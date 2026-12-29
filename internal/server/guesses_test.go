package server

import (
	"fmt"
	"net/http"
	"testing"
)

func guessList(c *client, part string) []any {
	return c.call(200, "GET", "/api/guesses", nil)[part].([]any)
}

// guessScore gives the right guesses of a player, or -1 without a place.
func guessScore(c *client, name string) float64 {
	for _, r := range guessList(c, "ranking") {
		if r.(m)["name"] == name {
			return r.(m)["right"].(float64)
		}
	}
	return -1
}

func TestGuessUntilTheMatchStarts(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor, tank, pixel, muis := login(t, h, codes[0]), login(t, h, codes[1]), login(t, h, codes[2]), login(t, h, codes[3])
	admin.call(200, "POST", "/api/admin/matches", m{"gameId": 1, "bestOf": 1, "startsAt": "2027-02-19T20:00", "a": ids[:1], "b": ids[1:2]})
	todo := func(c *client) any { return c.call(200, "GET", "/api/me", nil)["guessTodo"] }
	if todo(noor) != 0.0 || todo(pixel) != 1.0 {
		t.Error("only who does not play can guess")
	}

	at(t, h, lanAddr, lanHost).call(401, "PUT", "/api/guesses/1", m{"side": "a"})
	at(t, h, lanAddr, lanHost).call(401, "GET", "/api/guesses", nil)
	pixel.call(403, "GET", "/api/admin/guesses", nil)
	for _, c := range []*client{noor, tank} {
		if got := c.call(403, "PUT", "/api/guesses/1", m{"side": "a"})["error"]; got != "guess_own" {
			t.Errorf("a player of the match: %v", got)
		}
	}
	pixel.call(400, "PUT", "/api/guesses/1", m{"side": "c"})
	pixel.call(400, "PUT", "/api/guesses/1", m{"side": "a", "player": ids[3]})
	pixel.call(404, "PUT", "/api/guesses/99", m{"side": "a"})

	// Change, take back, choose again: it stays one guess.
	for _, side := range []string{"b", "", "b", "a"} {
		pixel.call(200, "PUT", "/api/guesses/1", m{"side": side})
	}
	if todo(pixel) != 0.0 {
		t.Error("the guess still waits")
	}
	// What the others chose is a secret until the start, also for the organiser.
	for name, open := range map[string][]any{"muis": guessList(muis, "open"), "admin": admin.call(200, "GET", "/api/admin/guesses", nil)["open"].([]any)} {
		x := open[0].(m)
		if x["count"] != 1.0 || x["forA"] != 0.0 || x["forB"] != 0.0 || x["mine"] != "" {
			t.Errorf("%s sees %v", name, x)
		}
	}
	muis.call(200, "PUT", "/api/guesses/1", m{"side": "b"})

	noor.call(200, "POST", "/api/matches/1/start", m{})
	for _, side := range []string{"b", ""} {
		if got := pixel.call(409, "PUT", "/api/guesses/1", m{"side": side})["error"]; got != "guess_closed" {
			t.Errorf("after the start: %v", got)
		}
	}
	if x := guessList(noor, "busy")[0].(m); x["forA"] != 1.0 || x["forB"] != 1.0 {
		t.Errorf("after the start everyone sees the split: %v", x)
	}

	// A result counts once it is confirmed, and moves along with a correction.
	noor.call(200, "POST", "/api/matches/1/report", m{"winner": "a"})
	if guessScore(pixel, "Pixel") != -1 {
		t.Error("points before the other side confirmed")
	}
	tank.call(200, "POST", "/api/matches/1/confirm", m{})
	if guessScore(pixel, "Pixel") != 1 || guessScore(pixel, "Muis") != 0 || points(t, pixel, "Pixel") != 0 {
		t.Error("wrong points, or they are in the ladder")
	}
	admin.call(200, "POST", "/api/admin/matches/1/reopen", m{})
	if guessScore(pixel, "Pixel") != -1 {
		t.Error("points of a result that was taken back")
	}
	pixel.call(409, "PUT", "/api/guesses/1", m{"side": "b"})
	tank.call(200, "POST", "/api/matches/1/report", m{"winner": "b"})
	noor.call(200, "POST", "/api/matches/1/confirm", m{})
	if guessScore(pixel, "Pixel") != 0 || guessScore(pixel, "Muis") != 1 {
		t.Error("the points did not follow the correction")
	}

	// A player who leaves takes their guesses along. So does a deleted match.
	muis.call(200, "DELETE", "/api/me", nil)
	if n := len(guessList(pixel, "ranking")); n != 1 {
		t.Errorf("%d players in the ranking after one left", n)
	}
	admin.call(200, "DELETE", "/api/admin/matches/1", nil)
	if len(guessList(pixel, "ranking")) != 0 || len(guessList(pixel, "done")) != 0 {
		t.Error("guesses of a deleted match stay")
	}
}

func TestGuessesOnlyForWhoTakesPart(t *testing.T) {
	s, _, h := newApp2(t)
	admin, ids, codes := setUp(t, h)
	pixel := login(t, h, codes[2])
	match := m{"gameId": 1, "bestOf": 1, "startsAt": "2027-02-19T20:00", "a": ids[:1], "b": ids[1:2]}
	admin.call(200, "POST", "/api/admin/matches", match)
	admin.call(200, "POST", "/api/admin/matches", match)
	pixel.call(200, "PUT", "/api/guesses/1", m{"side": "a"})
	pixel.call(200, "PUT", "/api/guesses/2", m{"side": "a"})
	takesPart := fmt.Sprintf("/api/admin/players/%d/takes-part", ids[2])
	admin.call(200, "PUT", takesPart, m{"on": false})
	if got := pixel.call(403, "PUT", "/api/guesses/1", m{"side": "b"})["error"]; got != "guess_not_in" {
		t.Errorf("got %v", got)
	}
	if len(guessList(pixel, "open")) != 0 || pixel.call(200, "GET", "/api/me", nil)["guessTodo"] != 0.0 {
		t.Error("matches to guess for someone who does not take part")
	}
	admin.call(200, "PUT", takesPart, m{"on": true})

	// The best one gets a place in the Hall of Fame when the edition closes.
	admin.call(200, "POST", "/api/admin/matches/1/start", m{})
	admin.call(200, "PUT", "/api/admin/matches/1/score", m{"a": 1, "b": 0})
	admin.call(200, "POST", "/api/admin/matches/1/confirm", m{})
	best := func() (n int) {
		for _, e := range pixel.call(200, "GET", "/api/hall", nil)["editions"].([]any) {
			for _, x := range e.(m)["honours"].([]any) {
				if x.(m)["code"] == "guessBest" && x.(m)["player"].(m)["name"] == "Pixel" {
					n++
				}
			}
		}
		return
	}
	if best() != 0 {
		t.Error("a winner before the edition is over")
	}
	admin.call(200, "POST", "/api/admin/editions", next("Zomer", 1, ids...))
	if best() != 1 {
		t.Error("the best guesser is not in the Hall of Fame")
	}
	pixel.call(404, "PUT", "/api/guesses/2", m{"side": "b"}) // an old edition
	if len(guessList(pixel, "ranking")) != 0 {
		t.Error("the ranking starts again with each edition")
	}
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"guesses"}})
	if best() != 0 {
		t.Error("a part that is off still shows in the Hall of Fame")
	}
	admin.call(200, "DELETE", "/api/admin/editions/1", m{"name": "Winter"})
	checkKeys(t, s)
}

func TestGuessesOfATournamentAndTheScreen(t *testing.T) {
	h, admin, ids, codes := party(t)
	admin.call(200, "POST", "/api/admin/tournaments", tourInput(1, 0, 0, ids...))
	state := admin.call(200, "GET", "/api/admin/state", nil)
	first := state["matches"].([]any)[0].(m)
	id, a := int(first["id"].(float64)), int(first["a"].([]any)[0].(m)["id"].(float64))
	var fan *client
	for i, c := range codes {
		if c := login(t, h, c); ids[i] != a && ids[i] != int(first["b"].([]any)[0].(m)["id"].(float64)) {
			fan = c
		}
	}
	fan.call(200, "PUT", fmt.Sprintf("/api/guesses/%d", id), m{"side": "a"})
	tv := at(t, h, lanAddr, lanHost)
	tv.header = http.Header{"Authorization": {"Bearer " + state["screenToken"].(string)}}
	busy := func() m { return tv.call(200, "GET", "/api/screen", nil)["guesses"].(m)["busy"].(m) }
	if len(busy()) != 0 {
		t.Error("the screen tells what was guessed before the start")
	}
	admin.call(200, "POST", fmt.Sprintf("/api/admin/matches/%d/start", id), m{})
	if got := fmt.Sprint(busy()); got != fmt.Sprintf("map[%d:[1 0]]", id) {
		t.Errorf("on the screen: %v", got)
	}
	// The other side stops: nobody played, so nobody gets a point.
	admin.call(200, "DELETE", fmt.Sprintf("/api/admin/players/%d", a), nil)
	if len(guessList(fan, "ranking")) != 0 {
		t.Error("points for a match that was not played")
	}
	if x := guessList(fan, "done"); len(x) != 1 || x[0].(m)["walkover"] != true {
		t.Errorf("got %v", x)
	}
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"guesses"}})
	if tv.call(200, "GET", "/api/screen", nil)["guesses"] != nil || fan.call(200, "GET", "/api/me", nil)["guessTodo"] != nil {
		t.Error("a part that is off still shows")
	}
}
