package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func costOf(title string, cents int, equal bool, shares ...m) m {
	return m{"title": title, "cents": cents, "equal": equal, "shares": shares}
}

func part(id, cents int) m { return m{"id": id, "cents": cents} }

// debts gives the open debts as "from>to:cents", with places in ids for names.
func debts(c *client, path string, ids []int) string {
	c.t.Helper()
	nr := map[float64]int{}
	for i, id := range ids {
		nr[float64(id)] = i
	}
	out := []string{}
	for _, d := range c.call(200, "GET", path, nil)["open"].([]any) {
		d := d.(m)
		out = append(out, fmt.Sprintf("%d>%d:%v", nr[d["from"].(float64)], nr[d["to"].(float64)], d["cents"]))
	}
	return strings.Join(out, " ")
}

func TestSplitEqually(t *testing.T) {
	for _, c := range []struct {
		cents int64
		n     int
	}{{1000, 3}, {1, 1}, {7, 7}, {maxCostCents, 17}, {101, 100}} {
		var sum, low, high int64 = 0, maxCostCents, 0
		for _, s := range splitEqually(c.cents, make([]int64, c.n)) {
			sum += s.Cents
			low, high = min(low, s.Cents), max(high, s.Cents)
		}
		if sum != c.cents || high-low > 1 {
			t.Errorf("%d over %d: sum %d, from %d to %d", c.cents, c.n, sum, low, high)
		}
	}
}

func TestCosts(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor, tank, pixel, muis := login(t, h, codes[0]), login(t, h, codes[1]), login(t, h, codes[2]), login(t, h, codes[3])
	const url, manage = "/api/costs", "/api/admin/costs"

	noor.call(200, "POST", url, costOf("Pizza", 1000, true, part(ids[0], 0), part(ids[1], 0), part(ids[2], 0)))
	if got := debts(admin, manage, ids); got != "1>0:333 2>0:333" {
		t.Fatalf("got %s", got)
	}
	// Money that goes both ways is taken together.
	tank.call(200, "POST", url, costOf("Cola", 500, false, part(ids[0], 400), part(ids[2], 100)))
	if got := debts(admin, manage, ids); got != "2>0:333 2>1:100 0>1:67" {
		t.Fatalf("got %s", got)
	}

	// A player sees only what they are part of.
	if got := debts(tank, url, ids); got != "2>1:100 0>1:67" {
		t.Errorf("got %s", got)
	}
	if s, _ := json.Marshal(muis.call(200, "GET", url, nil)); strings.Contains(string(s), "Pizza") || !strings.Contains(string(s), `"costs":[]`) || !strings.Contains(string(s), `"open":[]`) {
		t.Errorf("an outsider sees %s", s)
	}
	if c := pixel.call(200, "GET", "/api/me", nil)["costs"].(m); c["owe"] != 433.0 || c["get"] != 0.0 || c["currency"] != "EUR" {
		t.Errorf("got %v", c)
	}
	at(t, h, lanAddr, lanHost).call(401, "GET", url, nil)
	noor.call(403, "GET", manage, nil)

	// Only the one who gets the money ticks it off, and only the amount of now.
	paid := func(from, to, cents int) m { return m{"edition": 1, "from": ids[from], "to": ids[to], "cents": cents} }
	pixel.call(403, "POST", url+"/paid", paid(2, 0, 333))
	if e := noor.call(409, "POST", url+"/paid", paid(2, 0, 300))["error"]; e != "cost_changed" {
		t.Errorf("got %v", e)
	}
	noor.call(200, "POST", url+"/paid", paid(2, 0, 333))
	noor.call(409, "POST", url+"/paid", paid(2, 0, 333)) // a double tap
	admin.call(200, "POST", manage+"/paid", paid(0, 1, 67))
	if got := debts(admin, manage, ids); got != "2>1:100" {
		t.Errorf("got %s", got)
	}
	id := noor.call(200, "GET", url, nil)["paid"].([]any)[1].(m)["id"]
	pixel.call(404, "DELETE", fmt.Sprintf("%s/paid/%v", url, id), nil)
	noor.call(200, "DELETE", fmt.Sprintf("%s/paid/%v", url, id), nil)
	if got := debts(admin, manage, ids); got != "2>0:333 2>1:100" {
		t.Errorf("got %s", got)
	}

	// Only the payer or the organiser changes a cost. Others are told nothing.
	change := costOf("Pizza's", 1200, true, part(ids[0], 0), part(ids[1], 0), part(ids[2], 0))
	tank.call(403, "PUT", url+"/1", change)
	muis.call(404, "PUT", url+"/1", change)
	muis.call(404, "DELETE", url+"/1", nil)
	noor.call(200, "PUT", url+"/1", change)
	// Tank got 67 back already, and now owes 400 - 400 + 67.
	if got := debts(admin, manage, ids); got != "2>0:400 2>1:100 1>0:67" {
		t.Errorf("got %s", got)
	}
	noor.call(200, "DELETE", url+"/1", nil)
	admin.call(200, "DELETE", manage+"/2", nil)
	if got := debts(admin, manage, ids); got != "1>0:67" { // what was paid too much comes back
		t.Errorf("got %s", got)
	}
}

func TestCostsRefusesMistakes(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor := login(t, h, codes[0])
	a, b := part(ids[0], 500), part(ids[1], 500)
	for _, c := range []struct {
		status int
		want   string
		in     m
	}{
		{400, "empty", costOf(" ", 1000, true, a, b)},
		{400, "cost_amount", costOf("x", 0, true, a, b)},
		{400, "cost_amount", costOf("x", -5, true, a, b)},
		{400, "cost_amount", costOf("x", 1, true, a, b)},
		{400, "cost_amount", costOf("x", maxCostCents+1, true, a, b)},
		{400, "cost_who", costOf("x", 1000, true)},
		{400, "cost_who", costOf("x", 1000, true, a)},
		{400, "cost_sum", costOf("x", 1001, false, a, b)},
		{400, "cost_sum", costOf("x", 1000, false, part(ids[0], 1500), part(ids[1], -500))},
		{400, "bad_request", costOf("x", 1000, true, a, b, b)},
		{409, "player_gone", costOf("x", 1000, true, a, part(999, 0))},
	} {
		if got := noor.call(c.status, "POST", "/api/costs", c.in)["error"]; got != c.want {
			t.Errorf("%v: got %v, want %s", c.in, got, c.want)
		}
	}
	// A player cannot say that someone else paid; the organiser can.
	in := costOf("x", 1000, true, a, b)
	in["payer"] = ids[1]
	noor.call(200, "POST", "/api/costs", in)
	if got := debts(admin, "/api/admin/costs", ids); got != "1>0:500" {
		t.Errorf("got %s", got)
	}
	admin.call(200, "POST", "/api/admin/costs", in)
	if got := debts(admin, "/api/admin/costs", ids); got != "" {
		t.Errorf("got %s", got)
	}
	in["payer"] = 999
	admin.call(409, "POST", "/api/admin/costs", in)

	admin.call(200, "PUT", "/api/admin/costs/currency", m{"currency": "CHF"})
	admin.call(400, "PUT", "/api/admin/costs/currency", m{"currency": "<b>"})
	if got := noor.call(200, "GET", "/api/costs", nil)["currency"]; got != "CHF" {
		t.Errorf("got %v", got)
	}
}

func TestCostOfFood(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	noor.call(200, "POST", "/api/food", m{"title": "Frituur", "minutes": 0, "menu": nil})
	split := func() any { return noor.call(200, "GET", "/api/food", nil)["rounds"].([]any)[0].(m)["split"] }
	in := costOf("Frituur", 900, true, part(ids[0], 0), part(ids[1], 0))
	in["food"] = 7
	tank.call(404, "POST", "/api/costs", in)
	in["food"] = 1
	if split() != false {
		t.Error("paid too early")
	}
	tank.call(200, "POST", "/api/costs", in)
	if e := noor.call(409, "POST", "/api/costs", in)["error"]; e != "cost_food_twice" || split() != true {
		t.Errorf("got %v", e)
	}
	noor.call(200, "DELETE", "/api/food/1", nil)
	if got := debts(admin, "/api/admin/costs", ids); got != "0>1:450" {
		t.Errorf("the cost went with the order: %s", got)
	}
}

func TestLeavingKeepsAmountsWithoutName(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	in := costOf("Zaal", 900, true, part(ids[0], 0), part(ids[1], 0), part(ids[2], 0))
	noor.call(200, "POST", "/api/costs", in)
	tank.call(200, "DELETE", "/api/me", nil)
	s, _ := json.Marshal(noor.call(200, "GET", "/api/costs", nil))
	if strings.Contains(string(s), "Tank") || debts(noor, "/api/costs", ids) != "1>0:300 2>0:300" {
		t.Errorf("got %s", s)
	}
	noor.call(200, "PUT", "/api/costs/1", in) // it can still be corrected
	noor.call(409, "POST", "/api/costs", in)  // but not used for something new
	admin.call(200, "POST", "/api/admin/costs/paid", m{"edition": 1, "from": ids[1], "to": ids[0], "cents": 300})
}

func TestDebtsOfAnEarlierEdition(t *testing.T) {
	a, h := newApp(t)
	admin, ids, codes := setUp(t, h)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	const url, manage = "/api/costs", "/api/admin/costs"
	in := costOf("Zaal", 900, true, part(ids[0], 0), part(ids[1], 0), part(ids[2], 0))
	noor.call(200, "POST", url, in)
	admin.call(200, "POST", "/api/admin/editions", m{"name": "Zomer", "from": "2027-07-01", "to": "2027-07-03", "place": "", "after": 1, "players": ids[:2]})

	if got := debts(noor, url, ids); got != "1>0:300 2>0:300" {
		t.Errorf("got %s", got)
	}
	if n, err := a.store.openDebts(1); n != 2 || err != nil {
		t.Errorf("got %d %v", n, err)
	}
	warned := func() string {
		out := ""
		for _, e := range admin.call(200, "GET", "/api/admin/state", nil)["editions"].([]any) {
			out += fmt.Sprintf("%v:%v ", e.(m)["name"], e.(m)["debts"])
		}
		return out
	}
	if got := warned(); !strings.Contains(got, "Winter:2 ") {
		t.Errorf("no warning before deleting: %s", got)
	}
	x := tank.call(200, "GET", url, nil)["costs"].([]any)[0].(m)
	if x["title"] != "Zaal" || x["mine"] != false || x["edition"] != 1.0 {
		t.Errorf("got %v", x)
	}
	noor.call(404, "PUT", url+"/1", costOf("Zaal", 900, true, part(ids[0], 0), part(ids[1], 0))) // an old cost is fixed
	noor.call(409, "POST", url, in)                                                              // Pixel does not take part any more
	noor.call(200, "POST", url, costOf("Friet", 1000, true, part(ids[0], 0), part(ids[1], 0)))
	if got := debts(admin, manage, ids); got != "1>0:500 1>0:300 2>0:300" { // not added up
		t.Errorf("got %s", got)
	}
	for _, i := range []int{1, 2} {
		noor.call(200, "POST", url+"/paid", m{"edition": 1, "from": ids[i], "to": ids[0], "cents": 300})
	}
	if s, _ := json.Marshal(noor.call(200, "GET", url, nil)["costs"]); strings.Contains(string(s), "Zaal") {
		t.Errorf("a settled edition is still listed: %s", s)
	}
	if n, _ := a.store.openDebts(1); n != 0 {
		t.Errorf("%d left", n)
	}
	if got := warned(); strings.Contains(got, "Winter:2") || !strings.Contains(got, "Zomer:1 ") {
		t.Errorf("got %s", got)
	}
	admin.call(200, "DELETE", "/api/admin/editions/1", m{"name": "Winter"})
	if got := debts(admin, manage, ids); got != "1>0:500" {
		t.Errorf("got %s", got)
	}
}
