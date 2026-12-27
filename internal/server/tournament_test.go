package server

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"
	"time"
)

// tourInput is a tournament in which every player is a team.
func tourInput(game, groups, advance int, ids ...int) m {
	teams := [][]int{}
	for _, id := range ids {
		teams = append(teams, []int{id})
	}
	return m{"name": "Winter Cup", "gameId": game, "teams": teams, "groups": groups, "advance": advance, "bestOfGroup": 1, "bestOf": 3,
		"third": true, "startsAt": "2027-02-19T20:00", "minutes": 30}
}

// bigParty has n players in total.
func bigParty(t *testing.T, n int) (h http.Handler, admin *client, ids []int, codes []string) {
	h, admin, ids, codes = party(t)
	for i := len(ids); i < n; i++ {
		r := admin.call(200, "POST", "/api/admin/players", m{"name": fmt.Sprintf("Speler %d", i+1)})
		ids = append(ids, int(r["id"].(float64)))
		codes = append(codes, r["code"].(string))
	}
	return
}

func tour(c *client) m {
	return c.call(200, "GET", "/api/admin/state", nil)["tournaments"].([]any)[0].(m)
}

func openMatches(c *client) (out []m) {
	for _, x := range c.call(200, "GET", "/api/admin/state", nil)["matches"].([]any) {
		if x := x.(m); x["status"] != "done" {
			out = append(out, x)
		}
	}
	return
}

func play(c *client, match m, a, b int) {
	url := fmt.Sprintf("/api/admin/matches/%v", match["id"])
	c.call(200, "POST", url+"/start", m{})
	c.call(200, "PUT", url+"/score", m{"a": a, "b": b})
	c.call(200, "POST", url+"/confirm", m{})
}

func need(match m) int { return int(match["bestOf"].(float64))/2 + 1 }

func TestRoundRobin(t *testing.T) {
	for n := 2; n <= maxGroupSize; n++ {
		met := map[[2]int]int{}
		for _, round := range roundRobin(n) {
			busy := map[int]bool{}
			for _, p := range round {
				if busy[p[0]] || busy[p[1]] || p[0] == p[1] {
					t.Errorf("%d teams: somebody plays twice in a round", n)
				}
				busy[p[0]], busy[p[1]] = true, true
				met[[2]int{min(p[0], p[1]), max(p[0], p[1])}]++
			}
		}
		if len(met) != n*(n-1)/2 {
			t.Errorf("%d teams: %d pairs meet", n, len(met))
		}
		for p, times := range met {
			if times != 1 {
				t.Errorf("%d teams: %v meet %d times", n, p, times)
			}
		}
		if want := (&tournament{Groups: 1, Teams: make([]tourTeam, n)}).groupRounds(); want != len(roundRobin(n)) {
			t.Errorf("%d teams: %d rounds planned, %d made", n, want, len(roundRobin(n)))
		}
	}
}

func TestFirstPlaces(t *testing.T) {
	for groups := 1; groups <= maxGroups; groups++ {
		for advance := 1; advance <= maxAdvance; advance++ {
			if groups*advance < 2 {
				continue
			}
			lines := (&tournament{Groups: groups, Advance: advance}).firstPlaces()
			seen := map[place]bool{}
			for i := 0; i < len(lines); i += 2 {
				a, b := lines[i], lines[i+1]
				if a.Bye && b.Bye {
					t.Errorf("%d groups, %d go on: an empty match", groups, advance)
				}
				if groups > 1 && !a.Bye && !b.Bye && a.Group == b.Group {
					t.Errorf("%d groups, %d go on: group %d meets again in the first round", groups, advance, a.Group)
				}
				for _, p := range []place{a, b} {
					if !p.Bye {
						seen[p] = true
					}
				}
			}
			if len(seen) != groups*advance {
				t.Errorf("%d groups, %d go on: %d places", groups, advance, len(seen))
			}
		}
	}
	// Two from each of four groups can only meet again in the final.
	lines := (&tournament{Groups: 4, Advance: 2}).firstPlaces()
	for half := range 2 {
		groups := map[int]bool{}
		for _, p := range lines[half*4 : half*4+4] {
			groups[p.Group] = true
		}
		if len(groups) != 4 {
			t.Errorf("a group meets again before the final: %v", lines)
		}
	}
}

// Play complete tournaments of all sizes, with random results and people who stop.
func TestWholeTournaments(t *testing.T) {
	_, admin, ids, _ := bigParty(t, 17)
	for n := 2; n <= 17; n++ {
		for _, groups := range []int{0, 1, 2, 3, 4} {
			advance := 0
			if groups > 0 {
				advance = min(2, n/groups)
				if n/groups < 2 || (n+groups-1)/groups > maxGroupSize {
					continue
				}
			}
			for _, stop := range []bool{false, true} {
				name := fmt.Sprintf("%d players, %d groups, stop=%v", n, groups, stop)
				admin.call(200, "POST", "/api/admin/tournaments", tourInput(1, groups, advance, ids[:n]...))
				id := tour(admin)["id"]
				played := 0
				for turn := 0; ; turn++ {
					open := openMatches(admin)
					if len(open) == 0 {
						break
					}
					x := open[rand.IntN(len(open))]
					if len(x["a"].([]any)) != 1 || len(x["b"].([]any)) != 1 {
						t.Fatalf("%s: a match without players", name)
					}
					if stop && turn%4 == 3 {
						now := tour(admin)
						team := now["teams"].([]any)[rand.IntN(n)].(m)
						if team["out"].(float64) == 0 {
							admin.call(200, "POST", fmt.Sprintf("/api/admin/tournaments/%v/teams/%v/withdraw", id, team["id"]), m{})
						}
						continue
					}
					w, l := need(x), rand.IntN(need(x))
					if rand.IntN(2) == 0 {
						w, l = l, w
					}
					play(admin, x, w, l)
					played++
				}
				end := tour(admin)
				if end["champion"].(float64) == 0 {
					t.Fatalf("%s: no champion", name)
				}
				if !stop {
					want := n - 1
					if groups > 0 {
						want = groups*advance - 1
						for g := range groups {
							size := (n + groups - 1 - g) / groups
							want += size * (size - 1) / 2
						}
					}
					if (groups == 0 && n >= 4) || groups*advance >= 4 {
						want++ // the match for third place
					}
					if played != want {
						t.Errorf("%s: %d matches, want %d", name, played, want)
					}
				}
				admin.call(200, "DELETE", fmt.Sprintf("/api/admin/tournaments/%v", id), nil)
			}
		}
	}
	if n := len(admin.call(200, "GET", "/api/admin/state", nil)["matches"].([]any)); n != 0 {
		t.Errorf("%d matches stay after deleting", n)
	}
}

func TestTournamentCorrections(t *testing.T) {
	_, admin, ids, _ := bigParty(t, 8)
	admin.call(200, "POST", "/api/admin/tournaments", tourInput(1, 2, 2, ids...))
	id := tour(admin)["id"]
	admin.call(200, "POST", fmt.Sprintf("/api/admin/tournaments/%v/draw", id), m{})
	group := openMatches(admin)
	if len(group) != 12 {
		t.Fatalf("%d group matches", len(group))
	}
	admin.call(409, "DELETE", fmt.Sprintf("/api/admin/matches/%v", group[0]["id"]), nil)
	for _, x := range group {
		play(admin, x, 1, 0)
	}
	admin.call(409, "POST", fmt.Sprintf("/api/admin/tournaments/%v/draw", id), m{})
	if n := len(openMatches(admin)); n != 2 {
		t.Fatalf("%d semi-finals", n)
	}
	// A correction in the groups takes the semi-finals back...
	last := fmt.Sprintf("/api/admin/matches/%v", group[11]["id"])
	admin.call(200, "POST", last+"/reopen", m{})
	if open := openMatches(admin); len(open) != 1 || open[0]["stage"] != "group" {
		t.Fatalf("after reopening: %v", open)
	}
	admin.call(200, "PUT", last+"/score", m{"a": 0, "b": 1})
	admin.call(200, "POST", last+"/confirm", m{})
	semis := openMatches(admin)
	if len(semis) != 2 {
		t.Fatalf("%d semi-finals after the correction", len(semis))
	}
	// ...but not once one of them has started, and then nothing may change.
	admin.call(200, "POST", fmt.Sprintf("/api/admin/matches/%v/start", semis[0]["id"]), m{})
	if got := admin.call(409, "POST", last+"/reopen", m{})["error"]; got != "tour_next_started" {
		t.Errorf("got %v", got)
	}
	if n := len(openMatches(admin)); n != 2 {
		t.Errorf("a refused correction changed something: %d open", n)
	}
	admin.call(200, "PUT", fmt.Sprintf("/api/admin/matches/%v/score", semis[0]["id"]), m{"a": 2, "b": 0})
	admin.call(200, "POST", fmt.Sprintf("/api/admin/matches/%v/confirm", semis[0]["id"]), m{})
	play(admin, semis[1], 0, 2)
	stages := map[any]int{}
	for _, x := range openMatches(admin) {
		stages[x["stage"]]++
		play(admin, x, 2, 1)
	}
	if stages["ko"] != 1 || stages["third"] != 1 {
		t.Errorf("last matches: %v", stages)
	}
	if tour(admin)["champion"].(float64) == 0 {
		t.Error("no champion")
	}
}

// Someone who deletes their account must not block the others.
func TestDeletedPlayerInTournament(t *testing.T) {
	h, admin, ids, codes := bigParty(t, 4)
	admin.call(200, "POST", "/api/admin/tournaments", tourInput(1, 0, 0, ids...))
	login(t, h, codes[0]).call(200, "DELETE", "/api/me", nil)
	if n := len(openMatches(admin)); n != 1 {
		t.Fatalf("%d open matches, want the other semi-final", n)
	}
	play(admin, openMatches(admin)[0], 2, 0)
	open := openMatches(admin) // the deleted player also loses the match for third place
	if len(open) != 1 || open[0]["round"].(float64) != 2 || open[0]["stage"] != "ko" {
		t.Fatalf("got %v", open)
	}
	noor := login(t, h, codes[1])
	total := 0.0
	for _, r := range noor.call(200, "GET", "/api/me", nil)["ladders"].(m)["0"].([]any) {
		total += r.(m)["points"].(float64)
	}
	if total != 3 {
		t.Errorf("%v points in the ladder: only the match that was played counts", total)
	}
	for _, x := range admin.call(200, "GET", "/api/admin/state", nil)["matches"].([]any) {
		if x := x.(m); x["walkover"] == true {
			admin.call(409, "POST", fmt.Sprintf("/api/admin/matches/%v/reopen", x["id"]), m{})
		}
	}

	// In a team, the others play on.
	h, admin, ids, codes = bigParty(t, 4)
	in := tourInput(2, 0, 0)
	in["teams"] = [][]int{ids[:2], ids[2:]}
	admin.call(200, "POST", "/api/admin/tournaments", in)
	login(t, h, codes[0]).call(200, "DELETE", "/api/me", nil)
	open = openMatches(admin)
	if len(open) != 1 || len(open[0]["a"].([]any))+len(open[0]["b"].([]any)) != 3 {
		t.Errorf("got %v", open)
	}
}

func TestTournamentRights(t *testing.T) {
	h, admin, ids, codes := bigParty(t, 4)
	in := tourInput(1, 2, 1, ids...)
	noor := login(t, h, codes[0])
	routes := [][2]string{{"POST", "/api/admin/tournaments"}, {"DELETE", "/api/admin/tournaments/1"},
		{"POST", "/api/admin/tournaments/1/draw"}, {"POST", "/api/admin/tournaments/1/teams/1/withdraw"}}
	for _, r := range routes {
		noor.call(403, r[0], r[1], in)
		at(t, h, pcAddr, pcHost).call(401, r[0], r[1], in)
		if r[1] != "/api/admin/tournaments" {
			admin.call(404, r[0], r[1], nil)
		}
	}
	admin.call(200, "POST", "/api/admin/tournaments", in)
	if n := len(noor.call(200, "GET", "/api/me", nil)["tournaments"].([]any)); n != 1 {
		t.Error("a player does not see the tournament")
	}
	if s := at(t, h, lanAddr, lanHost).raw("GET", "/api/public", "", nil).Body.String(); strings.Contains(s, "Winter Cup") {
		t.Error("anyone can see the tournament")
	}

	for name, change := range map[string]func(m){
		"one team":        func(x m) { x["teams"] = [][]int{{ids[0]}} },
		"twice":           func(x m) { x["teams"] = [][]int{{ids[0]}, {ids[0]}} },
		"empty team":      func(x m) { x["teams"] = [][]int{{ids[0]}, {}} },
		"two in solo":     func(x m) { x["teams"] = [][]int{ids[:2], ids[2:]} },
		"unknown":         func(x m) { x["teams"] = [][]int{{ids[0]}, {999}} },
		"too many groups": func(x m) { x["groups"] = 3 },
		"negative":        func(x m) { x["groups"] = -1 },
		"advance":         func(x m) { x["advance"] = 3 },
		"nobody advances": func(x m) { x["advance"] = 0 },
		"no final":        func(x m) { x["groups"] = 1 },
		"best of":         func(x m) { x["bestOf"] = 2 },
		"minutes":         func(x m) { x["minutes"] = 0 },
		"time":            func(x m) { x["startsAt"] = "straks" },
		"name":            func(x m) { x["name"] = " " },
	} {
		x := tourInput(1, 2, 1, ids...)
		change(x)
		if got := admin.call(400, "POST", "/api/admin/tournaments", x)["error"]; got == nil {
			t.Error(name)
		}
	}
	if n := len(admin.call(200, "GET", "/api/admin/state", nil)["tournaments"].([]any)); n != 1 {
		t.Errorf("%d tournaments: a refused one was kept", n)
	}
	admin.call(409, "PUT", "/api/admin/games", m{"games": []m{}}) // has a tournament
}

func TestGroupRanking(t *testing.T) {
	win := func(a, b int64, sa, sb int) tourMatch {
		x := tourMatch{Stage: stageGroup, Group: 1, A: a, B: b, Status: "done", Winner: "a", ScoreA: sa, ScoreB: sb}
		if sb > sa {
			x.Winner = "b"
		}
		return x
	}
	tr := &tournament{Groups: 1, Advance: 2, Teams: []tourTeam{{ID: 1, Group: 1, Seed: 1}, {ID: 2, Group: 1, Seed: 2}, {ID: 3, Group: 1, Seed: 3}, {ID: 4, Group: 1, Seed: 4}}}
	rank := func(ms ...tourMatch) (s string) {
		for _, r := range tr.group(1, ms).Rows {
			s += fmt.Sprint(r.Team)
		}
		return
	}
	// 2 and 3 are level on wins; 3 won their match, although 2 has a better balance.
	if got := rank(win(1, 2, 2, 0), win(1, 3, 2, 0), win(1, 4, 2, 0), win(3, 2, 2, 1), win(2, 4, 2, 0), win(4, 3, 2, 0), win(3, 4, 1, 0)); got[:1] != "1" || strings.Index(got, "3") > strings.Index(got, "2") {
		t.Errorf("got %s", got)
	}
	// A circle of three: the balance decides.
	if got := rank(win(1, 2, 2, 1), win(2, 3, 2, 0), win(3, 1, 2, 1), win(1, 4, 2, 0), win(2, 4, 2, 0), win(3, 4, 2, 0)); got != "2134" {
		t.Errorf("got %s", got)
	}
	tr.Teams[1].Out = outInGroup
	if got := rank(win(2, 1, 2, 0), win(2, 3, 2, 0)); got[3:] != "2" {
		t.Errorf("someone who stopped is not last: %s", got)
	}
}

func TestLateRoundsAreNotInThePast(t *testing.T) {
	tr := &tournament{StartsAt: "2027-02-19T20:00", Minutes: 30}
	at := func(h, m int) time.Time { return time.Date(2027, 2, 19, h, m, 10, 0, time.Local) }
	for _, x := range []struct {
		round int
		now   time.Time
		want  string
	}{{2, at(12, 0), "2027-02-19T21:00"}, {2, at(21, 42), "2027-02-19T21:45"}, {2, at(21, 45), "2027-02-19T21:45"}, {0, at(22, 0), "2027-02-19T20:00"}} {
		if got := tr.startOf(x.round, x.now); got != x.want {
			t.Errorf("round %d at %v: %s, want %s", x.round, x.now, got, x.want)
		}
	}
}
