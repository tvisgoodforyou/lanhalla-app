package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const (
	pcAddr  = "127.0.0.1:5000"
	lanAddr = "192.168.1.20:5000"
	pcHost  = "localhost:8420"
	lanHost = "192.168.1.10:8420"
)

type client struct {
	t            *testing.T
	h            http.Handler
	remote, host string
	cookies      map[string]string
	header       http.Header
}

func newApp(t *testing.T) (*App, http.Handler) {
	t.Helper()
	s, err := OpenStore(filepath.Join(t.TempDir(), "map met spatie #1", "x.db"))
	if err == nil {
		t.Fatal("a missing folder should be an error")
	}
	s, err = OpenStore(filepath.Join(t.TempDir(), "test #1 100%25é.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	a := New(s, 8420, "test")
	t.Cleanup(a.Shutdown)
	return a, a.Handler()
}

func (c *client) raw(method, path, contentType string, body []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, bytes.NewReader(body))
	r.RemoteAddr, r.Host = c.remote, c.host
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	for k, v := range c.header {
		r.Header[k] = v
	}
	for k, v := range c.cookies {
		r.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	for _, ck := range w.Result().Cookies() {
		// The browser comes back from Google or Discord with this one; it is not a login.
		sso := ck.Name == ssoCookie && ck.SameSite == http.SameSiteLaxMode && ck.Secure && ck.Path == "/api/sso/"
		if !ck.HttpOnly || (ck.SameSite != http.SameSiteStrictMode && !sso) {
			c.t.Errorf("cookie %s is not protected", ck.Name)
		}
		if ck.MaxAge < 0 {
			delete(c.cookies, ck.Name)
		} else {
			c.cookies[ck.Name] = ck.Value
		}
	}
	return w
}

// call sends JSON and checks the status.
func (c *client) call(want int, method, path string, body any) map[string]any {
	c.t.Helper()
	b, _ := json.Marshal(body)
	w := c.raw(method, path, "application/json", b)
	if w.Code != want {
		c.t.Fatalf("%s %s: got %d (%s), want %d", method, path, w.Code, strings.TrimSpace(w.Body.String()), want)
	}
	out := map[string]any{}
	json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func at(t *testing.T, h http.Handler, remote, host string) *client {
	return &client{t: t, h: h, remote: remote, host: host, cookies: map[string]string{}, header: http.Header{}}
}

type m = map[string]any

// party sets up a LAN party with one 1v1 game, one team game and four players.
func party(t *testing.T) (h http.Handler, admin *client, ids []int, codes []string) {
	_, h = newApp(t)
	admin, ids, codes = setUp(t, h)
	return
}

func setUp(t *testing.T, h http.Handler) (admin *client, ids []int, codes []string) {
	admin = at(t, h, pcAddr, pcHost)
	admin.call(200, "POST", "/api/admin/password", m{"password": "een lang wachtwoord"})
	admin.call(200, "PUT", "/api/admin/org", m{"name": "Club", "lang": "nl", "brand": "#112233", "accent": "#FFD23F", "plate": "none"})
	admin.call(200, "PUT", "/api/admin/edition", m{"name": "Winter", "from": "2027-02-19", "to": "2027-02-21", "place": "Garage"})
	admin.call(200, "POST", "/api/admin/games", m{"name": "Rocket League", "mode": "solo"})
	admin.call(200, "POST", "/api/admin/games", m{"name": "CS2", "mode": "team"})
	admin.call(200, "POST", "/api/admin/setup-done", m{})
	for _, n := range []string{"Noor", "Tank", "Pixel", "Muis"} {
		r := admin.call(200, "POST", "/api/admin/players", m{"name": n})
		ids = append(ids, int(r["id"].(float64)))
		codes = append(codes, r["code"].(string))
	}
	return
}

func login(t *testing.T, h http.Handler, code string) *client {
	c := at(t, h, lanAddr, lanHost)
	c.call(200, "POST", "/api/login", m{"code": code})
	return c
}

func points(t *testing.T, c *client, name string) float64 {
	t.Helper()
	for _, r := range c.call(200, "GET", "/api/me", nil)["ladders"].(m)["0"].([]any) {
		if r.(m)["name"] == name {
			return r.(m)["points"].(float64)
		}
	}
	t.Fatalf("%s is not in the ladder", name)
	return 0
}

func TestManagementOnlyOnThisPC(t *testing.T) {
	h, admin, _, _ := party(t)
	routes := [][2]string{{"GET", "/api/admin/status"}, {"POST", "/api/admin/password"}, {"POST", "/api/admin/login"}, {"GET", "/api/admin/state"},
		{"PUT", "/api/admin/org"}, {"PUT", "/api/admin/logo"}, {"POST", "/api/admin/players"}, {"POST", "/api/admin/matches"}, {"POST", "/api/admin/screen-link"}}
	for name, c := range map[string]*client{
		"other device":        at(t, h, lanAddr, lanHost),
		"other device, faked": at(t, h, lanAddr, pcHost),
		"this PC by LAN name": at(t, h, pcAddr, lanHost),
	} {
		c.cookies = admin.cookies // even with a stolen session
		for _, r := range routes {
			if w := c.raw(r[0], r[1], "application/json", []byte("{}")); w.Code != 403 {
				t.Errorf("%s: %s %s gave %d", name, r[0], r[1], w.Code)
			}
		}
		if w := c.raw("GET", "/beheer", "", nil); w.Code != 403 {
			t.Errorf("%s: /beheer gave %d", name, w.Code)
		}
	}
	// On this PC, but without the password.
	anon := at(t, h, pcAddr, pcHost)
	for _, r := range routes[3:] {
		anon.call(401, r[0], r[1], m{})
	}
}

func TestStrangersAreRefused(t *testing.T) {
	_, h := newApp(t)
	for _, c := range []*client{
		at(t, h, "8.8.8.8:1", lanHost),           // from the internet
		at(t, h, lanAddr, "evil.example"),        // DNS rebinding
		at(t, h, pcAddr, "evil.example:8420"),    // DNS rebinding on this PC
		at(t, h, pcAddr, "localhost.evil.com"),   // look-alike
		at(t, h, "[2001:db8::1]:1", "localhost"), // from the internet, IPv6
	} {
		if w := c.raw("GET", "/api/public", "", nil); w.Code != 403 {
			t.Errorf("%s via %s gave %d", c.remote, c.host, w.Code)
		}
	}
}

func TestOtherWebsitesCannotAct(t *testing.T) {
	h, admin, _, codes := party(t)
	admin.header.Set("Origin", "https://evil.example")
	admin.call(403, "POST", "/api/admin/players", m{"name": "Spion"})
	admin.header = http.Header{"Sec-Fetch-Site": {"cross-site"}}
	admin.call(403, "POST", "/api/admin/players", m{"name": "Spion"})
	p := login(t, h, codes[0])
	p.header.Set("Origin", "http://192.168.1.99")
	p.call(403, "DELETE", "/api/me", nil)
	// A plain HTML form can only send these types.
	p.header = http.Header{}
	if w := p.raw("POST", "/api/login", "text/plain", []byte(`{"code":"x"}`)); w.Code != 415 {
		t.Errorf("form post gave %d", w.Code)
	}
}

func TestPasswordRules(t *testing.T) {
	a, h := newApp(t)
	c := at(t, h, pcAddr, pcHost)
	c.call(400, "POST", "/api/admin/password", m{"password": "kort"})
	c.call(200, "POST", "/api/admin/password", m{"password": "een lang wachtwoord"})
	other := at(t, h, pcAddr, pcHost)
	other.call(409, "POST", "/api/admin/password", m{"password": "nog een wachtwoord"})
	other.call(200, "POST", "/api/admin/login", m{"password": "een lang wachtwoord"})
	for range 10 {
		other.call(401, "POST", "/api/admin/login", m{"password": "fout wachtwoord"})
	}
	other.call(429, "POST", "/api/admin/login", m{"password": "een lang wachtwoord"})
	if err := a.store.ResetAdminPassword(); err != nil {
		t.Fatal(err)
	}
	c.call(401, "GET", "/api/admin/state", nil)
	c.call(200, "POST", "/api/admin/password", m{"password": "een nieuw wachtwoord"})
}

func TestCodesAreLimitedAndRevocable(t *testing.T) {
	h, admin, ids, codes := party(t)
	p := login(t, h, strings.ToLower(strings.ReplaceAll(codes[0], "-", " ")))
	r := admin.call(200, "POST", fmt.Sprintf("/api/admin/players/%d/code", ids[0]), m{})
	p.call(401, "GET", "/api/me", nil)
	bad := at(t, h, lanAddr, lanHost)
	bad.call(401, "POST", "/api/login", m{"code": codes[0]})
	for range 9 {
		bad.call(401, "POST", "/api/login", m{"code": "AAAA-AAAA-AAAA"})
	}
	bad.call(429, "POST", "/api/login", m{"code": r["code"]})
	// Someone else on another device is not affected.
	other := at(t, h, "192.168.1.21:1", lanHost)
	other.call(200, "POST", "/api/login", m{"code": r["code"]})
}

func TestSecretsAreNotStoredOrShown(t *testing.T) {
	a, h := newApp(t)
	c := at(t, h, pcAddr, pcHost)
	c.call(200, "POST", "/api/admin/password", m{"password": "een lang wachtwoord"})
	code := c.call(200, "POST", "/api/admin/players", m{"name": "Noor"})["code"].(string)
	var hash, pw, token string
	a.store.db.QueryRow("SELECT code_hash, admin_hash, token_hash FROM players, org, sessions").Scan(&hash, &pw, &token)
	if hash == "" || strings.Contains(hash, code) || strings.Contains(hash, normalizeCode(code)) {
		t.Error("the code is stored as is")
	}
	if !strings.HasPrefix(pw, "argon2id") || token == c.cookies[adminCookie] {
		t.Error("the password or session is stored as is")
	}
	body := c.raw("GET", "/api/admin/state", "", nil).Body.String()
	for _, s := range []string{code, hash, pw, token, "hash"} {
		if strings.Contains(body, s) {
			t.Errorf("the state shows a secret: %q", s)
		}
	}
}

func TestMatchFlowAndRights(t *testing.T) {
	h, admin, ids, codes := party(t)
	games := admin.call(200, "GET", "/api/admin/state", nil)["games"].([]any)
	solo, team := games[0].(m)["id"], games[1].(m)["id"]
	add := func(want int, game any, a, b []int) {
		admin.call(want, "POST", "/api/admin/matches", m{"gameId": game, "bestOf": 5, "startsAt": "2027-02-19T20:45", "a": a, "b": b})
	}
	add(200, solo, ids[:1], ids[1:2])
	add(400, solo, ids[:2], ids[2:3])
	add(400, team, ids[:2], ids[1:3])
	add(400, team, []int{}, ids[1:3])
	add(400, team, []int{999}, ids[1:3])
	add(200, team, ids[:2], ids[2:4])
	if n := len(admin.call(200, "GET", "/api/admin/state", nil)["matches"].([]any)); n != 2 {
		t.Fatalf("a refused match was kept: %d", n)
	}

	noor, tank, pixel := login(t, h, codes[0]), login(t, h, codes[1]), login(t, h, codes[2])
	pixel.call(404, "POST", "/api/matches/1/start", m{}) // not Pixel's match
	noor.call(409, "POST", "/api/matches/1/report", m{"winner": "a"})
	noor.call(200, "POST", "/api/matches/1/start", m{})
	noor.call(400, "POST", "/api/matches/1/report", m{"winner": "c"})
	noor.call(200, "POST", "/api/matches/1/report", m{"winner": "a"})
	noor.call(409, "POST", "/api/matches/1/confirm", m{}) // not your own report
	pixel.call(404, "POST", "/api/matches/1/confirm", m{})
	if points(t, noor, "Noor") != 0 {
		t.Fatal("points before confirmation")
	}
	tank.call(200, "POST", "/api/matches/1/dispute", m{})
	tank.call(200, "POST", "/api/matches/1/report", m{"winner": "a"})
	noor.call(200, "POST", "/api/matches/1/confirm", m{})
	if points(t, noor, "Noor") != 3 || points(t, noor, "Tank") != 0 {
		t.Fatal("wrong points after confirmation")
	}
	noor.call(409, "POST", "/api/matches/1/report", m{"winner": "b"})

	// The organiser plays the team match to the end with a score.
	admin.call(200, "POST", "/api/admin/matches/2/start", m{})
	admin.call(400, "PUT", "/api/admin/matches/2/score", m{"a": 3, "b": 3})
	admin.call(400, "PUT", "/api/admin/matches/2/score", m{"a": 4, "b": 0})
	admin.call(200, "PUT", "/api/admin/matches/2/score", m{"a": 1, "b": 2})
	admin.call(400, "POST", "/api/admin/matches/2/confirm", m{})
	admin.call(200, "PUT", "/api/admin/matches/2/score", m{"a": 1, "b": 3})
	admin.call(200, "POST", "/api/admin/matches/2/confirm", m{})
	if points(t, noor, "Pixel") != 3 || points(t, noor, "Muis") != 3 || points(t, noor, "Noor") != 3 {
		t.Fatal("wrong team points")
	}
	admin.call(200, "POST", "/api/admin/matches/2/reopen", m{})
	if points(t, noor, "Pixel") != 0 {
		t.Fatal("points stay after reopening")
	}

	// Deleting an account hides the name, drops open matches and keeps the result of others.
	tank.call(200, "DELETE", "/api/me", nil)
	tank.call(401, "GET", "/api/me", nil)
	at(t, h, "192.168.1.22:1", lanHost).call(401, "POST", "/api/login", m{"code": codes[1]})
	if s := noor.raw("GET", "/api/me", "", nil).Body.String(); strings.Contains(s, "Tank") || points(t, noor, "Noor") != 3 {
		t.Error("deleting went wrong")
	}
	if n := len(noor.call(200, "GET", "/api/me", nil)["matches"].([]any)); n != 1 {
		t.Errorf("%d matches left, want 1", n)
	}
}

func TestBigScreenNeedsLink(t *testing.T) {
	h, admin, _, _ := party(t)
	token := admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)
	tv := at(t, h, lanAddr, lanHost)
	tv.call(401, "GET", "/api/screen", nil)
	tv.header.Set("Authorization", "Bearer "+token)
	tv.call(200, "GET", "/api/screen", nil)
	admin.call(200, "POST", "/api/admin/screen-link", m{})
	tv.call(401, "GET", "/api/screen", nil)
}

func TestStreamLinks(t *testing.T) {
	for link, want := range map[string]string{
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ&t=5s": "dQw4w9WgXcQ", "youtu.be/dQw4w9WgXcQ?si=x": "dQw4w9WgXcQ",
		" https://youtube.com/live/dQw4w9WgXcQ?feature=share": "dQw4w9WgXcQ", "https://m.youtube.com/shorts/dQw4w9WgXcQ": "dQw4w9WgXcQ",
		"https://studio.youtube.com/video/dQw4w9WgXcQ/livestreaming": "dQw4w9WgXcQ",
		"https://www.youtube.com/@lanclub/live":                      "", "https://www.youtube.com/embed/live_stream?channel=x": "",
		"https://evil.example/watch?v=dQw4w9WgXcQ": "", "https://youtube.com.evil.example/watch?v=dQw4w9WgXcQ": "",
		"https://youtube.com@evil.example/watch?v=dQw4w9WgXcQ": "", "javascript://youtube.com/watch?v=dQw4w9WgXcQ": "",
		"https://youtu.be/dQw4w9WgXc\"": "", "": "", "https://youtube.com": "", "https://youtube.com/watch": "",
	} {
		platform, got := streamLink(link)
		if got != want || (want != "") != (platform == "youtube") {
			t.Errorf("%q gave %q %q, want %q", link, platform, got, want)
		}
	}
	for link, want := range map[string]string{
		"https://www.twitch.tv/LAN_club?referrer=raid": "twitch lan_club", "twitch.tv/lanclub/": "twitch lanclub", " https://m.twitch.tv/lanclub/videos": "twitch lanclub",
		"https://dashboard.twitch.tv/u/lanclub/stream-manager": "twitch lanclub", "https://player.twitch.tv/?channel=lanclub&parent=x": "twitch lanclub",
		"https://www.twitch.tv/videos/2345678901?t=1h": "twitch_video 2345678901", "https://player.twitch.tv/?video=v2345678901": "twitch_video 2345678901",
		"https://www.twitch.tv": " ", "https://www.twitch.tv/directory/category/x": " ", "https://www.twitch.tv/videos": " ", "https://www.twitch.tv/videos/12a": " ",
		"https://twitch.tv.evil.example/lanclub": " ", "https://twitch.tv@evil.example/lanclub": " ", "javascript://twitch.tv/lanclub": " ",
		"https://twitch.tv/a%22onload=": " ", "https://player.twitch.tv/?channel=x%26parent=evil": " ",
	} {
		if platform, id := streamLink(link); platform+" "+id != want {
			t.Errorf("%q gave %q %q, want %q", link, platform, id, want)
		}
	}
}

func TestStreams(t *testing.T) {
	h, admin, _, codes := party(t)
	add := func(want int, title, link, vis string) {
		admin.call(want, "POST", "/api/admin/streams", m{"title": title, "link": link, "visibility": vis})
	}
	add(200, "Voor ons", "https://youtu.be/aaaaaaaaaaa", "link")
	add(200, "Voor iedereen", "https://youtu.be/bbbbbbbbbbb", "public")
	add(400, "Fout", "https://evil.example/aaaaaaaaaaa", "link")
	add(400, "Fout", "https://youtu.be/ccccccccccc", "geheim")

	anyone := at(t, h, lanAddr, lanHost)
	sees := func(c *client, path string) (bool, bool) {
		s := c.raw("GET", path, "", nil).Body.String()
		return strings.Contains(s, "aaaaaaaaaaa"), strings.Contains(s, "bbbbbbbbbbb")
	}
	if a, b := sees(anyone, "/api/public"); a || !b {
		t.Error("without a login, only the public stream should show")
	}
	if a, b := sees(login(t, h, codes[0]), "/api/me"); !a || !b {
		t.Error("a player should see both streams")
	}
	tv := at(t, h, lanAddr, lanHost)
	tv.header.Set("Authorization", "Bearer "+admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string))
	if a, b := sees(tv, "/api/screen"); a || b {
		t.Error("the screen link should not show streams")
	}
	admin.call(200, "PUT", "/api/admin/streams/1", m{"visibility": "public"})
	if a, _ := sees(anyone, "/api/public"); !a {
		t.Error("the stream did not become public")
	}
	admin.call(200, "DELETE", "/api/admin/streams/1", nil)
	admin.call(404, "DELETE", "/api/admin/streams/1", nil)
	for range maxStreams - 1 {
		add(200, "Meer", "https://youtu.be/ddddddddddd", "link")
	}
	add(409, "Te veel", "https://youtu.be/ddddddddddd", "link")
}

func TestStreamsOnScreen(t *testing.T) {
	h, admin, _, codes := party(t)
	for i := range maxOnScreen + 1 {
		link := []string{"https://twitch.tv/lanclub", "https://youtu.be/aaaaaaaaaaa"}[i%2]
		admin.call(200, "POST", "/api/admin/streams", m{"title": "S", "link": link, "visibility": "link"})
	}
	login(t, h, codes[0]).call(403, "PUT", "/api/admin/streams/1/on-screen", m{"on": true})
	tv := at(t, h, lanAddr, lanHost)
	tv.header.Set("Authorization", "Bearer "+admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string))
	shown := func() int { return len(tv.call(200, "GET", "/api/screen", nil)["streams"].([]any)) }
	for i := range maxOnScreen {
		admin.call(200, "PUT", fmt.Sprintf("/api/admin/streams/%d/on-screen", i+1), m{"on": true})
		if shown() != i+1 {
			t.Fatalf("%d streams on the screen, want %d", shown(), i+1)
		}
	}
	admin.call(409, "PUT", "/api/admin/streams/5/on-screen", m{"on": true})
	admin.call(200, "PUT", "/api/admin/streams/1/on-screen", m{"on": true}) // again changes nothing
	admin.call(200, "PUT", "/api/admin/streams/1/on-screen", m{"on": false})
	admin.call(200, "PUT", "/api/admin/streams/5/on-screen", m{"on": true})
	admin.call(404, "PUT", "/api/admin/streams/99/on-screen", m{"on": true})
	if shown() != maxOnScreen {
		t.Error("swapping a stream went wrong")
	}
}

func TestOneMatchInOBS(t *testing.T) {
	_, admin, ids, _ := party(t)
	for i := range 2 {
		admin.call(200, "POST", "/api/admin/matches", m{"gameId": 1, "bestOf": 1, "startsAt": "2027-02-19T20:00", "a": ids[i : i+1], "b": ids[i+2 : i+3]})
	}
	admin.call(200, "PUT", "/api/admin/matches/1/on-stream", m{"on": true})
	admin.call(200, "PUT", "/api/admin/matches/2/on-stream", m{"on": true})
	on := []bool{}
	for _, x := range admin.call(200, "GET", "/api/admin/state", nil)["matches"].([]any) {
		on = append(on, x.(m)["onStream"].(bool))
	}
	if len(on) != 2 || on[0] || !on[1] {
		t.Errorf("got %v", on)
	}
}

// A database from version 0.1 must keep working.
func TestUpgradeKeepsData(t *testing.T) {
	p := filepath.Join(t.TempDir(), "oud.db")
	all := migrations
	migrations = all[:1]
	s, err := OpenStore(p)
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE org SET name = 'Oude club'"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = OpenStore(p); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if o, err := s.org(); err != nil || o.Name != "Oude club" {
		t.Errorf("got %+v, %v", o, err)
	}
	if _, err := s.streams(1, false); err != nil {
		t.Error(err)
	}
}

func TestPublicPageKeepsPartyPrivate(t *testing.T) {
	h, admin, _, _ := party(t)
	admin.call(200, "PUT", "/api/admin/announcement", m{"text": "Pizza om 21 uur"})
	s := at(t, h, lanAddr, lanHost).raw("GET", "/api/public", "", nil).Body.String()
	for _, x := range []string{"Noor", "Pizza", "oken"} {
		if strings.Contains(s, x) {
			t.Errorf("anyone can see %q", x)
		}
	}
	at(t, h, lanAddr, lanHost).call(401, "GET", "/api/me", nil)
}

func TestTextRules(t *testing.T) {
	_, admin, _, _ := party(t)
	for _, n := range []string{"", "   ", "noor", "a\u202eb", "a\x00b", strings.Repeat("x", 25)} {
		b, _ := json.Marshal(m{"name": n})
		if w := admin.raw("POST", "/api/admin/players", "application/json", b); w.Code < 400 || w.Code > 409 {
			t.Errorf("name %q gave %d", n, w.Code)
		}
	}
	admin.call(200, "POST", "/api/admin/players", m{"name": "<b>Zoë 🎮"})
	admin.call(400, "PUT", "/api/admin/org", m{"name": "x", "lang": "nl", "brand": "red;}", "accent": "#ffffff", "plate": "none"})
	admin.call(400, "PUT", "/api/admin/edition", m{"name": "x", "from": "2027-02-21", "to": "2027-02-19", "place": ""})
}

func TestLogo(t *testing.T) {
	h, admin, _, _ := party(t)
	img := image.NewRGBA(image.Rect(0, 0, 2000, 1000))
	img.Set(5, 5, color.White)
	var j bytes.Buffer
	jpeg.Encode(&j, img, nil)
	// Put a fake location note in the JPEG, right after the first marker.
	secret := []byte("GPS-51.05,3.72")
	data := append([]byte{0xff, 0xd8, 0xff, 0xfe, 0, byte(len(secret) + 2)}, secret...)
	data = append(data, j.Bytes()[2:]...)
	if w := admin.raw("PUT", "/api/admin/logo", "image/jpeg", data); w.Code != 200 {
		t.Fatalf("logo gave %d %s", w.Code, w.Body)
	}
	w := at(t, h, lanAddr, lanHost).raw("GET", "/api/logo", "", nil)
	cfg, err := png.DecodeConfig(bytes.NewReader(w.Body.Bytes()))
	if err != nil || cfg.Width != 512 || cfg.Height != 256 {
		t.Errorf("logo is %v %v", cfg, err)
	}
	if bytes.Contains(w.Body.Bytes(), secret) {
		t.Error("the logo still holds the location")
	}
	bomb := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\xff\xff\x00\x00\xff\xff\x08\x02\x00\x00\x00")
	for name, b := range map[string][]byte{"svg": []byte("<svg onload=alert(1)>"), "empty": nil, "huge": bomb, "big file": make([]byte, maxLogoBytes+1)} {
		if w := admin.raw("PUT", "/api/admin/logo", "image/png", b); w.Code != 400 {
			t.Errorf("%s gave %d", name, w.Code)
		}
	}
}

func TestPagesAndHeaders(t *testing.T) {
	_, h := newApp(t)
	c := at(t, h, pcAddr, pcHost)
	for path, want := range map[string]int{"/": 200, "/beheer": 200, "/scherm": 200, "/obs/match": 200, "/obs/x": 404, "/static/app.css": 200, "/static/js/common.js": 200, "/static/tvisgood4you.svg": 200,
		"/static/beheer.html": 404, "/static/../web.go": 307, "/static/": 404, "/nope": 404, "/api/nope": 404} {
		w := c.raw("GET", path, "", nil)
		if w.Code != want {
			t.Errorf("%s gave %d, want %d", path, w.Code, want)
		}
		if !strings.HasPrefix(w.Header().Get("Content-Security-Policy"), "default-src 'none'; script-src 'self'") {
			t.Errorf("%s has no content policy", path)
		}
	}
}

// Every text needs all five languages, with the same blanks to fill in, and
// every text that the pages ask for must exist.
func TestTranslations(t *testing.T) {
	a, _ := newApp(t)
	b, err := fs.ReadFile(a.static, "i18n.json")
	if err != nil {
		t.Fatal(err)
	}
	var texts map[string][]string
	if err := json.Unmarshal(b, &texts); err != nil {
		t.Fatal(err)
	}
	blank := regexp.MustCompile(`\{\w+\}`)
	for k, row := range texts {
		if len(row) != 5 {
			t.Errorf("%s has %d languages", k, len(row))
			continue
		}
		for _, s := range row {
			if strings.TrimSpace(s) == "" || len(blank.FindAllString(s, -1)) != len(blank.FindAllString(row[0], -1)) {
				t.Errorf("%s: check %q", k, s)
			}
		}
	}
	files, _ := fs.Glob(a.static, "js/*.js")
	use := regexp.MustCompile(`\bt\('(\w+)'[,)]`)
	for _, f := range files {
		src, _ := fs.ReadFile(a.static, f)
		for _, hit := range use.FindAllStringSubmatch(string(src), -1) {
			if texts[hit[1]] == nil {
				t.Errorf("%s uses the missing text %q", f, hit[1])
			}
		}
	}
}

func TestLadderSharesPlaces(t *testing.T) {
	ps := []player{{ID: 1, Name: "A"}, {ID: 2, Name: "B"}, {ID: 3, Name: "C"}}
	win := func(a, b int) match {
		return match{GameID: 1, Status: "done", Winner: "a", A: ps[a : a+1], B: ps[b : b+1]}
	}
	got := ladder(ps, []match{win(1, 0), win(2, 0)}, 0)
	if got[0].Pos != 1 || got[1].Pos != 1 || got[2].Pos != 3 || got[2].Name != "A" {
		t.Errorf("got %+v", got)
	}
	if ladder(ps, []match{win(1, 0)}, 2)[0].Points != 0 {
		t.Error("another game was counted")
	}
}
