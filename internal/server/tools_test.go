package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func newDraw(kind string, players []int, options []string, teams int) m {
	return m{"kind": kind, "title": "Test", "players": players, "options": options, "teams": teams}
}

func latestDraw(c *client, path string) m {
	c.t.Helper()
	return c.call(200, "GET", path, nil)["draws"].([]any)[0].(m)
}

func TestWheel(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor := login(t, h, codes[0])

	hits := map[int]int{}
	for range 80 {
		r := noor.call(200, "POST", "/api/draws", newDraw("pick", ids[:2], []string{"Gast"}, 0))
		hits[int(r["winner"].(float64))]++
		d := latestDraw(noor, "/api/draws")
		for i, e := range d["entries"].([]any) {
			if (e.(m)["group"].(float64) == 1) != (i == int(r["winner"].(float64))) {
				t.Fatalf("the wheel would stop at the wrong name: %v %v", r, d)
			}
		}
	}
	for i := range 3 { // each misses with a chance of 1 in 10^14
		if hits[i] == 0 {
			t.Errorf("entry %d never won: %v", i, hits)
		}
	}
	if n := len(noor.call(200, "GET", "/api/draws", nil)["draws"].([]any)); n != keptDraws {
		t.Errorf("%d draws kept", n)
	}

	admin.call(200, "POST", "/api/admin/draws", newDraw("teams", ids, []string{"Gast"}, 2))
	sizes := map[float64]int{}
	for _, e := range latestDraw(admin, "/api/admin/draws")["entries"].([]any) {
		sizes[e.(m)["group"].(float64)]++
	}
	if len(sizes) != 2 || sizes[1]+sizes[2] != 5 || max(sizes[1], sizes[2]) != 3 {
		t.Errorf("unfair teams: %v", sizes)
	}

	for want, in := range map[string]m{
		"draw_few":      newDraw("pick", ids[:1], nil, 0),
		"draw_teams":    newDraw("teams", ids[:2], nil, 3),
		"draw_lots_few": newDraw("lots", ids[:2], nil, 0),
		"bad_request":   newDraw("x", ids, nil, 0),
		"name_taken":    newDraw("pick", nil, []string{"Pizza", "pizza"}, 0),
		"bad_text":      newDraw("pick", nil, []string{"a", "b\u202e"}, 0),
	} {
		if got := admin.call(400, "POST", "/api/admin/draws", in)["error"]; got != want {
			t.Errorf("got %v, want %s", got, want)
		}
	}
	admin.call(400, "POST", "/api/admin/draws", newDraw("pick", []int{ids[0], ids[0]}, nil, 0))
	admin.call(409, "POST", "/api/admin/draws", newDraw("pick", []int{ids[0], 999}, nil, 0))

	// Nobody but the organiser can remove a result.
	id := latestDraw(noor, "/api/draws")["id"]
	noor.call(404, "DELETE", fmt.Sprintf("/api/draws/%v", id), nil)
	noor.call(403, "DELETE", fmt.Sprintf("/api/admin/draws/%v", id), nil)
	at(t, h, lanAddr, lanHost).call(401, "GET", "/api/draws", nil)
	admin.call(200, "DELETE", fmt.Sprintf("/api/admin/draws/%v", id), nil)
}

func TestSecretNames(t *testing.T) {
	h, admin, ids, codes := party(t)
	admin.call(200, "POST", "/api/admin/draws", newDraw("lots", ids, nil, 0))
	got := map[string]bool{}
	names := []string{"Noor", "Tank", "Pixel", "Muis"}
	for i, code := range codes {
		d := latestDraw(login(t, h, code), "/api/draws")
		you := d["you"].(m)["name"].(string)
		if you == names[i] {
			t.Errorf("%s drew their own name", you)
		}
		got[you] = true
		delete(d, "you")
		for _, e := range d["entries"].([]any) {
			if e.(m)["group"] != 0.0 || len(e.(m)) != 2 {
				t.Errorf("an entry says too much: %v", e)
			}
		}
	}
	if len(got) != 4 {
		t.Errorf("not everyone was drawn: %v", got)
	}
	if d := latestDraw(admin, "/api/admin/draws"); d["you"] != nil {
		t.Errorf("the organiser sees %v", d["you"])
	}
	late := admin.call(200, "POST", "/api/admin/players", m{"name": "Laat"})["code"].(string)
	if d := latestDraw(login(t, h, late), "/api/draws"); d["you"] != nil {
		t.Error("someone who does not take part sees a name")
	}
}

func TestScreenShowsOnlyDrawsOfOrganiser(t *testing.T) {
	h, admin, ids, codes := party(t)
	tv := at(t, h, lanAddr, lanHost)
	tv.header = http.Header{"Authorization": {"Bearer " + admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)}}
	login(t, h, codes[0]).call(200, "POST", "/api/draws", newDraw("pick", ids, nil, 0))
	if d := tv.call(200, "GET", "/api/screen", nil)["draw"]; d != nil {
		t.Errorf("the screen shows a draw of a player: %v", d)
	}
	admin.call(200, "POST", "/api/admin/draws", newDraw("lots", ids, nil, 0))
	if d := tv.call(200, "GET", "/api/screen", nil)["draw"].(m); d["kind"] != "lots" || d["you"] != nil {
		t.Errorf("got %v", d)
	}
}

func TestFood(t *testing.T) {
	h, admin, _, codes := party(t)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	noor.call(200, "POST", "/api/food", m{"title": "Frituur", "minutes": 30, "menu": []string{"Grote friet", " ", "grote friet", "Cola"}})
	if e := noor.call(409, "POST", "/api/food", m{"title": "Nog een", "minutes": 0, "menu": nil})["error"]; e != "food_one" {
		t.Errorf("got %v", e)
	}
	round := func(c *client, base string) m {
		return c.call(200, "GET", base, nil)["rounds"].([]any)[0].(m)
	}
	r := round(tank, "/api/food")
	path := fmt.Sprintf("/api/food/%v", r["id"])
	if len(r["menu"].([]any)) != 2 || r["mine"] != false || r["open"] != true {
		t.Errorf("got %v", r)
	}
	if len(tank.call(200, "GET", "/api/me", nil)["food"].([]any)) != 1 {
		t.Error("the front page does not show the open order")
	}
	noor.call(200, "PUT", path+"/line", m{"item": "Grote friet", "qty": 1})
	tank.call(200, "PUT", path+"/line", m{"item": "grote FRIET", "qty": 1})
	tank.call(200, "PUT", path+"/line", m{"item": "Grote friet", "qty": 3})
	tank.call(200, "PUT", path+"/line", m{"item": "Cola", "qty": 1})
	tank.call(200, "PUT", path+"/line", m{"item": "cola", "qty": 0})
	for _, q := range []int{-1, 21} {
		tank.call(400, "PUT", path+"/line", m{"item": "Cola", "qty": q})
	}
	lines, _ := json.Marshal(round(admin, "/api/admin/food")["lines"])
	if s := string(lines); strings.Count(s, "qty") != 2 || !strings.Contains(s, `"player":"Tank"`) || !strings.Contains(s, `"qty":3`) {
		t.Errorf("got %s", s)
	}
	for i := range maxOrderLines - 1 {
		tank.call(200, "PUT", path+"/line", m{"item": fmt.Sprint("snack ", i), "qty": 1})
	}
	tank.call(409, "PUT", path+"/line", m{"item": "te veel", "qty": 1})

	// Only the one who started it, or the organiser, can close and delete it.
	tank.call(403, "PUT", path+"/open", m{"open": false})
	tank.call(403, "DELETE", path, nil)
	at(t, h, lanAddr, lanHost).call(401, "PUT", path+"/line", m{"item": "Cola", "qty": 1})
	noor.call(200, "PUT", path+"/open", m{"open": false})
	if e := tank.call(409, "PUT", path+"/line", m{"item": "Cola", "qty": 1})["error"]; e != "food_closed" {
		t.Errorf("got %v", e)
	}
	admin.call(200, "PUT", strings.Replace(path, "/api", "/api/admin", 1)+"/open", m{"open": true})
	tank.call(200, "PUT", path+"/line", m{"item": "snack 1", "qty": 2})

	// Someone who leaves takes their order along.
	tank.call(200, "DELETE", "/api/me", nil)
	if s, _ := json.Marshal(round(noor, "/api/food")); strings.Contains(string(s), "snack") {
		t.Errorf("still there: %s", s)
	}
	noor.call(200, "DELETE", path, nil)
	noor.call(404, "DELETE", path, nil)
}

func TestFoodClosesByItself(t *testing.T) {
	a, h := newApp(t)
	admin, _, codes := setUp(t, h)
	noor := login(t, h, codes[0])
	admin.call(200, "POST", "/api/admin/food", m{"title": "Pizza", "minutes": 30, "menu": nil})
	noor.call(200, "PUT", "/api/food/1/line", m{"item": "Margherita", "qty": 1})
	soon := stamp(time.Now().Add(60 * time.Millisecond))
	if _, err := a.store.db.Exec("UPDATE food_rounds SET ends_at = ?", soon); err != nil {
		t.Fatal(err)
	}
	page := a.hub.join(remoteIP(&http.Request{RemoteAddr: lanAddr}), 0, false)
	if err := a.watchAllFood(); err != nil { // as after a restart
		t.Fatal(err)
	}
	select {
	case <-page.changed:
	case <-time.After(5 * time.Second):
		t.Fatal("open pages are not told")
	}
	noor.call(409, "PUT", "/api/food/1/line", m{"item": "Margherita", "qty": 2})
	if len(noor.call(200, "GET", "/api/me", nil)["food"].([]any)) != 0 {
		t.Error("the front page still shows it")
	}
}

func TestLeavingErasesDraws(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor := login(t, h, codes[0])
	noor.call(200, "POST", "/api/draws", newDraw("pick", ids, []string{"GEHEIM"}, 0))
	noor.call(200, "POST", "/api/draws", newDraw("lots", ids, nil, 0))
	noor.call(200, "DELETE", "/api/me", nil)
	list := admin.call(200, "GET", "/api/admin/draws", nil)["draws"].([]any)
	s, _ := json.Marshal(list)
	if len(list) != 1 || strings.Contains(string(s), "GEHEIM") || strings.Contains(string(s), "Noor") {
		t.Errorf("got %s", s)
	}
	gone := slices.ContainsFunc(codes[1:], func(c string) bool {
		return latestDraw(login(t, h, c), "/api/draws")["you"].(m)["deleted"] == true
	})
	if !gone {
		t.Error("nobody is told that the name they drew has left")
	}
}

func TestDrawNews(t *testing.T) {
	old := drawQuiet
	t.Cleanup(func() { drawQuiet = old })
	h, admin, ids, codes := party(t)
	noor, other := login(t, h, codes[0]), login(t, h, codes[1])
	news := func(c *client) []any {
		t.Helper()
		list, _ := c.call(200, "GET", "/api/me", nil)["draws"].([]any)
		return list
	}

	admin.call(200, "POST", "/api/admin/draws", newDraw("teams", ids[:2], nil, 2))
	if n := news(noor); len(n) != 0 {
		t.Errorf("shown while the wheel still turns: %v", n)
	}
	drawQuiet = 0
	time.Sleep(2 * time.Millisecond)
	if n := news(noor); len(n) != 1 || n[0].(m)["group"].(float64) == 0 {
		t.Errorf("no team: %v", n)
	}
	if n := news(login(t, h, codes[2])); len(n) != 0 {
		t.Errorf("a draw between others: %v", n)
	}

	noor.call(200, "POST", "/api/draws", newDraw("pick", ids[:2], nil, 0))
	admin.call(200, "POST", "/api/admin/draws", newDraw("lots", ids, nil, 0))
	time.Sleep(2 * time.Millisecond)
	if n := news(noor); len(n) != 2 {
		t.Errorf("own draw is no news: %v", n)
	}
	n := news(other)
	if len(n) != 3 || n[0].(m)["kind"] != "lots" || n[0].(m)["name"] != "" || n[1].(m)["name"] == "" {
		t.Errorf("wrong news, or a secret name: %v", n)
	}
	if _, told := n[0].(m)["you"]; told {
		t.Error("the secret name is on the first page")
	}

	// Between things: news for everyone from the organiser, not from a player.
	admin.call(200, "POST", "/api/admin/draws", newDraw("pick", nil, []string{"Pizza", "Friet"}, 0))
	noor.call(200, "POST", "/api/draws", newDraw("pick", nil, []string{"Rood", "Blauw"}, 0))
	time.Sleep(2 * time.Millisecond)
	if n := news(other); len(n) != newsDraws || (n[0].(m)["name"] != "Pizza" && n[0].(m)["name"] != "Friet") {
		t.Errorf("wrong news: %v", n)
	}

	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"wheel"}})
	if n := news(other); n != nil {
		t.Errorf("the part is off: %v", n)
	}
}

func TestFoodOrdered(t *testing.T) {
	h, admin, _, codes := party(t)
	noor, other := login(t, h, codes[0]), login(t, h, codes[1])
	admin.call(200, "POST", "/api/admin/food", m{"title": "Pizza", "minutes": 0, "menu": []string{"Margherita"}})
	id := noor.call(200, "GET", "/api/me", nil)["food"].([]any)[0].(m)["id"]
	noor.call(200, "PUT", fmt.Sprintf("/api/food/%v/line", id), m{"item": "Margherita", "qty": 1})
	if n := noor.call(200, "GET", "/api/me", nil)["ordered"].([]any); len(n) != 1 || n[0] != id {
		t.Errorf("not seen as ordered: %v", n)
	}
	if n := other.call(200, "GET", "/api/me", nil)["ordered"].([]any); len(n) != 0 {
		t.Errorf("the order of someone else: %v", n)
	}
}
