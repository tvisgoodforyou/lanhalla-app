package server

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func raw64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := b64.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The example in RFC 8291, section 5.
func TestSealPushLikeTheStandard(t *testing.T) {
	key, err := ecdh.P256().NewPrivateKey(raw64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := sealPush([]byte("When I grow up, I want to be a watermelon\x02"),
		raw64(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"),
		raw64(t, "BTBZMqHH6r4Tts7J_aSIgg"), key, raw64(t, "DGv6ra1nlYgDCS1FRnbzlw"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"; b64.EncodeToString(got) != want {
		t.Errorf("got %s", b64.EncodeToString(got))
	}
}

func TestPushOnlyToKnownServices(t *testing.T) {
	for s, want := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/abc":                 true,
		"https://web.push.apple.com/QAbc":                         true,
		"https://updates.push.services.mozilla.com/wpush/v2/gAAA": true,
		"https://wns2-par02p.notify.windows.com/w/?token=BQ":      true,
		"http://fcm.googleapis.com/fcm/send/abc":                  false,
		"https://fcm.googleapis.com:8443/fcm/send/abc":            false,
		"https://fcm.googleapis.com@127.0.0.1/x":                  false,
		"https://fcm.googleapis.com.evil.example/x":               false,
		"https://evilpush.apple.com/x":                            false,
		"https://127.0.0.1/x":                                     false,
		"https://localhost:8420/api/admin/quit":                   false,
		"https://storage.googleapis.com/x":                        false,
		"https://web.push.apple.com":                              false,
		"file:///etc/passwd":                                      false,
	} {
		if _, ok := cleanEndpoint(s); ok != want {
			t.Errorf("%s: %v", s, ok)
		}
	}
}

// phone is a browser with notifications, and the push service it belongs to.
type phone struct {
	key  *ecdh.PrivateKey
	auth []byte
	url  string
}

type pushService struct {
	t      *testing.T
	mu     sync.Mutex
	phones map[string]*phone
	got    []string // address and text
	status int
	auths  map[string]bool
}

func (s *pushService) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res := &http.Response{StatusCode: s.status, Status: http.StatusText(s.status), Body: io.NopCloser(strings.NewReader("")), Request: r}
	if s.status == 0 {
		return nil, errors.New("no internet")
	}
	if s.status != 201 {
		return res, nil
	}
	b, _ := io.ReadAll(r.Body)
	p := s.phones[r.URL.String()]
	if p == nil {
		s.t.Errorf("a message to %s", r.URL)
		return res, nil
	}
	if len(b) != 86+pushSize+16 {
		s.t.Errorf("the length %d tells something", len(b))
	}
	s.auths[r.Header.Get("Authorization")] = true
	s.got = append(s.got, r.URL.Path+" "+p.open(s.t, b))
	return res, nil
}

func (p *phone) open(t *testing.T, b []byte) string {
	salt, n := b[:16], int(b[20])
	if binary.BigEndian.Uint32(b[16:]) != 4096 {
		t.Error("wrong record size")
	}
	from, err := ecdh.P256().NewPublicKey(b[21 : 21+n])
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := p.key.ECDH(from)
	ikm, _ := hkdf.Key(sha256.New, shared, p.auth, "WebPush: info\x00"+string(p.key.PublicKey().Bytes())+string(from.Bytes()), 32)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, b[21+n:], nil)
	if err != nil {
		t.Fatal(err)
	}
	return string(bytes.TrimSuffix(bytes.TrimRight(plain, "\x00"), []byte{2}))
}

func (s *pushService) signUp(c *client, name string, choice m) *phone {
	key, _ := ecdh.P256().GenerateKey(rand.Reader)
	p := &phone{key, make([]byte, 16), "https://fcm.googleapis.com/fcm/send/" + name}
	s.phones[p.url] = p
	in := m{"endpoint": p.url, "key": b64.EncodeToString(key.PublicKey().Bytes()), "auth": b64.EncodeToString(p.auth), "lang": "en",
		"direct": true, "groups": true, "matches": true, "news": true}
	for k, v := range choice {
		in[k] = v
	}
	c.call(200, "PUT", "/api/push", in)
	return p
}

// wait gives what arrived, after everything that is on its way is done.
func (s *pushService) wait(want int) []string {
	s.t.Helper()
	for range 200 {
		s.mu.Lock()
		n := len(s.got)
		s.mu.Unlock()
		if n >= want {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	s.mu.Lock()
	defer s.mu.Unlock()
	got := s.got
	s.got = nil
	if len(got) != want {
		s.t.Errorf("got %d notifications, want %d: %v", len(got), want, got)
	}
	return got
}

func pushParty(t *testing.T) (a *App, s *pushService, admin *client, ids []int, players []*client) {
	a, h, admin, ids, codes := openParty(t)
	s = &pushService{t: t, phones: map[string]*phone{}, status: 201, auths: map[string]bool{}}
	a.push.http.Transport = s
	for i, code := range codes[:3] {
		c := atHome(t, h, fmt.Sprintf("203.0.113.%d", i+1))
		c.call(200, "POST", "/api/login", m{"code": code})
		players = append(players, c)
	}
	return a, s, admin, ids, players
}

func devices(a *App) (n int) {
	a.store.db.QueryRow("SELECT COUNT(*) FROM push_devices").Scan(&n)
	return
}

func TestPushChat(t *testing.T) {
	a, s, _, ids, p := pushParty(t)
	noor, tank, pixel := p[0], p[1], p[2]
	s.signUp(noor, "noor", nil)
	s.signUp(tank, "tank", nil)
	s.signUp(pixel, "pixel", nil)
	c := newChat(noor, "direct", m{"player": ids[1]})
	send(noor, 200, c, "GEHEIM plan")
	unread := func() {
		t.Helper()
		if err := a.pushUnread(1); err != nil {
			t.Fatal(err)
		}
	}
	unread()
	got := s.wait(1)[0]
	if !strings.HasPrefix(got, "/fcm/send/tank ") || !strings.Contains(got, "new private message") || !strings.Contains(got, "https://"+homeHost+"/#open=chat") {
		t.Errorf("got %s", got)
	}
	for _, x := range []string{"GEHEIM", "Noor", "Tank", "Club"} {
		if strings.Contains(got, x) {
			t.Errorf("a notification tells %s", x)
		}
	}
	send(noor, 200, c, "nog iets")
	unread() // there is already one on the screen
	s.wait(0)
	tank.call(200, "POST", c+"/read", m{"id": 2})
	unread() // everything is read
	s.wait(0)
	send(noor, 200, c, "en nog")
	unread()
	s.wait(1)
	// Nothing about someone you blocked, or of a kind you turned off.
	tank.call(200, "POST", c+"/read", m{"id": 3})
	g := newChat(noor, "group", m{"name": "Plan", "players": ids[1:3]})
	send(noor, 200, g, "hoi")
	s.signUp(pixel, "pixel", m{"groups": false})
	tank.call(200, "PUT", fmt.Sprintf("/api/blocks/%d", ids[0]), m{"on": true})
	if err := a.pushUnread(2); err != nil {
		t.Fatal(err)
	}
	s.wait(0)
}

func TestPushQuietAndOff(t *testing.T) {
	a, s, admin, ids, p := pushParty(t)
	s.signUp(p[0], "noor", nil)
	s.signUp(p[1], "tank", nil)
	news := func(want int, text string) {
		t.Helper()
		admin.call(200, "PUT", "/api/admin/announcement", m{"text": text})
		s.wait(want)
	}
	p[0].call(200, "PUT", "/api/me/status", m{"kind": "sleeping", "note": "", "minutes": 30})
	news(1, "een")
	a.pushAll("matches", []int64{int64(ids[0])}, "pushMatch", "now", time.Minute)
	s.wait(1)
	if _, err := a.store.db.Exec("UPDATE players SET status_until = '2020-01-01T00:00:00.000Z'"); err != nil {
		t.Fatal(err)
	}
	news(2, "twee")
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"push"}})
	news(0, "drie")
	p[0].call(403, "POST", "/api/push/test", m{})
	if x := p[0].call(200, "GET", "/api/me", nil)["push"]; x != nil {
		t.Errorf("the page still gets %v", x)
	}
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{}})
	news(2, "vier") // the devices were kept
}

func TestPushMatchesAndNews(t *testing.T) {
	a, s, admin, ids, p := pushParty(t)
	s.signUp(p[0], "noor", nil)
	s.signUp(p[1], "tank", m{"news": false, "lang": "nl"})
	s.signUp(p[2], "pixel", nil)
	admin.call(200, "PUT", "/api/admin/announcement", m{"text": "GEHEIMpizza"})
	if got := strings.Join(s.wait(2), " "); strings.Contains(got, "GEHEIM") || strings.Contains(got, "/tank") {
		t.Errorf("got %s", got)
	}
	admin.call(200, "PUT", "/api/admin/announcement", m{"text": "GEHEIMpizza"}) // nothing new
	admin.call(200, "PUT", "/api/admin/announcement", m{"text": ""})
	s.wait(0)

	admin.call(200, "POST", "/api/admin/matches", m{"gameId": 1, "bestOf": 1, "startsAt": "2027-02-19T20:00", "a": ids[:1], "b": ids[1:2]})
	at := func(clock string) {
		t.Helper()
		when, _ := time.ParseInLocation("2006-01-02T15:04", "2027-02-19T"+clock, time.Local)
		if err := a.pushMatchesAt(when); err != nil {
			t.Fatal(err)
		}
	}
	at("19:54")
	s.wait(0)
	at("19:55")
	if got := strings.Join(s.wait(2), " "); !strings.Contains(got, "Je match begint") || !strings.Contains(got, "Your match starts") {
		t.Errorf("got %s", got)
	}
	at("19:56")
	at("20:00")
	s.wait(0)
	p[0].call(200, "POST", "/api/matches/1/start", m{})
	p[0].call(200, "POST", "/api/matches/1/report", m{"winner": "a"})
	if got := s.wait(1)[0]; !strings.HasPrefix(got, "/fcm/send/tank ") {
		t.Errorf("got %s", got)
	}
	// Every service gets one signature that this server made, used again.
	if len(s.auths) != 1 {
		t.Errorf("%d signatures", len(s.auths))
	}
	for h := range s.auths {
		token, public, _ := strings.Cut(strings.TrimPrefix(h, "vapid t="), ", k=")
		parts := strings.Split(token, ".")
		key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), raw64(t, public))
		if err != nil {
			t.Fatal(err)
		}
		sum, sig := sha256.Sum256([]byte(parts[0]+"."+parts[1])), raw64(t, parts[2])
		if !ecdsa.Verify(key, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
			t.Error("the signature is wrong")
		}
		var c struct {
			Aud, Sub string
			Exp      int64
		}
		json.Unmarshal(raw64(t, parts[1]), &c)
		if left := time.Until(time.Unix(c.Exp, 0)); c.Aud != "https://fcm.googleapis.com" || c.Sub != "https://"+homeHost || left > 24*time.Hour || left < time.Hour {
			t.Errorf("claims %+v", c)
		}
	}
}

func TestPushDeviceBelongsToOneLogin(t *testing.T) {
	a, s, admin, ids, p := pushParty(t)
	noor, tank := p[0], p[1]
	on := func(c *client) any { return c.call(200, "GET", "/api/me", nil)["push"].(m)["on"] }
	if on(noor) != nil {
		t.Error("notifications are on by themselves")
	}
	shared := s.signUp(noor, "shared", nil)
	if on(noor) == nil || on(tank) != nil {
		t.Error("the choice is not of one player")
	}
	noor.call(200, "POST", "/api/push/test", m{})
	s.wait(1)
	tank.call(409, "POST", "/api/push/test", m{})
	// Someone else logs in on the same browser.
	s.signUp(tank, "shared", nil)
	if on(noor) != nil || devices(a) != 1 || shared == s.phones[shared.url] {
		t.Error("two players on one device")
	}
	tank.call(200, "POST", "/api/logout", m{})
	if devices(a) != 0 {
		t.Error("a device stays after logging out")
	}
	s.signUp(noor, "noor", nil)
	admin.call(200, "POST", fmt.Sprintf("/api/admin/players/%d/code", ids[0]), m{})
	if devices(a) != 0 {
		t.Error("a device stays after a new code")
	}
	s.signUp(p[2], "pixel", nil)
	p[2].call(200, "DELETE", "/api/me", nil)
	if devices(a) != 0 {
		t.Error("a device stays after deleting the player")
	}
}

func TestPushFailures(t *testing.T) {
	a, s, admin, _, p := pushParty(t)
	s.signUp(p[0], "noor", nil)
	for _, status := range []int{0, 500, 403, 302} {
		s.status = status
		p[0].call(409, "POST", "/api/push/test", m{})
		if devices(a) != 1 {
			t.Errorf("a device is gone after %d", status)
		}
	}
	s.status = 410
	p[0].call(409, "POST", "/api/push/test", m{})
	if devices(a) != 0 {
		t.Error("a device that is gone stays")
	}
	// Bad input, and the address on the local network.
	good := m{"endpoint": "https://fcm.googleapis.com/fcm/send/x", "key": "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4",
		"auth": "BTBZMqHH6r4Tts7J_aSIgg", "lang": "nl", "direct": true, "groups": true, "matches": true, "news": true}
	for k, v := range map[string]string{"endpoint": "https://127.0.0.1/x", "key": "AAAA", "auth": "AAAA", "lang": "xx"} {
		in := m{}
		for a, b := range good {
			in[a] = b
		}
		in[k] = v
		p[0].call(400, "PUT", "/api/push", in)
	}
	h := a.Handler()
	at(t, viaTunnel(h), pcAddr, homeHost).call(403, "PUT", "/api/push", good)
	stranger := atHome(t, h, "203.0.113.77")
	stranger.call(401, "PUT", "/api/push", good)
	code := admin.call(200, "POST", "/api/admin/players", m{"name": "Lan"})["code"].(string)
	lan := login(t, h, code)
	lan.call(409, "PUT", "/api/push", good)
	if x := lan.call(200, "GET", "/api/me", nil)["push"].(m); x["key"] != nil || x["url"] != "https://"+homeHost {
		t.Errorf("on the local network: %v", x)
	}
	// Off means that nothing leaves this PC.
	s.status = 201
	s.signUp(p[0], "noor", nil)
	a.outside.set.On = false
	a.pushNews()
	a.pushAll("news", nil, "pushNews", "now", time.Hour)
	s.wait(0)
}

func TestPushKeyStaysHere(t *testing.T) {
	a, s, admin, _, p := pushParty(t)
	s.signUp(p[0], "noor", nil)
	p[0].call(200, "GET", "/api/me", nil) // makes the key
	b, err := os.ReadFile(a.pushFile())
	if err != nil {
		t.Fatal(err)
	}
	var saved struct{ Key string }
	json.Unmarshal(b, &saved)
	for _, c := range []*client{p[0], admin} {
		for _, path := range []string{"/api/me", "/api/admin/state"} {
			if strings.Contains(body(c, path), saved.Key) {
				t.Errorf("%s shows the key", path)
			}
		}
	}
	name, err := a.backups.make()
	if err != nil {
		t.Fatal(err)
	}
	if w := admin.raw("GET", "/api/admin/backups/"+name, "", nil); w.Code != 200 || bytes.Contains(w.Body.Bytes(), []byte("push.json")) {
		t.Errorf("backup: %d", w.Code)
	}
	// The same key after a restart, and a new one when the file is broken.
	again := newPusher(context.Background(), a.pushFile())
	first, _ := a.push.publicKey()
	if k, _ := again.publicKey(); k != first || k == "" {
		t.Error("another key after a restart")
	}
	os.WriteFile(a.pushFile(), []byte("{"), 0o600)
	again = newPusher(context.Background(), a.pushFile())
	if k, err := again.publicKey(); err != nil || k == first || k == "" {
		t.Error("a broken file", err)
	}
}

func TestOnlyTheAppPageMayUseTheMicrophone(t *testing.T) {
	_, h, _, _, _ := openParty(t)
	home, lan := atHome(t, h, "203.0.113.5"), at(t, h, lanAddr, lanHost)
	policy := func(c *client, path string) bool {
		return strings.Contains(c.raw("GET", path, "", nil).Header().Get("Permissions-Policy"), "microphone=(self)")
	}
	if !policy(home, "/") || policy(home, "/beheer") || policy(home, "/scherm") || policy(lan, "/") {
		t.Error("the microphone is open where it should not be, or closed on the page of players")
	}
	for path, typ := range map[string]string{"/sw.js": "text/javascript; charset=utf-8", "/app.webmanifest": "application/manifest+json", "/static/icon-192.png": "image/png"} {
		if w := home.raw("GET", path, "", nil); w.Code != 200 || w.Header().Get("Content-Type") != typ {
			t.Errorf("%s: %d %s", path, w.Code, w.Header().Get("Content-Type"))
		}
	}
}
