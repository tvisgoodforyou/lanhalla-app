package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
)

const homeHost = "lan.example.com"

// allowOutside tests joining from home, although it is not offered yet.
func allowOutside(t *testing.T) {
	outsideReady = true
	t.Cleanup(func() { outsideReady = false })
}

// viaTunnel makes every request count as one that came in on the tunnel's port.
func viaTunnel(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), outsideKey{}, true)))
	})
}

// atHome is a visitor from the internet. The tunnel itself runs on the server PC.
func atHome(t *testing.T, h http.Handler, ip string) *client {
	c := at(t, viaTunnel(h), pcAddr, homeHost)
	c.header = http.Header{"Cf-Connecting-Ip": {ip}, "X-Forwarded-Proto": {"https"}, "X-Forwarded-For": {ip}}
	return c
}

func openParty(t *testing.T) (a *App, h http.Handler, admin *client, ids []int, codes []string) {
	allowOutside(t)
	a, h = newApp(t)
	admin, ids, codes = setUp(t, h)
	a.outside.set = outsideSettings{On: true, Host: homeHost}
	return
}

func coAdmin(t *testing.T, admin, c *client, name string) (id any) {
	r := admin.call(200, "POST", "/api/admin/admins", m{"name": name})
	c.call(200, "POST", "/api/admin/code", m{"code": strings.ToLower(r["code"].(string))})
	return r["id"]
}

func TestOutsideIsOffAtFirst(t *testing.T) {
	h, _, _, codes := party(t)
	c := atHome(t, h, "203.0.113.5")
	c.call(403, "GET", "/api/public", nil)
	c.call(403, "POST", "/api/login", m{"code": codes[0]})
}

func TestPlayerAtHome(t *testing.T) {
	_, h, _, _, codes := openParty(t)
	c := atHome(t, h, "203.0.113.5")
	w := c.raw("POST", "/api/login", "application/json", []byte(`{"code":"`+codes[0]+`"}`))
	if w.Code != 200 || !w.Result().Cookies()[0].Secure || w.Header().Get("Strict-Transport-Security") == "" {
		t.Fatalf("login gave %d with %v", w.Code, w.Header())
	}
	if e := c.call(200, "GET", "/api/me", nil)["edition"].(m); e["place"] != "Garage" {
		t.Errorf("a player should see the place: %v", e)
	}
	// A stranger may see the name of the party, not where or when it is.
	for _, x := range atHome(t, h, "203.0.113.6").call(200, "GET", "/api/public", nil)["edition"].(m) {
		if x == "Garage" || x == "2027-02-19" || x == "2027-02-21" {
			t.Errorf("a stranger sees %v", x)
		}
	}
}

func TestOutsideOnlyOverHTTPSAndTheOwnAddress(t *testing.T) {
	_, h, _, _, _ := openParty(t)
	for name, change := range map[string]func(*client){
		"other host":        func(c *client) { c.host = "evil.example" },
		"localhost":         func(c *client) { c.host = pcHost },
		"no address":        func(c *client) { delete(c.header, "Cf-Connecting-Ip") },
		"two addresses":     func(c *client) { c.header["Cf-Connecting-Ip"] = []string{"1.1.1.1", "2.2.2.2"} },
		"broken address":    func(c *client) { c.header.Set("Cf-Connecting-Ip", "x") },
		"unknown protocol":  func(c *client) { delete(c.header, "X-Forwarded-Proto") },
		"other website":     func(c *client) { c.header.Set("Origin", "https://evil.example") },
		"login over http":   func(c *client) { c.header.Set("X-Forwarded-Proto", "http") },
		"another subdomain": func(c *client) { c.host = "x." + homeHost },
	} {
		c := atHome(t, h, "203.0.113.5")
		change(c)
		if w := c.raw("POST", "/api/login", "application/json", []byte("{}")); w.Code != 403 {
			t.Errorf("%s gave %d", name, w.Code)
		}
	}
	c := atHome(t, h, "203.0.113.5")
	c.header.Set("X-Forwarded-Proto", "http")
	if w := c.raw("GET", "/", "", nil); w.Code != 308 || w.Header().Get("Location") != "https://"+homeHost+"/" {
		t.Errorf("http gave %d to %s", w.Code, w.Header().Get("Location"))
	}
}

// The tunnel program runs on the server PC. Its visitors must never count as
// someone who sits at that PC, also when the tunnel uses the wrong port.
func TestTunnelIsNotThisPC(t *testing.T) {
	a, h, admin, _, _ := openParty(t)
	for _, host := range []string{homeHost, "localhost", pcHost, "127.0.0.1:8421"} {
		a.outside.set.Host = hostOnly(host) // the worst case: even this name is allowed
		c := atHome(t, h, "203.0.113.5")
		c.host = host
		c.cookies = admin.cookies // even with the stolen session of the main organiser
		for _, r := range [][2]string{{"POST", "/api/admin/password"}, {"POST", "/api/admin/login"}} {
			c.call(403, r[0], r[1], m{"password": "een lang wachtwoord"})
		}
		for _, r := range [][2]string{{"GET", "/api/admin/state"}, {"PUT", "/api/admin/outside"}, {"DELETE", "/api/admin/party"}, {"POST", "/api/admin/admins"}} {
			c.call(401, r[0], r[1], m{})
		}
		if s := c.call(200, "GET", "/api/admin/status", nil); s["here"] != false || s["loggedIn"] != false || s["passwordSet"] != nil {
			t.Errorf("status: %v", s)
		}
	}
	for k, v := range map[string]string{"Cf-Connecting-Ip": "203.0.113.5", "X-Forwarded-For": "203.0.113.5", "Cf-Ray": "1", "Forwarded": "for=1.2.3.4"} {
		c := at(t, h, pcAddr, pcHost)
		c.cookies = admin.cookies
		c.header.Set(k, v)
		if w := c.raw("GET", "/api/admin/state", "", nil); w.Code != 403 {
			t.Errorf("%s on the normal port gave %d", k, w.Code)
		}
	}
}

func TestCoAdminRights(t *testing.T) {
	a, h, admin, _, codes := openParty(t)
	co := atHome(t, h, "203.0.113.5")
	id := coAdmin(t, admin, co, "Mede")
	co.call(200, "PUT", "/api/admin/announcement", m{"text": "Pizza!"})
	co.call(200, "POST", "/api/admin/players", m{"name": "Nieuw"})
	co.call(200, "GET", "/api/admin/reports", nil)
	state := co.call(200, "GET", "/api/admin/state", nil)
	if state["owner"] != false || state["admins"] != nil || state["outside"] != nil || state["outsideURL"] != "https://"+homeHost {
		t.Errorf("wrong state: %v", state)
	}
	// Only for the main organiser, also when the admin sits at the server PC.
	here := at(t, h, pcAddr, pcHost)
	hereID := coAdmin(t, admin, here, "Hier")
	for _, c := range []*client{co, here} {
		for _, r := range [][2]string{{"DELETE", "/api/admin/party"}, {"DELETE", "/api/admin/players/1"}, {"POST", "/api/admin/players/1/code"},
			{"POST", "/api/admin/admins"}, {"POST", "/api/admin/admins/1/code"}, {"DELETE", "/api/admin/admins/1"},
			{"PUT", "/api/admin/outside"}, {"POST", "/api/admin/outside/test"}, {"GET", "/api/admin/backups"}, {"POST", "/api/admin/backups"},
			{"PUT", "/api/admin/backup-folder"}, {"PUT", "/api/admin/backup-upload"}, {"POST", "/api/admin/backup-upload/restore"},
			{"GET", "/api/admin/backups/x"}, {"POST", "/api/admin/backups/x/restore"}} {
			if got := c.call(403, r[0], r[1], m{"name": "Winter"})["error"]; got != "only_owner" {
				t.Errorf("%s %s: %v", r[0], r[1], got)
			}
		}
	}
	// The connection on the local network can be read by others: no management.
	lan := at(t, h, lanAddr, lanHost)
	lan.cookies = here.cookies
	lan.call(403, "GET", "/api/admin/state", nil)
	lan.call(403, "POST", "/api/admin/code", m{"code": "x"})

	// A code opens only its own door, and an admin is not a player.
	atHome(t, h, "203.0.113.7").call(401, "POST", "/api/admin/code", m{"code": codes[0]})
	co.call(401, "GET", "/api/me", nil)

	// Removing an admin, or a new code, works at once.
	admin.call(200, "DELETE", "/api/admin/admins/"+num(id), nil)
	co.call(401, "GET", "/api/admin/state", nil)
	fresh := admin.call(200, "POST", "/api/admin/admins/"+num(hereID)+"/code", m{})["code"]
	here.call(401, "GET", "/api/admin/state", nil)
	here.call(200, "POST", "/api/admin/code", m{"code": fresh})
	if _, err := a.store.db.Exec("UPDATE admin_sessions SET expires = 1"); err != nil {
		t.Fatal(err)
	}
	here.call(401, "GET", "/api/admin/state", nil)
}

func num(id any) string { return strconv.Itoa(int(id.(float64))) }

func TestCoAdminTakesOverTheBrowser(t *testing.T) {
	_, h, admin, _, _ := openParty(t)
	code := admin.call(200, "POST", "/api/admin/admins", m{"name": "Mede"})["code"]
	old := at(t, h, pcAddr, pcHost)
	old.cookies = map[string]string{adminCookie: admin.cookies[adminCookie]}
	admin.call(200, "POST", "/api/admin/code", m{"code": code})
	admin.call(403, "DELETE", "/api/admin/party", m{"name": "Winter"})
	old.call(401, "GET", "/api/admin/state", nil)
	admin.call(200, "POST", "/api/admin/login", m{"password": "een lang wachtwoord"})
	if admin.cookies[coAdminCookie] != "" || admin.call(200, "GET", "/api/admin/state", nil)["owner"] != true {
		t.Error("the main organiser is not back")
	}
}

func TestGuessingFromTheInternet(t *testing.T) {
	_, h, _, _, codes := openParty(t)
	for i := range 10 {
		c := atHome(t, h, "2001:db8:1:2::"+string(rune('1'+i%9))) // one home, many addresses
		c.call(401, "POST", "/api/login", m{"code": "x"})
		c.call(401, "POST", "/api/admin/code", m{"code": "x"})
	}
	c := atHome(t, h, "2001:db8:1:2:ffff::9")
	c.call(429, "POST", "/api/login", m{"code": codes[0]})
	c.call(429, "POST", "/api/admin/code", m{"code": "x"})
	atHome(t, h, "2001:db8:1:3::1").call(200, "POST", "/api/login", m{"code": codes[0]})
	login(t, h, codes[1]) // the local network does not notice
}

func TestHostNames(t *testing.T) {
	for in, want := range map[string]string{"lan.example.com": homeHost, " https://LAN.example.com/ ": homeHost, "http://lan.example.com": "", "localhost": "",
		"127.0.0.1": "", "lan.example.com/x": "", "lan.example.com:8420": "", "a..b": "", "-a.com": "", "a@b.com": "", "": ""} {
		if got := cleanHost(in); got != want {
			t.Errorf("%q gave %q", in, got)
		}
	}
}

// The real door: open, reachable on this PC only, closed again, and remembered.
func TestOutsideDoor(t *testing.T) {
	allowOutside(t)
	a, h := newApp(t)
	free := httptest.NewServer(nil)
	port := free.Listener.Addr().String()
	free.Close()
	n, _ := strconv.Atoi(port[strings.LastIndex(port, ":")+1:])
	a.port = n - 1
	admin, _, _ := setUp(t, h)
	t.Cleanup(a.Shutdown)
	get := func() int {
		r, _ := http.NewRequest("GET", "http://"+port+"/api/public", nil)
		r.Host = homeHost
		r.Header = http.Header{"Cf-Connecting-Ip": {"203.0.113.5"}, "X-Forwarded-Proto": {"https"}}
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			return 0
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res.StatusCode
	}
	if got := get(); got != 0 {
		t.Fatalf("the door is open at the start: %d", got)
	}
	admin.call(400, "PUT", "/api/admin/outside", m{"on": true, "host": ""})
	admin.call(400, "PUT", "/api/admin/outside", m{"on": true, "host": "geen adres"})
	admin.call(200, "PUT", "/api/admin/outside", m{"on": true, "host": "https://" + homeHost + "/"})
	if got := get(); got != 200 {
		t.Fatalf("got %d", got)
	}
	again := New(a.store, a.port, "test")
	if err := again.OpenOutside(); err == nil {
		t.Error("the port is taken, so this should fail")
	}
	a.applyOutside(outsideSettings{})
	if err := again.OpenOutside(); err != nil || get() != 200 {
		t.Errorf("not open again after a restart: %v", err)
	}
	again.Shutdown()
	a.applyOutside(outsideSettings{On: true, Host: homeHost})
	admin.call(200, "PUT", "/api/admin/outside", m{"on": false, "host": homeHost})
	if got := get(); got != 0 {
		t.Errorf("the door is still open: %d", got)
	}
	if b, err := os.ReadFile(a.outsideFile()); err != nil || !strings.Contains(string(b), `"on":false`) {
		t.Errorf("saved %s, %v", b, err)
	}
}

// A backup must not carry a login of another admin, and putting one back ends
// the logins of now.
func TestBackupEndsCoAdminLogins(t *testing.T) {
	a, h, admin, _, _ := openParty(t)
	co := atHome(t, h, "203.0.113.5")
	coAdmin(t, admin, co, "Mede")
	co.call(200, "GET", "/api/admin/state", nil)
	name, err := a.backups.make()
	if err != nil {
		t.Fatal(err)
	}
	admin.call(200, "POST", "/api/admin/backups/"+name+"/restore", m{})
	co.call(401, "GET", "/api/admin/state", nil)
	var admins, logins int
	if err := a.store.db.QueryRow("SELECT (SELECT COUNT(*) FROM admins), (SELECT COUNT(*) FROM admin_sessions)").Scan(&admins, &logins); err != nil {
		t.Fatal(err)
	}
	if admins != 1 || logins != 0 {
		t.Errorf("%d admins and %d logins after putting back", admins, logins)
	}
}

// Joining from home is not offered yet: nothing may open the door or show it.
func TestOutsideCannotBeTurnedOn(t *testing.T) {
	a, h := newApp(t)
	admin, _, _ := setUp(t, h)
	admin.call(404, "PUT", "/api/admin/outside", m{"on": true, "host": homeHost})
	admin.call(404, "POST", "/api/admin/outside/test", m{})
	if s := admin.call(200, "GET", "/api/admin/state", nil); s["outside"] != nil || s["outsideURL"] != "" {
		t.Errorf("the page still shows it: %v %v", s["outside"], s["outsideURL"])
	}
	// Someone who turned it on in an earlier version.
	if err := os.WriteFile(a.outsideFile(), []byte(`{"on":true,"host":"`+homeHost+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.OpenOutside(); err != nil || a.outside.srv != nil {
		t.Errorf("the old settings opened the door: %v", err)
	}
	if err := a.applyOutside(outsideSettings{On: true, Host: homeHost}); err == nil || a.outside.srv != nil {
		t.Error("the door opened")
	}
	atHome(t, h, "203.0.113.5").call(403, "GET", "/api/public", nil)

	// Other admins can log in on the server PC, and nowhere else.
	code := admin.call(200, "POST", "/api/admin/admins", m{"name": "Mede"})["code"]
	at(t, h, lanAddr, lanHost).call(403, "POST", "/api/admin/code", m{"code": code})
	here := at(t, h, pcAddr, pcHost)
	here.call(200, "POST", "/api/admin/code", m{"code": code})
	here.call(200, "GET", "/api/admin/state", nil)
	here.call(403, "GET", "/api/admin/backups", nil)
}
