package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func asText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func awardsOf(c *client, base string) (m, []any) {
	c.t.Helper()
	r := c.call(200, "GET", base, nil)
	return r, r["awards"].([]any)
}

func TestAwards(t *testing.T) {
	a, h := newApp(t)
	admin, ids, codes := setUp(t, h)
	var ps []*client
	for _, c := range codes {
		ps = append(ps, login(t, h, c))
	}
	noor, tank, pixel, muis := ps[0], ps[1], ps[2], ps[3]
	tv := at(t, h, lanAddr, lanHost)
	tv.header = http.Header{"Authorization": {"Bearer " + admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)}}
	state := func(want int, s string) any {
		t.Helper()
		return admin.call(want, "PUT", "/api/admin/awards/state", m{"state": s})["error"]
	}
	vote := func(c *client, want, award, player int) any {
		t.Helper()
		return c.call(want, "PUT", fmt.Sprintf("/api/awards/%d/vote", award), m{"player": player})["error"]
	}

	if e := state(400, "voting"); e != "award_none" {
		t.Errorf("got %v", e)
	}
	add := func(want int, preset, title string) {
		t.Helper()
		admin.call(want, "POST", "/api/admin/awards", m{"preset": preset, "title": title})
	}
	add(200, "mvp", "")
	add(200, "", "Luidste lach")
	add(200, "rage", "")
	add(409, "mvp", "")
	add(409, "", "luidste LACH")
	add(400, "nope", "")
	add(400, "mvp", "met titel")
	add(400, "", " ")
	add(400, "", "x\u202ey")

	// Voting only works between the start and the end, and not for yourself.
	if e := vote(noor, 409, 1, ids[1]); e != "award_closed" {
		t.Errorf("got %v", e)
	}
	state(409, "closed")
	state(200, "voting")
	state(409, "voting")
	if e := vote(noor, 400, 1, ids[0]); e != "award_self" {
		t.Errorf("got %v", e)
	}
	vote(noor, 409, 1, 999)
	vote(noor, 404, 99, ids[1])
	at(t, h, lanAddr, lanHost).call(401, "PUT", "/api/awards/1/vote", m{"player": ids[1]})
	vote(noor, 200, 1, ids[2])
	vote(noor, 200, 1, ids[1]) // a vote can change, and counts once
	vote(pixel, 200, 1, ids[1])
	vote(tank, 200, 1, ids[0])
	vote(noor, 200, 2, ids[2])
	vote(tank, 200, 2, ids[3])
	vote(muis, 200, 2, ids[2])
	vote(muis, 200, 2, 0)

	// Nobody sees votes of others, not even the organiser.
	r, list := awardsOf(noor, "/api/awards")
	if r["voters"] != 3.0 || list[0].(m)["mine"] != float64(ids[1]) || list[2].(m)["mine"] != 0.0 {
		t.Errorf("got %s", asText(r))
	}
	if s := asText(first(awardsOf(admin, "/api/admin/awards"))); strings.Contains(s, `"mine":`+fmt.Sprint(ids[1])) || strings.Contains(s, "voter_id") {
		t.Errorf("the organiser sees too much: %s", s)
	}
	if n := noor.call(200, "GET", "/api/me", nil)["awards"].(m); n["state"] != "voting" || n["todo"] != 1.0 {
		t.Errorf("got %v", n)
	}

	// The winner stays a secret until it is shown, and the votes are gone.
	admin.call(409, "POST", "/api/admin/awards/1/show", m{})
	state(200, "closed")
	var left int
	if err := a.store.db.QueryRow("SELECT COUNT(*) FROM award_votes").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d votes left, %v", left, err)
	}
	for _, x := range second(awardsOf(admin, "/api/admin/awards")) {
		if len(x.(m)["winners"].([]any)) != 0 || x.(m)["shown"] != "" {
			t.Errorf("too early: %v", x)
		}
	}
	if s := asText(tv.call(200, "GET", "/api/screen", nil)["award"]); s != "null" {
		t.Errorf("the screen shows %s", s)
	}
	vote(noor, 409, 1, ids[2])
	add(409, "fair", "")
	noor.call(403, "POST", "/api/admin/awards/1/show", m{})
	admin.call(200, "POST", "/api/admin/awards/1/show", m{})
	admin.call(409, "POST", "/api/admin/awards/1/show", m{})
	if w := tv.call(200, "GET", "/api/screen", nil)["award"].(m); w["preset"] != "mvp" || len(w["winners"].([]any)) != 1 || w["winners"].([]any)[0].(m)["name"] != "Tank" {
		t.Errorf("got %v", w)
	}
	_, list = awardsOf(noor, "/api/awards")
	if len(list[0].(m)["winners"].([]any)) != 1 || len(list[1].(m)["winners"].([]any)) != 0 {
		t.Errorf("got %s", asText(list))
	}

	// A tie has two winners; an award without votes has none. Whoever leaves
	// loses the name and not the place of others.
	tank.call(200, "DELETE", "/api/me", nil)
	if err := a.store.tx(func(tx *sql.Tx) error { return finishAwards(tx, 1) }); err != nil {
		t.Fatal(err)
	}
	wins, err := a.store.awardWinners(1)
	if err != nil || len(wins) != 3 || !wins[0].Winners[0].Deleted || wins[0].Winners[0].Name != "" || len(wins[1].Winners) != 2 || len(wins[2].Winners) != 0 {
		t.Errorf("got %s, %v", asText(wins), err)
	}

	state(200, "draft")
	if _, list = awardsOf(noor, "/api/awards"); len(list) != 3 || list[0].(m)["shown"] != "" || len(list[0].(m)["winners"].([]any)) != 0 {
		t.Errorf("got %s", asText(list))
	}
	admin.call(200, "DELETE", "/api/admin/awards/2", nil)
	admin.call(404, "DELETE", "/api/admin/awards/2", nil)

	// An edition that ends in the middle of the voting still gets its winners.
	state(200, "voting")
	vote(noor, 200, 1, ids[3])
	if err := a.store.tx(func(tx *sql.Tx) error { return finishAwards(tx, 1) }); err != nil {
		t.Fatal(err)
	}
	if wins, _ = a.store.awardWinners(1); len(wins) != 2 || wins[0].Winners[0].Name != "Muis" {
		t.Errorf("got %s", asText(wins))
	}
}

// Someone who does not take part in this edition cannot win. When the next
// edition starts, the winners of the old one go to the Hall of Fame.
func TestAwardsAndEditions(t *testing.T) {
	a, h := newApp(t)
	admin, ids, codes := setUp(t, h)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	admin.call(200, "POST", "/api/admin/awards", m{"preset": "mvp", "title": ""})
	admin.call(200, "POST", "/api/admin/awards", m{"preset": "", "title": "Luidste lach"})
	admin.call(200, "PUT", "/api/admin/awards/state", m{"state": "voting"})
	noor.call(200, "PUT", "/api/awards/1/vote", m{"player": ids[2]})
	noor.call(200, "PUT", "/api/awards/2/vote", m{"player": ids[1]})
	tank.call(200, "PUT", "/api/awards/2/vote", m{"player": ids[3]})
	if _, err := a.store.db.Exec("DELETE FROM edition_players WHERE player_id IN (?,?)", ids[2], ids[3]); err != nil {
		t.Fatal(err)
	}
	tank.call(409, "PUT", "/api/awards/1/vote", m{"player": ids[2]})
	login(t, h, codes[3]).call(409, "PUT", "/api/awards/1/vote", m{"player": ids[1]})
	tank.call(409, "POST", "/api/shame", m{"about": ids[2], "text": "x"})
	if s := asText(first(awardsOf(noor, "/api/awards"))["people"]); strings.Contains(s, "Pixel") {
		t.Errorf("got %s", s)
	}
	if err := a.store.tx(func(tx *sql.Tx) error {
		for _, f := range editionClosers {
			if err := f(tx, 1); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := awardHonours(a.store, 1)
	if err != nil || len(got) != 1 || got[0].Player.Name != "Tank" || got[0].Title != "Luidste lach" || got[0].Kind != "award" || got[0].Code != "" {
		t.Errorf("got %s, %v", asText(got), err)
	}
}

func first(a m, _ []any) m      { return a }
func second(_ m, b []any) []any { return b }

func TestWallOfShame(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor, tank, pixel := login(t, h, codes[0]), login(t, h, codes[1]), login(t, h, codes[2])
	get := func(c *client) (m, []any) {
		t.Helper()
		r := c.call(200, "GET", "/api/shame", nil)
		return r, r["posts"].([]any)
	}
	post := func(c *client, want, about int, text string) any {
		t.Helper()
		return c.call(want, "POST", "/api/shame", m{"about": about, "text": text})["error"]
	}
	post(noor, 200, ids[1], "Viel van zijn stoel")
	post(noor, 200, ids[1], "Vergat zijn muis")
	post(tank, 200, ids[2], "Schoot op het eigen team")
	admin.call(200, "POST", "/api/admin/shame", m{"about": ids[0], "text": "Kabel uitgetrokken"})
	post(noor, 400, ids[1], "  ")
	post(noor, 400, ids[1], strings.Repeat("x", 141))
	post(noor, 409, 999, "x")
	at(t, h, lanAddr, lanHost).call(401, "GET", "/api/shame", nil)

	// Who wrote it is always visible.
	_, posts := get(pixel)
	if len(posts) != 4 || posts[0].(m)["by"] != nil || posts[3].(m)["by"].(m)["name"] != "Noor" {
		t.Errorf("got %s", asText(posts))
	}
	for range 2 {
		pixel.call(200, "PUT", "/api/shame/1/laugh", m{"on": true})
	}
	if _, p := get(pixel); p[3].(m)["laughs"] != 1.0 || p[3].(m)["mine"] != true {
		t.Errorf("got %v", p[3])
	}

	// Taken away by the one it is about, by the author, or by the organiser.
	pixel.call(403, "DELETE", "/api/shame/1", nil)
	tank.call(200, "DELETE", "/api/shame/1", nil)
	noor.call(200, "DELETE", "/api/shame/2", nil)
	admin.call(200, "DELETE", "/api/admin/shame/4", nil)
	noor.call(403, "DELETE", "/api/admin/shame/3", nil)
	noor.call(404, "DELETE", "/api/shame/1", nil)

	// Someone who wants no part in it disappears, and nobody can add more.
	pixel.call(200, "PUT", "/api/shame/off", m{"on": true})
	r, posts := get(noor)
	if len(posts) != 0 || strings.Contains(asText(r["people"]), "Pixel") {
		t.Errorf("got %s", asText(r))
	}
	if e := post(noor, 409, ids[2], "toch"); e != "shame_off" {
		t.Errorf("got %v", e)
	}
	noor.call(404, "PUT", "/api/shame/3/laugh", m{"on": true})
	if r, _ = get(pixel); r["off"] != true {
		t.Error("the switch does not show")
	}
	pixel.call(200, "PUT", "/api/shame/off", m{"on": false})
	if _, posts = get(noor); len(posts) != 1 {
		t.Errorf("got %s", asText(posts))
	}

	// The wall has room for everyone.
	for i := range maxShameOwn {
		post(noor, 200, ids[3], fmt.Sprint("nummer ", i))
	}
	post(noor, 409, ids[3], "te veel")
	post(tank, 200, ids[0], "GEHEIM")
	noor.call(200, "DELETE", "/api/me", nil)
	if r, posts = get(tank); len(posts) != 1 || strings.Contains(asText(r), "GEHEIM") || strings.Contains(asText(r), "Noor") {
		t.Errorf("got %s", asText(r))
	}
}

func TestShameRecords(t *testing.T) {
	p := []player{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}}
	game := func(at string, winner, loser, bestOf, score int, walkover bool) match {
		return match{Status: "done", Winner: "b", BestOf: bestOf, ScoreB: score, FinishedAt: at, Walkover: walkover, A: []player{{ID: int64(loser)}}, B: []player{{ID: int64(winner)}}}
	}
	ms := []match{
		game("5", 1, 2, 1, 1, false), game("1", 1, 2, 3, 2, false), game("2", 1, 2, 1, 1, false), // 2 loses three times,
		game("3", 2, 1, 1, 1, false), // but not in a row
		game("6", 1, 3, 1, 1, true), game("7", 1, 3, 1, 1, true), game("8", 1, 3, 1, 1, true),
		{Status: "live", A: p[:1], B: p[2:3]},
	}
	got := map[string]string{}
	for _, s := range shameStats(p, ms, map[int64]int{4: 3, 1: 3, 2: 1, 9: 50}) {
		ids := []int64{}
		for _, x := range s.Players {
			ids = append(ids, x.ID)
		}
		got[s.Kind] = fmt.Sprint(s.N, ids)
	}
	if want := (map[string]string{"lost": "3 [2]", "streak": "2 [2]", "zero": "1 [2]", "eaten": "3 [1 4]"}); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if s := shameStats(p, nil, map[int64]int{1: 3, 2: 3, 3: 3, 4: 3}); len(s) != 0 {
		t.Errorf("a record of everyone: %v", s)
	}
}
