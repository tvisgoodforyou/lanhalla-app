package server

import (
	"bytes"
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// fillParty makes a LAN party that has something in every table.
func fillParty(t *testing.T, s *Store, h http.Handler) (admin, noor *client, ids []int, codes []string) {
	t.Helper()
	admin, ids, codes = setUp(t, h)
	admin.call(200, "POST", "/api/admin/matches", m{"gameId": 1, "bestOf": 1, "startsAt": "2027-02-19T20:00", "a": ids[:1], "b": ids[1:2]})
	admin.call(200, "POST", "/api/admin/tournaments", tourInput(1, 0, 0, ids...))
	admin.call(200, "POST", "/api/admin/streams", m{"title": "GEHEIMstream", "link": "https://youtu.be/dQw4w9WgXcQ", "visibility": "link"})
	admin.call(200, "POST", "/api/admin/servers", m{"gameId": 1, "name": "GEHEIMserver", "address": "GEHEIMip", "password": "GEHEIMww", "note": ""})
	admin.call(200, "PUT", "/api/admin/announcement", m{"text": "GEHEIMpizza"})
	noor = login(t, h, codes[0])
	tank := login(t, h, codes[1])
	upload(tank, testGif(2))
	c := newChat(tank, "direct", m{"player": ids[0]})
	g := newChat(tank, "group", m{"name": "GEHEIMgroep", "players": ids[:1]})
	tank.call(200, "POST", c+"/messages", m{"text": "GEHEIMbericht", "file": 1})
	id := lastMessage(noor, c)["id"]
	noor.call(200, "POST", g+"/messages", m{"text": "GEHEIMantwoord"})
	noor.call(200, "PUT", fmt.Sprintf("/api/messages/%v/reaction", id), m{"emoji": "👍"})
	noor.call(200, "POST", fmt.Sprintf("/api/messages/%v/report", id), m{})
	noor.call(200, "PUT", fmt.Sprintf("/api/blocks/%d", ids[1]), m{"on": true})
	noor.call(200, "PUT", fmt.Sprintf("/api/buddies/%d", ids[2]), m{"on": true})
	noor.call(200, "PUT", "/api/me/clan", m{"clan": "GEHEIM"})
	noor.raw("PUT", "/api/me/photo", "image/jpeg", testFace("GEHEIM"))
	mate := at(t, h, pcAddr, pcHost)
	mate.call(200, "POST", "/api/admin/code", m{"code": admin.call(200, "POST", "/api/admin/admins", m{"name": "Mede"})["code"]})
	photo := addTo(tank, "photo", testPhoto(60, 40))
	noor.call(200, "POST", photo+"/comments", m{"text": "GEHEIMreactie"})
	noor.call(200, "PUT", photo+"/reaction", m{"emoji": "👍"})
	noor.call(200, "POST", photo+"/report", m{})
	tank.call(200, "POST", "/api/draws", m{"kind": "pick", "title": "GEHEIMwiel", "players": ids, "options": []string{}, "teams": 0})
	tank.call(200, "POST", "/api/food", m{"title": "GEHEIMfriet", "minutes": 30, "menu": []string{"GEHEIMsaus"}})
	tank.call(200, "PUT", "/api/food/1/line", m{"item": "GEHEIMsnack", "qty": 2})
	tank.call(200, "POST", "/api/costs", m{"title": "GEHEIMkost", "cents": 1000, "equal": true, "shares": []m{{"id": ids[0]}, {"id": ids[1]}}, "food": 1})
	tank.call(200, "POST", "/api/costs/paid", m{"edition": 1, "from": ids[0], "to": ids[1], "cents": 500})
	startBingo(admin, 3, "GEHEIMtaak")
	admin.call(200, "POST", "/api/admin/trials", newTrial(1, "GEHEIMparcours", false))
	noor.raw("POST", "/api/trials/1/time?ms=61000", "application/octet-stream", testPhoto(60, 40))
	admin.call(200, "POST", "/api/admin/trials/1/times", m{"player": ids[1], "ms": 60000})
	tank.call(200, "GET", "/api/bingo", nil)
	tank.call(200, "POST", "/api/eggs", m{"key": "logo"})
	login(t, h, codes[2]).call(200, "PUT", "/api/guesses/1", m{"side": "a"})
	tank.call(200, "POST", "/api/music", m{"title": "GEHEIMlied", "artist": "GEHEIMband", "link": ""})
	startQuiz(admin, "GEHEIMvraag")
	answerQuiz(tank, 200, 0)
	admin.call(200, "PUT", "/api/admin/music/jam", m{"link": "https://spotify.link/GEHEIMjam"})
	noor.call(200, "POST", "/api/shame", m{"about": ids[1], "text": "GEHEIMblunder"})
	tank.call(200, "PUT", "/api/shame/1/laugh", m{"on": true})
	tank.call(200, "PUT", "/api/shame/off", m{"on": true})
	for _, a := range []m{{"preset": "mvp", "title": ""}, {"preset": "", "title": "GEHEIMaward"}} {
		admin.call(200, "POST", "/api/admin/awards", a)
	}
	admin.call(200, "PUT", "/api/admin/awards/state", m{"state": "voting"})
	noor.call(200, "PUT", "/api/awards/1/vote", m{"player": ids[1]})
	if _, err := s.db.Exec("INSERT INTO award_winners (award_id, player_id) VALUES (2, ?)", ids[0]); err != nil { // votes and winners are never there together
		t.Fatal(err)
	}
	admin.call(200, "POST", "/api/admin/nextgame", m{"games": []int{1, 2}})
	noor.call(200, "PUT", "/api/nextgame/1/vote", m{"option": 1})
	tank.call(200, "PUT", "/api/recap/off", m{"on": true})
	admin.call(200, "PUT", "/api/admin/recap", m{"edition": 1, "what": "name", "id": ids[0], "on": true})
	for _, q := range []string{"INSERT INTO recap_photos SELECT id FROM album_items", "INSERT INTO recap_blunders SELECT id FROM shame_posts"} { // both were taken back above
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	admin.call(200, "PUT", "/api/admin/recap", m{"edition": 1, "what": "open", "on": true})
	if _, err := s.db.Exec("INSERT INTO signup_settings (edition_id, until, link_key) VALUES (1, '2027-02-19', 'GEHEIMlink')"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO signups (edition_id, name, name_key, note, via, created) VALUES (1, 'GEHEIMnaam', 'geheimnaam', 'GEHEIMallergie', 'link', '')"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO sso_links (provider, subject, player_id, admin_id) VALUES ('google','GEHEIMaccount',?,NULL), ('google','x',NULL,1)", ids[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO push_devices (session, endpoint, key, auth, lang, direct, groups, matches, news)
		SELECT token_hash, 'GEHEIMadres', x'01', x'01', 'nl', 1, 1, 1, 1 FROM sessions WHERE player_id = ? LIMIT 1`, ids[0]); err != nil {
		t.Fatal(err)
	}
	return
}

func TestDeletePartyErasesEverything(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := New(s, 8420, "test").Handler()
	admin, noor, _, codes := fillParty(t, s, h)
	token := admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)

	// Every table must hold something first, or this test proves nothing.
	count := func(table string) (n int) {
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM "` + table + `"`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return
	}
	var tables []string
	if err := s.tx(func(tx *sql.Tx) (err error) { tables, err = tableNames(tx); return }); err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		if count(table) == 0 {
			t.Errorf("nothing in %s to delete", table)
		}
	}

	// Not without the right name, not by a player, not from another device.
	for _, name := range []string{"", "Win", "Club"} {
		if got := admin.call(400, "DELETE", "/api/admin/party", m{"name": name})["error"]; got != "wrong_name" {
			t.Errorf("%q: got %v", name, got)
		}
	}
	noor.call(403, "DELETE", "/api/admin/party", m{"name": "Winter"})
	at(t, h, pcAddr, pcHost).call(401, "DELETE", "/api/admin/party", m{"name": "Winter"})
	if count("players") != 4 {
		t.Fatal("a refused request deleted something")
	}

	admin.call(200, "DELETE", "/api/admin/party", m{"name": " winter "})
	for _, table := range tables {
		want := 0
		switch table {
		case "org", "sessions", "admins", "admin_sessions", "sso_links": // the organisation, the organiser and the other admin
			want = 1
		}
		if n := count(table); n != want {
			t.Errorf("%s: %d rows left, want %d", table, n, want)
		}
	}
	for _, f := range []string{path, path + "-wal"} {
		data, err := os.ReadFile(f)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		for _, secret := range []string{"GEHEIM", "Noor", "Garage", "GIF89a", "dQw4w9WgXcQ"} {
			if bytes.Contains(data, []byte(secret)) {
				t.Errorf("%s still contains %q", filepath.Base(f), secret)
			}
		}
	}

	noor.call(401, "GET", "/api/me", nil)
	at(t, h, lanAddr, lanHost).call(401, "POST", "/api/login", m{"code": codes[0]})
	tv := at(t, h, lanAddr, lanHost)
	tv.header = http.Header{"Authorization": {"Bearer " + token}}
	tv.call(401, "GET", "/api/screen", nil)
	tv.header = http.Header{"Authorization": {"Bearer "}}
	tv.call(401, "GET", "/api/screen", nil)

	// The organisation stays, and a new party can start right away.
	state := admin.call(200, "GET", "/api/admin/state", nil)
	if org := state["org"].(m); org["name"] != "Club" || org["setupDone"] != false || state["edition"] != nil {
		t.Errorf("wrong state: %v", state)
	}
	admin.call(409, "DELETE", "/api/admin/party", m{"name": "Winter"})
	admin.call(200, "PUT", "/api/admin/edition", m{"name": "Zomer", "from": "2027-07-01", "to": "2027-07-02", "place": ""})
	admin.call(200, "POST", "/api/admin/setup-done", m{})
	if now := admin.call(200, "GET", "/api/admin/state", nil)["screenToken"]; now == token || now == "" {
		t.Error("the old big screen link works again")
	}
	admin.call(200, "POST", "/api/admin/players", m{"name": "Noor"})
}

// What belongs to one edition goes with it, whichever part made it. What
// belongs to the players stays.
func TestDeleteFullEdition(t *testing.T) {
	s, _, h := newApp2(t)
	admin, _, ids, _ := fillParty(t, s, h)
	admin.call(200, "POST", "/api/admin/editions", next("Zomer", 1, ids...))
	admin.call(200, "DELETE", "/api/admin/editions/1", m{"name": "Winter"})
	checkKeys(t, s)
	stays := []string{"org", "sessions", "admins", "admin_sessions", "sso_links", "push_devices", "players", "editions", "edition_players", "games", "game_servers",
		"chats", "chat_members", "messages", "reactions", "reports", "files", "blocks", "buddies", "shame_off", "recap_off"}
	var tables []string
	if err := s.tx(func(tx *sql.Tx) (err error) { tables, err = tableNames(tx); return }); err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM "` + table + `"`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if (n > 0) != slices.Contains(stays, table) {
			t.Errorf("%s: %d rows after deleting the edition", table, n)
		}
	}
}
