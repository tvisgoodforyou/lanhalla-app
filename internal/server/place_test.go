package server

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeMap struct {
	mu     sync.Mutex
	asked  []*http.Request
	status int
	body   string
	header http.Header
}

func (f *fakeMap) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, r)
	return &http.Response{StatusCode: f.status, Header: f.header, Body: io.NopCloser(strings.NewReader(f.body)), Request: r}, nil
}

func mapApp(t *testing.T) (*App, *client, *client, *fakeMap) {
	t.Helper()
	a, h, admin, codes := fullParty(t)
	f := &fakeMap{status: 200, header: http.Header{}}
	a.maps.http.Transport, a.maps.gap = f, 0
	return a, admin, login(t, h, codes[0]), f
}

func TestPinOnlyForPlayers(t *testing.T) {
	a, admin, noor, _ := mapApp(t)
	save := func(want int, p any) {
		admin.call(want, "PUT", "/api/admin/edition", m{"name": "Zomer", "from": "2027-02-19", "to": "2027-02-21", "place": "Garage", "pin": p})
	}
	pinOf := func(c *client, path string) any { return c.call(200, "GET", path, nil)["edition"].(m)["pin"] }
	save(200, m{"lat": 51.0543421, "lon": 3.7174243})
	for path, c := range map[string]*client{"/api/admin/state": admin, "/api/me": noor} {
		if p, _ := pinOf(c, path).(m); p["lat"] != 51.05434 || p["lon"] != 3.71742 {
			t.Errorf("%s: pin %v", path, p)
		}
	}
	if p := pinOf(noor, "/api/public"); p != nil {
		t.Errorf("without a login you can see the pin: %v", p)
	}
	screen := &client{t: t, h: a.Handler(), remote: lanAddr, host: lanHost, cookies: map[string]string{},
		header: http.Header{"Authorization": {"Bearer " + admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)}}}
	if p := pinOf(screen, "/api/screen"); p != nil {
		t.Errorf("the big screen gets the pin: %v", p)
	}
	if _, err := a.store.db.Exec("UPDATE org SET parts_off = 'wheel'"); err != nil {
		t.Fatal(err)
	}
	if p := pinOf(screen, "/api/screen"); p != nil {
		t.Errorf("the big screen gets the pin without the wheel: %v", p)
	}
	save(400, m{"lat": 89, "lon": 3})
	save(400, m{"lat": 51, "lon": 181})
	save(200, nil)
	if p := pinOf(admin, "/api/admin/state"); p != nil {
		t.Errorf("the pin is still there: %v", p)
	}
}

func TestMapSearch(t *testing.T) {
	a, admin, noor, f := mapApp(t)
	f.body = `[{"lat":"51.05","lon":"3.72","name":"","display_name":"5, Veldstraat, Gent, België","place_rank":30,
		"address":{"road":"Veldstraat","house_number":"5","postcode":"9000","city":"Gent","country_code":"be"}},
		{"lat":"51.05","lon":"3.72","name":"Gent","display_name":"Gent, België","place_rank":16,"address":{"city":"Gent","postcode":"9000"}},
		{"lat":"51.05","lon":"3.72","name":"Zaal","display_name":"Zaal, 1, Korenmarkt, Gent","place_rank":30,"address":{"locality":"Korenmarkt","house_number":"1","postcode":"9000","city":"Gent"}},
		{"lat":"51.06","lon":"3.73","name":"Gent","display_name":"Gent, België","place_rank":14,"address":{"city":"Gent"}},
		{"lat":"x","lon":"3.72","name":"kapot"},
		{"lat":"1","lon":"2","name":"a\u202eb\u0007` + strings.Repeat("é", 100) + `","display_name":"x"}]`
	ask := m{"text": "Veldstraat 5 & Gent", "lang": "nl"}
	noor.call(403, "POST", "/api/admin/map/search", ask)
	if len(f.asked) != 0 {
		t.Fatal("a player could search")
	}
	places := admin.call(200, "POST", "/api/admin/map/search", ask)["places"].([]any)
	if len(places) != 4 || places[0].(m)["name"] != "Veldstraat 5, 9000 Gent" || places[1].(m)["name"] != "Gent" || places[2].(m)["name"] != "Zaal, Korenmarkt 1, 9000 Gent" {
		t.Fatalf("got %v", places)
	}
	// Whatever comes in must be accepted when it is saved.
	if n := places[3].(m)["name"].(string); n == "" {
		t.Error("no name")
	} else if _, err := cleanText(n, maxPlace, true); err != nil {
		t.Errorf("%q: %v", n, err)
	}
	r := f.asked[0]
	if r.URL.Host != "nominatim.openstreetmap.org" || r.URL.Path != "/search" || r.URL.Query().Get("q") != ask["text"] ||
		!strings.HasPrefix(r.UserAgent(), "Lanhalla/") || r.Header.Get("Cookie") != "" || r.Referer() != "" {
		t.Errorf("asked %v %v", r.URL, r.Header)
	}
	admin.call(200, "POST", "/api/admin/map/search", ask)
	if len(f.asked) != 1 {
		t.Error("the same search was asked twice")
	}

	f.body = `{"error":"Unable to geocode"}`
	if got := admin.call(200, "POST", "/api/admin/map/name", m{"pin": m{"lat": 0, "lon": 0}, "lang": "en"})["places"].([]any); len(got) != 0 {
		t.Errorf("found something at sea: %v", got)
	}
	// After a refusal we leave the service alone.
	f.status = 429
	admin.call(503, "POST", "/api/admin/map/search", m{"text": "Brugge", "lang": "nl"})
	n := len(f.asked)
	admin.call(503, "POST", "/api/admin/map/search", m{"text": "Aalst", "lang": "nl"})
	if len(f.asked) != n {
		t.Error("asked again after a refusal")
	}
	a.maps.conf = mapConfig{}
	admin.call(503, "POST", "/api/admin/map/search", ask)
	admin.call(503, "GET", "/api/admin/map/1/0/0", nil)
}

func TestMapSearchWaits(t *testing.T) {
	a, admin, _, f := mapApp(t)
	f.body, a.maps.gap = "[]", 150*time.Millisecond
	start := time.Now()
	for _, s := range []string{"a", "b", "c"} {
		admin.call(200, "POST", "/api/admin/map/search", m{"text": s, "lang": "nl"})
	}
	if d := time.Since(start); d < 300*time.Millisecond {
		t.Errorf("three searches in %v", d)
	}
}

func TestMapTiles(t *testing.T) {
	a, admin, noor, f := mapApp(t)
	f.body = "\x89PNG\r\n\x1a\nmap"
	f.header = http.Header{"Cache-Control": {"max-age=3600"}, "Etag": {`"v1"`}}
	const path = "/api/admin/map/3/4/2"
	if w := noor.raw("GET", path, "", nil); w.Code != 403 {
		t.Errorf("a player got %d", w.Code)
	}
	for range 2 {
		w := admin.raw("GET", path, "", nil)
		if w.Code != 200 || w.Body.String() != f.body || w.Header().Get("Content-Type") != "image/png" || !strings.HasPrefix(w.Header().Get("Cache-Control"), "private, max-age=3") {
			t.Fatalf("got %d %v", w.Code, w.Header())
		}
	}
	if len(f.asked) != 1 || f.asked[0].URL.String() != "https://tile.openstreetmap.org/3/4/2.png" {
		t.Fatalf("asked %d times, %v", len(f.asked), f.asked[0].URL)
	}
	for _, p := range []string{"3/8/0", "3/-1/0", "20/0/0", "a/0/0"} {
		if w := admin.raw("GET", "/api/admin/map/"+p, "", nil); w.Code != 404 {
			t.Errorf("%s gave %d", p, w.Code)
		}
	}
	// An old square is checked again, and stays when it did not change.
	old := a.maps.tiles["3/4/2"]
	old.until = time.Now().Add(-time.Second)
	a.maps.tiles["3/4/2"] = old
	want := f.body
	f.status, f.body = 304, ""
	if w := admin.raw("GET", path, "", nil); w.Code != 200 || w.Body.String() != want || f.asked[1].Header.Get("If-None-Match") != `"v1"` {
		t.Errorf("after a check: %d", w.Code)
	}
	// Something that is not a picture is never passed on.
	f.status, f.body = 200, "<script>alert(1)</script>"
	if w := admin.raw("GET", "/api/admin/map/3/1/1", "", nil); w.Code != 502 || strings.Contains(w.Body.String(), "script") {
		t.Errorf("a page was passed on: %d", w.Code)
	}
}

func TestMapConfig(t *testing.T) {
	file := filepath.Join(t.TempDir(), "map.json")
	for text, want := range map[string]mapConfig{
		`{"search":""}`:            {Tiles: "https://tile.openstreetmap.org/{z}/{x}/{y}.png"},
		`{"search":"","tiles":""}`: {},
		`broken`:                   {},
	} {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := loadMaps(file, "test").conf; got != want {
			t.Errorf("%s gave %+v", text, got)
		}
	}
}
