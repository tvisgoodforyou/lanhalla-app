package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestStatus(t *testing.T) {
	a, h := newApp(t)
	admin, ids, codes := setUp(t, h)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	key := fmt.Sprint(ids[0])
	of := func(c *client, url string) any {
		t.Helper()
		return c.call(200, "GET", url, nil)["statuses"].(m)[key]
	}
	set := func(kind, note string, minutes int) m { return m{"kind": kind, "note": note, "minutes": minutes} }

	if got := of(tank, "/api/me"); got != nil {
		t.Errorf("a status that nobody chose: %v", got)
	}
	noor.call(200, "PUT", "/api/me/status", set("sleeping", "  tot  straks ", 480))
	for _, x := range []struct {
		c   *client
		url string
	}{{noor, "/api/me"}, {tank, "/api/me"}, {tank, "/api/chats"}, {admin, "/api/admin/state"}} {
		s, _ := of(x.c, x.url).(m)
		if s["kind"] != "sleeping" || s["note"] != "tot straks" {
			t.Fatalf("%s: got %v", x.url, s)
		}
		until, err := time.Parse(time.RFC3339, s["until"].(string))
		if left := time.Until(until); err != nil || left < 479*time.Minute || left > 480*time.Minute {
			t.Errorf("%s: ends in %v, %v", x.url, left, err)
		}
	}

	// Not for the login page or the big screen.
	stranger := at(t, h, lanAddr, lanHost)
	stranger.call(401, "PUT", "/api/me/status", set("away", "", 0))
	token := admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)
	tv := at(t, h, lanAddr, lanHost)
	tv.header.Set("Authorization", "Bearer "+token)
	for _, x := range []struct {
		c   *client
		url string
	}{{stranger, "/api/public"}, {tv, "/api/screen"}} {
		if w := x.c.raw("GET", x.url, "", nil); w.Code != 200 || strings.Contains(w.Body.String(), "tot straks") || strings.Contains(w.Body.String(), "sleeping") {
			t.Errorf("%s gave %d, or shows a status", x.url, w.Code)
		}
	}

	for _, b := range []m{set("hacking", "", 0), set("away", "", 7), set("away", "", -30), set("away", strings.Repeat("x", maxStatusNote+1), 0),
		set("away", "a\u202eb", 0), {"kind": "away", "note": "", "minutes": 0, "id": ids[1]}} {
		noor.call(400, "PUT", "/api/me/status", b)
	}
	if s, _ := of(tank, "/api/me").(m); s["kind"] != "sleeping" {
		t.Errorf("a refused status changed it to %v", s)
	}

	// It ends by itself.
	if _, err := a.store.db.Exec("UPDATE players SET status_until = ? WHERE id = ?", stamp(time.Now().Add(-time.Second)), ids[0]); err != nil {
		t.Fatal(err)
	}
	if got := of(tank, "/api/me"); got != nil {
		t.Errorf("still there after the end: %v", got)
	}

	noor.call(200, "PUT", "/api/me/status", set("gaming", "", 0))
	if s, _ := of(tank, "/api/me").(m); s["kind"] != "gaming" || s["until"] != "" {
		t.Errorf("got %v", s)
	}
	noor.call(200, "PUT", "/api/me/status", set("", "left over", 30))
	if got := of(tank, "/api/me"); got != nil {
		t.Errorf("cleared, but it is %v", got)
	}

	// The organiser can clear it, and it goes with the player.
	left := func() (n int) {
		t.Helper()
		if err := a.store.db.QueryRow("SELECT COUNT(*) FROM players WHERE status <> '' OR status_note <> '' OR status_until <> ''").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return
	}
	noor.call(200, "PUT", "/api/me/status", set("away", "rude", 60))
	admin.call(200, "DELETE", "/api/admin/players/"+key+"/profile", nil)
	if left() != 0 {
		t.Error("the organiser cleared it, but something is left")
	}
	noor.call(200, "PUT", "/api/me/status", set("away", "note", 60))
	noor.call(200, "DELETE", "/api/me", nil)
	if left() != 0 {
		t.Error("something is left of a deleted player")
	}
}

// Open pages hear it when a status ends, also after a restart.
func TestStatusEndRefreshesPages(t *testing.T) {
	a, h := newApp(t)
	_, ids, _ := setUp(t, h)
	if _, err := a.store.db.Exec("UPDATE players SET status = 'away', status_until = ? WHERE id = ?", stamp(time.Now().Add(300*time.Millisecond)), ids[0]); err != nil {
		t.Fatal(err)
	}
	l := a.hub.join(remoteIP(&http.Request{RemoteAddr: lanAddr}), 0, false)
	if err := a.watchAllStatuses(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-l.changed:
	case <-time.After(5 * time.Second):
		t.Fatal("no refresh")
	}
	if all, err := a.store.statuses(); err != nil || len(all) != 0 {
		t.Errorf("got %v, %v", all, err)
	}
}
