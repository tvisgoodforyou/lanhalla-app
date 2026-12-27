package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func inDays(n int) string { return time.Now().AddDate(0, 0, n).Format(time.DateOnly) }

// signupParty is a LAN party next week, four players, with sign-ups open.
func signupParty(t *testing.T, places int) (a *App, h http.Handler, admin *client, ids []int, codes []string, key string) {
	a, h, admin, ids, codes = openParty(t)
	admin.call(200, "PUT", "/api/admin/edition", m{"name": "Winter", "from": inDays(7), "to": inDays(9), "place": "Garage"})
	openSignup(admin, places)
	key = signupOf(admin)["set"].(m)["key"].(string)
	return
}

func openSignup(admin *client, places int) {
	admin.t.Helper()
	admin.call(200, "PUT", "/api/admin/signup", m{"open": true, "until": inDays(6), "places": places, "ask": m{"days": true, "games": true, "note": true}})
}

func signupOf(admin *client) m { return admin.call(200, "GET", "/api/admin/state", nil)["signup"].(m) }

func signupRow(t *testing.T, admin *client, name string) m {
	t.Helper()
	for _, x := range signupOf(admin)["list"].([]any) {
		if x.(m)["name"] == name {
			return x.(m)
		}
	}
	t.Fatalf("%s did not sign up", name)
	return nil
}

func form(key, name string) m {
	return m{"key": key, "asMe": false, "name": name, "days": []string{inDays(8), inDays(7)}, "games": "CS2", "note": "noten"}
}

func signUp(c *client, key, name string) string {
	c.t.Helper()
	return c.call(200, "POST", "/api/signup", form(key, name))["token"].(string)
}

func statusOf(c *client, token string) any {
	c.t.Helper()
	mine := c.call(200, "POST", "/api/signup/look", m{"key": "", "tokens": []string{token}})["mine"].([]any)
	if len(mine) == 0 {
		return nil
	}
	return mine[0].(m)["status"]
}

func TestSignupFromLinkToCode(t *testing.T) {
	_, h, admin, _, _, key := signupParty(t, 0)
	c := atHome(t, h, "203.0.113.5")
	token := signUp(c, key, "Vos")
	row := signupRow(t, admin, "Vos")
	if row["days"] != inDays(7)+","+inDays(8) || row["games"] != "CS2" || row["note"] != "noten" || row["status"] != "new" {
		t.Errorf("wrong row: %v", row)
	}
	c.call(409, "POST", "/api/signup/claim", m{"token": token}) // nobody said yes
	if len(admin.call(200, "GET", "/api/admin/state", nil)["players"].([]any)) != 4 {
		t.Error("a player before anyone approved")
	}
	if got := admin.call(200, "POST", "/api/admin/signup/approve", m{"ids": []any{row["id"]}}); len(got["codes"].([]any)) != 0 {
		t.Errorf("the admin sees the code: %v", got)
	}
	if s := statusOf(c, token); s != "approved" {
		t.Errorf("status %v", s)
	}
	got := c.call(200, "POST", "/api/signup/claim", m{"token": token})
	if c.call(200, "GET", "/api/me", nil)["me"].(m)["name"] != "Vos" {
		t.Error("not logged in")
	}
	login(t, h, got["code"].(string))
	atHome(t, h, "203.0.113.6").call(404, "POST", "/api/signup/claim", m{"token": token}) // only once
	if s := statusOf(c, token); s != nil {
		t.Errorf("the secret still works: %v", s)
	}
}

// What a stranger learns: nothing without the key, and never about others.
func TestSignupTellsNothing(t *testing.T) {
	_, h, admin, _, codes, key := signupParty(t, 0)
	c := atHome(t, h, "203.0.113.5")
	for _, k := range []string{"", "x", key + "x", strings.ToLower(key)} {
		out := c.call(200, "POST", "/api/signup/look", m{"key": k, "tokens": []string{"", "x"}})
		if out["open"] != false || out["edition"] != nil || out["key"] != false {
			t.Errorf("key %q shows %v", k, out)
		}
		c.call(403, "POST", "/api/signup", form(k, "Vos"))
	}
	signUp(c, key, "Vos")
	// The same answer for a name that is free, of a player, or signed up already.
	for _, name := range []string{"Uil", "Noor", "Vos"} {
		if out := c.call(200, "POST", "/api/signup", form(key, name)); len(out) != 1 || out["token"] == "" {
			t.Errorf("%s: %v", name, out)
		}
	}
	w := c.raw("POST", "/api/signup/look", "application/json", []byte(`{"key":"`+key+`","tokens":[]}`))
	for _, secret := range []string{"Garage", "Vos", "Noor", "noten", "announcement"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Errorf("a stranger sees %q", secret)
		}
	}
	// Only for admins, and what people wrote is not for players or a screen.
	c.call(401, "POST", "/api/admin/signup/approve", m{"ids": []int{1}})
	noor := login(t, h, codes[0])
	noor.call(403, "POST", "/api/admin/signup/approve", m{"ids": []int{1}})
	if b := noor.raw("GET", "/api/me", "", nil).Body.String(); strings.Contains(b, "noten") || strings.Contains(b, "Vos") || strings.Contains(b, key) {
		t.Error("a player sees the sign-ups")
	}
	if b := c.raw("GET", "/api/public", "", nil).Body.String(); strings.Contains(b, key) || strings.Contains(b, "signup") {
		t.Error("the login page tells about the sign-ups")
	}
	co := atHome(t, h, "203.0.113.9")
	coAdmin(t, admin, co, "Mede")
	if len(signupOf(co)["list"].([]any)) != 4 {
		t.Error("another admin cannot help")
	}
}

// Typing the name of a player must never give access to that account.
func TestSignupCannotTakeAnAccount(t *testing.T) {
	_, h, admin, ids, codes, key := signupParty(t, 0)
	c := atHome(t, h, "203.0.113.5")
	admin.call(200, "POST", "/api/admin/editions", m{"after": 1, "name": "Zomer", "from": inDays(7), "to": inDays(9), "place": "", "players": []int{}})
	openSignup(admin, 0)
	key = signupOf(admin)["set"].(m)["key"].(string)
	token := signUp(c, key, " nOOr ")
	row := signupRow(t, admin, "nOOr")
	if row["taken"] != true {
		t.Error("the admin is not warned")
	}
	if e := admin.call(409, "POST", "/api/admin/signup/approve", m{"ids": []any{row["id"]}})["error"]; e != "signup_name" {
		t.Errorf("got %v", e)
	}
	c.call(409, "POST", "/api/signup/claim", m{"token": token})
	admin.call(200, "PUT", "/api/admin/signups/"+num(row["id"]), m{"name": "Noor2"})
	admin.call(200, "POST", "/api/admin/signup/approve", m{"ids": []any{row["id"]}})
	c.call(200, "POST", "/api/signup/claim", m{"token": token})
	if name := c.call(200, "GET", "/api/me", nil)["me"].(m)["name"]; name != "Noor2" {
		t.Errorf("logged in as %v", name)
	}

	// The real one signs up with their own login, and keeps their code.
	noor := login(t, h, codes[0])
	if noor.call(200, "GET", "/api/me", nil)["signup"] != true {
		t.Error("no way to sign up")
	}
	me := form("", "Iemand anders")
	me["asMe"] = true
	c.call(409, "POST", "/api/signup", me) // takes part already
	noor.call(200, "POST", "/api/signup", me)
	noor.call(409, "POST", "/api/signup", me)
	row = signupRow(t, admin, "Noor")
	noor.call(200, "POST", "/api/signup/withdraw", m{"token": ""})
	noor.call(200, "POST", "/api/signup", me)
	row = signupRow(t, admin, "Noor")
	admin.call(200, "POST", "/api/admin/signup/approve", m{"ids": []any{row["id"]}})
	if x := signupRow(t, admin, "Noor"); int(x["player"].(float64)) != ids[0] || x["status"] != "approved" {
		t.Errorf("wrong player: %v", x)
	}
	login(t, h, codes[0])
}

func TestSignupWaitingList(t *testing.T) {
	_, h, admin, ids, _, key := signupParty(t, 5)
	c := atHome(t, h, "203.0.113.5")
	first, second := signUp(c, key, "Een"), signUp(c, key, "Twee")
	if a, b := statusOf(c, first), statusOf(c, second); a != "new" || b != "waiting" {
		t.Errorf("%v and %v", a, b)
	}
	if c.call(200, "POST", "/api/signup/look", m{"key": key, "tokens": []string{}})["full"] != true {
		t.Error("the page does not say that it is full")
	}
	out := admin.call(200, "POST", "/api/admin/signup/approve", m{"ids": []any{signupRow(t, admin, "Een")["id"], signupRow(t, admin, "Twee")["id"]}})
	if out["left"] != 1.0 {
		t.Errorf("got %v", out)
	}
	two := signupRow(t, admin, "Twee")["id"]
	if e := admin.call(409, "POST", "/api/admin/signup/approve", m{"ids": []any{two}})["error"]; e != "signup_full" {
		t.Errorf("got %v", e)
	}
	// A place comes free: the next one moves up by itself.
	admin.call(200, "DELETE", fmt.Sprintf("/api/admin/players/%d", ids[3]), nil)
	if s := statusOf(c, second); s != "new" {
		t.Errorf("still %v", s)
	}
	admin.call(200, "POST", "/api/admin/signup/approve", m{"ids": []any{two}})
}

func TestSignupRefuseAndWithdraw(t *testing.T) {
	a, h, admin, _, _, key := signupParty(t, 0)
	c := atHome(t, h, "203.0.113.5")
	token := signUp(c, key, "Vos")
	id := num(signupRow(t, admin, "Vos")["id"])
	admin.call(200, "POST", "/api/admin/signups/"+id+"/refuse", m{})
	if row := signupRow(t, admin, "Vos"); row["note"] != "" || row["days"] != "" || row["games"] != "" {
		t.Errorf("kept too much: %v", row)
	}
	if statusOf(c, token) != "refused" {
		t.Error("the person does not see the answer")
	}
	atHome(t, h, "203.0.113.6").call(409, "POST", "/api/signup/withdraw", m{"token": "x"})
	c.call(200, "POST", "/api/signup/withdraw", m{"token": token})
	var n int
	if a.store.db.QueryRow("SELECT COUNT(*) FROM signups").Scan(&n); n != 0 {
		t.Errorf("%d left", n)
	}

	// A new link stops the old one, not the people who are in already.
	token = signUp(c, key, "Uil")
	admin.call(200, "POST", "/api/admin/signup/key", m{})
	c.call(403, "POST", "/api/signup", form(key, "Das"))
	if statusOf(c, token) != "new" {
		t.Error("the own link stopped too")
	}
	// A new code from the organiser stops the link of that person.
	row := signupRow(t, admin, "Uil")
	admin.call(200, "POST", "/api/admin/signup/approve", m{"ids": []any{row["id"]}})
	admin.call(409, "DELETE", "/api/admin/signups/"+num(row["id"]), nil)
	admin.call(200, "POST", "/api/admin/players/"+num(signupRow(t, admin, "Uil")["player"])+"/code", m{})
	c.call(404, "POST", "/api/signup/claim", m{"token": token})
}

func TestSignupClosed(t *testing.T) {
	a, h, admin, _, _, key := signupParty(t, 0)
	c := atHome(t, h, "203.0.113.5")
	ask := m{"days": false, "games": false, "note": false}
	for _, x := range []m{
		{"open": true, "until": inDays(-1), "places": 0, "ask": ask},
		{"open": true, "until": inDays(10), "places": 0, "ask": ask},
		{"open": true, "until": "x", "places": 0, "ask": ask},
		{"open": true, "until": inDays(6), "places": -1, "ask": ask},
		{"open": true, "until": inDays(6), "places": 201, "ask": ask},
	} {
		admin.call(400, "PUT", "/api/admin/signup", x)
	}
	// What is not asked is not kept either.
	admin.call(200, "PUT", "/api/admin/signup", m{"open": true, "until": inDays(0), "places": 0, "ask": ask})
	signUp(c, key, "Vos")
	if row := signupRow(t, admin, "Vos"); row["note"] != "" || row["days"] != "" || row["games"] != "" {
		t.Errorf("kept %v", row)
	}
	// The last day has passed.
	if _, err := a.store.db.Exec("UPDATE signup_settings SET until = ?", inDays(-1)); err != nil {
		t.Fatal(err)
	}
	c.call(403, "POST", "/api/signup", form(key, "Uil"))
	openSignup(admin, 0)
	for name, change := range map[string]func(m){
		"no days":    func(x m) { x["days"] = []string{} },
		"other day":  func(x m) { x["days"] = []string{inDays(20)} },
		"no name":    func(x m) { x["name"] = " " },
		"long name":  func(x m) { x["name"] = strings.Repeat("x", 25) },
		"long note":  func(x m) { x["note"] = strings.Repeat("x", 201) },
		"odd letter": func(x m) { x["name"] = "Vos\u202e" },
	} {
		x := form(key, "Uil")
		change(x)
		if w := c.raw("POST", "/api/signup", "application/json", mustJSON(x)); w.Code != 400 {
			t.Errorf("%s gave %d", name, w.Code)
		}
	}
	admin.call(200, "PUT", "/api/admin/signup", m{"open": false, "until": inDays(6), "places": 0, "ask": ask})
	c.call(403, "POST", "/api/signup", form(key, "Uil"))
	c.header.Set("Origin", "https://evil.example")
	if w := c.raw("POST", "/api/signup", "application/json", mustJSON(form(key, "Uil"))); w.Code != 403 {
		t.Errorf("another website gave %d", w.Code)
	}
}

func TestSignupSpam(t *testing.T) {
	a, h, admin, _, _, key := signupParty(t, 0)
	c := atHome(t, h, "203.0.113.5")
	for i := range 10 {
		signUp(c, key, fmt.Sprint("Vos", i))
	}
	c.call(429, "POST", "/api/signup", form(key, "Nog een"))
	signUp(atHome(t, h, "203.0.113.6"), key, "Uil")
	for i := range maxSignups - 11 {
		if _, err := a.store.db.Exec("INSERT INTO signups (edition_id, name, name_key, via, created) VALUES (1, ?1, ?1, 'link', '')", fmt.Sprint("x", i)); err != nil {
			t.Fatal(err)
		}
	}
	atHome(t, h, "203.0.113.7").call(409, "POST", "/api/signup", form(key, "Te veel"))
	if n := len(signupOf(admin)["list"].([]any)); n != maxSignups {
		t.Errorf("%d rows", n)
	}
}

func TestSignupList(t *testing.T) {
	_, h, admin, _, _, _ := signupParty(t, 0)
	rows := []m{
		{"name": " Vos  van het Bos met een lange naam", "days": "vrijdag, zaterdag", "games": "CS2\nRocket League", "note": "noten\u0000"},
		{"name": "Uil", "days": "", "games": "", "note": ""},
		{"name": "uil", "days": "", "games": "", "note": ""},  // twice in the list
		{"name": "Noor", "days": "", "games": "", "note": ""}, // takes part already
		{"name": " \u202e", "days": "", "games": "", "note": ""},
	}
	load := func(want int, rows []m) m { return admin.call(want, "POST", "/api/admin/signup/list", m{"rows": rows}) }
	if out := load(200, rows); out["added"] != 2.0 || out["skipped"] != 3.0 {
		t.Errorf("got %v", out)
	}
	if out := load(200, rows); out["added"] != 0.0 {
		t.Errorf("loading again: %v", out)
	}
	vos := signupRow(t, admin, "Vos van het Bos met een")
	if vos["games"] != "CS2 Rocket League" || vos["note"] != "noten" || vos["days"] != "vrijdag, zaterdag" {
		t.Errorf("wrong row: %v", vos)
	}
	out := admin.call(200, "POST", "/api/admin/signup/approve", m{"ids": []any{vos["id"], signupRow(t, admin, "Uil")["id"]}})
	codes := out["codes"].([]any)
	if len(codes) != 2 {
		t.Fatalf("got %v", out)
	}
	if name := login(t, h, codes[1].(m)["code"].(string)).call(200, "GET", "/api/me", nil)["me"].(m)["name"]; name != "Uil" {
		t.Errorf("logged in as %v", name)
	}
	load(400, []m{})
	load(400, make([]m, maxSignupRows+1))
	long := make([]m, maxSignupRows)
	for i := range long {
		long[i] = m{"name": fmt.Sprint("Speler ", i), "days": strings.Repeat("é", 120), "games": strings.Repeat("é", 120), "note": strings.Repeat("é", 200)}
	}
	if out := load(200, long); out["added"] != 200.0 {
		t.Errorf("a full list: %v", out)
	}
}

// A player from an earlier edition who is on a list keeps the same account.
func TestSignupListOldPlayer(t *testing.T) {
	_, h, admin, ids, codes, _ := signupParty(t, 0)
	admin.call(200, "POST", "/api/admin/editions", m{"after": 1, "name": "Zomer", "from": inDays(7), "to": inDays(9), "place": "", "players": []int{}})
	admin.call(200, "POST", "/api/admin/signup/list", m{"rows": []m{{"name": "tank", "days": "", "games": "", "note": ""}}})
	out := admin.call(200, "POST", "/api/admin/signup/approve", m{"ids": []any{signupRow(t, admin, "tank")["id"]}})
	if len(out["codes"].([]any)) != 0 || int(signupRow(t, admin, "tank")["player"].(float64)) != ids[1] {
		t.Errorf("got %v", out)
	}
	login(t, h, codes[1])
}

func TestSignupsAreErased(t *testing.T) {
	a, h, admin, ids, _, key := signupParty(t, 0)
	count := func() (n int) {
		a.store.db.QueryRow("SELECT COUNT(*) FROM signups").Scan(&n)
		return
	}
	c := atHome(t, h, "203.0.113.5")
	signUp(c, key, "Vos")
	if a.eraseSignups(inDays(9)); count() != 1 {
		t.Error("gone on the last day itself")
	}
	if a.eraseSignups(inDays(10)); count() != 0 {
		t.Error("still there after the LAN party")
	}
	signUp(c, key, "Vos")
	admin.call(200, "POST", "/api/admin/signup/approve", m{"ids": []any{signupRow(t, admin, "Vos")["id"]}})
	admin.call(200, "DELETE", "/api/admin/players/"+num(signupRow(t, admin, "Vos")["player"]), nil)
	if count() != 0 {
		t.Error("still there after deleting the player")
	}
	signUp(c, key, "Uil")
	admin.call(200, "POST", "/api/admin/editions", m{"after": 1, "name": "Zomer", "from": inDays(20), "to": inDays(21), "place": "", "players": ids})
	if count() != 0 {
		t.Error("still there in the next edition")
	}
	c.call(403, "POST", "/api/signup", form(key, "Das"))
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
