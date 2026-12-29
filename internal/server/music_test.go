package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func newSong(title, artist, link string) m { return m{"title": title, "artist": artist, "link": link} }

func songsOf(c *client, path string) (out []m) {
	c.t.Helper()
	for _, x := range c.call(200, "GET", path, nil)["songs"].([]any) {
		out = append(out, x.(m))
	}
	return
}

func titles(list []m) string {
	var out []string
	for _, x := range list {
		out = append(out, x["title"].(string))
	}
	return strings.Join(out, " ")
}

func TestMusic(t *testing.T) {
	h, admin, _, codes := party(t)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	tv := at(t, h, lanAddr, lanHost)
	tv.header = http.Header{"Authorization": {"Bearer " + admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)}}
	path := func(c *client, title string) string {
		t.Helper()
		for _, x := range songsOf(admin, "/api/admin/music") {
			if x["title"] == title {
				base := "/api/music/"
				if c == admin {
					base = "/api/admin/music/"
				}
				return fmt.Sprint(base, x["id"])
			}
		}
		t.Fatalf("no song %q", title)
		return ""
	}

	for _, s := range []string{"Een", "Twee", "Drie"} {
		noor.call(200, "POST", "/api/music", newSong(s, "", ""))
	}
	if e := noor.call(409, "POST", "/api/music", newSong("Vier", "", ""))["error"]; e != "music_own" {
		t.Errorf("got %v", e)
	}
	// The same song again is a vote, also for someone who has enough songs.
	if r := noor.call(200, "POST", "/api/music", newSong(" een ", "", "")); r["already"] != true {
		t.Errorf("got %v", r)
	}
	if r := tank.call(200, "POST", "/api/music", newSong("DRIE", "", "")); r["already"] != true {
		t.Errorf("got %v", r)
	}
	list := songsOf(tank, "/api/music")
	if titles(list) != "Drie Een Twee" || list[0]["votes"] != 2.0 || list[0]["voted"] != true || list[1]["votes"] != 1.0 || list[1]["voted"] != false || list[0]["mine"] != false {
		t.Errorf("got %v", list)
	}
	// Voting twice counts once.
	for range 2 {
		tank.call(200, "PUT", path(tank, "Twee")+"/vote", m{"on": true})
	}
	tank.call(200, "PUT", path(tank, "Drie")+"/vote", m{"on": false})
	if list = songsOf(tank, "/api/music"); titles(list) != "Twee Een Drie" || list[0]["votes"] != 2.0 {
		t.Errorf("got %v", list)
	}

	// Only the one who asked, or the organiser, takes a song away. Only the
	// organiser says what plays.
	tank.call(403, "DELETE", path(tank, "Een"), nil)
	tank.call(404, "PUT", path(tank, "Een")+"/state", m{"state": "now"})
	tank.call(403, "PUT", path(admin, "Een")+"/state", m{"state": "now"})
	at(t, h, lanAddr, lanHost).call(401, "GET", "/api/music", nil)
	at(t, h, lanAddr, lanHost).call(401, "PUT", path(tank, "Een")+"/vote", m{"on": true})
	admin.call(400, "PUT", path(admin, "Een")+"/state", m{"state": "x"})

	if s := tv.call(200, "GET", "/api/screen", nil)["song"]; s != nil {
		t.Errorf("the screen shows a request that nobody looked at: %v", s)
	}
	admin.call(200, "PUT", path(admin, "Twee")+"/state", m{"state": "now"})
	admin.call(200, "PUT", path(admin, "Een")+"/state", m{"state": "now"})
	if s := tv.call(200, "GET", "/api/screen", nil)["song"].(m); s["title"] != "Een" {
		t.Errorf("got %v", s)
	}
	list = songsOf(noor, "/api/music")
	if titles(list) != "Een Drie Twee" || list[0]["state"] != "now" || list[2]["state"] != "done" {
		t.Errorf("got %v", list)
	}
	tank.call(409, "PUT", path(tank, "Een")+"/vote", m{"on": true})
	noor.call(409, "DELETE", path(noor, "Een"), nil)
	noor.call(200, "DELETE", path(noor, "Drie"), nil)
	admin.call(200, "PUT", path(admin, "Twee")+"/state", m{"state": "wait"})
	admin.call(200, "POST", "/api/admin/music", newSong("Van ons", "", ""))
	if list = songsOf(noor, "/api/music"); titles(list) != "Een Twee Van ons" || list[2]["by"] != nil || list[2]["mine"] != false {
		t.Errorf("got %v", list)
	}

	// Off means off, also on the big screen.
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"music"}})
	noor.call(403, "POST", "/api/music", newSong("Vijf", "", ""))
	if s := tv.call(200, "GET", "/api/screen", nil)["song"]; s != nil {
		t.Errorf("got %v", s)
	}
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{}})

	// Someone who leaves takes their songs and votes along.
	noor.call(200, "DELETE", "/api/me", nil)
	if list = songsOf(admin, "/api/admin/music"); titles(list) != "Van ons" {
		t.Errorf("got %v", list)
	}

	// A new edition starts with an empty list, and the old one is closed.
	old := path(admin, "Van ons")
	admin.call(200, "POST", "/api/admin/editions", next("Zomer", 1))
	if n := len(songsOf(admin, "/api/admin/music")); n != 0 {
		t.Errorf("%d songs came along", n)
	}
	admin.call(404, "DELETE", old, nil)
}

func TestSongLinks(t *testing.T) {
	for in, want := range map[string]string{
		"": "",
		"https://open.spotify.com/track/4PTG3Z6ehGkBFwjybzWkR8?si=follow": "https://open.spotify.com/track/4PTG3Z6ehGkBFwjybzWkR8",
		"http://www.youtube.com/watch?v=dQw4w9WgXcQ&list=x&pp=y":          "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"youtu.be/dQw4w9WgXcQ?si=x#t=1":                                   "https://youtu.be/dQw4w9WgXcQ",
		"https://music.apple.com/be/album/a/1?i=2&uo=4":                   "https://music.apple.com/be/album/a/1?i=2",
		"HTTPS://Open.Spotify.com/track/1":                                "https://open.spotify.com/track/1",
	} {
		if got, err := cleanSongLink(in); got != want || err != nil {
			t.Errorf("%q: got %q, %v", in, got, err)
		}
	}
	for _, in := range []string{
		"javascript:alert(1)", "javascript://open.spotify.com/%0aalert(1)", "data:text/html,x", "file:///c:/x", "spotify:track:1",
		"https://example.com/", "https://open.spotify.com.example.com/", "https://open.spotify.com@example.com/", "https://x@open.spotify.com/",
		"https://open.spotify.com:8080/", "https://example.com/open.spotify.com", "https://xyoutube.com/", "https://192.168.1.1/", "https://open.spotify.com\\@example.com/",
		"https://youtu.be/" + strings.Repeat("x", maxSongLength),
	} {
		if got, err := cleanSongLink(in); err == nil {
			t.Errorf("%q was accepted as %q", in, got)
		}
	}
}

// The link is for the organiser, who plays the music.
func TestSongLinkOnlyForOrganiser(t *testing.T) {
	h, admin, _, codes := party(t)
	noor := login(t, h, codes[0])
	noor.call(400, "POST", "/api/music", newSong("Een", "", "https://example.com/x"))
	noor.call(400, "POST", "/api/music", newSong("", "", "https://youtu.be/x"))
	noor.call(400, "POST", "/api/music", newSong("a\u202eb", "", ""))
	noor.call(200, "POST", "/api/music", newSong("Een", "", "https://youtu.be/x"))
	if x := songsOf(noor, "/api/music")[0]; x["link"] != nil {
		t.Errorf("got %v", x)
	}
	if x := songsOf(admin, "/api/admin/music")[0]; x["link"] != "https://youtu.be/x" {
		t.Errorf("got %v", x)
	}
	if r := noor.call(200, "POST", "/api/music", newSong("Andere titel", "", "http://youtu.be/x?si=1")); r["already"] != true {
		t.Errorf("got %v", r)
	}
}

func TestJam(t *testing.T) {
	for in, want := range map[string]string{
		"https://spotify.link/AbC123":                       "https://spotify.link/AbC123",
		"Kom erbij! http://Spotify.link/AbC?x=1 tot straks": "https://spotify.link/AbC?x=1",
		"open.spotify.com/socialsession/9xY?pi=a#x":         "https://open.spotify.com/socialsession/9xY?pi=a",
	} {
		if got, err := cleanJamLink(in); got != want || err != nil {
			t.Errorf("%q: got %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"x", "https://spotify.link/", "https://spotify.link.example.com/a", "https://spotify.link@example.com/a", "https://example.com/spotify.link",
		"javascript://spotify.link/%0aalert(1)", "https://open.spotify.com/track/1", "https://open.spotify.com/intl-nl/playlist/1", "https://spotify.link/" + strings.Repeat("x", maxSongLength)} {
		if got, err := cleanJamLink(in); err == nil {
			t.Errorf("%q was accepted as %q", in, got)
		}
	}

	h, admin, _, codes := party(t)
	noor := login(t, h, codes[0])
	tv := at(t, h, lanAddr, lanHost)
	tv.header = http.Header{"Authorization": {"Bearer " + admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)}}
	jam := func() (any, any) {
		return noor.call(200, "GET", "/api/music", nil)["jam"], tv.call(200, "GET", "/api/screen", nil)["jam"]
	}
	if a, b := jam(); a != "" || b != nil {
		t.Errorf("got %v and %v", a, b)
	}
	link := m{"link": "https://spotify.link/AbC123"}
	noor.call(403, "PUT", "/api/admin/music/jam", link)
	admin.call(400, "PUT", "/api/admin/music/jam", m{"link": "https://example.com/"})
	admin.call(200, "PUT", "/api/admin/music/jam", link)
	if a, b := jam(); a != "https://spotify.link/AbC123" || b.(m)["path"] == "" {
		t.Errorf("got %v and %v", a, b)
	}
	// The login page tells nobody.
	if s := fmt.Sprint(at(t, h, lanAddr, lanHost).call(200, "GET", "/api/public", nil)); strings.Contains(s, "AbC123") {
		t.Error("the login page shows the invitation")
	}
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"music"}})
	if b := tv.call(200, "GET", "/api/screen", nil)["jam"]; b != nil {
		t.Errorf("got %v", b)
	}
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{}})
	admin.call(200, "PUT", "/api/admin/music/jam", m{"link": ""})
	if a, b := jam(); a != "" || b != nil {
		t.Errorf("got %v and %v", a, b)
	}
}
