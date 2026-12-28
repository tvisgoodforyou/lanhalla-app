package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const quickHost = "some-random-words.trycloudflare.com"

// The tests start themselves as a stand-in for cloudflared.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "tunnel" {
		fakeTunnel(os.Args[2:])
		return
	}
	os.Exit(m.Run())
}

func fakeTunnel(args []string) {
	fmt.Fprintln(os.Stderr, "INF args", strings.Join(args, " "))
	switch os.Getenv("LANHALLA_FAKE_TUNNEL") {
	case "refused": // what cloudflared 2026.12.2 says without internet
		fmt.Fprintln(os.Stderr, `failed to request quick Tunnel: Post "https://api.trycloudflare.com/tunnel": dial tcp: no such host`)
		os.Exit(1)
	case "no edge":
		fmt.Fprintln(os.Stderr, "INF |  https://"+quickHost+"          |")
		os.Exit(1)
	}
	if slices.ContainsFunc(os.Environ(), func(s string) bool { return strings.HasPrefix(s, "TUNNEL_") }) {
		os.Exit(1)
	}
	fmt.Fprintln(os.Stderr, "INF |  Your quick Tunnel has been created! Visit it at (it may take some time to be reachable):  |")
	fmt.Fprintln(os.Stderr, "INF |  https://"+quickHost+"          |")
	fmt.Fprintln(os.Stderr, "INF Registered tunnel connection connIndex=0")
	if os.Getenv("LANHALLA_FAKE_TUNNEL") == "stops" {
		time.Sleep(300 * time.Millisecond)
		os.Exit(1)
	}
	time.Sleep(time.Minute)
}

func freePort(t *testing.T) int {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func quickParty(t *testing.T) (a *App, h http.Handler, admin *client, codes []string) {
	a, h = newApp(t)
	admin, _, codes = setUp(t, h)
	a.port = freePort(t) - 1
	a.outside.quick.exe = os.Args[0]
	a.outside.quick.ready = func(context.Context, string) error { return nil }
	return
}

func waitQuick(t *testing.T, admin *client, state, problem string) {
	t.Helper()
	var q m
	for range 200 {
		q = admin.call(200, "GET", "/api/admin/state", nil)["quick"].(m)
		if q["state"] == state && q["problem"] == problem {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("got %v, want %s %q", q, state, problem)
}

// doorOpen visits the port of the tunnel for real.
func doorOpen(a *App, host string) int {
	r, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/api/public", a.OutsidePort()), nil)
	r.Host = host
	r.Header = http.Header{"Cf-Connecting-Ip": {"203.0.113.5"}, "X-Forwarded-Proto": {"https"}}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		return 0
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	return res.StatusCode
}

func TestQuickTunnel(t *testing.T) {
	t.Setenv("TUNNEL_TOKEN", "of another tunnel")
	a, h, admin, codes := quickParty(t)
	admin.call(200, "PUT", "/api/admin/outside", m{"on": false, "host": homeHost})
	if doorOpen(a, quickHost) != 0 {
		t.Fatal("the door is open at the start")
	}
	admin.call(200, "PUT", "/api/admin/outside/quick", m{"on": true})
	admin.call(200, "PUT", "/api/admin/outside/quick", m{"on": true}) // twice does nothing
	waitQuick(t, admin, "on", "")
	s := admin.call(200, "GET", "/api/admin/state", nil)
	if s["outsideURL"] != "https://"+quickHost || s["outsideTemporary"] != true || s["outside"].(m)["host"] != homeHost {
		t.Errorf("state: %v %v %v", s["outsideURL"], s["outsideTemporary"], s["outside"])
	}
	if doorOpen(a, quickHost) != 200 || doorOpen(a, homeHost) != 403 || doorOpen(a, "localhost") != 403 {
		t.Error("only the new address may work")
	}
	if got := admin.call(409, "PUT", "/api/admin/outside", m{"on": true, "host": homeHost})["error"]; got != "outside_one" {
		t.Error(got)
	}

	c := atHome(t, h, "203.0.113.5")
	c.host = quickHost
	c.call(200, "POST", "/api/login", m{"code": codes[0]})
	// An address that is gone tomorrow is of no use for these.
	if p := c.call(200, "GET", "/api/me", nil)["push"].(m); p["url"] != "" || p["key"] != nil {
		t.Errorf("notifications: %v", p)
	}
	c.call(409, "PUT", "/api/push", m{})
	admin.call(200, "PUT", "/api/admin/sso/discord", m{"id": "123456789012345678", "secret": "abcdefghijklmnopqrstuvwxyz012345"})
	if x := c.call(200, "GET", "/api/public", nil)["sso"].([]any); len(x) != 0 {
		t.Errorf("offers %v", x)
	}
	c.call(404, "POST", "/api/sso/discord/start", m{})
	// Nobody from outside turns it on or off, or uses the password.
	c.cookies = admin.cookies
	c.call(401, "PUT", "/api/admin/outside/quick", m{"on": false})
	c.call(403, "POST", "/api/admin/login", m{"password": "een lang wachtwoord"})
	co := at(t, h, pcAddr, pcHost)
	coAdmin(t, admin, co, "Mede")
	co.call(403, "PUT", "/api/admin/outside/quick", m{"on": false})
	if co.call(200, "GET", "/api/admin/state", nil)["quick"] != nil {
		t.Error("another admin sees the state")
	}

	admin.call(200, "PUT", "/api/admin/outside/quick", m{"on": false})
	waitQuick(t, admin, "off", "")
	if doorOpen(a, quickHost) != 0 || a.outsideURL() != "" {
		t.Error("still open")
	}
	// The own domain works again, and then the button does not.
	admin.call(200, "PUT", "/api/admin/outside", m{"on": true, "host": homeHost})
	admin.call(409, "PUT", "/api/admin/outside/quick", m{"on": true})
	if doorOpen(a, homeHost) != 200 {
		t.Error("the own domain does not work")
	}
	// It does not come back by itself.
	admin.call(200, "PUT", "/api/admin/outside", m{"on": false, "host": homeHost})
	admin.call(200, "PUT", "/api/admin/outside/quick", m{"on": true})
	waitQuick(t, admin, "on", "")
	a.Shutdown()
	if doorOpen(a, quickHost) != 0 || a.startQuick() == nil {
		t.Error("open after the end")
	}
	again := New(a.store, a.port, "test")
	defer again.Shutdown()
	if err := again.OpenOutside(); err != nil || again.outsideURL() != "" || doorOpen(again, quickHost) != 0 {
		t.Error("open after a restart", err)
	}
}

func TestQuickTunnelFails(t *testing.T) {
	a, _, admin, _ := quickParty(t)
	for mode, problem := range map[string]string{"refused": "quick_start", "no edge": "quick_start", "stops": "quick_stopped"} {
		t.Setenv("LANHALLA_FAKE_TUNNEL", mode)
		admin.call(200, "PUT", "/api/admin/outside/quick", m{"on": true})
		waitQuick(t, admin, "off", problem)
		if doorOpen(a, quickHost) != 0 {
			t.Error(mode, "leaves the door open")
		}
	}
	a.outside.quick.exe += "x"
	if e := admin.call(409, "PUT", "/api/admin/outside/quick", m{"on": true})["error"]; e != "quick_missing" {
		t.Error(e)
	}
}

func TestNextEvent(t *testing.T) {
	a, h := newApp(t)
	admin, ids, codes := setUp(t, h)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	ask := func(c *client, s seen) seen {
		w := c.raw("GET", fmt.Sprintf("/api/events/next?changes=%d&chat=%d", s.Changes, s.Chat), "", nil)
		if w.Code != 200 {
			t.Errorf("got %d", w.Code)
		}
		var out seen
		json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	n, p := ask(noor, seen{}), ask(tank, seen{}) // the first answer comes at once
	next := func(c *client, s seen) chan seen {
		out := make(chan seen, 1)
		go func() { out <- ask(c, s) }()
		return out
	}
	forNoor, forTank := next(noor, n), next(tank, p)
	time.Sleep(100 * time.Millisecond)
	select {
	case <-forNoor:
		t.Fatal("an answer without news")
	default:
	}
	// Only the people in a chat hear of it.
	chat := noor.call(200, "POST", "/api/chats/direct", m{"player": ids[2]})
	noor.call(200, "POST", fmt.Sprintf("/api/chats/%v/messages", chat["id"]), m{"text": "hoi"})
	if got := <-forNoor; got.Chat == n.Chat {
		t.Error("no news about the chat")
	}
	select {
	case got := <-forTank:
		if got.Chat != p.Chat {
			t.Error("someone else hears of a chat")
		}
		p = got
		forTank = next(tank, p)
	case <-time.After(100 * time.Millisecond):
	}
	admin.call(200, "PUT", "/api/admin/announcement", m{"text": "Pizza!"})
	if got := <-forTank; got.Changes == p.Changes {
		t.Error("no news")
	}
	// What happened between two questions is not missed.
	if got := ask(noor, n); got.Changes == n.Changes {
		t.Error("missed a change")
	}
	a.hub.wait(maxWaiting)
	if w := noor.raw("GET", fmt.Sprintf("/api/events/next?changes=%d&chat=%d", ask(noor, seen{}).Changes, ask(noor, seen{}).Chat), "", nil); w.Code != 503 {
		t.Errorf("too many waiting gave %d", w.Code)
	}
}

// The address is kept from everyone until it works. The visit that finds that
// out has to get in, though.
func TestQuickTunnelWaits(t *testing.T) {
	quickRetry = 20 * time.Millisecond
	defer func() { quickRetry = 5 * time.Second }()
	a, _, admin, _ := quickParty(t)
	var works atomic.Bool
	a.outside.quick.ready = func(_ context.Context, host string) error {
		if host != quickHost || !works.Load() {
			return errors.New("not yet")
		}
		return nil
	}
	admin.call(200, "PUT", "/api/admin/outside/quick", m{"on": true})
	waitQuick(t, admin, "waiting", "")
	if s := admin.call(200, "GET", "/api/admin/state", nil); s["outsideURL"] != "" || strings.Contains(fmt.Sprint(s), quickHost) {
		t.Error("the address is shown too early")
	}
	if doorOpen(a, quickHost) != 200 {
		t.Error("the visit does not get in")
	}
	admin.call(200, "PUT", "/api/admin/outside/quick", m{"on": false}) // stopping while it waits
	works.Store(true)
	admin.call(200, "PUT", "/api/admin/outside/quick", m{"on": true})
	waitQuick(t, admin, "on", "")
	if a.outsideURL() != "https://"+quickHost {
		t.Error(a.outsideURL())
	}
}

// In December 2026 this mostly took four to six minutes.
const quickRealWait = 22 * time.Minute

// TestQuickTunnelForReal makes a real address at Cloudflare. It needs the path
// of cloudflared in LANHALLA_CLOUDFLARED, as the test on GitHub does when it is started by hand.
func TestQuickTunnelForReal(t *testing.T) {
	exe := os.Getenv("LANHALLA_CLOUDFLARED")
	if exe == "" {
		t.Skip("LANHALLA_CLOUDFLARED is not set")
	}
	a, _, admin, codes := quickParty(t)
	a.outside.quick.exe = exe
	a.outside.quick.ready = a.quickReady
	begin := time.Now()
	admin.call(200, "PUT", "/api/admin/outside/quick", m{"on": true})
	for state := ""; state != "on"; time.Sleep(200 * time.Millisecond) {
		was := state
		if state = a.quickState()["state"]; state != was {
			t.Logf("%s after %v", state, time.Since(begin).Round(time.Millisecond))
		}
		if state == "off" {
			t.Fatal("cloudflared did not start")
		}
		if time.Since(begin) > quickRealWait {
			t.Fatal("Cloudflare did not publish the address in time")
		}
	}
	url := a.outsideURL()
	jar, _ := cookiejar.New(nil)
	c := http.Client{Timeout: 40 * time.Second, Jar: jar}
	do := func(method, path, body string) (int, string) {
		r, _ := http.NewRequest(method, url+path, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		// Cloudflare has to replace what a visitor claims.
		r.Header.Set("X-Forwarded-Proto", "http")
		res, err := c.Do(r)
		if err != nil {
			return 0, err.Error()
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	code, text := 0, ""
	for range 90 {
		if code, text = do("GET", "/api/public", ""); code == 200 {
			break
		}
		time.Sleep(time.Second)
	}
	if code != 200 {
		t.Fatal("not reachable:", code, text)
	}
	t.Logf("reachable after %v", time.Since(begin).Round(time.Millisecond))
	admin.call(200, "POST", "/api/admin/outside/test", m{})
	if code, text = do("POST", "/api/login", `{"code":"`+codes[0]+`"}`); code != 200 {
		t.Fatal("login:", code, text)
	}
	if code, _ = do("GET", "/api/me", ""); code != 200 {
		t.Error("me:", code)
	}
	if code, _ = do("POST", "/api/admin/login", `{"password":"een lang wachtwoord"}`); code != 403 {
		t.Error("the password works from outside:", code)
	}
	_, text = do("GET", "/api/events/next", "")
	var s seen
	json.Unmarshal([]byte(text), &s)
	path := fmt.Sprintf("/api/events/next?changes=%d&chat=%d", s.Changes, s.Chat)
	begin = time.Now()
	if code, text = do("GET", path, ""); code != 200 || time.Since(begin) < waitTime-time.Second {
		t.Error("waiting without news:", code, text, time.Since(begin))
	}
	var changed time.Time
	time.AfterFunc(2*time.Second, func() { changed = time.Now(); a.hub.changed() })
	if code, text = do("GET", path, ""); code != 200 || !strings.Contains(text, fmt.Sprint(s.Changes+1)) {
		t.Error("news:", code, text)
	}
	t.Logf("news after %v", time.Since(changed).Round(time.Millisecond))
	admin.call(200, "PUT", "/api/admin/outside/quick", m{"on": false})
	if code, _ = do("GET", "/api/public", ""); code == 200 {
		t.Error("still reachable")
	}
}
