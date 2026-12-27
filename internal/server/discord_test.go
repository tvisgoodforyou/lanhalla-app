package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	hookKey  = "GEHEIMsleutel_van-de-webhook-1234567890"
	hookLink = "https://discord.com/api/webhooks/123456789012345678/" + hookKey
)

type discordPost struct {
	path string
	body struct {
		Content  string `json:"content"`
		Flags    int    `json:"flags"`
		Mentions struct {
			Parse []string `json:"parse"`
		} `json:"allowed_mentions"`
	}
}

// discordParty has a fake Discord that answers with the given statuses, then 200.
func discordParty(t *testing.T, statuses ...int) (a *App, admin *client, ids []int, codes []string, got chan discordPost, logs *bytes.Buffer) {
	got = make(chan discordPost, 50)
	left := make(chan int, 50)
	for _, s := range statuses {
		left <- s
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := discordPost{path: r.URL.Path}
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &p.body)
		got <- p
		select {
		case s := <-left:
			w.Header().Set("Retry-After", "0.01")
			w.Header().Set("Location", "/elders")
			w.WriteHeader(s)
		default:
			w.Write([]byte("{}"))
		}
	}))
	api, waits := discordAPI, discordWaits
	discordAPI, discordWaits = srv.URL+"/", []time.Duration{time.Millisecond, time.Millisecond}
	logs = &bytes.Buffer{}
	out := log.Writer()
	log.SetOutput(logs)
	a, h := newApp(t)
	t.Cleanup(func() { a.Shutdown(); srv.Close(); discordAPI, discordWaits = api, waits; log.SetOutput(out) })
	admin, ids, codes = setUp(t, h)
	if err := a.moments.check(); err != nil { // the party is known from here on
		t.Fatal(err)
	}
	return
}

func nextPost(t *testing.T, got chan discordPost) string {
	t.Helper()
	select {
	case p := <-got:
		if p.path != "/123456789012345678/"+hookKey {
			t.Errorf("posted to %q", p.path)
		}
		if p.body.Mentions.Parse == nil || len(p.body.Mentions.Parse) != 0 || p.body.Flags != 4 {
			t.Errorf("mentions or previews are possible: %+v", p.body)
		}
		return p.body.Content
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was posted")
		return ""
	}
}

func noPost(t *testing.T, got chan discordPost) {
	t.Helper()
	select {
	case p := <-got:
		t.Fatalf("posted %q", p.body.Content)
	case <-time.After(150 * time.Millisecond):
	}
}

func hook(results, champions, announcements bool) m {
	return m{"url": hookLink, "results": results, "champions": champions, "announcements": announcements}
}

func (c *client) play(a, b int, scoreA, scoreB int) int {
	c.t.Helper()
	before := len(c.call(200, "GET", "/api/admin/state", nil)["matches"].([]any))
	c.call(200, "POST", "/api/admin/matches", m{"gameId": 1, "bestOf": 3, "startsAt": "2027-02-20T20:00", "a": []int{a}, "b": []int{b}})
	all := c.call(200, "GET", "/api/admin/state", nil)["matches"].([]any)
	if len(all) != before+1 {
		c.t.Fatal("no match was made")
	}
	id := 0
	for _, x := range all {
		id = max(id, int(x.(map[string]any)["id"].(float64)))
	}
	c.finish(id, scoreA, scoreB)
	return id
}

func (c *client) finish(id, scoreA, scoreB int) {
	c.t.Helper()
	url := "/api/admin/matches/" + strconv.Itoa(id)
	c.raw("POST", url+"/start", "application/json", []byte("{}"))
	c.call(200, "PUT", url+"/score", m{"a": scoreA, "b": scoreB})
	c.call(200, "POST", url+"/confirm", m{})
}

func TestDiscordIsOffAndSecret(t *testing.T) {
	a, admin, ids, _, got, logs := discordParty(t)
	admin.play(ids[0], ids[1], 2, 0)
	admin.call(200, "PUT", "/api/admin/announcement", m{"text": "Pizza"})
	admin.call(404, "POST", "/api/admin/discord/test", m{})
	noPost(t, got)

	for _, link := range []string{"", "x", "http://discord.com/api/webhooks/123456789012345678/" + hookKey,
		"https://discord.com.evil.example/api/webhooks/123456789012345678/" + hookKey, "https://evil.example/https://discord.com/api/webhooks/123456789012345678/" + hookKey,
		"https://discord.com@evil.example/api/webhooks/123456789012345678/" + hookKey, "https://discord.com/api/webhooks/123456789012345678/../../users",
		hookLink + "?x=1", hookLink + "/github"} {
		in := hook(true, true, true)
		in["url"] = link
		admin.call(400, "PUT", "/api/admin/discord", in)
	}
	admin.call(200, "PUT", "/api/admin/discord", hook(true, true, true))
	noPost(t, got) // nothing old

	// The link is in one file, and nowhere else.
	for _, path := range []string{"/api/admin/state", "/api/admin/status", "/api/public", "/api/admin/backups"} {
		if strings.Contains(admin.raw("GET", path, "", nil).Body.String(), "GEHEIM") {
			t.Errorf("%s shows the link", path)
		}
	}
	name := admin.call(200, "POST", "/api/admin/backups", m{})["name"].(string)
	if _, err := a.backups.unpack(filepath.Join(a.backups.own(), name), filepath.Join(t.TempDir(), "uit")); err != nil {
		t.Fatal(err)
	}
	filepath.Walk(a.store.dir, func(path string, info os.FileInfo, _ error) error {
		if info.Mode().IsRegular() && filepath.Base(path) != "discord.json" {
			if b, _ := os.ReadFile(path); bytes.Contains(b, []byte("GEHEIM")) || strings.Contains(path, "discord") {
				t.Errorf("%s has the link", path)
			}
		}
		return nil
	})
	z, _ := os.ReadFile(filepath.Join(a.backups.own(), name))
	if bytes.Contains(z, []byte("discord.json")) {
		t.Error("the backup has the file")
	}
	if strings.Contains(logs.String(), "GEHEIM") {
		t.Error("the log has the link")
	}

	// A new start still knows it; turning it off erases it.
	if loadDiscord(a.discordFile(), a.static).now() != a.discord.now() || a.discord.now().Key != hookKey {
		t.Error("the settings were not kept")
	}
	admin.call(200, "DELETE", "/api/admin/discord", nil)
	if _, err := os.Stat(a.discordFile()); !os.IsNotExist(err) {
		t.Error("the link is still there")
	}
	admin.play(ids[0], ids[1], 2, 0)
	noPost(t, got)
}

func TestDiscordOnlyForTheOwner(t *testing.T) {
	a, admin, _, codes, got, _ := discordParty(t)
	admin.call(200, "PUT", "/api/admin/discord", hook(true, true, true))
	co := at(t, admin.h, pcAddr, pcHost)
	co.call(200, "POST", "/api/admin/code", m{"code": admin.call(200, "POST", "/api/admin/admins", m{"name": "Hulp"})["code"]})
	state := co.call(200, "GET", "/api/admin/state", nil)
	if state["discord"] != nil || state["discordAnnouncements"] != true {
		t.Error("another admin sees too much, or not that announcements go out")
	}
	player := at(t, admin.h, lanAddr, lanHost)
	player.call(200, "POST", "/api/login", m{"code": codes[0]})
	for c, want := range map[*client]int{co: 403, player: 403, at(t, admin.h, pcAddr, pcHost): 401} {
		c.call(want, "PUT", "/api/admin/discord", hook(false, false, false))
		c.call(want, "DELETE", "/api/admin/discord", nil)
		c.call(want, "POST", "/api/admin/discord/test", m{})
	}
	if s := a.discord.now(); !s.Results || s.Key != hookKey {
		t.Error("someone else changed it")
	}
	noPost(t, got)
}

func TestDiscordMessages(t *testing.T) {
	_, admin, ids, codes, got, _ := discordParty(t)
	admin.call(200, "PUT", "/api/admin/org", m{"name": "Club @everyone", "lang": "en", "brand": "#112233", "accent": "#ffd23f", "plate": "none"})
	admin.call(200, "PUT", "/api/admin/discord", hook(true, true, true))
	admin.call(200, "POST", "/api/admin/discord/test", m{})
	if s := nextPost(t, got); s != `👋 Lanhalla is connected to this channel. Greetings from **Club \@everyone**!` {
		t.Errorf("got %q", s)
	}
	evil := int(admin.call(200, "POST", "/api/admin/players", m{"name": "@everyone <@1> **x**"})["id"].(float64))
	id := admin.play(evil, ids[1], 1, 2)
	s := nextPost(t, got)
	if !strings.HasPrefix(s, "🎮 **Rocket League**\n**") || !strings.HasSuffix(s, `** beats \@everyone \<\@1\> \*\*x\*\* 2–1`) {
		t.Errorf("got %q", s)
	}
	noPost(t, got)
	admin.call(200, "POST", "/api/admin/matches/"+strconv.Itoa(id)+"/reopen", m{})
	noPost(t, got)
	admin.finish(id, 2, 1)
	if s := nextPost(t, got); !strings.HasPrefix(s, "✏️ Corrected result\n🎮") || !strings.Contains(s, `x\*\*** beats `) {
		t.Errorf("got %q", s)
	}

	admin.call(200, "PUT", "/api/admin/announcement", m{"text": "Food! https://evil.example"})
	if s := nextPost(t, got); s != `📢 Food! https\:\/\/evil.example` {
		t.Errorf("got %q", s)
	}
	admin.call(200, "PUT", "/api/admin/announcement", m{"text": ""})
	admin.call(200, "PUT", "/api/admin/edition", m{"name": "Winter", "from": "2027-02-19", "to": "2027-02-21", "place": "GEHEIMstraat"})
	player := at(t, admin.h, lanAddr, lanHost)
	player.call(200, "POST", "/api/login", m{"code": codes[0]})
	noPost(t, got)

	// The final comes before the winner of the tournament.
	admin.call(200, "POST", "/api/admin/tournaments", m{"name": "Cup", "gameId": 1, "teams": [][]int{{ids[0]}, {ids[1]}}, "groups": 0, "advance": 0,
		"bestOfGroup": 1, "bestOf": 1, "third": false, "startsAt": "2027-02-20T20:00", "minutes": 30})
	admin.finish(id+1, 1, 0)
	if s := nextPost(t, got); !strings.HasPrefix(s, "🎮 **Rocket League** · Cup, Final\n") {
		t.Errorf("got %q", s)
	}
	if s := nextPost(t, got); !strings.HasPrefix(s, "🏆 **Cup**\n**") || !strings.HasSuffix(s, "** wins the tournament!") {
		t.Errorf("got %q", s)
	}

	// Each kind can be off.
	admin.call(200, "PUT", "/api/admin/discord", m{"url": "", "results": false, "champions": false, "announcements": false})
	admin.play(ids[0], ids[1], 2, 0)
	admin.call(200, "PUT", "/api/admin/announcement", m{"text": "Slapen"})
	noPost(t, got)
}

func TestDiscordTrouble(t *testing.T) {
	a, admin, _, _, got, logs := discordParty(t, 500, 429, 200, 302, 404)
	admin.call(200, "PUT", "/api/admin/discord", hook(true, true, true))
	problem := func(want string) {
		t.Helper()
		for range 100 {
			if admin.call(200, "GET", "/api/admin/state", nil)["discord"].(map[string]any)["problem"] == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("the problem is not %q", want)
	}
	a.discord.add("een")
	for range 3 { // twice again, then it is there
		if s := nextPost(t, got); s != "een" {
			t.Fatalf("got %q", s)
		}
	}
	problem("")
	a.discord.add("twee") // a redirect is not followed
	nextPost(t, got)
	problem("discord_failed")
	noPost(t, got)
	a.discord.add("drie") // the webhook is gone: stop using it
	nextPost(t, got)
	problem("discord_gone")
	a.discord.add("vier")
	noPost(t, got)
	admin.call(200, "PUT", "/api/admin/discord", m{"url": strings.Replace(hookLink, "1234567890", "1234567891", 1), "results": true, "champions": true, "announcements": true})
	problem("")
	admin.call(200, "PUT", "/api/admin/discord", hook(true, true, true))

	// Without internet the app goes on, and the link stays out of the log.
	discordAPI = "http://127.0.0.1:1/"
	if e := admin.call(502, "POST", "/api/admin/discord/test", m{}); e["error"] != "discord_offline" {
		t.Errorf("got %v", e)
	}
	for range 3 * discordQueue {
		a.discord.add("vol")
	}
	a.sendDiscord(context.Background(), "x")
	if !strings.Contains(logs.String(), "refused") || strings.Contains(logs.String(), "GEHEIM") {
		t.Errorf("the log is wrong: %s", logs)
	}
}

func TestDiscordLongNames(t *testing.T) {
	a, _ := newApp(t)
	side := make([]player, 200)
	for i := range side {
		side[i] = player{Name: strings.Repeat("@", 24), Clan: "******"}
	}
	if s := a.discord.resultText("nl", &match{Game: strings.Repeat("*", 32), Winner: "a", A: side, B: side}); len([]rune(s)) > discordMaxText {
		t.Errorf("%d characters", len([]rune(s)))
	}
}
