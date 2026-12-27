package server

import (
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	googleID  = "123456-abc.apps.googleusercontent.com"
	discordID = "123456789012345678"
	ssoSecret = "GEHEIMsecret-123"
)

// fakeSSO plays Google and Discord. account is who logs in there.
type fakeSSO struct {
	account string
	claims  func(m) // changes the ID token
	refuse  string  // the error for the next token
	form    url.Values
	nonce   string
}

func (f *fakeSSO) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/token":
		r.ParseForm()
		f.form = r.PostForm
		if f.refuse != "" {
			writeJSON(w, 400, m{"error": f.refuse})
			return
		}
		claims := m{"iss": "https://accounts.google.com", "aud": googleID, "sub": f.account, "nonce": f.nonce, "exp": time.Now().Unix() + 60}
		if f.claims != nil {
			f.claims(claims)
		}
		b, _ := json.Marshal(claims)
		writeJSON(w, 200, m{"access_token": "tok", "id_token": "e30." + base64.RawURLEncoding.EncodeToString(b) + ".x"})
	case "/user":
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		writeJSON(w, 200, m{"id": f.account, "username": "GEHEIMnaam"})
	}
}

func ssoParty(t *testing.T) (a *App, h http.Handler, f *fakeSSO, admin *client, ids []int, codes []string) {
	a, h, admin, ids, codes = openParty(t)
	f = &fakeSSO{account: "1001"}
	srv := httptest.NewServer(f)
	old := ssoProviders
	ssoProviders = map[string]ssoProvider{}
	for name, p := range old {
		p.tokenURL, p.userURL = srv.URL+"/token", srv.URL+"/user"
		ssoProviders[name] = p
	}
	t.Cleanup(func() { srv.Close(); ssoProviders = old })
	admin.call(200, "PUT", "/api/admin/sso/google", m{"id": googleID, "secret": ssoSecret})
	admin.call(200, "PUT", "/api/admin/sso/discord", m{"id": discordID, "secret": ssoSecret})
	return
}

func leave(c *client, f *fakeSSO, name string, admin, link bool) url.Values {
	c.t.Helper()
	u, _ := url.Parse(c.call(200, "POST", "/api/sso/"+name+"/start", m{"admin": admin, "link": link})["url"].(string))
	f.nonce = u.Query().Get("nonce")
	return u.Query()
}

func comeBack(c *client, name string, q url.Values) string {
	c.t.Helper()
	w := c.raw("GET", "/api/sso/"+name+"/callback?"+q.Encode(), "", nil)
	if w.Code != 303 {
		c.t.Fatalf("coming back gave %d", w.Code)
	}
	return w.Header().Get("Location")
}

// visit goes to Google or Discord and back.
func visit(c *client, f *fakeSSO, name string, admin, link bool) string {
	c.t.Helper()
	q := leave(c, f, name, admin, link)
	return comeBack(c, name, url.Values{"state": {q.Get("state")}, "code": {"abc"}})
}

func expect(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %q, want %q", what, got, want)
	}
}

func TestSSOPlayer(t *testing.T) {
	a, h, f, _, ids, codes := ssoParty(t)
	for _, name := range []string{"google", "discord"} {
		f.account = map[string]string{"google": "1001", "discord": "223456789012345678"}[name]
		c := atHome(t, h, "203.0.113.5")
		expect(t, "a stranger", visit(c, f, name, false, false), "/#sso=unknown")
		c.call(401, "GET", "/api/me", nil)
		c.call(401, "POST", "/api/sso/"+name+"/start", m{"link": true})
		c.call(200, "POST", "/api/login", m{"code": codes[0]})
		expect(t, "linking", visit(c, f, name, false, true), "/#sso=linked")
		if f.form.Get("client_secret") != ssoSecret || len(f.form.Get("code_verifier")) < 43 || f.form.Get("redirect_uri") != "https://"+homeHost+"/api/sso/"+name+"/callback" {
			t.Errorf("asked for a token with %v", f.form)
		}
		if got := c.call(200, "GET", "/api/me", nil)["sso"].(m); got[name] != true {
			t.Errorf("linked: %v", got)
		}
		next := atHome(t, h, "203.0.113.6")
		expect(t, "logging in", visit(next, f, name, false, false), "/#sso=ok")
		if got := next.call(200, "GET", "/api/me", nil)["me"].(m)["id"]; got != float64(ids[0]) {
			t.Errorf("logged in as %v", got)
		}
		// The same account does not open the management page.
		expect(t, "as admin", visit(next, f, name, true, false), "/beheer#sso=unknown")
		// Nobody else can take the account over.
		other := atHome(t, h, "203.0.113.7")
		other.call(200, "POST", "/api/login", m{"code": codes[1]})
		expect(t, "someone else", visit(other, f, name, false, true), "/#sso=taken")
	}
	var plain int
	if err := a.store.db.QueryRow("SELECT COUNT(*) FROM sso_links WHERE subject LIKE '%1001%' OR length(subject) < 40").Scan(&plain); err != nil || plain != 0 {
		t.Errorf("account numbers are stored as they are: %d %v", plain, err)
	}
	c := atHome(t, h, "203.0.113.5")
	c.call(200, "POST", "/api/login", m{"code": codes[0]})
	c.call(200, "DELETE", "/api/me/sso/discord", nil)
	expect(t, "after unlinking", visit(atHome(t, h, "203.0.113.8"), f, "discord", false, false), "/#sso=unknown")
}

func TestSSOForgery(t *testing.T) {
	a, h, f, _, _, codes := ssoParty(t)
	c := atHome(t, h, "203.0.113.5")
	c.call(200, "POST", "/api/login", m{"code": codes[0]})
	expect(t, "linking", visit(c, f, "google", false, true), "/#sso=linked")

	other := atHome(t, h, "203.0.113.6")
	q := leave(c, f, "google", false, false)
	back := url.Values{"state": {q.Get("state")}, "code": {"abc"}}
	expect(t, "another browser", comeBack(other, "google", back), "/#sso=failed")
	leave(other, f, "google", false, false) // now it does have a cookie, but its own
	expect(t, "another browser with a cookie", comeBack(other, "google", back), "/#sso=failed")
	f.nonce = q.Get("nonce")
	cookie := c.cookies[ssoCookie]
	expect(t, "the right browser", comeBack(c, "google", back), "/#sso=ok")
	c.cookies[ssoCookie] = cookie
	expect(t, "the same answer again", comeBack(c, "google", back), "/#sso=failed")
	expect(t, "an invented state", comeBack(c, "google", url.Values{"state": {"x"}, "code": {"abc"}}), "/#sso=failed")

	q = leave(other, f, "google", false, false)
	expect(t, "the wrong provider", comeBack(other, "discord", url.Values{"state": {q.Get("state")}, "code": {"abc"}}), "/#sso=failed")
	q = leave(other, f, "google", false, false)
	expect(t, "cancelled", comeBack(other, "google", url.Values{"state": {q.Get("state")}, "error": {"access_denied"}}), "/#sso=cancelled")
	q = leave(other, f, "google", false, false)
	a.sso.mu.Lock()
	try := a.sso.pending[q.Get("state")]
	try.expires = time.Now().Add(-time.Second)
	a.sso.pending[q.Get("state")] = try
	a.sso.mu.Unlock()
	expect(t, "too late", comeBack(other, "google", url.Values{"state": {q.Get("state")}, "code": {"abc"}}), "/#sso=failed")

	a.ssoTries = newLimiter(100, time.Minute)
	for name, change := range map[string]func(m){
		"another app":    func(c m) { c["aud"] = "evil" },
		"another issuer": func(c m) { c["iss"] = "https://evil.example" },
		"another nonce":  func(c m) { c["nonce"] = "x" },
		"expired":        func(c m) { c["exp"] = time.Now().Unix() - 1 },
		"no account":     func(c m) { c["sub"] = "" },
	} {
		f.claims = change
		expect(t, name, visit(other, f, "google", false, false), "/#sso=failed")
	}
	f.claims, f.refuse = nil, "invalid_grant"
	expect(t, "refused", visit(other, f, "google", false, false), "/#sso=failed")
	other.call(401, "GET", "/api/me", nil)
}

// A new code, or a player or admin who leaves, also ends the link.
func TestSSOEnds(t *testing.T) {
	_, h, f, admin, ids, codes := ssoParty(t)
	c := atHome(t, h, "203.0.113.5")
	c.call(200, "POST", "/api/login", m{"code": codes[0]})
	expect(t, "linking", visit(c, f, "google", false, true), "/#sso=linked")
	q := leave(c, f, "discord", false, true) // still there when the code changes
	admin.call(200, "POST", "/api/admin/players/"+num(float64(ids[0]))+"/code", m{})
	f.account = "223456789012345678"
	expect(t, "linking with an old login", comeBack(c, "discord", url.Values{"state": {q.Get("state")}, "code": {"abc"}}), "/#sso=failed")
	f.account = "1001"
	expect(t, "after a new code", visit(c, f, "google", false, false), "/#sso=unknown")

	gone := atHome(t, h, "203.0.113.6")
	gone.call(200, "POST", "/api/login", m{"code": codes[1]})
	expect(t, "linking", visit(gone, f, "google", false, true), "/#sso=linked")
	gone.call(200, "DELETE", "/api/me", nil)
	expect(t, "after leaving", visit(gone, f, "google", false, false), "/#sso=unknown")

	co := atHome(t, h, "203.0.113.7")
	id := coAdmin(t, admin, co, "Mede")
	expect(t, "linking an admin", visit(co, f, "google", true, true), "/beheer#sso=linked")
	if s := co.call(200, "GET", "/api/admin/state", nil); s["sso"].(m)["google"] != true || s["ssoKeys"] != nil {
		t.Errorf("a co-admin sees %v and %v", s["sso"], s["ssoKeys"])
	}
	again := atHome(t, h, "203.0.113.8")
	expect(t, "an admin", visit(again, f, "google", true, false), "/beheer#sso=ok")
	again.call(200, "GET", "/api/admin/state", nil)
	again.call(403, "DELETE", "/api/admin/party", m{"name": "x"})
	again.call(401, "GET", "/api/me", nil)
	admin.call(200, "POST", "/api/admin/admins/"+num(id)+"/code", m{})
	expect(t, "after a new admin code", visit(again, f, "google", true, false), "/beheer#sso=unknown")
	again.call(401, "GET", "/api/admin/state", nil)
	co.call(200, "POST", "/api/admin/code", m{"code": admin.call(200, "POST", "/api/admin/admins/"+num(id)+"/code", m{})["code"]})
	expect(t, "linking again", visit(co, f, "google", true, true), "/beheer#sso=linked")
	admin.call(200, "DELETE", "/api/admin/admins/"+num(id), nil)
	expect(t, "a removed admin", visit(again, f, "google", true, false), "/beheer#sso=unknown")
}

func TestSSOKeys(t *testing.T) {
	a, h, f, admin, _, codes := ssoParty(t)
	file := filepath.Join(a.store.dir, "sso.json")
	if loaded := loadSSO(file); len(loaded.clients) != 2 || loaded.clients["google"].Secret != ssoSecret {
		t.Errorf("after a restart: %v", loaded.clients)
	}
	if w := admin.raw("GET", "/api/admin/state", "", nil); strings.Contains(w.Body.String(), ssoSecret) || !strings.Contains(w.Body.String(), googleID) {
		t.Error("the management page should know the ID and never the secret")
	}
	// No other file has the secret, and backups leave this one out.
	files := 0
	err := filepath.WalkDir(a.store.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path == file {
			return err
		}
		files++
		b, err := os.ReadFile(path)
		if strings.Contains(string(b), ssoSecret) {
			t.Errorf("the secret is in %s", d.Name())
		}
		return err
	})
	if err != nil || files == 0 {
		t.Fatal(files, err)
	}
	for _, in := range []m{{"id": "", "secret": ssoSecret}, {"id": "https://evil.example", "secret": ssoSecret}, {"id": googleID, "secret": "a b"}, {"id": googleID, "secret": ""}} {
		admin.call(400, "PUT", "/api/admin/sso/google", in)
	}
	admin.call(404, "PUT", "/api/admin/sso/evil", m{"id": googleID, "secret": ssoSecret})

	co, player := atHome(t, h, "203.0.113.5"), atHome(t, h, "203.0.113.6")
	coAdmin(t, admin, co, "Mede")
	player.call(200, "POST", "/api/login", m{"code": codes[0]})
	co.call(403, "PUT", "/api/admin/sso/google", m{"id": googleID, "secret": ssoSecret})
	co.call(403, "DELETE", "/api/admin/sso/google", nil)
	co.call(403, "POST", "/api/admin/sso/google/test", m{})
	player.call(401, "DELETE", "/api/admin/sso/google", nil)

	for refuse, want := range map[string]int{"invalid_grant": 200, "invalid_client": 409, "redirect_uri_mismatch": 409, "strange": 409} {
		f.refuse = refuse
		admin.call(want, "POST", "/api/admin/sso/google/test", m{})
	}
	// Not on the local network, and not when it is off.
	lan := at(t, h, lanAddr, lanHost)
	if got := lan.call(200, "GET", "/api/public", nil)["sso"].([]any); len(got) != 0 {
		t.Errorf("offered on the local network: %v", got)
	}
	lan.call(404, "POST", "/api/sso/google/start", m{})
	lan.call(404, "GET", "/api/sso/google/callback", nil)
	if got := player.call(200, "GET", "/api/public", nil)["sso"].([]any); len(got) != 2 {
		t.Errorf("offered at home: %v", got)
	}
	admin.call(200, "DELETE", "/api/admin/sso/google", nil)
	player.call(404, "POST", "/api/sso/google/start", m{})
	a.ssoTries = newLimiter(2, time.Minute)
	for _, want := range []int{200, 200, 429} {
		player.call(want, "POST", "/api/sso/discord/start", m{})
	}
}
