package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"lanhalla/internal/helper"
)

func TestCastDirector(t *testing.T) {
	now := time.Now()
	type turn struct {
		after int // seconds
		live  []int64
		want  []int64
	}
	run := func(name string, d *castDirector, matches []castMatch, two bool, turns ...turn) {
		t.Helper()
		for i, x := range turns {
			now = now.Add(time.Duration(x.after) * time.Second)
			d.step(x.live, matches, two, 30*time.Second, now)
			if !slices.Equal(d.shown, x.want) {
				t.Errorf("%s, step %d: %v is shown, want %v", name, i, d.shown, x.want)
			}
		}
	}
	all := []int64{1, 2, 3}
	run("taking turns", &castDirector{}, nil, false, turn{0, nil, nil}, turn{1, all, []int64{1}}, turn{29, all, []int64{1}}, turn{1, all, []int64{2}},
		turn{1, []int64{1, 3}, []int64{3}}, turn{30, []int64{1, 3}, []int64{1}}, turn{1, nil, nil})
	run("two of two", &castDirector{}, nil, true, turn{0, []int64{2}, []int64{2}}, turn{1, []int64{1, 2}, []int64{1, 2}}, turn{99, []int64{1, 2}, []int64{1, 2}})
	run("two of three", &castDirector{}, nil, true, turn{0, all, []int64{1, 2}}, turn{30, all, []int64{3, 1}}, turn{1, all, []int64{3, 1}}, turn{30, all, []int64{2, 3}},
		turn{1, []int64{1, 3, 4}, []int64{3, 4}})
	run("pinned", &castDirector{pins: []int64{3}}, nil, false, turn{0, []int64{1}, []int64{1}}, turn{1, all, []int64{3}}, turn{99, all, []int64{3}})
	run("one of two pinned", &castDirector{pins: []int64{3}}, nil, true, turn{0, all, []int64{3, 1}}, turn{30, all, []int64{3, 2}}, turn{1, []int64{3}, []int64{3}})
	run("both pinned", &castDirector{pins: []int64{3, 1}}, nil, true, turn{0, all, []int64{3, 1}}, turn{99, all, []int64{3, 1}})
	teams := []castMatch{{[]int64{8}, []int64{9}}, {[]int64{2, 5}, []int64{1}}}
	five := []int64{1, 2, 3, 4, 5}
	run("a match goes first", &castDirector{}, teams, true, turn{0, five, []int64{2, 1}}, turn{30, five, []int64{5, 1}}, turn{1, []int64{1, 3}, []int64{1}}, turn{1, []int64{3, 4}, []int64{3, 4}})
	run("a match on one screen", &castDirector{}, teams, false, turn{0, five, []int64{2}}, turn{30, five, []int64{5}}, turn{30, five, []int64{1}}, turn{30, five, []int64{2}})
}

// castApp has the game view on, with a stand-in for MediaMTX.
func castApp(t *testing.T) (a *App, h http.Handler, admin *client, ids []int, codes []string, asked *[]string) {
	a, h = newApp(t)
	admin, ids, codes = setUp(t, h)
	asked = &[]string{}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.Method+" "+r.URL.Path)
		if r.Method == "POST" {
			w.Header().Set("Location", r.URL.Path+"/0f6cbb1e-1111-4222-8333-444455556666")
			w.WriteHeader(201)
			fmt.Fprint(w, "v=0 answer")
		}
	}))
	t.Cleanup(fake.Close)
	fmt.Sscanf(fake.URL, "http://127.0.0.1:%d", &a.cast.port)
	a.cast.mu.Lock()
	a.cast.cfg.On = true // without waking runCast, so nothing is started
	a.cast.mu.Unlock()
	return
}

func bearer(c *client, key string) *client {
	c.header.Set("Authorization", "Bearer "+key)
	return c
}

func TestCastKeys(t *testing.T) {
	_, h, admin, ids, codes, asked := castApp(t)
	noor := login(t, h, codes[0])
	key := noor.call(200, "GET", "/api/cast", nil)["key"].(string)
	send := func(key, contentType string) *httptest.ResponseRecorder {
		return bearer(at(t, h, lanAddr, lanHost), key).raw("POST", "/api/cast/whip", contentType, []byte("v=0 offer"))
	}
	w := send(key, "application/sdp")
	if w.Code != 201 || w.Body.String() != "v=0 answer" || w.Header().Get("Location") != "/api/cast/whip/0f6cbb1e-1111-4222-8333-444455556666" {
		t.Fatal(w.Code, w.Body, w.Header())
	}
	if want := fmt.Sprintf("POST /speler-%d/whip", ids[0]); (*asked)[0] != want {
		t.Fatalf("%q was asked, want %q", *asked, want)
	}
	if w := bearer(at(t, h, lanAddr, lanHost), key).raw("DELETE", w.Header().Get("Location"), "", nil); w.Code != 200 || len(*asked) != 2 {
		t.Fatal("stopping:", w.Code, *asked)
	}
	// Somebody else's number, a changed key, no key, or something that is no offer.
	_, mac, _ := strings.Cut(key, ".")
	for _, k := range []string{fmt.Sprintf("%d.%s", ids[1], mac), key + "x", "", "1", "."} {
		if w := send(k, "application/sdp"); w.Code != 401 {
			t.Errorf("key %q: %d", k, w.Code)
		}
	}
	if w := send(key, "text/plain"); w.Code != 415 {
		t.Error("another content type:", w.Code)
	}
	for _, path := range []string{"/api/cast/whip/..%2f..%2fconfig", "/api/cast/whip/x"} {
		if w := bearer(at(t, h, lanAddr, lanHost), key).raw("DELETE", path, "", nil); w.Code != 404 {
			t.Error(path, w.Code)
		}
	}
	at(t, h, lanAddr, lanHost).call(401, "GET", "/api/cast", nil)
	if len(*asked) != 2 {
		t.Fatal("a refused request reached MediaMTX:", *asked)
	}
	// A new code ends the old key, and so does leaving the LAN party.
	code := admin.call(200, "POST", fmt.Sprintf("/api/admin/players/%d/code", ids[0]), m{})["code"].(string)
	if w := send(key, "application/sdp"); w.Code != 401 {
		t.Error("the key of an old code still works:", w.Code)
	}
	key = login(t, h, code).call(200, "GET", "/api/cast", nil)["key"].(string)
	admin.call(200, "DELETE", fmt.Sprintf("/api/admin/players/%d", ids[0]), nil)
	if w := send(key, "application/sdp"); w.Code != 401 {
		t.Error("the key of a deleted player still works:", w.Code)
	}
}

func TestCastGuessing(t *testing.T) {
	_, h, _, _, codes, _ := castApp(t)
	key := login(t, h, codes[0]).call(200, "GET", "/api/cast", nil)["key"].(string)
	c := at(t, h, lanAddr, lanHost)
	for range 20 {
		bearer(c, "1.wrong").raw("POST", "/api/cast/whip", "application/sdp", nil)
	}
	if w := bearer(c, key).raw("POST", "/api/cast/whip", "application/sdp", nil); w.Code != 429 {
		t.Fatal("guessing goes on:", w.Code)
	}
}

// TestCastProgram: the program is for one player, and only for this network.
func TestCastProgram(t *testing.T) {
	a, h, admin, ids, codes, _ := castApp(t)
	noor := login(t, h, codes[0])
	a.cast.program = filepath.Join(t.TempDir(), "spelbeeld.exe")
	if e := noor.call(409, "GET", "/api/cast/program", nil)["error"]; e != "cast_missing" {
		t.Fatal(e)
	}
	if noor.call(200, "GET", "/api/cast", nil)["program"] != false {
		t.Fatal("a missing program is offered")
	}
	if err := os.WriteFile(a.cast.program, []byte("MZ program"), 0o600); err != nil {
		t.Fatal(err)
	}
	mine := noor.call(200, "GET", "/api/cast", nil)
	w := noor.raw("GET", "/api/cast/program?lang=fr", "", nil)
	if w.Code != 200 || mine["program"] != true || w.Header().Get("Content-Length") != strconv.Itoa(w.Body.Len()) || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal(w.Code, w.Header())
	}
	file := filepath.Join(t.TempDir(), "download.exe")
	if err := os.WriteFile(file, w.Body.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	ticket, err := helper.Open(file)
	if err != nil || ticket.Key != mine["key"] || ticket.Server != "http://"+lanHost || ticket.Lang != "fr" || !strings.HasPrefix(ticket.Key, fmt.Sprint(ids[0], ".")) {
		t.Fatal(ticket, err)
	}
	if mine["store"] != nil || mine["link"] != nil {
		t.Fatal("the Store is offered before Lanhalla is there")
	}
	storeID = "9TEST"
	defer func() { storeID = "" }()
	mine = noor.call(200, "GET", "/api/cast?lang=fr", nil)
	if fromLink, err := helper.FromLink(mine["link"].(string)); err != nil || fromLink != ticket || mine["store"] != "https://apps.microsoft.com/detail/9TEST" {
		t.Fatal(mine, err)
	}
	at(t, h, lanAddr, lanHost).call(401, "GET", "/api/cast/program", nil)
	a.outside.set = outsideSettings{On: true, Host: homeHost}
	far := atHome(t, h, "203.0.113.5")
	far.call(200, "POST", "/api/login", m{"code": codes[1]})
	far.call(404, "GET", "/api/cast/program", nil)
	if got := far.call(200, "GET", "/api/cast", nil); got["program"] != false || got["link"] != nil {
		t.Fatal("the program is offered from outside")
	}
	// Watching stays on this network.
	a.cast.mu.Lock()
	a.cast.director.online, a.cast.director.shown = []int64{int64(ids[1])}, []int64{int64(ids[1])}
	a.cast.mu.Unlock()
	token := admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)
	if w := bearer(atHome(t, h, "203.0.113.6"), token).raw("POST", fmt.Sprintf("/api/screen/cast/%d", ids[1]), "application/sdp", []byte("v=0")); w.Code != 404 {
		t.Fatal("watching from outside:", w.Code)
	}
	a.cast.mu.Lock()
	a.cast.cfg.On = false
	a.cast.mu.Unlock()
	noor.call(404, "GET", "/api/cast/program", nil)
}

func TestCastWatching(t *testing.T) {
	a, h, admin, ids, codes, asked := castApp(t)
	token := admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)
	path := fmt.Sprintf("/api/screen/cast/%d", ids[1])
	watch := func(token string) int {
		return bearer(at(t, h, lanAddr, lanHost), token).raw("POST", path, "application/sdp", []byte("v=0")).Code
	}
	if c := watch(token); c != 404 {
		t.Fatal("a player who is not shown can be watched:", c)
	}
	a.cast.mu.Lock()
	a.cast.director.online, a.cast.director.shown = []int64{int64(ids[1])}, []int64{int64(ids[1])}
	a.cast.mu.Unlock()
	if c := watch("wrong"); c != 401 || len(*asked) > 0 {
		t.Fatal("watching without the link:", c)
	}
	if c := watch(token); c != 201 {
		t.Fatal(c)
	}
	me := login(t, h, codes[1]).call(200, "GET", "/api/me", nil)["cast"].(m)
	if me["live"] != true || me["shown"] != true {
		t.Fatal("a player must see that they are live:", me)
	}
	screen := bearer(at(t, h, lanAddr, lanHost), token).call(200, "GET", "/api/screen", nil)["cast"].(m)
	if len(screen["shown"].([]any)) != 1 {
		t.Fatal(screen)
	}
	a.cast.mu.Lock()
	a.cast.cfg.On = false
	a.cast.mu.Unlock()
	if c := watch(token); c != 404 {
		t.Fatal("off, but still to be watched:", c)
	}
}

func TestCastManagement(t *testing.T) {
	a, h, admin, ids, codes, _ := castApp(t)
	const key = "live_123456_SecretKey"
	admin.call(400, "PUT", "/api/admin/cast/keys/twitch", m{"key": "rtmps://example.com/app#x"})
	admin.call(400, "PUT", "/api/admin/cast/keys/twitch", m{"key": "bad\nkey: x"})
	admin.call(404, "PUT", "/api/admin/cast/keys/other", m{"key": key})
	admin.call(200, "PUT", "/api/admin/cast/keys/twitch", m{"key": " " + key + " "})
	if saved, _ := os.ReadFile(a.castFile()); !strings.Contains(string(saved), key) {
		t.Fatal("the key is not kept")
	}
	// Nowhere else: not in an answer, the settings file of MediaMTX or the log.
	state, _ := json.Marshal(admin.call(200, "GET", "/api/admin/state", nil))
	conf := a.cast.mediaConfig("pass", "studio", []string{"192.168.1.2"})
	if strings.Contains(string(state), key) || strings.Contains(conf, key) || strings.Contains(a.cast.hide("error rtmps://x/app#"+key), key) {
		t.Fatal("the stream key leaks")
	}
	if name, err := a.backups.make(); err != nil {
		t.Fatal(err)
	} else if b, _ := os.ReadFile(filepath.Join(a.backups.own(), name)); strings.Contains(string(b), "cast.json") {
		t.Fatal("the stream key is in a backup")
	}
	for _, line := range []string{"apiAddress: 127.0.0.1:", "rtmpAddress: 127.0.0.1:", "webrtcAddress: 127.0.0.1:", "rtsp: false", "hls: false", "srt: false", "moq: false"} {
		if !strings.Contains(conf, line) {
			t.Error("missing in the settings of MediaMTX:", line)
		}
	}
	direct := func(want int, change m) {
		t.Helper()
		in := m{"pins": []int{}, "two": false, "seconds": 30, "onScreen": true}
		for k, v := range change {
			in[k] = v
		}
		admin.call(want, "PUT", "/api/admin/cast/director", in)
	}
	direct(200, m{"two": true, "pins": ids[:2]})
	direct(400, m{"pins": ids[:2]})
	direct(400, m{"two": true, "pins": []int{ids[0], ids[0]}})
	direct(400, m{"seconds": 1})
	direct(404, m{"pins": []int{999}})
	if a.cast.cfg.Two != true || len(a.cast.director.pins) != 2 {
		t.Error("a refused choice changed something")
	}
	admin.call(200, "DELETE", "/api/admin/cast/keys/twitch", nil)
	if saved, _ := os.ReadFile(a.castFile()); strings.Contains(string(saved), key) {
		t.Fatal("the key is not forgotten")
	}
	// Players have nothing to do with any of this.
	noor := login(t, h, codes[0])
	for _, x := range [][2]string{{"PUT", ""}, {"PUT", "/keys/twitch"}, {"DELETE", "/keys/twitch"}, {"GET", "/studio"}, {"PUT", "/director"}} {
		noor.call(403, x[0], "/api/admin/cast"+x[1], m{})
	}
}

func TestCastWithoutMediaMTX(t *testing.T) {
	a, h := newApp(t)
	admin, _, codes := setUp(t, h)
	a.cast.exe = filepath.Join(t.TempDir(), "mediamtx")
	if e := admin.call(409, "PUT", "/api/admin/cast", m{"on": true})["error"]; e != "cast_missing" {
		t.Fatal(e)
	}
	login(t, h, codes[0]).call(404, "GET", "/api/cast", nil)
}

// TestCastMediaMTX starts the real program. It needs the path of MediaMTX in
// LANHALLA_MEDIAMTX, as the test on GitHub does.
func TestCastMediaMTX(t *testing.T) {
	exe := os.Getenv("LANHALLA_MEDIAMTX")
	if exe == "" {
		t.Skip("LANHALLA_MEDIAMTX is not set")
	}
	a, h := newApp(t)
	admin, _, _ := setUp(t, h)
	a.cast.exe, a.cast.port = exe, 18430
	state := func() m { return admin.call(200, "GET", "/api/admin/state", nil)["cast"].(m) }
	wait := func(want bool) {
		t.Helper()
		for range 200 {
			if state()["running"] == want {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("running is not", want, state())
	}
	admin.call(200, "PUT", "/api/admin/cast/keys/youtube", m{"key": "abcd-efgh-ijkl"})
	admin.call(200, "PUT", "/api/admin/cast", m{"on": true})
	wait(true)
	res, err := a.cast.ask(t.Context(), "GET", a.cast.apiURL("config/paths/get/"+castBroadcast), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var conf struct{ Forward []struct{ Dest string } }
	json.NewDecoder(res.Body).Decode(&conf)
	res.Body.Close()
	if len(conf.Forward) != 1 || !strings.HasPrefix(conf.Forward[0].Dest, "rtmps://") {
		t.Fatal("the broadcast has no destination:", len(conf.Forward))
	}
	// Without the password of this run, MediaMTX answers nobody.
	if res, err := http.Get(a.cast.apiURL("paths/list")); err != nil || res.StatusCode != 401 {
		t.Fatal(res, err)
	}
	admin.call(200, "PUT", "/api/admin/cast", m{"on": false})
	wait(false)
	if _, err := http.Get(a.cast.apiURL("paths/list")); err == nil {
		t.Fatal("MediaMTX still runs")
	}
}
