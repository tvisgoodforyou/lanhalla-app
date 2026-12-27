package server

import (
	"encoding/json"
	"fmt"
	"io"
	stdmaps "maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeBox is a Hue bridge, an IKEA hub and a Home Assistant in one.
type fakeBox struct {
	*httptest.Server
	mu      sync.Mutex
	pressed bool
	broken  bool
	lamps   map[string]m // what each lamp shows now
	changes map[string][]time.Time
	seen    []string
}

const boxKey = "a-key-of-the-box-1234"

func newFakeBox(t *testing.T, secure bool) *fakeBox {
	b := &fakeBox{lamps: map[string]m{}, changes: map[string][]time.Time{}}
	h := http.HandlerFunc(b.answer)
	if secure {
		b.Server = httptest.NewTLSServer(h)
	} else {
		b.Server = httptest.NewServer(h)
	}
	t.Cleanup(b.Close)
	return b
}

func (b *fakeBox) host() string { return b.Listener.Addr().String() }

func (b *fakeBox) now(id string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out, _ := json.Marshal(b.lamps[id])
	return string(out)
}

func (b *fakeBox) set(f func()) { b.mu.Lock(); defer b.mu.Unlock(); f() }

func (b *fakeBox) answer(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	var in m
	json.Unmarshal(body, &in)
	reply := func(v any) { json.NewEncoder(w).Encode(v) }
	change := func(id string, next m) {
		if b.lamps[id] == nil {
			w.WriteHeader(404)
			return
		}
		b.seen = append(b.seen, id+" "+string(body))
		b.changes[id] = append(b.changes[id], time.Now())
		stdmaps.Copy(b.lamps[id], next)
		reply(m{})
	}
	if b.broken {
		w.WriteHeader(500)
		return
	}
	switch path := r.URL.Path; {
	case path == "/api" && r.Method == "POST":
		if !b.pressed {
			reply([]m{{"error": m{"type": 101, "description": "link button not pressed"}}})
			return
		}
		reply([]m{{"success": m{"username": boxKey}}})
	case path == "/v1/oauth/authorize":
		reply(m{"code": "the-code"})
	case path == "/v1/oauth/token":
		if !b.pressed || !strings.Contains(string(body), "code=the-code") {
			w.WriteHeader(403)
			return
		}
		reply(m{"access_token": boxKey})
	case r.Header.Get("hue-application-key") != boxKey && r.Header.Get("Authorization") != "Bearer "+boxKey:
		w.WriteHeader(403)
	case path == "/clip/v2/resource/room":
		reply(m{"data": []m{{"metadata": m{"name": "Garage"}, "children": []m{{"rid": "dev-a"}}}}})
	case path == "/clip/v2/resource/light":
		data := []m{{"id": "plug", "on": m{"on": true}}}
		for id, l := range b.lamps {
			x := m{"id": id, "owner": m{"rid": "dev-" + id}, "metadata": m{"name": "Lamp " + id}}
			stdmaps.Copy(x, l)
			data = append(data, x)
		}
		reply(m{"data": data})
	case strings.HasPrefix(path, "/clip/v2/resource/light/"):
		// Like the real lamps: a colour ends the white tone, and the other way round.
		if in["color"] != nil {
			in["color_temperature"] = m{"mirek": nil}
		}
		delete(in, "dynamics")
		change(strings.TrimPrefix(path, "/clip/v2/resource/light/"), in)
	case path == "/v1/devices":
		data := []m{{"id": "blind", "type": "blinds"}}
		for id, l := range b.lamps {
			data = append(data, m{"id": id, "type": "light", "isReachable": true, "attributes": l, "room": m{"name": "Garage"}})
		}
		reply(data)
	case strings.HasPrefix(path, "/v1/devices/"):
		var list []struct{ Attributes m }
		if json.Unmarshal(body, &list); len(list) != 1 {
			w.WriteHeader(400)
			return
		}
		next := list[0].Attributes
		if next["colorHue"] != nil {
			next["colorMode"] = "color"
		} else if next["colorTemperature"] != nil {
			next["colorMode"] = "temperature"
		}
		change(strings.TrimPrefix(path, "/v1/devices/"), next)
	case path == "/api/states":
		data := []m{{"entity_id": "sensor.door", "state": "on"}, {"entity_id": "light.gone", "state": "unavailable"}}
		for id, l := range b.lamps {
			attributes := stdmaps.Clone(l)
			state := attributes["state"]
			delete(attributes, "state")
			data = append(data, m{"entity_id": id, "state": state, "attributes": attributes})
		}
		reply(data)
	case path == "/api/services/light/turn_on", path == "/api/services/light/turn_off":
		id := in["entity_id"].(string)
		delete(in, "entity_id")
		delete(in, "transition")
		in["state"] = "on"
		if strings.HasSuffix(path, "off") {
			in["state"] = "off"
		}
		if v, ok := in["brightness_pct"]; ok {
			in["brightness"] = v
			delete(in, "brightness_pct")
		}
		if in["hs_color"] != nil {
			in["color_mode"] = "hs"
		} else if in["color_temp_kelvin"] != nil {
			in["color_mode"] = "color_temp"
		}
		change(id, in)
	default:
		w.WriteHeader(404)
	}
}

func hueLamp(on bool, brightness, mirek int) m {
	return m{"on": m{"on": on}, "dimming": m{"brightness": brightness}, "color": m{"xy": m{"x": 0.4, "y": 0.4}}, "color_temperature": m{"mirek": mirek}}
}

// connected makes an app with a box and quick shows.
func connected(t *testing.T, kind string, lamps map[string]m) (*App, http.Handler, *client, []int, *fakeBox) {
	a, h := newApp(t)
	t.Cleanup(a.Shutdown)
	a.lights.unit = 20 * time.Millisecond
	admin, ids, _ := setUp(t, h)
	b := newFakeBox(t, kind != boxHA)
	b.lamps = lamps
	b.pressed = true
	var wait pairing
	key, cert, err := connectBox(t.Context(), kind, b.host(), boxKey, &wait)
	if err == errLampButton && kind == boxIKEA {
		key, cert, err = connectBox(t.Context(), kind, b.host(), "", &wait)
	}
	if err != nil {
		t.Fatal(err)
	}
	a.lights.mu.Lock()
	err = a.lights.save(lightsConfig{Kind: kind, Host: b.host(), Key: key, Cert: cert})
	a.lights.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	return a, h, admin, ids, b
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 1000 {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("this never happened: " + what)
}

func (a *App) lightsBusy() bool { return a.lightsNow(false)["busy"].(bool) }

func TestLightsGoBack(t *testing.T) {
	kinds := map[string]map[string]m{
		boxHue: {"a": hueLamp(true, 40, 366), "b": hueLamp(false, 70, 250), "other": hueLamp(true, 10, 200),
			"c": {"on": m{"on": true}, "dimming": m{"brightness": 25}, "color": m{"xy": m{"x": 0.2, "y": 0.3}}, "color_temperature": m{"mirek": nil}}},
		boxIKEA: {"a": {"customName": "A", "isOn": true, "lightLevel": 40, "colorMode": "temperature", "colorTemperature": 2700, "colorHue": 10, "colorSaturation": 0.5},
			"b": {"customName": "B", "isOn": false, "lightLevel": 70, "colorMode": "color", "colorTemperature": 2700, "colorHue": 90, "colorSaturation": 0.5}, "other": {"isOn": true, "lightLevel": 1},
			"c": {"customName": "C", "isOn": true, "lightLevel": 25}},
		boxHA: {"light.a": {"state": "on", "brightness": 40, "color_mode": "color_temp", "color_temp_kelvin": 2700, "supported_color_modes": []string{"color_temp", "hs"}},
			"light.b": {"state": "on", "brightness": 70, "color_mode": "hs", "hs_color": []int{10, 20}, "supported_color_modes": []string{"hs"}}, "light.other": {"state": "on", "brightness": 3, "supported_color_modes": []string{"brightness"}},
			"light.c": {"state": "on", "brightness": 25, "color_mode": "brightness", "supported_color_modes": []string{"brightness"}}},
	}
	// Which facts of a lamp must be the same again.
	facts := map[string][]string{boxHue: {"on", "dimming", "color_temperature"}, boxIKEA: {"isOn", "lightLevel", "colorMode"}, boxHA: {"state", "brightness", "color_mode"}}
	for kind, lamps := range kinds {
		t.Run(kind, func(t *testing.T) {
			before := map[string]m{}
			chosen := []string{}
			for id, l := range lamps {
				before[id] = stdmaps.Clone(l)
				if !strings.Contains(id, "other") {
					chosen = append(chosen, id)
				}
			}
			a, _, admin, _, b := connected(t, kind, lamps)
			if n := len(admin.call(200, "GET", "/api/admin/lights/lamps", nil)["lamps"].([]any)); n != 4 {
				t.Fatalf("%d lamps", n)
			}
			admin.call(200, "PUT", "/api/admin/lights", m{"on": false, "lamps": chosen, "moments": m{}})
			admin.call(200, "POST", "/api/admin/lights/test", m{"show": "champion"})
			waitFor(t, "the show starts", a.lightsBusy)
			admin.call(409, "POST", "/api/admin/lights/test", m{"show": "result"})
			waitFor(t, "the show ends", func() bool { return !a.lightsBusy() })
			b.set(func() {
				for id, was := range before {
					for _, fact := range facts[kind] {
						x, _ := json.Marshal(was[fact])
						y, _ := json.Marshal(b.lamps[id][fact])
						if string(x) != string(y) {
							t.Errorf("%s: %s was %s and is now %s", id, fact, x, y)
						}
					}
				}
				for id, n := range b.changes {
					if strings.Contains(id, "other") {
						t.Errorf("%s was not chosen and changed %d times", id, len(n))
					} else if len(n) < 5 {
						t.Errorf("%s changed only %d times", id, len(n))
					}
				}
			})
			if p := a.lightsNow(true)["problem"]; p != "" {
				t.Errorf("problem %v", p)
			}
		})
	}
}

// Nobody may get a flash: at most one change per lamp every three seconds.
func TestLightsNeverFlash(t *testing.T) {
	if lightStep < 3*time.Second || lightFade < time.Second {
		t.Fatal("the lights change too fast")
	}
	a, _, admin, _, b := connected(t, boxHue, map[string]m{"a": hueLamp(true, 40, 366)})
	admin.call(200, "PUT", "/api/admin/lights", m{"on": true, "lamps": []string{"a"}, "moments": m{"started": true, "result": true, "champion": true}})
	for range 5 { // a storm of news
		a.lights.moment(moment{Kind: momentStarted})
		a.lights.moment(moment{Kind: momentResult, Match: &match{}})
		a.lights.moment(moment{Kind: momentResult, Match: &match{}, Final: true})
		a.lights.moment(moment{Kind: momentChampion})
	}
	waitFor(t, "the show starts", a.lightsBusy)
	waitFor(t, "the show ends", func() bool { return !a.lightsBusy() })
	b.set(func() {
		for i, at := range b.changes["a"][1:] {
			// Not after the last show: that is putting the lamp back.
			if gap := at.Sub(b.changes["a"][i]); i < len(b.changes["a"])-2 && gap < 3*a.lights.unit {
				t.Errorf("change %d came after %v", i, gap)
			}
		}
	})
}

func TestLightsFollowTheParty(t *testing.T) {
	a, _, admin, ids, b := connected(t, boxHue, map[string]m{"a": hueLamp(true, 40, 366)})
	shows := func() int {
		waitFor(t, "quiet", func() bool { return !a.lightsBusy() })
		n := 0
		b.set(func() { n = len(b.changes["a"]); b.changes = map[string][]time.Time{} })
		return n
	}
	duel := func() {
		admin.call(200, "POST", "/api/admin/matches", m{"gameId": 1, "bestOf": 1, "startsAt": "2027-02-19T20:00", "a": ids[:1], "b": ids[1:2]})
		play(admin, openMatches(admin)[0], 1, 0)
		a.moments.check()
		time.Sleep(30 * time.Millisecond)
	}
	duel()
	if n := shows(); n != 0 {
		t.Fatalf("off, but %d changes", n)
	}
	admin.call(200, "PUT", "/api/admin/lights", m{"on": true, "lamps": []string{"a"}, "moments": m{"result": true, "champion": true}})
	duel()
	if n := shows(); n != 2 { // green, and back
		t.Fatalf("a result gave %d changes", n)
	}
	admin.call(200, "POST", "/api/admin/tournaments", tourInput(1, 0, 0, ids[0], ids[1]))
	play(admin, openMatches(admin)[0], 2, 0)
	a.moments.check()
	time.Sleep(30 * time.Millisecond)
	if n := shows(); n != 10 { // red, eight steps, and back
		t.Fatalf("a final gave %d changes", n)
	}
}

func TestLightsStop(t *testing.T) {
	a, _, admin, _, b := connected(t, boxHue, map[string]m{"a": hueLamp(false, 40, 366)})
	a.lights.unit = time.Second // the real speed
	start := b.now("a")
	admin.call(200, "PUT", "/api/admin/lights", m{"on": true, "lamps": []string{"a"}, "moments": m{"champion": true}})
	begin := func() {
		a.lights.moment(moment{Kind: momentChampion})
		waitFor(t, "the lamp changes", func() bool { return b.now("a") != start })
		time.Sleep(50 * time.Millisecond)
	}
	begin()
	was := time.Now()
	admin.call(200, "POST", "/api/admin/lights/stop", m{})
	waitFor(t, "the lamps are back", func() bool { return !a.lightsBusy() })
	if d := time.Since(was); d > 2*time.Second {
		t.Errorf("stopping took %v", d)
	}
	compare := func() {
		t.Helper()
		b.set(func() {
			if on, _ := json.Marshal(b.lamps["a"]["on"]); string(on) != `{"on":false}` {
				t.Errorf("the lamp was off and is now %s", on)
			}
		})
	}
	compare()
	if a.lightsNow(false)["on"].(bool) {
		t.Error("still on after stopping")
	}
	// Closing Lanhalla during a show also puts the lamps back.
	admin.call(200, "PUT", "/api/admin/lights", m{"on": true, "lamps": []string{"a"}, "moments": m{"champion": true}})
	b.set(func() { b.lamps["a"] = hueLamp(false, 40, 366) })
	start = b.now("a")
	begin()
	a.Shutdown()
	compare()
}

// After a power cut in the middle of a show, the next start puts the lamps back.
func TestLightsAfterCrash(t *testing.T) {
	a, _, admin, _, b := connected(t, boxHue, map[string]m{"a": hueLamp(true, 40, 366), "b": hueLamp(true, 40, 366)})
	admin.call(200, "PUT", "/api/admin/lights", m{"on": true, "lamps": []string{"a", "b"}, "moments": m{"champion": true}})
	a.Shutdown()
	cfg := a.lights.cfg
	cfg.Before = map[string]lampWas{"a": {true, json.RawMessage(`{"dimming":{"brightness":77}}`)}, "gone": {true, json.RawMessage(`{}`)}}
	cfg.BeforeAt = time.Now().Add(-time.Minute)
	if err := a.lights.save(cfg); err != nil {
		t.Fatal(err)
	}
	b.set(func() { b.broken = true })
	next := loadLights(a.lights.file, func() {})
	next.unit = 5 * time.Millisecond
	go next.run(t.Context())
	time.Sleep(100 * time.Millisecond)
	b.set(func() { b.broken = false })
	waitFor(t, "the lamp is back", func() bool { return strings.Contains(b.now("a"), "77") })
	left := func() int { next.mu.Lock(); defer next.mu.Unlock(); return len(next.cfg.Before) }
	waitFor(t, "nothing left to put back", func() bool { return left() == 0 })
}

func TestLightsKeyAndRights(t *testing.T) {
	a, h, admin, _, b := connected(t, boxHue, map[string]m{"a": hueLamp(true, 40, 366)})
	state, _ := json.Marshal(admin.call(200, "GET", "/api/admin/state", nil)["lights"])
	if strings.Contains(string(state), boxKey) || !strings.Contains(string(state), `"kind":"hue"`) {
		t.Errorf("the page got %s", state)
	}
	admin.call(200, "POST", "/api/admin/backups", m{})
	name := admin.call(200, "GET", "/api/admin/backups", nil)["items"].([]any)[0].(m)["name"].(string)
	if zip := admin.raw("GET", "/api/admin/backups/"+name, "", nil).Body.String(); strings.Contains(zip, "lights.json") {
		t.Error("the backup has the key")
	}
	code := admin.call(200, "POST", "/api/admin/admins", m{"name": "Hulp"})["code"]
	co := at(t, h, pcAddr, pcHost)
	co.call(200, "POST", "/api/admin/code", m{"code": code})
	co.call(200, "POST", "/api/admin/lights/stop", m{})
	if x := co.call(200, "GET", "/api/admin/state", nil)["lights"].(m); x["host"] != nil {
		t.Errorf("another admin sees %v", x)
	}
	stranger := at(t, h, pcAddr, pcHost)
	for _, r := range [][2]string{{"POST", "/find"}, {"POST", "/connect"}, {"GET", "/lamps"}, {"PUT", ""}, {"DELETE", ""}, {"POST", "/test"}, {"POST", "/stop"}} {
		stranger.call(401, r[0], "/api/admin/lights"+r[1], m{})
		if r[1] != "/stop" {
			co.call(403, r[0], "/api/admin/lights"+r[1], m{})
		}
	}
	admin.call(400, "PUT", "/api/admin/lights", m{"on": false, "lamps": []string{"../config"}, "moments": m{}})
	admin.call(409, "PUT", "/api/admin/lights", m{"on": true, "lamps": []string{}, "moments": m{}})
	admin.call(409, "POST", "/api/admin/lights/connect", m{"kind": "hue", "host": "192.168.1.2", "key": ""}) // connected already
	admin.call(200, "DELETE", "/api/admin/lights", m{})
	if left, _ := os.ReadFile(a.lightsFile()); strings.Contains(string(left), boxKey) {
		t.Error("the key is still in the file")
	}
	for _, host := range []string{"", "8.8.8.8", "example.com", "192.168.1.2/x", "192.168.1.2:80", "2001:4860:4860::8888", "169.254.1.1%eth0"} {
		admin.call(400, "POST", "/api/admin/lights/connect", m{"kind": "hue", "host": host, "key": ""})
	}

	// Another box on the same address does not get the key.
	box, _ := openBox(boxHue, b.host(), boxKey, strings.Repeat("0", 64))
	seen := len(b.seen)
	if _, err := box.lamps(t.Context()); err == nil || lampError(err).Error() != err.Error() || !strings.Contains(err.Error(), "lights_cert") || len(b.seen) != seen {
		t.Errorf("a wrong certificate gave %v", err)
	}
	b.set(func() { b.pressed = false })
	for _, kind := range []string{boxHue, boxIKEA} {
		if _, _, err := connectBox(t.Context(), kind, b.host(), "", &pairing{}); err != errLampButton {
			t.Errorf("%s without the button: %v", kind, err)
		}
	}
	plain := newFakeBox(t, false)
	if _, _, err := connectBox(t.Context(), boxHA, plain.host(), "a wrong key", &pairing{}); err != errLampRefused {
		t.Errorf("a wrong key: %v", err)
	}
	if _, _, err := connectBox(t.Context(), boxHA, "127.0.0.1:1", boxKey, &pairing{}); lampError(err) != errLampReach {
		t.Errorf("nobody there: %v", err)
	}
}

func TestLampColors(t *testing.T) {
	for hue, want := range map[float64]hueXY{0: {0.64, 0.33}, 120: {0.3, 0.6}, 240: {0.15, 0.06}} {
		if got := toXY(hue, 1); fmt.Sprintf("%.2f %.2f", got.X, got.Y) != fmt.Sprintf("%.2f %.2f", want.X, want.Y) {
			t.Errorf("hue %v is %v, want %v", hue, got, want)
		}
	}
	if w := toXY(0, 0); fmt.Sprintf("%.3f %.3f", w.X, w.Y) != "0.313 0.329" {
		t.Errorf("white is %v", w)
	}
}
