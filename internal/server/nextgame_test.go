package server

import (
	"fmt"
	"net/http"
	"testing"
)

func lastVote(c *client, path string) m {
	c.t.Helper()
	return c.call(200, "GET", path, nil)["votes"].([]any)[0].(m)
}

// tally gives the votes per game, and which games won.
func tally(v m) (votes map[string]int, won []string) {
	votes = map[string]int{}
	for _, o := range v["options"].([]any) {
		o := o.(m)
		votes[o["name"].(string)] = int(o["votes"].(float64))
		if o["won"] == true {
			won = append(won, o["name"].(string))
		}
	}
	return
}

func TestNextGameVote(t *testing.T) {
	s, _, h := newApp2(t)
	admin, ids, codes := setUp(t, h)
	admin.call(200, "POST", "/api/admin/games", m{"name": "Golf", "mode": "solo"})
	var ps []*client
	for _, c := range codes {
		ps = append(ps, login(t, h, c))
	}
	tv := at(t, h, lanAddr, lanHost)
	tv.header = http.Header{"Authorization": {"Bearer " + admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)}}
	const list, vote = "/api/admin/nextgame", "/api/nextgame/1/vote"
	start := func(games ...int) { t.Helper(); admin.call(200, "POST", list, m{"games": games}) }
	choose := func(p, option int) { t.Helper(); ps[p].call(200, "PUT", vote, m{"option": option}) }

	// Only an organiser starts and stops, with games that can be played.
	ps[0].call(403, "POST", list, m{"games": []int{1, 2}})
	at(t, h, lanAddr, lanHost).call(401, "GET", "/api/nextgame", nil)
	for _, games := range [][]int{nil, {1}, {1, 1}} {
		if got := admin.call(400, "POST", list, m{"games": games})["error"]; got != "nextgame_few" {
			t.Errorf("%v: %v", games, got)
		}
	}
	admin.call(409, "POST", list, m{"games": []int{1, 99}})
	admin.call(200, "PUT", "/api/admin/games/3", m{"name": "Golf", "mode": "solo", "hidden": true})
	admin.call(409, "POST", list, m{"games": []int{1, 3}})
	admin.call(200, "PUT", "/api/admin/games/3", m{"name": "Golf", "mode": "solo", "hidden": false})
	if n := len(admin.call(200, "GET", list, nil)["votes"].([]any)); n != 0 {
		t.Fatalf("a refused vote left %d behind", n)
	}
	start(1, 2, 3)
	admin.call(409, "POST", list, m{"games": []int{1, 2}}) // one at a time

	// Everyone has one vote and can change it. Nobody sees who is ahead.
	choose(0, 2)
	choose(0, 1)
	choose(1, 2)
	choose(2, 3)
	choose(2, 0)
	ps[0].call(409, "PUT", vote, m{"option": 99})
	ps[0].call(404, "PUT", "/api/nextgame/9/vote", m{"option": 1})
	for _, c := range []*client{admin, tv, ps[3]} {
		var v m
		switch c {
		case admin:
			v = lastVote(c, list)
		case tv:
			v = c.call(200, "GET", "/api/screen", nil)["nextgame"].(m)
		default:
			v = c.call(200, "GET", "/api/me", nil)["nextgame"].(m)
		}
		votes, won := tally(v)
		if v["voters"] != 2.0 || v["mine"] != 0.0 || votes["CS2"]+votes["Rocket League"] != 0 || won != nil {
			t.Errorf("wrong or too much while the vote is open: %v", v)
		}
	}
	if v := lastVote(ps[0], "/api/nextgame"); v["mine"] != 1.0 {
		t.Errorf("own choice is missing: %v", v)
	}

	// A tie: a new round has only those games, and everyone votes again.
	admin.call(409, "POST", list+"/1/settle", m{"how": "chance"})
	admin.call(200, "POST", list+"/1/stop", m{})
	admin.call(409, "POST", list+"/1/stop", m{})
	if got := ps[3].call(409, "PUT", vote, m{"option": 1})["error"]; got != "award_closed" {
		t.Errorf("voting after the end: %v", got)
	}
	var left int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM game_vote_ballots").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d votes with a name stayed, %v", left, err)
	}
	if v := lastVote(admin, list); v["state"] != "tie" {
		t.Fatalf("no tie: %v", v)
	} else if votes, won := tally(v); len(won) != 2 || votes["Golf"] != 0 {
		t.Errorf("wrong tie: %v", v)
	}
	admin.call(409, "POST", list, m{"games": []int{1, 2}})
	admin.call(400, "POST", list+"/1/settle", m{"how": "x"})
	admin.call(200, "POST", list+"/1/settle", m{"how": "again"})
	if v := lastVote(ps[0], "/api/nextgame"); v["state"] != "open" || v["round"] != 2.0 || v["mine"] != 0.0 || len(v["options"].([]any)) != 2 {
		t.Errorf("wrong new round: %v", v)
	}
	ps[2].call(409, "PUT", vote, m{"option": 3})

	// Someone who leaves takes the vote along; the others decide.
	choose(0, 1)
	choose(1, 2)
	choose(2, 2)
	choose(3, 1)
	admin.call(200, "DELETE", fmt.Sprintf("/api/admin/players/%d", ids[3]), nil)
	admin.call(200, "POST", list+"/1/stop", m{})
	v := lastVote(ps[0], "/api/nextgame")
	if votes, won := tally(v); v["state"] != "closed" || v["lot"] != false || fmt.Sprint(won) != "[CS2]" || votes["CS2"] != 2 || votes["Rocket League"] != 1 {
		t.Errorf("wrong result: %v", v)
	}
	admin.call(409, "POST", list+"/1/settle", m{"how": "chance"})

	// Nobody voted: no winner, and no tie either.
	start(1, 2)
	admin.call(200, "POST", list+"/2/stop", m{})
	if v := lastVote(admin, list); v["state"] != "closed" {
		t.Errorf("a vote without votes: %v", v)
	} else if _, won := tally(v); won != nil {
		t.Errorf("a winner without votes: %v", v)
	}

	// Off is gone everywhere, and on brings it back.
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"nextgame"}})
	admin.call(403, "POST", list, m{"games": []int{1, 2}})
	if ps[0].call(200, "GET", "/api/me", nil)["nextgame"] != nil || tv.call(200, "GET", "/api/screen", nil)["nextgame"] != nil {
		t.Error("still there after turning it off")
	}
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{}})

	// A game that is erased takes its votes along. The screen gets an older one.
	start(1, 3)
	admin.call(200, "DELETE", "/api/admin/games/3", m{"matches": 0, "tournaments": 0})
	if v := lastVote(admin, list); v["id"] != 2.0 {
		t.Errorf("the vote stayed without its game: %v", v)
	}
	ps[0].call(403, "DELETE", list+"/2", nil)
	admin.call(200, "DELETE", list+"/2", nil)

	// The next edition starts clean; the result of the old one stays there.
	start(1, 2)
	admin.call(200, "POST", "/api/admin/editions", next("Zomer", 1, ids[:3]...))
	if n := len(ps[0].call(200, "GET", "/api/nextgame", nil)["votes"].([]any)); n != 0 {
		t.Errorf("%d votes in the new edition", n)
	}
	if err := s.db.QueryRow("SELECT COUNT(*) FROM game_votes").Scan(&left); err != nil || left != 1 {
		t.Errorf("%d votes left, want only the closed one, %v", left, err)
	}
	checkKeys(t, s)
}

// Chance picks only between the games that tied, and each can win.
func TestNextGameChance(t *testing.T) {
	h, admin, _, codes := party(t)
	admin.call(200, "POST", "/api/admin/games", m{"name": "Golf", "mode": "solo"})
	a, b := login(t, h, codes[0]), login(t, h, codes[1])
	wins := map[string]int{}
	const rounds = 8 // stays below the limit on how fast a player can post
	for i := range rounds {
		admin.call(200, "POST", "/api/admin/nextgame", m{"games": []int{1, 2, 3}})
		v := lastVote(admin, "/api/admin/nextgame")
		path := fmt.Sprintf("/nextgame/%v", v["id"])
		first := v["options"].([]any)[0].(m)["id"].(float64)
		a.call(200, "PUT", "/api"+path+"/vote", m{"option": first})
		b.call(200, "PUT", "/api"+path+"/vote", m{"option": first + 1})
		admin.call(200, "POST", "/api/admin"+path+"/stop", m{})
		admin.call(200, "POST", "/api/admin"+path+"/settle", m{"how": "chance"})
		v = lastVote(admin, "/api/admin/nextgame")
		_, won := tally(v)
		if v["state"] != "closed" || v["lot"] != true || len(won) != 1 || won[0] == "Golf" {
			t.Fatalf("round %d: %v", i, v)
		}
		wins[won[0]]++
	}
	if wins["Rocket League"]+wins["CS2"] != rounds {
		t.Errorf("wrong winners: %v", wins)
	}
}
