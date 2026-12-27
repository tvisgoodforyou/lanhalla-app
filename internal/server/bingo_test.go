package server

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func startBingo(admin *client, size int, word string) {
	admin.t.Helper()
	texts := []string{}
	for i := range size*size + 2 {
		texts = append(texts, fmt.Sprintf("%s %d", word, i))
	}
	admin.call(200, "POST", "/api/admin/bingo/tasks", m{"texts": texts})
	admin.call(200, "PUT", "/api/admin/bingo", m{"size": size, "running": true})
}

func bingoCardOf(c *client) (tasks []float64, marked []bool, texts []string) {
	c.t.Helper()
	for _, x := range c.call(200, "GET", "/api/bingo", nil)["card"].([]any) {
		cell := x.(m)
		tasks = append(tasks, cell["task"].(float64))
		marked = append(marked, cell["marked"] != "")
		texts = append(texts, cell["text"].(string))
	}
	return
}

func TestBingo(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor, tank, pixel := login(t, h, codes[0]), login(t, h, codes[1]), login(t, h, codes[2])

	if got := admin.call(409, "PUT", "/api/admin/bingo", m{"size": 3, "running": true})["error"]; got != "bingo_few" {
		t.Errorf("started without tasks: %v", got)
	}
	if tasks, _, _ := bingoCardOf(noor); len(tasks) != 0 {
		t.Error("a card before the start")
	}
	startBingo(admin, 3, "Taak")
	admin.call(409, "PUT", "/api/admin/bingo", m{"size": 4, "running": true}) // it already runs

	card, _, _ := bingoCardOf(noor)
	again, _, _ := bingoCardOf(noor)
	if len(card) != 9 || !slices.Equal(card, again) {
		t.Fatalf("the card is not fixed: %v %v", card, again)
	}
	other, _, _ := bingoCardOf(tank)

	// Someone else has to have seen it, and nobody can touch another card.
	noor.call(400, "POST", "/api/bingo/mark", m{"task": card[0], "witness": ids[0]})
	noor.call(400, "POST", "/api/bingo/mark", m{"task": card[0], "witness": 999})
	noor.call(409, "POST", "/api/bingo/mark", m{"task": 999, "witness": ids[1]})
	noor.call(200, "POST", "/api/bingo/mark", m{"task": card[0], "witness": ids[1]})
	noor.call(409, "POST", "/api/bingo/mark", m{"task": card[0], "witness": ids[1]})
	pixel.call(409, "POST", "/api/bingo/undo", m{"player": ids[0], "task": card[0]})
	if _, marked, _ := bingoCardOf(noor); !marked[0] {
		t.Fatal("not ticked, or a stranger took the tick away")
	}
	if n := len(tank.call(200, "GET", "/api/bingo", nil)["seen"].([]any)); n != 1 {
		t.Errorf("the witness sees %d ticks", n)
	}
	tank.call(200, "POST", "/api/bingo/undo", m{"player": ids[0], "task": card[0]})
	if _, marked, _ := bingoCardOf(noor); marked[0] {
		t.Error("the witness could not take it away")
	}

	// The first full line counts, also when someone else has more ticks.
	for _, pos := range []int{0, 1, 3, 5, 7} {
		tank.call(200, "POST", "/api/bingo/mark", m{"task": other[pos], "witness": ids[0]})
	}
	for _, pos := range []int{2, 4, 6} {
		noor.call(200, "POST", "/api/bingo/mark", m{"task": card[pos], "witness": ids[1]})
	}
	first := noor.call(200, "GET", "/api/bingo", nil)["standing"].([]any)[0].(m)
	if first["player"].(m)["name"] != "Noor" || first["bingo"] == "" || first["full"] != "" {
		t.Errorf("wrong first place: %v", first)
	}
	tv := at(t, h, lanAddr, lanHost)
	tv.header = http.Header{"Authorization": {"Bearer " + admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)}}
	if b := tv.call(200, "GET", "/api/screen", nil)["bingo"].(m); b["player"].(m)["name"] != "Noor" {
		t.Errorf("the big screen shows %v", b)
	}

	// Removing a task: what was done stays, and what was not is replaced.
	admin.call(200, "DELETE", fmt.Sprintf("/api/admin/bingo/tasks/%v", card[2]), nil)
	after, marked, _ := bingoCardOf(noor)
	if after[2] != card[2] || !marked[2] {
		t.Error("a task that was done disappeared")
	}
	undone := slices.IndexFunc(other, func(x float64) bool { return x == card[2] })
	if now, marked, _ := bingoCardOf(tank); undone >= 0 && !marked[undone] && now[undone] == card[2] {
		t.Error("a removed task is still open on a card")
	}
	admin.call(200, "DELETE", fmt.Sprintf("/api/admin/bingo/tasks/%v", card[0]), nil)
	for _, c := range []*client{noor, tank} {
		tasks, _, _ := bingoCardOf(c)
		slices.Sort(tasks)
		if len(slices.Compact(tasks)) != 9 {
			t.Error("a task is twice on a card")
		}
	}
	if got := admin.call(409, "DELETE", fmt.Sprintf("/api/admin/bingo/tasks/%v", card[1]), nil)["error"]; got != "bingo_keep" {
		t.Errorf("got %v", got)
	}

	admin.call(200, "PUT", fmt.Sprintf("/api/admin/bingo/tasks/%v", card[1]), m{"text": "Nieuwe woorden"})
	if _, _, texts := bingoCardOf(noor); texts[1] != "Nieuwe woorden" {
		t.Error("the words on the card did not change")
	}
	admin.call(400, "PUT", fmt.Sprintf("/api/admin/bingo/tasks/%v", card[1]), m{"text": strings.Repeat("x", 81)})
	admin.call(409, "POST", "/api/admin/bingo/tasks", m{"texts": []string{"nieuwe WOORDEN"}})
	admin.call(200, "POST", "/api/admin/bingo/undo", m{"player": ids[0], "task": card[4]})
	for _, c := range []string{"GET", "PUT"} {
		noor.call(403, c, "/api/admin/bingo", m{"size": 3, "running": false})
	}
	at(t, h, lanAddr, lanHost).call(401, "GET", "/api/bingo", nil)

	admin.call(200, "PUT", "/api/admin/bingo", m{"size": 3, "running": false})
	if tasks, _, _ := bingoCardOf(noor); len(tasks) != 0 {
		t.Error("the card is still there after stopping")
	}
	if n := len(admin.call(200, "GET", "/api/admin/bingo", nil)["tasks"].([]any)); n != 9 {
		t.Errorf("%d tasks left", n)
	}
}

func TestBingoLines(t *testing.T) {
	for _, size := range []int{3, 4} {
		lines := bingoLines(size)
		if len(lines) != 2*size+2 {
			t.Fatalf("%d lines", len(lines))
		}
		for _, line := range lines {
			cells := make([]bingoCell, size*size)
			for i := range cells {
				cells[i].pos = i
			}
			for i, pos := range line {
				if bingoScore(size, cells).Bingo != "" {
					t.Error("bingo too early")
				}
				cells[pos].Marked = fmt.Sprint(i + 1)
			}
			if row := bingoScore(size, cells); row.Bingo != fmt.Sprint(size) || row.Done != size || row.Full != "" {
				t.Errorf("line %v: %+v", line, row)
			}
		}
	}
}

func TestReadyBingoTasks(t *testing.T) {
	a, _ := newApp(t)
	b, err := fs.ReadFile(a.static, "bingo.json")
	if err != nil {
		t.Fatal(err)
	}
	var tasks [][]string
	if err := json.Unmarshal(b, &tasks); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, row := range tasks {
		if len(row) != 5 {
			t.Errorf("%v has %d languages", row, len(row))
		}
		for i, x := range row {
			if _, err := cleanText(x, maxBingoText, true); err != nil || seen[fmt.Sprint(i, x)] {
				t.Errorf("%q: %v, or twice", x, err)
			}
			seen[fmt.Sprint(i, x)] = true
		}
	}
	if len(tasks) < 20 {
		t.Errorf("only %d tasks", len(tasks))
	}
}

func eggsOf(c *client) map[string]m {
	c.t.Helper()
	out := map[string]m{}
	for _, x := range c.call(200, "GET", "/api/me", nil)["eggs"].(m)["found"].([]any) {
		out[x.(m)["key"].(string)] = x.(m)
	}
	return out
}

func TestEggs(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	if len(eggsOf(noor)) != 0 {
		t.Fatal("found something before the start")
	}
	noor.call(200, "POST", "/api/eggs", m{"key": "logo"})
	noor.call(200, "POST", "/api/eggs", m{"key": "logo"})
	for _, key := range []string{"bingo", "streak", "x", ""} { // only the server gives these
		noor.call(400, "POST", "/api/eggs", m{"key": key})
	}
	if got := eggsOf(noor); len(got) != 1 || got["logo"]["fresh"] != true || got["logo"]["edition"] != "Winter" {
		t.Errorf("got %v", got)
	}
	tank.call(200, "POST", "/api/eggs/seen", m{"keys": []string{"logo"}})
	if eggsOf(noor)["logo"]["fresh"] != true {
		t.Error("someone else marked it as seen")
	}
	noor.call(200, "POST", "/api/eggs/seen", m{"keys": []string{"logo"}})
	if eggsOf(noor)["logo"]["fresh"] != false {
		t.Error("it is told again")
	}

	noor.call(200, "PUT", "/api/me/clan", m{"clan": "Noob"})
	startBingo(admin, 3, "Taak")
	card, _, _ := bingoCardOf(noor)
	for _, task := range card {
		noor.call(200, "POST", "/api/bingo/mark", m{"task": task, "witness": ids[1]})
	}
	mine := eggsOf(noor)
	for _, key := range []string{"noob", "bingo", "fullcard"} {
		if mine[key] == nil {
			t.Errorf("%s was not found: %v", key, mine)
		}
	}
	if got := eggsOf(tank); len(got) != 1 || got["witness"] == nil {
		t.Errorf("the witness has %v", got)
	}
	// It is for good, and others only see how many.
	noor.call(200, "PUT", "/api/me/clan", m{"clan": ""})
	if eggsOf(noor)["noob"] == nil {
		t.Error("an achievement disappeared")
	}
	if b := tank.raw("GET", "/api/me", "", nil).Body.String(); strings.Contains(b, `"noob"`) || strings.Contains(b, eggTexts["logo"].Title[0]) {
		t.Error("a player sees what someone else found, or what is still secret")
	}
	at(t, h, lanAddr, lanHost).call(401, "POST", "/api/eggs", m{"key": "logo"})
}

func TestEggHonours(t *testing.T) {
	a, h := newApp(t)
	admin, _, codes := setUp(t, h)
	noor := login(t, h, codes[0])
	noor.call(200, "POST", "/api/eggs", m{"key": "logo"})
	noor.call(200, "POST", "/api/eggs", m{"key": "ship"})
	e, _ := a.store.edition()
	list, err := eggHonours(a.store, e.ID)
	if err != nil || len(list) != 1 || list[0].Player.Name != "Noor" || list[0].Count != 2 || list[0].Code != "" || list[0].Title != "" {
		t.Errorf("got %v %v", list, err)
	}
	noor.call(200, "GET", "/api/me", nil)
	noor.call(200, "DELETE", "/api/me", nil)
	if list, _ = eggHonours(a.store, e.ID); len(list) != 0 {
		t.Errorf("still there after deleting the account: %v", list)
	}
	admin.call(200, "GET", "/api/admin/state", nil)
}

func TestEggRules(t *testing.T) {
	won := func(id, ms int, w string) match {
		return match{Status: "done", BestOf: 1, Winner: w, FinishedAt: fmt.Sprintf("%03d", ms), A: []player{{ID: int64(id)}}, B: []player{{ID: 99}}}
	}
	rule := func(key string) func(*eggFacts) (bool, error) {
		return eggList[slices.IndexFunc(eggList, func(x egg) bool { return x.key == key })].found
	}
	for _, c := range []struct {
		key, results string
		want         bool
	}{
		{"streak", "wlww", false}, {"streak", "lwww", true},
		{"comeback", "llwl", false}, {"comeback", "wlllw", true},
		{"keepgoing", "llll", false}, {"keepgoing", "lllll", true}, {"keepgoing", "llllwl", false},
	} {
		f := &eggFacts{p: &player{ID: 1}}
		for i, r := range c.results {
			f.matches = append(f.matches, won(1, i, map[rune]string{'w': "a", 'l': "b"}[r]))
		}
		slices.Reverse(f.matches) // the order of the list does not matter
		if got, _ := rule(c.key)(f); got != c.want {
			t.Errorf("%s after %s: %v", c.key, c.results, got)
		}
	}
	for when, want := range map[string]bool{
		"2027-02-19 04:00": false, "2027-02-20 02:59": false, "2027-02-20 03:00": true,
		"2027-02-22 04:59": true, "2027-02-22 05:00": false, "2027-02-23 04:00": false,
	} {
		at, _ := time.Parse("2006-01-02 15:04", when)
		if got, _ := rule("night")(&eggFacts{edition: &edition{From: "2027-02-19", To: "2027-02-21"}, now: at}); got != want {
			t.Errorf("%s: %v", when, got)
		}
	}
	for _, x := range eggList {
		text, ok := eggTexts[x.key]
		if !ok || text.Icon == "" || slices.Contains(text.Title[:], "") || slices.Contains(text.Text[:], "") {
			t.Errorf("%s has no complete text", x.key)
		}
	}
	if len(eggTexts) != len(eggList) {
		t.Errorf("%d texts for %d rules", len(eggTexts), len(eggList))
	}
}

func TestBingoAndEggsOff(t *testing.T) {
	h, admin, _, codes := party(t)
	noor := login(t, h, codes[0])
	startBingo(admin, 3, "Taak")
	noor.call(200, "POST", "/api/eggs", m{"key": "logo"})
	card, _, _ := bingoCardOf(noor)
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"bingo", "eggs"}})
	noor.call(403, "GET", "/api/bingo", nil)
	admin.call(403, "GET", "/api/admin/bingo", nil)
	noor.call(403, "POST", "/api/eggs", m{"key": "ship"})
	if me := noor.call(200, "GET", "/api/me", nil); me["bingo"] != nil || me["eggs"] != nil {
		t.Error("a part that is off still shows")
	}
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{}})
	if again, _, _ := bingoCardOf(noor); !slices.Equal(card, again) || eggsOf(noor)["logo"] == nil {
		t.Error("the data did not come back")
	}
}
