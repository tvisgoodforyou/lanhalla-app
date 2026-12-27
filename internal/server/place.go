package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// The map for choosing where the LAN party is. The server asks OpenStreetMap,
// not the browser: so the pages still load nothing from other servers, and
// OpenStreetMap sees one address, that of the server. Nothing is asked before
// an admin opens the map or presses the search button.
//
// The rules of OpenStreetMap that shape this file: say which app is asking, at
// most one search per second, no searching while someone types, keep what was
// fetched, and be able to change or stop the service without a new version.
// https://operations.osmfoundation.org/policies/nominatim/
// https://operations.osmfoundation.org/policies/tiles/

// pinColumns is part of the migrations: never change it once released.
const pinColumns = `
ALTER TABLE editions ADD COLUMN lat REAL;
ALTER TABLE editions ADD COLUMN lon REAL;
`

const (
	maxPlace    = 80
	maxZoom     = 19
	maxLat      = 85.0511 // where the map ends
	maxTile     = 1 << 20
	keepTiles   = 600
	keepAnswers = 200
	tileAge     = 7 * 24 * time.Hour // when the answer does not say
	mapPause    = 10 * time.Minute   // after OpenStreetMap says no
)

type pin struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// clean checks a pin and rounds it to about a metre.
func (p *pin) clean() error {
	if math.Abs(p.Lat) > maxLat || math.Abs(p.Lon) > 180 {
		return bad("bad_request")
	}
	p.Lat, p.Lon = math.Round(p.Lat*1e5)/1e5, math.Round(p.Lon*1e5)/1e5
	return nil
}

// columns are lat and lon for the database, both empty without a pin.
func (p *pin) columns() (lat, lon any) {
	if p == nil {
		return nil, nil
	}
	return p.Lat, p.Lon
}

// mapConfig can be changed in map.json in the data folder, by hand. An empty
// address switches that part off.
type mapConfig struct {
	Search string `json:"search"` // a Nominatim server
	Tiles  string `json:"tiles"`  // with {z}, {x} and {y}
}

type tile struct {
	data  []byte
	etag  string
	until time.Time
}

type maps struct {
	conf  mapConfig
	agent string
	http  *http.Client
	gap   time.Duration // between two searches
	slots chan struct{} // tiles that are being fetched

	mu      sync.Mutex
	tiles   map[string]tile
	answers map[string][]found
	pause   time.Time

	searching sync.Mutex
	last      time.Time
}

func loadMaps(file, version string) *maps {
	m := &maps{
		conf:  mapConfig{Search: "https://nominatim.openstreetmap.org", Tiles: "https://tile.openstreetmap.org/{z}/{x}/{y}.png"},
		agent: "Lanhalla/" + version + " (LAN party server)",
		http: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		gap: 1100 * time.Millisecond, slots: make(chan struct{}, 4),
		tiles: map[string]tile{}, answers: map[string][]found{},
	}
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return m
	}
	if err == nil {
		err = json.Unmarshal(b, &m.conf)
	}
	if err != nil {
		// Someone wanted something else than the default: do not guess.
		log.Printf("map.json: %v", err)
		m.conf = mapConfig{}
	}
	return m
}

func (a *App) mapFile() string { return filepath.Join(a.store.dir, "map.json") }

// get asks the map service for something. A nil body means: not changed.
func (m *maps) get(ctx context.Context, address, lang, etag string) ([]byte, http.Header, error) {
	m.mu.Lock()
	paused := time.Now().Before(m.pause)
	m.mu.Unlock()
	if paused {
		return nil, nil, fail(http.StatusServiceUnavailable, "map_busy")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", m.agent)
	if lang != "" {
		req.Header.Set("Accept-Language", lang)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	res, err := m.http.Do(req)
	if err != nil {
		// Not in the log: the address holds what someone searched.
		return nil, nil, fail(http.StatusBadGateway, "map_offline")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotModified:
		return nil, res.Header, nil
	case http.StatusForbidden, http.StatusTooManyRequests:
		log.Printf("the map service refused with status %d", res.StatusCode)
		m.mu.Lock()
		m.pause = time.Now().Add(mapPause)
		m.mu.Unlock()
		return nil, nil, fail(http.StatusServiceUnavailable, "map_busy")
	default:
		log.Printf("the map service answered with status %d", res.StatusCode)
		return nil, nil, fail(http.StatusBadGateway, "map_offline")
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxTile+1))
	if err != nil || len(body) > maxTile {
		return nil, nil, fail(http.StatusBadGateway, "map_offline")
	}
	return body, res.Header, nil
}

// ---------- the picture of the map ----------

func (a *App) mapTile(w http.ResponseWriter, r *http.Request) error {
	z, err1 := strconv.Atoi(r.PathValue("z"))
	x, err2 := strconv.Atoi(r.PathValue("x"))
	y, err3 := strconv.Atoi(r.PathValue("y"))
	if err1 != nil || err2 != nil || err3 != nil || z < 0 || z > maxZoom || x < 0 || y < 0 || x >= 1<<z || y >= 1<<z {
		return errNotFound
	}
	if a.maps.conf.Tiles == "" {
		return fail(http.StatusServiceUnavailable, "map_off")
	}
	t, err := a.maps.tile(r.Context(), z, x, y)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", fmt.Sprintf("private, max-age=%d", max(0, int(time.Until(t.until).Seconds()))))
	_, err = w.Write(t.data)
	return err
}

func (m *maps) tile(ctx context.Context, z, x, y int) (tile, error) {
	key := fmt.Sprintf("%d/%d/%d", z, x, y)
	m.mu.Lock()
	old, have := m.tiles[key]
	m.mu.Unlock()
	if have && time.Now().Before(old.until) {
		return old, nil
	}
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	case <-ctx.Done():
		return tile{}, fail(http.StatusServiceUnavailable, "map_offline")
	}
	address := strings.NewReplacer("{z}", strconv.Itoa(z), "{x}", strconv.Itoa(x), "{y}", strconv.Itoa(y)).Replace(m.conf.Tiles)
	body, head, err := m.get(ctx, address, "", old.etag)
	if err != nil {
		if have {
			return old, nil // an old map is better than none
		}
		return tile{}, err
	}
	if body == nil {
		body = old.data
	}
	if !bytes.HasPrefix(body, []byte("\x89PNG\r\n\x1a\n")) {
		return tile{}, fail(http.StatusBadGateway, "map_offline")
	}
	t := tile{body, head.Get("ETag"), time.Now().Add(maxAge(head))}
	if t.etag == "" {
		t.etag = old.etag
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.tiles) >= keepTiles {
		for k := range m.tiles { // any one will do
			delete(m.tiles, k)
			break
		}
	}
	m.tiles[key] = t
	return t, nil
}

// maxAge is how long an answer stays good.
func maxAge(h http.Header) time.Duration {
	for _, part := range strings.Split(h.Get("Cache-Control"), ",") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(strings.ToLower(part)), "max-age="); ok {
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				return min(time.Duration(min(n, 1<<30))*time.Second, 365*24*time.Hour)
			}
		}
	}
	if t, err := http.ParseTime(h.Get("Expires")); err == nil {
		return max(0, time.Until(t))
	}
	return tileAge
}

// ---------- searching ----------

// found is one answer to a search. Name fits in the box, Full tells the
// difference between two places with the same name.
type found struct {
	Name string  `json:"name"`
	Full string  `json:"full"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	Zoom int     `json:"zoom"`
}

type osmPlace struct {
	Lat     string            `json:"lat"`
	Lon     string            `json:"lon"`
	Name    string            `json:"name"`
	Full    string            `json:"display_name"`
	Rank    int               `json:"place_rank"`
	Address map[string]string `json:"address"`
}

// mapSearch looks up a town or address, only when someone asks for it. It is a
// POST, so that an address never ends up in a history or log.
func (a *App) mapSearch(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Text string `json:"text"`
		Lang string `json:"lang"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	text, err := cleanText(in.Text, maxPlace, true)
	if err != nil {
		return err
	}
	return a.mapAnswer(w, r, "/search", in.Lang, url.Values{"q": {text}, "limit": {"5"}})
}

// mapName looks up the address of a spot on the map.
func (a *App) mapName(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Pin  pin    `json:"pin"`
		Lang string `json:"lang"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := in.Pin.clean(); err != nil {
		return err
	}
	return a.mapAnswer(w, r, "/reverse", in.Lang, url.Values{
		"lat": {strconv.FormatFloat(in.Pin.Lat, 'f', 5, 64)}, "lon": {strconv.FormatFloat(in.Pin.Lon, 'f', 5, 64)}})
}

func (a *App) mapAnswer(w http.ResponseWriter, r *http.Request, what, lang string, q url.Values) error {
	if !langs[lang] {
		return bad("bad_request")
	}
	if a.maps.conf.Search == "" {
		return fail(http.StatusServiceUnavailable, "map_off")
	}
	out, err := a.maps.ask(r.Context(), what, lang, q)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"places": out})
}

func (m *maps) ask(ctx context.Context, what, lang string, q url.Values) ([]found, error) {
	q.Set("format", "jsonv2")
	q.Set("addressdetails", "1")
	key := lang + what + "?" + q.Encode()

	// One at a time, and with a pause in between.
	m.searching.Lock()
	defer m.searching.Unlock()
	m.mu.Lock()
	known, ok := m.answers[key]
	m.mu.Unlock()
	if ok {
		return known, nil
	}
	select {
	case <-time.After(time.Until(m.last.Add(m.gap))):
	case <-ctx.Done():
		return nil, fail(http.StatusServiceUnavailable, "map_offline")
	}
	body, _, err := m.get(ctx, strings.TrimSuffix(m.conf.Search, "/")+what+"?"+q.Encode(), lang, "")
	m.last = time.Now()
	if err != nil {
		return nil, err
	}
	var list []osmPlace
	if what == "/reverse" {
		var one osmPlace // without a place when there is nothing, such as at sea
		err = json.Unmarshal(body, &one)
		list = []osmPlace{one}
	} else {
		err = json.Unmarshal(body, &list)
	}
	if err != nil {
		return nil, fail(http.StatusBadGateway, "map_offline")
	}
	out := []found{}
	seen := map[string]bool{}
	for _, p := range list {
		// A town is often in the list twice, once as a spot and once as an area.
		if f, ok := p.found(); ok && len(out) < 5 && !seen[f.Full] {
			seen[f.Full] = true
			out = append(out, f)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.answers) >= keepAnswers {
		clear(m.answers)
	}
	m.answers[key] = out
	return out, nil
}

// numberFirst are countries that write "12 High Street".
var numberFirst = map[string]bool{"fr": true, "gb": true, "ie": true, "lu": true, "us": true, "ca": true, "au": true, "nz": true}

func (p osmPlace) found() (found, bool) {
	lat, err1 := strconv.ParseFloat(p.Lat, 64)
	lon, err2 := strconv.ParseFloat(p.Lon, 64)
	at := pin{lat, lon}
	if err1 != nil || err2 != nil || math.IsNaN(lat) || math.IsNaN(lon) || at.clean() != nil {
		return found{}, false
	}
	first := func(keys ...string) string {
		for _, k := range keys {
			if v := p.Address[k]; v != "" {
				return v
			}
		}
		return ""
	}
	road, nr := first("road", "pedestrian", "footway", "square"), first("house_number")
	if road == "" && nr != "" { // a square can be written down like this
		road = first("place", "locality")
	}
	street := road
	if road != "" && nr != "" {
		street = road + " " + nr
		if numberFirst[p.Address["country_code"]] {
			street = nr + " " + road
		}
	}
	town := first("city", "town", "village", "hamlet", "municipality")
	parts := []string{}
	if p.Name != road && p.Name != town {
		parts = append(parts, p.Name)
	}
	parts = append(parts, street)
	if street != "" { // a postcode says little next to a whole town
		town = strings.TrimSpace(first("postcode") + " " + town)
	}
	parts = append(parts, town)
	name := ""
	for _, s := range parts {
		if s = plain(s, maxPlace); s == "" {
			continue
		}
		if name != "" {
			s = name + ", " + s
		}
		name = s
	}
	full := plain(p.Full, 200)
	if name == "" {
		name = full
	}
	if name = plain(name, maxPlace); name == "" {
		return found{}, false
	}
	zoom := 13
	switch {
	case p.Rank >= 26: // a street, a building
		zoom = 17
	case p.Rank > 0 && p.Rank < 12: // a province, a country
		zoom = 7
	}
	return found{name, full, at.Lat, at.Lon, zoom}, true
}

// plain makes text from outside fit the rules of cleanText.
func plain(s string, maxLen int) string {
	s = strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || c == unicode.ReplacementChar {
			return ' '
		}
		return c
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxLen {
		s = strings.TrimSpace(string(r[:maxLen]))
	}
	return s
}
