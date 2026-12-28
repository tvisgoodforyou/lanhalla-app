package server

import (
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Notifications on a locked phone. Each player turns them on per device, and
// that works only through the https address. A notification says that there is
// something, never who wrote it or what it says.

// pushTables is part of the migrations: never change it once released.
//
// A device belongs to one login, so that it stops when that login ends.
const pushTables = `
CREATE TABLE push_devices (
  session TEXT PRIMARY KEY REFERENCES sessions(token_hash) ON DELETE CASCADE,
  endpoint TEXT NOT NULL UNIQUE,
  key BLOB NOT NULL,
  auth BLOB NOT NULL,
  lang TEXT NOT NULL,
  direct INTEGER NOT NULL,
  groups INTEGER NOT NULL,
  matches INTEGER NOT NULL,
  news INTEGER NOT NULL
);
`

const (
	chatPushWait  = 4 * time.Second  // someone who is reading along needs no notification
	chatPushAgain = 10 * time.Minute // for more in a chat that stays unread
	matchPushTime = 5 * time.Minute  // before a match starts
	pushAtOnce    = 8
)

type pushSub struct {
	endpoint, lang string
	key, auth      []byte
}

type pushChoice struct {
	Lang    string `json:"lang"`
	Direct  bool   `json:"direct"`
	Groups  bool   `json:"groups"`
	Matches bool   `json:"matches"`
	News    bool   `json:"news"`
}

type pusher struct {
	file  string
	http  *http.Client
	ctx   context.Context
	slots chan struct{}

	mu     sync.Mutex
	key    *ecdsa.PrivateKey
	public string
	tokens map[string]signedToken
	told   map[[2]int64]toldChat // by chat and player
	soon   map[int64]string      // matches that were announced, with their start
}

type toldChat struct {
	read int64
	at   time.Time
}

func newPusher(ctx context.Context, file string) *pusher {
	return &pusher{file: file, ctx: ctx, slots: make(chan struct{}, pushAtOnce),
		tokens: map[string]signedToken{}, told: map[[2]int64]toldChat{}, soon: map[int64]string{},
		http: &http.Client{
			Timeout:       15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}}
}

// loadKey reads the key of this server, or makes one the first time. It belongs
// to this PC and is secret, so it has a file of its own and is never in the
// database, a backup or an answer. The caller holds mu.
func (p *pusher) loadKey() (*ecdsa.PrivateKey, error) {
	if p.key != nil {
		return p.key, nil
	}
	var saved struct {
		Key []byte `json:"key"`
	}
	b, err := os.ReadFile(p.file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var key *ecdsa.PrivateKey
	if err == nil {
		if err = json.Unmarshal(b, &saved); err == nil {
			key, err = ecdsa.ParseRawPrivateKey(elliptic.P256(), saved.Key)
		}
		if err != nil {
			log.Println("push.json is broken; making a new key") // devices sign up again by themselves
		}
	}
	if key == nil {
		if key, err = newPushKey(); err != nil {
			return nil, err
		}
		if saved.Key, err = key.Bytes(); err != nil {
			return nil, err
		}
		if b, err = json.Marshal(saved); err != nil {
			return nil, err
		}
		if err := os.WriteFile(p.file, b, 0o600); err != nil {
			return nil, err
		}
	}
	public, err := key.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	p.key, p.public = key, b64.EncodeToString(public)
	return key, nil
}

func (p *pusher) publicKey() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err := p.loadKey()
	return p.public, err
}

// ---------- what a player sets ----------

func (a *App) pushRoutes(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/push", a.player(a.pushSave))
	mux.HandleFunc("DELETE /api/push", a.player(a.pushStop))
	mux.HandleFunc("POST /api/push/test", a.player(a.pushTest))
}

func sessionHash(r *http.Request) string {
	c, err := r.Cookie(playerCookie)
	if err != nil {
		return ""
	}
	return hashSecret(c.Value)
}

// pushInfo tells the page of a player what is possible and what is on. url is
// the address where it works, for someone who is on the local address now.
func (a *App) pushInfo(r *http.Request) (map[string]any, error) {
	if o, err := a.store.org(); err != nil || o.off("push") {
		return nil, err
	}
	out := map[string]any{"url": a.ownURL(), "on": nil}
	if !isOutside(r) || a.ownURL() == "" {
		return out, nil
	}
	key, err := a.push.publicKey()
	if err != nil {
		// Only notifications fail then, not the page.
		log.Printf("push: %v", err)
		return out, nil
	}
	out["key"] = key
	var c pushChoice
	err = a.store.db.QueryRow("SELECT lang, direct, groups, matches, news FROM push_devices WHERE session = ?", sessionHash(r)).
		Scan(&c.Lang, &c.Direct, &c.Groups, &c.Matches, &c.News)
	if err == nil {
		out["on"] = c
	} else if err != sql.ErrNoRows {
		return nil, err
	}
	return out, nil
}

func (a *App) pushSave(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		pushChoice
		Endpoint string `json:"endpoint"`
		Key      string `json:"key"`
		Auth     string `json:"auth"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !isOutside(r) || a.ownURL() == "" {
		return fail(http.StatusConflict, "push_https")
	}
	if !a.profiles.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	key, err1 := b64.DecodeString(in.Key)
	auth, err2 := b64.DecodeString(in.Auth)
	if _, ok := cleanEndpoint(in.Endpoint); !ok || err1 != nil || err2 != nil || len(auth) != 16 || !langs[in.Lang] {
		return bad("push_browser")
	}
	if _, err := ecdh.P256().NewPublicKey(key); err != nil {
		return bad("push_browser")
	}
	err := a.store.tx(func(tx *sql.Tx) error {
		// The same browser may have been used by someone else before.
		if _, err := tx.Exec("DELETE FROM push_devices WHERE endpoint = ? OR session = ?", in.Endpoint, sessionHash(r)); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO push_devices (session, endpoint, key, auth, lang, direct, groups, matches, news)
			SELECT token_hash, ?, ?, ?, ?, ?, ?, ?, ? FROM sessions WHERE token_hash = ?`,
			in.Endpoint, key, auth, in.Lang, in.Direct, in.Groups, in.Matches, in.News, sessionHash(r))
		return err
	})
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) pushStop(w http.ResponseWriter, r *http.Request, _ *player) error {
	if _, err := a.store.db.Exec("DELETE FROM push_devices WHERE session = ?", sessionHash(r)); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// pushTest sends a notification to the device that asks for it.
func (a *App) pushTest(w http.ResponseWriter, r *http.Request, p *player) error {
	if !a.profiles.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	subs, err := a.pushSubs("d.session = ?", sessionHash(r))
	if err != nil {
		return err
	}
	if len(subs) == 0 || a.ownURL() == "" {
		return fail(http.StatusConflict, "push_off")
	}
	if err := a.pushTo(subs[0], "pushTest", "now", 10*time.Minute); err != nil {
		if err == errPushGone {
			return fail(http.StatusConflict, "push_off")
		}
		return fail(http.StatusConflict, "push_failed")
	}
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- sending ----------

// pushSubs finds devices with a login that still counts.
func (a *App) pushSubs(where string, args ...any) ([]pushSub, error) {
	return query(a.store, func(r *sql.Rows, s *pushSub) error { return r.Scan(&s.endpoint, &s.key, &s.auth, &s.lang) },
		"SELECT d.endpoint, d.key, d.auth, d.lang FROM push_devices d JOIN sessions s ON s.token_hash = d.session WHERE s.expires > ? AND "+where,
		append([]any{time.Now().Unix()}, args...)...)
}

// pushTo sends one text to one device. open is the page behind it.
func (a *App) pushTo(s pushSub, text, open string, life time.Duration) error {
	base := a.ownURL()
	if base == "" {
		return nil
	}
	// Newer iPhones show this form by themselves, also without our script.
	payload, err := json.Marshal(map[string]any{"web_push": 8030, "notification": map[string]string{
		"title": a.text(text, s.lang), "lang": s.lang, "tag": text, "navigate": base + "/#open=" + open,
	}})
	if err != nil {
		return err
	}
	err = a.push.post(a.push.ctx, s, payload, base, life)
	if err == errPushGone {
		if _, e := a.store.db.Exec("DELETE FROM push_devices WHERE endpoint = ?", s.endpoint); e != nil {
			log.Printf("push: %v", e)
		}
	}
	return err
}

// pushAll sends one text to all devices of some players that asked for this
// kind: direct, groups, matches or news. No players means everyone.
func (a *App) pushAll(kind string, players []int64, text, open string, life time.Duration) {
	if o, err := a.store.org(); err != nil || o.off("push") {
		return
	}
	where, args := "d."+kind+" = 1", []any{}
	if kind != "matches" { // someone who chose not to be disturbed still wants to play
		where += ` AND NOT EXISTS (SELECT 1 FROM players p WHERE p.id = s.player_id AND p.status IN ('busy','sleeping') AND (p.status_until = '' OR p.status_until > ?))`
		args = append(args, now())
	}
	if players != nil {
		if len(players) == 0 {
			return
		}
		where += " AND s.player_id IN (?" + strings.Repeat(",?", len(players)-1) + ")"
		for _, id := range players {
			args = append(args, id)
		}
	}
	subs, err := a.pushSubs(where, args...)
	if err != nil {
		log.Printf("push: %v", err)
		return
	}
	for _, s := range subs {
		select {
		case a.push.slots <- struct{}{}:
		case <-a.push.ctx.Done():
			return
		}
		go func() {
			defer func() { <-a.push.slots }()
			if err := a.pushTo(s, text, open, life); err != nil && err != errPushGone && a.push.ctx.Err() == nil {
				log.Printf("push: %v", err)
			}
		}()
	}
}

// pushChat tells the players who have not read a chat after a few seconds.
func (a *App) pushChat(chat int64) {
	if a.ownURL() == "" {
		return
	}
	time.AfterFunc(chatPushWait, func() {
		if a.push.ctx.Err() != nil {
			return
		}
		if err := a.pushUnread(chat); err != nil {
			log.Printf("push: %v", err)
		}
	})
}

func (a *App) pushUnread(chat int64) error {
	type unread struct {
		player, read int64
		kind         string
	}
	list, err := query(a.store, func(r *sql.Rows, u *unread) error { return r.Scan(&u.player, &u.read, &u.kind) },
		`SELECT cm.player_id, cm.read_id, c.kind FROM chat_members cm JOIN chats c ON c.id = cm.chat_id WHERE c.id = ?
		AND EXISTS (SELECT 1 FROM push_devices d JOIN sessions s ON s.token_hash = d.session WHERE s.player_id = cm.player_id)
		AND EXISTS (SELECT 1 FROM messages m WHERE `+sees+` AND m.id > cm.read_id AND m.player_id <> cm.player_id AND m.kind = 'message' AND m.deleted = 0)`, chat)
	if err != nil {
		return err
	}
	var players []int64
	kind := ""
	p := a.push
	p.mu.Lock()
	for k, t := range p.told {
		if time.Since(t.at) > chatPushAgain {
			delete(p.told, k)
		}
	}
	for _, u := range list {
		kind = u.kind
		k := [2]int64{chat, u.player}
		if t, ok := p.told[k]; ok && t.read == u.read {
			continue // there is already one on the screen
		}
		p.told[k] = toldChat{u.read, time.Now()}
		players = append(players, u.player)
	}
	p.mu.Unlock()
	if players == nil {
		return nil
	}
	if kind == "group" {
		a.pushAll("groups", players, "pushGroup", "chat", 4*time.Hour)
	} else {
		a.pushAll("direct", players, "pushDirect", "chat", 4*time.Hour)
	}
	return nil
}

// pushReported asks the other side whether a result is right.
func (a *App) pushReported(match int64) {
	if a.ownURL() == "" {
		return
	}
	players, err := query(a.store, func(r *sql.Rows, id *int64) error { return r.Scan(id) },
		`SELECT mp.player_id FROM match_players mp JOIN matches m ON m.id = mp.match_id
		WHERE m.id = ? AND m.status = 'reported' AND mp.side <> m.reported_by`, match)
	if err != nil {
		log.Printf("push: %v", err)
		return
	}
	if len(players) > 0 {
		go a.pushAll("matches", players, "pushReported", "now", time.Hour)
	}
}

func (a *App) pushNews() {
	if a.ownURL() != "" {
		go a.pushAll("news", nil, "pushNews", "now", 4*time.Hour)
	}
}

// watchMatches announces matches that are about to start.
func (a *App) watchMatches(ctx context.Context) {
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if a.ownURL() == "" {
			continue
		}
		if err := a.pushMatchesAt(time.Now()); err != nil {
			log.Printf("push: %v", err)
		}
	}
}

func (a *App) pushMatchesAt(at time.Time) error {
	const form = "2006-01-02T15:04" // as typed, in the time of this PC
	type row struct {
		match, player int64
		starts        string
	}
	rows, err := query(a.store, func(r *sql.Rows, x *row) error { return r.Scan(&x.match, &x.starts, &x.player) },
		`SELECT m.id, m.starts_at, mp.player_id FROM matches m JOIN match_players mp ON mp.match_id = m.id JOIN editions e ON e.id = m.edition_id
		WHERE e.active = 1 AND m.status = 'planned' AND m.starts_at > ? AND m.starts_at <= ? ORDER BY m.id`, at.Format(form), at.Add(matchPushTime).Format(form))
	if err != nil {
		return err
	}
	p := a.push
	now := map[int64]string{}
	var players []int64
	p.mu.Lock()
	for _, x := range rows {
		now[x.match] = x.starts
		if p.soon[x.match] != x.starts {
			players = append(players, x.player)
		}
	}
	p.soon = now
	p.mu.Unlock()
	if len(players) > 0 {
		a.pushAll("matches", players, "pushMatch", "now", matchPushTime)
	}
	return nil
}

// ---------- texts ----------

// text finds a text of the pages in one language.
func (a *App) text(key, lang string) string {
	a.textsOnce.Do(func() {
		b, err := fs.ReadFile(a.static, "i18n.json")
		if err == nil {
			err = json.Unmarshal(b, &a.texts)
		}
		if err != nil {
			log.Printf("i18n.json: %v", err)
		}
	})
	for i, l := range []string{"nl", "en", "fr", "de", "es"} {
		if row := a.texts[key]; l == lang && i < len(row) {
			return row[i]
		}
	}
	return "Lanhalla"
}

// ---------- the app on the home screen ----------

// An iPhone gives notifications only to a page on the home screen, and a script
// for notifications has to come from the top folder.
func (a *App) pushPages(mux *http.ServeMux) {
	mux.HandleFunc("GET /sw.js", a.page("js/sw.js"))
	mux.HandleFunc("GET /app.webmanifest", a.page("app.webmanifest"))
}

func (a *App) pushFile() string { return filepath.Join(a.store.dir, "push.json") }
