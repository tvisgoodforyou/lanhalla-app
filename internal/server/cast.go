package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	gomaps "maps"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"lanhalla/internal/helper"
)

// The game view: players share the window of their game, and Lanhalla shows one
// player, or two next to each other, on the big screen and in the broadcast.
// Players do that in the browser: in Lanhalla itself over https, or with the
// small program in cmd/spelbeeld, which they download here. OBS can do it too.
// It is off until the main organiser turns it on.
//
// MediaMTX, a separate program, carries the pictures (castmedia.go). Only its
// UDP port is open to the local network. Everyone else talks to Lanhalla, which
// checks who may send or watch before it passes the question on.
//
// The broadcast goes from OBS on this PC to MediaMTX, which sends the same
// stream to Twitch and YouTube. So it is encoded once.

const castMaxSDP = 64 << 10

// castPlatforms are where a broadcast can go, always over an encrypted
// connection. The stream key comes after the hash.
var castPlatforms = []struct{ name, dest string }{
	{"twitch", "rtmps://ingest.global-contribute.live-video.net/app#"},
	{"youtube", "rtmps://a.rtmps.youtube.com/live2#"},
}

var (
	castKeyRE     = regexp.MustCompile(`^[A-Za-z0-9_-]{8,200}$`)
	castSecretRE  = regexp.MustCompile(`^[A-Z2-7]{26,52}$`)
	castSessionRE = regexp.MustCompile(`^[0-9a-f-]{36}$`)
)

// castConfig belongs to this PC and holds the stream keys. So it is in a file of
// its own and never in the database, a backup, the log or an answer.
type castConfig struct {
	On       bool              `json:"on"`
	OnScreen bool              `json:"onScreen"` // also on the big screen
	Two      bool              `json:"two"`      // two players next to each other
	Seconds  int               `json:"seconds"`  // how long a turn takes
	Secret   string            `json:"secret"`   // the keys of the players are made from this
	Studio   string            `json:"studio"`   // what OBS on this PC needs for the broadcast
	Keys     map[string]string `json:"keys"`     // the stream keys, by platform
}

// storeID is the number of Lanhalla in the Microsoft Store, the same as in
// store/identity.json. When it is empty, players only get the download.
var storeID = "9PB8N7RMPRRM"

type cast struct {
	file    string
	exe     string // MediaMTX
	program string // what players download
	port    int    // the first of four ports
	changed func()
	wake    chan struct{}
	done    chan struct{}
	http    *http.Client
	tries   *limiter

	mu       sync.Mutex
	cfg      castConfig
	pass     string // between Lanhalla and MediaMTX, new at each start
	running  bool
	problem  string
	newKeys  bool // MediaMTX does not know the stream keys yet
	director castDirector
	targets  map[string]string // how sending to each platform goes
}

func loadCast(file string, port int, changed func()) *cast {
	c := &cast{file: file, port: port, changed: changed, wake: make(chan struct{}, 1), done: make(chan struct{}),
		http: &http.Client{Timeout: 12 * time.Second}, tries: newLimiter(20, 10*time.Minute), targets: map[string]string{}}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Join(filepath.Dir(exe), "spelbeeld")
		c.exe, c.program = filepath.Join(dir, "mediamtx"), filepath.Join(dir, "spelbeeld.exe")
		if runtime.GOOS == "windows" {
			c.exe += ".exe"
		}
	}
	b, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(b, &c.cfg)
	}
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("cast.json: %v", err)
		}
		c.cfg = castConfig{OnScreen: true}
	}
	gomaps.DeleteFunc(c.cfg.Keys, func(_, key string) bool { return !castKeyRE.MatchString(key) })
	if c.cfg.Keys == nil {
		c.cfg.Keys = map[string]string{}
	}
	if !castSecretRE.MatchString(c.cfg.Secret) || !castSecretRE.MatchString(c.cfg.Studio) {
		c.cfg.On = false
		c.cfg.Secret, c.cfg.Studio = rand.Text(), rand.Text()
	}
	if c.cfg.Seconds < castMinTurn || c.cfg.Seconds > castMaxTurn {
		c.cfg.Seconds = 30
	}
	return c
}

// save needs the lock.
func (c *cast) save(next castConfig) error {
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := os.WriteFile(c.file, b, 0o600); err != nil {
		return err
	}
	c.cfg = next
	return nil
}

func (a *App) castFile() string { return filepath.Join(a.store.dir, "cast.json") }

func (a *App) castRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/cast", a.player(a.myCast))
	mux.HandleFunc("GET /api/cast/program", a.player(a.castProgram))
	// The program and OBS have no login; they send the key of the player.
	mux.HandleFunc("POST /api/cast/whip", a.wrap(a.castSend))
	mux.HandleFunc("DELETE /api/cast/whip/{session}", a.wrap(a.castStop))
	mux.HandleFunc("POST /api/screen/cast/{id}", a.wrap(a.castWatch))
	mux.HandleFunc("PUT /api/admin/cast", a.owner(a.castSwitch))
	mux.HandleFunc("PUT /api/admin/cast/keys/{platform}", a.owner(a.saveCastKey))
	mux.HandleFunc("DELETE /api/admin/cast/keys/{platform}", a.owner(a.deleteCastKey))
	mux.HandleFunc("GET /api/admin/cast/studio", a.owner(a.castStudio))
	mux.HandleFunc("PUT /api/admin/cast/director", a.admin(a.castDirect))
}

// ---------- players ----------

// key is what lets a player send. It is made from the invite code, so a
// new code or a deleted player also ends it.
func (c *cast) key(id int64, codeHash string) string {
	c.mu.Lock()
	mac := hmac.New(sha256.New, []byte(c.cfg.Secret))
	c.mu.Unlock()
	fmt.Fprintf(mac, "%d|%s", id, codeHash)
	return fmt.Sprintf("%d.%s", id, base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:18]))
}

// castCode returns the hash of the code of someone who takes part now, or "".
func (s *Store) castCode(id int64) (string, error) {
	var hash string
	err := s.db.QueryRow(`SELECT p.code_hash FROM players p JOIN edition_players ep ON ep.player_id = p.id
		JOIN editions e ON e.id = ep.edition_id WHERE p.id = ? AND p.deleted = 0 AND p.code_hash IS NOT NULL AND e.active = 1`, id).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return hash, err
}

func (a *App) myCast(w http.ResponseWriter, r *http.Request, p *player) error {
	hash, err := a.store.castCode(p.ID)
	if err != nil {
		return err
	}
	if hash == "" || !a.cast.isOn() {
		return errNotFound
	}
	key := a.cast.key(p.ID, hash)
	_, err = os.Stat(a.cast.program)
	out := map[string]any{"key": key, "program": err == nil && !isOutside(r)}
	if storeID != "" && !isOutside(r) {
		lang, err := a.castLang(r)
		if err != nil {
			return err
		}
		// Only an address on this network fits in a link.
		if link, err := helper.Link(helper.Ticket{Server: "http://" + r.Host, Key: key, Name: p.Name, Lang: lang}); err == nil {
			out["link"], out["store"] = link, "https://apps.microsoft.com/detail/"+storeID
		}
	}
	return writeJSON(w, http.StatusOK, out)
}

// castLang is the language that the page of the player has now.
func (a *App) castLang(r *http.Request) (string, error) {
	if lang := r.URL.Query().Get("lang"); langs[lang] {
		return lang, nil
	}
	o, err := a.store.org()
	if err != nil {
		return "", err
	}
	return o.Lang, nil
}

// castProgram is the small program for this player. The address and the key are
// added at the end of the file, so there is nothing to fill in.
func (a *App) castProgram(w http.ResponseWriter, r *http.Request, p *player) error {
	hash, err := a.store.castCode(p.ID)
	if err != nil {
		return err
	}
	if hash == "" || !a.cast.isOn() || isOutside(r) {
		return errNotFound
	}
	lang, err := a.castLang(r)
	if err != nil {
		return err
	}
	ticket, err := helper.Seal(helper.Ticket{Server: "http://" + r.Host, Key: a.cast.key(p.ID, hash), Name: p.Name, Lang: lang})
	if err != nil {
		return err
	}
	f, err := os.Open(a.cast.program)
	if err != nil {
		return fail(http.StatusConflict, "cast_missing")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="Lanhalla-spelbeeld.exe"`)
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size()+int64(len(ticket)), 10))
	if _, err := io.Copy(w, f); err == nil {
		w.Write(ticket)
	}
	return nil
}

func (c *cast) isOn() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.On
}

// castPlayer checks the key of a sender and returns the player. The question may
// come over https, but the pictures only arrive on the local network.
func (a *App) castPlayer(r *http.Request) (int64, error) {
	if !a.cast.isOn() {
		return 0, errNotFound
	}
	from := clientIP(r).String()
	if !a.cast.tries.take(from) {
		return 0, fail(http.StatusTooManyRequests, "too_many")
	}
	got, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	number, _, _ := strings.Cut(got, ".")
	id, err := strconv.ParseInt(number, 10, 64)
	if err != nil {
		return 0, fail(http.StatusUnauthorized, "bad_link")
	}
	hash, err := a.store.castCode(id)
	if err != nil {
		return 0, err
	}
	if hash == "" || subtle.ConstantTimeCompare([]byte(got), []byte(a.cast.key(id, hash))) != 1 {
		return 0, fail(http.StatusUnauthorized, "bad_link")
	}
	a.cast.tries.ok(from)
	return id, nil
}

// castSend is WHIP (RFC 9725): a sender offers its picture and gets an answer.
func (a *App) castSend(w http.ResponseWriter, r *http.Request) error {
	id, err := a.castPlayer(r)
	if err != nil {
		return err
	}
	res, err := a.cast.exchange(w, r, castPath(id)+"/whip")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	session := res.Header.Get("Location")
	session = session[strings.LastIndex(session, "/")+1:]
	if !castSessionRE.MatchString(session) {
		return errors.New("cast: no session in the answer of MediaMTX")
	}
	w.Header().Set("Location", "/api/cast/whip/"+session)
	return sendSDP(w, res)
}

func (a *App) castStop(w http.ResponseWriter, r *http.Request) error {
	id, err := a.castPlayer(r)
	if err != nil {
		return err
	}
	session := r.PathValue("session")
	if !castSessionRE.MatchString(session) {
		return errNotFound
	}
	res, err := a.cast.ask(r.Context(), http.MethodDelete, a.cast.mediaURL(castPath(id)+"/whip/"+session), "", nil)
	if err != nil {
		return errCastOff
	}
	res.Body.Close()
	poke(a.cast.wake)
	w.WriteHeader(http.StatusOK)
	return nil
}

// castWatch is WHEP: the big screen and the page for OBS get the picture of a
// player, but only while the director shows that player.
func (a *App) castWatch(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.screenToken(r); err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	a.cast.mu.Lock()
	shown := slices.Contains(a.cast.director.shown, id)
	a.cast.mu.Unlock()
	if !shown || !a.cast.isOn() || isOutside(r) {
		return errNotFound
	}
	res, err := a.cast.exchange(w, r, castPath(id)+"/whep")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return sendSDP(w, res)
}

var errCastOff = fail(http.StatusServiceUnavailable, "cast_stopped")

// exchange passes an offer on to MediaMTX. Nothing else of the request goes along.
func (c *cast) exchange(w http.ResponseWriter, r *http.Request, path string) (*http.Response, error) {
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/sdp" {
		return nil, fail(http.StatusUnsupportedMediaType, "bad_request")
	}
	offer, err := io.ReadAll(http.MaxBytesReader(w, r.Body, castMaxSDP))
	if err != nil {
		return nil, bad("bad_request")
	}
	res, err := c.ask(r.Context(), http.MethodPost, c.mediaURL(path), "application/sdp", bytes.NewReader(offer))
	if err != nil {
		return nil, errCastOff
	}
	if res.StatusCode != http.StatusCreated {
		res.Body.Close()
		return nil, fail(http.StatusConflict, "cast_refused")
	}
	return res, nil
}

func sendSDP(w http.ResponseWriter, res *http.Response) error {
	answer, err := io.ReadAll(io.LimitReader(res.Body, castMaxSDP))
	if err != nil {
		return errCastOff
	}
	w.Header().Set("Content-Type", "application/sdp")
	w.WriteHeader(http.StatusCreated)
	w.Write(answer)
	return nil
}

// ---------- what the pages see ----------

// castMe tells a player whether they are live and on screen.
func (a *App) castMe(r *http.Request, id int64) map[string]bool {
	if !a.cast.isOn() {
		return map[string]bool{"on": false}
	}
	a.cast.mu.Lock()
	defer a.cast.mu.Unlock()
	d := &a.cast.director
	return map[string]bool{"on": true, "live": slices.Contains(d.online, id), "shown": slices.Contains(d.shown, id)}
}

// castScreen lists who the director shows, from left to right.
func (a *App) castScreen(edition int64) (map[string]any, error) {
	people, err := a.store.participants(edition)
	if err != nil {
		return nil, err
	}
	a.cast.mu.Lock()
	defer a.cast.mu.Unlock()
	shown := []player{}
	for _, id := range a.cast.director.shown {
		if i := slices.IndexFunc(people, func(p player) bool { return p.ID == id }); i >= 0 {
			shown = append(shown, people[i])
		}
	}
	return map[string]any{"onScreen": a.cast.cfg.OnScreen, "shown": shown}, nil
}

// castAdmin never has a stream key, only which ones are there.
func (a *App) castAdmin(owner bool) map[string]any {
	c := a.cast
	c.mu.Lock()
	defer c.mu.Unlock()
	d := &c.director
	out := map[string]any{"on": c.cfg.On, "running": c.running, "problem": c.problem, "onScreen": c.cfg.OnScreen, "two": c.cfg.Two, "seconds": c.cfg.Seconds,
		"online": append([]int64{}, d.online...), "shown": append([]int64{}, d.shown...), "pins": append([]int64{}, d.pins...)}
	if owner {
		_, err := os.Stat(c.exe)
		out["ready"] = err == nil
		targets := []map[string]any{}
		for _, p := range castPlatforms {
			targets = append(targets, map[string]any{"name": p.name, "set": c.cfg.Keys[p.name] != "", "state": c.targets[p.name]})
		}
		out["targets"] = targets
	}
	return out
}

// ---------- management ----------

func (a *App) castSwitch(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		On bool `json:"on"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	c := a.cast
	if _, err := os.Stat(c.exe); in.On && err != nil {
		return fail(http.StatusConflict, "cast_missing")
	}
	return a.changeCast(w, func(next *castConfig) { next.On = in.On })
}

func (a *App) changeCast(w http.ResponseWriter, change func(*castConfig)) error {
	c := a.cast
	c.mu.Lock()
	next := c.cfg
	next.Keys = gomaps.Clone(c.cfg.Keys)
	change(&next)
	err := c.save(next)
	c.mu.Unlock()
	if err != nil {
		return err
	}
	poke(c.wake)
	return a.done(w)
}

func (c *cast) turnOff() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.cfg.On {
		return nil
	}
	next := c.cfg
	next.On = false
	defer poke(c.wake)
	return c.save(next)
}

func castPlatform(r *http.Request) (string, error) {
	name := r.PathValue("platform")
	for _, p := range castPlatforms {
		if p.name == name {
			return name, nil
		}
	}
	return "", errNotFound
}

func (a *App) saveCastKey(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Key string `json:"key"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	name, err := castPlatform(r)
	if err != nil {
		return err
	}
	key := strings.TrimSpace(in.Key)
	if !castKeyRE.MatchString(key) {
		return bad("cast_key")
	}
	return a.changeCast(w, func(next *castConfig) {
		next.Keys[name] = key
		a.cast.newKeys = true
	})
}

func (a *App) deleteCastKey(w http.ResponseWriter, r *http.Request) error {
	name, err := castPlatform(r)
	if err != nil {
		return err
	}
	return a.changeCast(w, func(next *castConfig) {
		delete(next.Keys, name)
		a.cast.newKeys = true
	})
}

// castStudio is the address for OBS on this PC. It is only good on this PC.
func (a *App) castStudio(w http.ResponseWriter, r *http.Request) error {
	if !fromThisPC(r) {
		return fail(http.StatusForbidden, "only_this_pc")
	}
	a.cast.mu.Lock()
	defer a.cast.mu.Unlock()
	return writeJSON(w, http.StatusOK, map[string]string{"server": fmt.Sprintf("rtmp://%s/%s?user=studio&pass=%s", a.cast.addr(castRTMP), castBroadcast, a.cast.cfg.Studio)})
}

func (a *App) castDirect(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Pins     []int64 `json:"pins"`
		Two      bool    `json:"two"`
		Seconds  int     `json:"seconds"`
		OnScreen bool    `json:"onScreen"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.Pins) > 2 || (len(in.Pins) == 2 && (in.Pins[0] == in.Pins[1] || !in.Two)) || in.Seconds < castMinTurn || in.Seconds > castMaxTurn {
		return bad("bad_request")
	}
	for _, id := range in.Pins {
		if hash, err := a.store.castCode(id); err != nil {
			return err
		} else if hash == "" {
			return errNotFound
		}
	}
	return a.changeCast(w, func(next *castConfig) {
		next.Two, next.Seconds, next.OnScreen = in.Two, in.Seconds, in.OnScreen
		a.cast.director.pins = in.Pins
	})
}
