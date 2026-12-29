package server

import (
	"database/sql"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The parts together: what one of them does must not break or show another.

// rowCounts lists how much there is of everything.
func rowCounts(t *testing.T, s *Store) string {
	t.Helper()
	names, err := query(s, func(r *sql.Rows, n *string) error { return r.Scan(n) },
		"SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT IN ('sessions', 'admin_sessions', 'sqlite_sequence') ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	out := ""
	for _, name := range names {
		var n int
		if err := s.db.QueryRow("SELECT COUNT(*) FROM " + name).Scan(&n); err != nil {
			t.Fatal(err)
		}
		out += fmt.Sprintln(name, n)
	}
	return out
}

func TestBackupHoldsEveryPart(t *testing.T) {
	a, h := newApp(t)
	admin, _, _, _ := fillParty(t, a.store, h)
	before := rowCounts(t, a.store)
	for _, table := range []string{"game_votes", "game_vote_ballots", "guesses", "songs", "trials", "trial_times", "quiz_questions", "quiz_answers", "recaps", "recap_players", "recap_photos", "recap_blunders", "recap_off"} {
		if strings.Contains(before, "\n"+table+" 0\n") || !strings.Contains(before, "\n"+table+" ") {
			t.Errorf("nothing in %s to test with", table)
		}
	}
	name := admin.call(200, "POST", "/api/admin/backups", nil)["name"].(string)
	admin.call(200, "DELETE", "/api/admin/players/2", nil)
	admin.call(200, "DELETE", "/api/admin/trials/1", nil)
	if rowCounts(t, a.store) == before {
		t.Fatal("nothing changed")
	}
	admin.call(200, "POST", "/api/admin/backups/"+name+"/restore", nil)
	if after := rowCounts(t, a.store); after != before {
		t.Errorf("not everything is back:\n%s\n%s", before, after)
	}
}

func TestEveryPartOffAndOnAgain(t *testing.T) {
	a, h := newApp(t)
	admin, noor, _, _ := fillParty(t, a.store, h)
	tv := at(t, h, lanAddr, lanHost)
	bearer(tv, admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string))
	pages := func(when string) {
		t.Helper()
		for path, c := range map[string]*client{"/api/admin/state": admin, "/api/me": noor, "/api/screen": tv} {
			if w := c.raw("GET", path, "", nil); w.Code != 200 {
				t.Errorf("%s: %s gave %d %s", when, path, w.Code, w.Body)
			}
		}
	}
	count := func() string { return rowCounts(t, a.store) }
	before := count()
	all := []string{}
	for name := range parts {
		all = append(all, name)
		admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{name}})
		pages(name + " off")
		for _, path := range parts[name] {
			c := noor
			if strings.HasPrefix(path, "/api/admin/") {
				c = admin
			}
			if w := c.raw("GET", path, "", nil); w.Code != 403 || !strings.Contains(w.Body.String(), "part_off") {
				t.Errorf("%s off: %s gave %d", name, path, w.Code)
			}
		}
	}
	admin.call(200, "PUT", "/api/admin/parts", m{"off": all})
	pages("everything off")
	for path, c := range map[string]*client{"/api/me": noor, "/api/screen": tv} {
		text := c.raw("GET", path, "", nil).Body.String()
		for _, secret := range []string{"GEHEIMlied", "GEHEIMvraag", "GEHEIMparcours"} {
			if strings.Contains(text, secret) {
				t.Errorf("everything off: %s still has %s", path, secret)
			}
		}
	}
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{}})
	pages("everything on")
	if after := count(); after != before {
		t.Errorf("turning parts off and on changed the data:\n%s\n%s", before, after)
	}
}

// Every address in the program needs the right person.
func TestEveryAddressIsGuarded(t *testing.T) {
	a, h := newApp(t)
	_, noor, _, _ := fillParty(t, a.store, h)
	stranger, onPC := at(t, h, lanAddr, lanHost), at(t, h, pcAddr, pcHost)
	route := regexp.MustCompile(`HandleFunc\("([A-Z]+) (/api/[^"]*)", a\.(player|asPlayer|admin|asAdmin)\(`)
	seen := 0
	for _, f := range []string{"music.go", "nextgame.go", "guesses.go", "trials.go", "quiz.go", "recap.go"} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		hits := route.FindAllStringSubmatch(string(src), -1)
		if all := strings.Count(string(src), "HandleFunc("); f != "recap.go" && len(hits) != all { // the big screen has a key of its own
			t.Errorf("%s: %d of %d addresses are guarded", f, len(hits), all)
		}
		for _, x := range hits {
			path := strings.ReplaceAll(x[2], "{id}", "1")
			seen++
			if w := stranger.raw(x[1], path, "application/json", []byte("{}")); w.Code != 401 && w.Code != 403 {
				t.Errorf("a stranger: %s %s gave %d", x[1], path, w.Code)
			}
			if w := onPC.raw(x[1], path, "application/json", []byte("{}")); w.Code != 401 {
				t.Errorf("on the PC without a password: %s %s gave %d", x[1], path, w.Code)
			}
			if strings.HasPrefix(path, "/api/admin/") {
				if w := noor.raw(x[1], path, "application/json", []byte("{}")); w.Code != 401 && w.Code != 403 {
					t.Errorf("a player: %s %s gave %d", x[1], path, w.Code)
				}
			} else if strings.Contains(strings.ToLower(x[3]), "admin") {
				t.Errorf("%s is for admins but is not under /api/admin/", path)
			}
		}
	}
	if seen < 40 {
		t.Errorf("only %d addresses were found", seen)
	}
}

func TestRecapHasTheOtherParts(t *testing.T) {
	_, h, admin, ids, codes := fullRecap(t)
	noor, pixel := login(t, h, codes[0]), login(t, h, codes[2])
	admin.call(200, "POST", "/api/admin/matches", m{"gameId": 1, "bestOf": 1, "startsAt": "2026-02-20T20:00", "a": []int{ids[0]}, "b": []int{ids[1]}})
	last := 0
	for _, x := range admin.call(200, "GET", "/api/admin/state", nil)["matches"].([]any) {
		last = max(last, int(x.(m)["id"].(float64)))
	}
	pixel.call(200, "PUT", fmt.Sprintf("/api/guesses/%d", last), m{"side": "a"})
	noor.call(200, "POST", fmt.Sprintf("/api/matches/%d/start", last), m{})
	admin.call(200, "PUT", fmt.Sprintf("/api/admin/matches/%d/score", last), m{"a": 1, "b": 0})
	admin.call(200, "POST", fmt.Sprintf("/api/admin/matches/%d/confirm", last), m{})

	admin.call(200, "POST", "/api/admin/trials", newTrial(1, "Kronkelweg", false))
	admin.call(200, "POST", "/api/admin/trials/1/times", m{"player": ids[0], "ms": 60000})
	startQuiz(admin, "Vraag")
	answerQuiz(noor, 200, 1)
	moveQuiz(admin, 200, "close")

	part := func(name string) string {
		return asText(admin.call(200, "GET", "/api/admin/recap", nil)["recap"].(m)[name])
	}
	if strings.Contains(part("trials"), "Kronkelweg") || strings.Contains(part("fun"), "quiz") {
		t.Error("a winner before it is over")
	}
	moveQuiz(admin, 200, "stop")
	admin.call(200, "PUT", "/api/admin/trials/1/closed", m{"on": true})
	if !strings.Contains(part("trials"), "Kronkelweg") || !strings.Contains(part("fun"), `"quiz"`) || !strings.Contains(part("fun"), `"guesses"`) {
		t.Errorf("missing: %s %s", part("trials"), part("fun"))
	}
	if strings.Contains(part("trials")+part("fun"), "Noor") || strings.Contains(part("fun"), "Pixel") {
		t.Error("a name that nobody picked")
	}
	admin.call(200, "PUT", "/api/admin/recap", pick("everyone", 0, true))
	if !strings.Contains(part("trials"), "Noor") || !strings.Contains(part("fun"), "Noor") || !strings.Contains(part("fun"), "Pixel") {
		t.Errorf("the names are missing: %s %s", part("trials"), part("fun"))
	}
	noor.call(200, "PUT", "/api/recap/off", m{"on": true})
	if strings.Contains(part("trials")+part("fun"), "Noor") {
		t.Error("Noor stays out of it")
	}
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"trials", "quiz", "guesses"}})
	if part("trials") != "[]" || part("fun") != "[]" {
		t.Error("parts that are off are in it")
	}
}
