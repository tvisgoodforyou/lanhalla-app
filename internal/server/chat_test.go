package server

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/jpeg"
	"net/netip"
	"strings"
	"testing"
)

func newChat(c *client, path string, body m) string {
	c.t.Helper()
	return fmt.Sprintf("/api/chats/%v", c.call(200, "POST", "/api/chats/"+path, body)["id"])
}

func send(c *client, want int, chat, text string) {
	c.t.Helper()
	c.call(want, "POST", chat+"/messages", m{"text": text})
}

func body(c *client, path string) string { return c.raw("GET", path, "", nil).Body.String() }

// lastMessage returns the newest message of a chat as this player sees it.
func lastMessage(c *client, chat string) m {
	c.t.Helper()
	ms := c.call(200, "GET", chat, nil)["messages"].([]any)
	if len(ms) == 0 {
		c.t.Fatal("no messages")
	}
	return ms[len(ms)-1].(m)
}

func upload(c *client, data []byte) *client {
	c.t.Helper()
	if w := c.raw("POST", "/api/files", "image/png", data); w.Code != 200 {
		c.t.Fatalf("upload gave %d %s", w.Code, w.Body)
	}
	return c
}

func testGif(frames int) []byte {
	g := &gif.GIF{}
	for i := range frames {
		f := image.NewPaletted(image.Rect(0, 0, 40, 30), palette.Plan9)
		f.SetColorIndex(i, 3, 9)
		g.Image, g.Delay = append(g.Image, f), append(g.Delay, 10)
	}
	var b bytes.Buffer
	gif.EncodeAll(&b, g)
	return b.Bytes()
}

func TestChatIsPrivate(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor, tank, pixel := login(t, h, codes[0]), login(t, h, codes[1]), login(t, h, codes[2])
	c := newChat(noor, "direct", m{"player": ids[1]})
	if c != newChat(tank, "direct", m{"player": ids[0]}) {
		t.Fatal("two people got two chats")
	}
	if strings.Contains(body(tank, "/api/chats"), `"direct"`) {
		t.Error("an empty chat shows up")
	}
	send(noor, 200, c, "geheim\nplan 🏴󠁧󠁢󠁥󠁮󠁧󠁿")
	upload(noor, testGif(2))
	noor.call(200, "POST", c+"/messages", m{"file": 1})
	if s := lastMessage(tank, c); s["file"].(m)["gif"] != true {
		t.Error("the gif did not arrive")
	}

	anyone := at(t, h, lanAddr, lanHost)
	for _, r := range [][2]string{{"GET", c}, {"POST", c + "/messages"}, {"POST", c + "/read"}, {"PUT", c + "/name"}, {"POST", c + "/members"},
		{"DELETE", c + "/members/3"}, {"DELETE", c + "/members/1"}, {"PUT", "/api/messages/1"}, {"DELETE", "/api/messages/1"},
		{"PUT", "/api/messages/1/reaction"}, {"POST", "/api/messages/1/report"}, {"GET", "/api/files/1"}} {
		in := m{}
		switch r[1] {
		case c + "/messages", "/api/messages/1":
			in = m{"text": "x"}
		case c + "/name":
			in = m{"name": "x"}
		case c + "/members":
			in = m{"players": ids[2:3]}
		case "/api/messages/1/reaction":
			in = m{"emoji": "👍"}
		}
		if r[1] == c+"/read" { // says nothing, and does nothing
			pixel.call(200, r[0], r[1], m{"id": 1})
		} else {
			pixel.call(404, r[0], r[1], in)
		}
		anyone.call(401, r[0], r[1], in)
		if w := admin.raw(r[0], r[1], "application/json", nil); w.Code != 401 {
			t.Errorf("the organiser got %d on %s", w.Code, r[1])
		}
	}
	for _, p := range []string{"/api/chats", "/api/gifs", "/api/me"} {
		if s := body(pixel, p); strings.Contains(s, "geheim") || strings.Contains(s, `"width"`) {
			t.Errorf("%s shows a private chat", p)
		}
	}
	for _, p := range []string{"/api/admin/state", "/api/admin/reports"} {
		if strings.Contains(body(admin, p), "geheim") {
			t.Errorf("%s shows a private chat", p)
		}
	}
	// A quote or a picture cannot be used to carry something out of a chat.
	other := newChat(pixel, "direct", m{"player": ids[0]})
	pixel.call(404, "POST", other+"/messages", m{"text": "x", "reply": 1})
	pixel.call(404, "POST", other+"/messages", m{"text": "x", "file": 1})
	noor.call(404, "POST", other+"/messages", m{"text": "x", "reply": 1})
	noor.call(200, "POST", other+"/messages", m{"file": 1}) // sharing your own is fine
	pixel.call(200, "GET", "/api/files/1", nil)
}

func TestChatMessages(t *testing.T) {
	h, _, ids, codes := party(t)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	c := newChat(noor, "direct", m{"player": ids[1]})
	send(noor, 400, c, " \n ")
	send(noor, 400, c, strings.Repeat("é", maxChatText+1))
	send(noor, 200, c, "hallo\u202e")
	if s := lastMessage(tank, c)["text"]; s != "hallo" {
		t.Errorf("got %q", s)
	}
	unread := func(p *client) float64 {
		return p.call(200, "GET", c, nil)["chat"].(m)["unread"].(float64)
	}
	if unread(tank) != 1 || unread(noor) != 0 {
		t.Error("wrong unread count")
	}
	tank.call(200, "POST", c+"/read", m{"id": 1})
	if unread(tank) != 0 {
		t.Error("still unread")
	}

	tank.call(200, "POST", c+"/messages", m{"text": "hoi", "reply": 1})
	if q := lastMessage(noor, c)["reply"].(m); q["text"] != "hallo" {
		t.Errorf("quote is %v", q)
	}
	noor.call(400, "PUT", "/api/messages/2/reaction", m{"emoji": "<b>"})
	noor.call(200, "PUT", "/api/messages/2/reaction", m{"emoji": "👍🏽"})
	noor.call(200, "PUT", "/api/messages/2/reaction", m{"emoji": "❤️"})
	if r := lastMessage(tank, c)["reactions"].([]any); len(r) != 1 || r[0].(m)["emoji"] != "❤️" {
		t.Errorf("reactions are %v", r)
	}
	noor.call(200, "PUT", "/api/messages/2/reaction", m{"emoji": ""})

	noor.call(403, "PUT", "/api/messages/2", m{"text": "x"})
	noor.call(403, "DELETE", "/api/messages/2", nil)
	noor.call(200, "PUT", "/api/messages/1", m{"text": "dag"})
	noor.call(200, "DELETE", "/api/messages/1", nil)
	if s := body(tank, c); strings.Contains(s, "dag") || strings.Contains(s, "hallo") {
		t.Error("a deleted message is still there")
	}
	noor.call(409, "PUT", "/api/messages/1", m{"text": "x"})

	for range 80 {
		noor.raw("POST", c+"/messages", "application/json", []byte(`{"text":"spam"}`))
	}
	noor.call(429, "POST", c+"/messages", m{"text": "spam"})
	send(tank, 200, c, "stop") // only the one who floods has to wait
}

func TestChatPages(t *testing.T) {
	a, h := newApp(t)
	for _, n := range []string{"Noor", "Tank"} {
		a.store.db.Exec("INSERT INTO players (name, code_hash, created) VALUES (?, ?, ?)", n, hashSecret(strings.Repeat(n[:1], 12)), now())
	}
	noor := login(t, h, "NNNN-NNNN-NNNN")
	c := newChat(noor, "direct", m{"player": 2})
	for i := range 120 {
		a.store.db.Exec("INSERT INTO messages (chat_id, player_id, kind, text, created) VALUES (1, 1, 'message', ?, ?)", i, now())
	}
	got := func(q string) (int, float64, bool) {
		r := noor.call(200, "GET", c+q, nil)
		ms := r["messages"].([]any)
		return len(ms), ms[0].(m)["id"].(float64), r["more"].(bool)
	}
	for q, want := range map[string]string{"": "50 71 true", "?before=71": "50 21 true", "?before=21": "20 1 false", "?from=21": "100 21 true", "?from=1": "120 1 false"} {
		if n, first, more := got(q); fmt.Sprint(n, first, more) != want {
			t.Errorf("%q gave %v %v %v, want %s", q, n, first, more, want)
		}
	}
}

func TestChatGroups(t *testing.T) {
	h, _, ids, codes := party(t)
	noor, tank, pixel := login(t, h, codes[0]), login(t, h, codes[1]), login(t, h, codes[2])
	noor.call(400, "POST", "/api/chats/group", m{"name": "Leeg", "players": []int{}})
	c := newChat(noor, "group", m{"name": "Pizza", "players": ids[1:2]})
	send(noor, 200, c, "eerste geheim")
	tank.call(403, "PUT", c+"/name", m{"name": "Friet"})
	tank.call(403, "POST", c+"/members", m{"players": ids[2:3]})
	tank.call(403, "DELETE", fmt.Sprintf("%s/members/%d", c, ids[0]), nil)
	pixel.call(404, "GET", c, nil)
	noor.call(200, "POST", c+"/members", m{"players": ids[2:3]})
	if s := body(pixel, c); strings.Contains(s, "geheim") || !strings.Contains(s, `"added"`) {
		t.Error("a new member can read what was said before")
	}
	tank.call(200, "POST", c+"/messages", m{"text": "ja", "reply": 2})
	if lastMessage(tank, c)["reply"] == nil || lastMessage(pixel, c)["reply"] != nil {
		t.Error("a quote shows an older message to a new member")
	}
	pixel.call(404, "PUT", "/api/messages/2/reaction", m{"emoji": "👍"})

	noor.call(200, "DELETE", fmt.Sprintf("%s/members/%d", c, ids[2]), nil)
	pixel.call(404, "GET", c, nil)
	send(pixel, 404, c, "nog hier")
	noor.call(200, "DELETE", fmt.Sprintf("%s/members/%d", c, ids[0]), nil)
	noor.call(404, "GET", c, nil)
	tank.call(200, "PUT", c+"/name", m{"name": "Friet"}) // the next one is in charge
	tank.call(200, "DELETE", fmt.Sprintf("%s/members/%d", c, ids[1]), nil)
	tank.call(404, "GET", c, nil)
}

func TestBlocking(t *testing.T) {
	h, _, ids, codes := party(t)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	c := newChat(noor, "direct", m{"player": ids[1]})
	g := newChat(noor, "group", m{"name": "Groep", "players": ids[1:3]})
	upload(tank, testGif(1))
	tank.call(200, "POST", g+"/messages", m{"text": "vervelend", "file": 1})
	noor.call(200, "GET", "/api/files/1", nil)
	noor.call(200, "PUT", fmt.Sprintf("/api/blocks/%d", ids[1]), m{"on": true})
	send(tank, 403, c, "hoi")
	send(noor, 403, c, "hoi")
	tank.call(409, "POST", "/api/chats/group", m{"name": "Toch", "players": ids[:1]})
	noor.call(404, "GET", "/api/files/1", nil)
	if s := body(noor, g) + body(noor, "/api/chats"); strings.Contains(s, "vervelend") {
		t.Error("a blocked player is still visible in a group")
	}
	if strings.Contains(body(tank, "/api/chats"), `"blocked":[1`) {
		t.Error("the blocked player is told")
	}
	noor.call(200, "PUT", fmt.Sprintf("/api/blocks/%d", ids[1]), m{"on": false})
	send(tank, 200, c, "sorry")
}

func TestReports(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	c := newChat(noor, "direct", m{"player": ids[1]})
	send(tank, 200, c, "iets privé")
	upload(tank, testGif(1))
	tank.call(200, "POST", c+"/messages", m{"text": "iets lelijks", "file": 1})
	tank.call(400, "POST", "/api/messages/2/report", m{})
	noor.call(200, "POST", "/api/messages/2/report", m{})
	noor.call(200, "POST", "/api/messages/2/report", m{})
	tank.call(200, "DELETE", "/api/messages/2", nil) // too late to hide it
	rs := admin.call(200, "GET", "/api/admin/reports", nil)["reports"].([]any)
	if len(rs) != 1 || rs[0].(m)["text"] != "iets lelijks" || rs[0].(m)["reporter"] != "Noor" || rs[0].(m)["gone"] != true {
		t.Fatalf("reports are %v", rs)
	}
	if strings.Contains(body(admin, "/api/admin/reports"), "privé") {
		t.Error("the organiser sees more than the reported message")
	}
	if w := admin.raw("GET", "/api/admin/reports/1/file", "", nil); w.Code != 200 {
		t.Errorf("the reported picture gave %d", w.Code)
	}
	for _, x := range []*client{noor, tank} {
		x.call(403, "GET", "/api/admin/reports", nil)
		x.call(403, "GET", "/api/admin/reports/1/file", nil)
	}
	noor.call(200, "POST", "/api/messages/1/report", m{})
	newest := admin.call(200, "GET", "/api/admin/reports", nil)["reports"].([]any)[0].(m)["id"]
	admin.call(200, "DELETE", fmt.Sprintf("/api/admin/reports/%v/message", newest), nil)
	if strings.Contains(body(noor, c), "privé") {
		t.Error("the message is still there")
	}
	admin.call(200, "DELETE", "/api/admin/reports/1", nil)
	admin.call(404, "GET", "/api/admin/reports/1/file", nil)
}

func TestDeletingAccountErasesChat(t *testing.T) {
	a, h := newApp(t)
	for _, n := range []string{"Noor", "Tank", "Pixel"} {
		a.store.db.Exec("INSERT INTO players (name, code_hash, created) VALUES (?, ?, ?)", n, hashSecret(strings.Repeat(n[:1], 12)), now())
	}
	noor, tank := login(t, h, "NNNN-NNNN-NNNN"), login(t, h, "TTTT-TTTT-TTTT")
	c := newChat(noor, "direct", m{"player": 2})
	g := newChat(tank, "group", m{"name": "Groep", "players": []int{1, 3}})
	upload(tank, testGif(1))
	upload(tank, testGif(2))
	for _, x := range []string{c, g} {
		tank.call(200, "POST", x+"/messages", m{"text": "van tank", "file": 1})
	}
	tank.call(200, "POST", g+"/messages", m{"file": 2})
	noor.call(200, "POST", g+"/messages", m{"text": "van noor", "file": 2, "reply": lastMessage(noor, g)["id"]})
	noor.call(200, "POST", "/api/messages/2/report", m{})
	tank.call(200, "DELETE", "/api/me", nil)

	noor.call(404, "GET", c, nil)
	if s := body(noor, g); strings.Contains(s, "van tank") || strings.Contains(s, "Tank") || !strings.Contains(s, "van noor") {
		t.Errorf("wrong messages left: %s", s)
	}
	noor.call(200, "PUT", g+"/name", m{"name": "Van ons"}) // the group has a new owner
	noor.call(404, "GET", "/api/files/1", nil)
	noor.call(200, "GET", "/api/files/2", nil)
	var n int
	a.store.db.QueryRow("SELECT COUNT(*) FROM files WHERE player_id = 2").Scan(&n)
	if n != 0 {
		t.Error("a file still points to the player")
	}
	var problem string
	if a.store.db.QueryRow("PRAGMA foreign_key_check").Scan(&problem); problem != "" {
		t.Error("broken references in", problem)
	}
}

func TestChatFiles(t *testing.T) {
	h, _, _, codes := party(t)
	noor := login(t, h, codes[0])
	img := image.NewRGBA(image.Rect(0, 0, 3000, 1500))
	img.Set(5, 5, color.White)
	var j bytes.Buffer
	jpeg.Encode(&j, img, nil)
	secret := []byte("GPS-51.05,3.72")
	photo := append([]byte{0xff, 0xd8, 0xff, 0xfe, 0, byte(len(secret) + 2)}, secret...)
	photo = append(photo, j.Bytes()[2:]...)
	g := testGif(3)
	noted := append(append(append([]byte{}, g[:len(g)-1]...), 0x21, 0xfe, byte(len(secret))), secret...)
	noted = append(append(noted, 0, 0x3b), secret...) // a note, and something after the end
	for i, data := range [][]byte{photo, noted} {
		upload(noor, data)
		w := noor.raw("GET", fmt.Sprintf("/api/files/%d", i+1), "", nil)
		if w.Code != 200 || bytes.Contains(w.Body.Bytes(), secret) || w.Header().Get("Content-Type") != []string{"image/jpeg", "image/gif"}[i] {
			t.Errorf("file %d: %d %v", i, w.Code, w.Header())
		}
		if i == 0 {
			if cfg, _ := jpeg.DecodeConfig(w.Body); cfg.Width != 1600 || cfg.Height != 800 {
				t.Errorf("photo is %v", cfg)
			}
		} else if all, err := gif.DecodeAll(w.Body); err != nil || len(all.Image) != 3 {
			t.Errorf("gif is broken: %v", err)
		}
	}

	// Many large frames that hold almost nothing.
	bomb := append([]byte("GIF89a"), 0xb0, 4, 0xb0, 4, 0x80, 0, 0, 0, 0, 0, 255, 255, 255)
	for range 100 {
		bomb = append(bomb, 0x2c, 0, 0, 0, 0, 0xb0, 4, 0xb0, 4, 0, 2, 1, 0x44, 0)
	}
	bomb = append(bomb, 0x3b)
	if gifFits(bomb) || !gifFits(g) {
		t.Error("the size of a gif is counted wrong")
	}
	for name, b := range map[string][]byte{"bomb": bomb, "cut off": g[:len(g)/2], "svg": []byte("<svg onload=alert(1)>"), "html": []byte("GIF89a<script>"), "empty": nil, "big": make([]byte, maxChatFile+1)} {
		if w := noor.raw("POST", "/api/files", "image/gif", b); w.Code != 400 {
			t.Errorf("%s gave %d", name, w.Code)
		}
	}
}

func TestChatNewsOnlyForMembers(t *testing.T) {
	a, h := newApp(t)
	for _, n := range []string{"Noor", "Tank", "Pixel"} {
		a.store.db.Exec("INSERT INTO players (name, code_hash, created) VALUES (?, ?, ?)", n, hashSecret(strings.Repeat(n[:1], 12)), now())
	}
	noor := login(t, h, "NNNN-NNNN-NNNN")
	c := newChat(noor, "direct", m{"player": 2})
	ls := map[int64]*listener{}
	for id := range int64(4) {
		ls[id] = a.hub.join(netip.Addr{}, id, false)
	}
	send(noor, 200, c, "hoi")
	for id, l := range ls {
		if got, want := len(l.chat) == 1, id == 1 || id == 2; got != want || len(l.changed) != 0 {
			t.Errorf("player %d: news %v, want %v", id, got, want)
		}
	}
}

func TestIsEmoji(t *testing.T) {
	for s, want := range map[string]bool{"👍": true, "❤️": true, "👨‍👩‍👧": true, "🏴󠁧󠁢󠁥󠁮󠁧󠁿": true, "": false, "a": false, "漢": false, "👍 ": false, "\u202e": false, strings.Repeat("👍", 13): false} {
		if isEmoji(s) != want {
			t.Errorf("%q", s)
		}
	}
}
