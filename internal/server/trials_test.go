package server

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func newTrial(game int, track string, ladder bool) m {
	return m{"gameId": game, "track": track, "note": "Drie rondes", "needPhoto": false, "ladder": ladder}
}

func sendTime(want int, c *client, trial, ms int, photo []byte) string {
	c.t.Helper()
	w := c.raw("POST", fmt.Sprintf("/api/trials/%d/time?ms=%d", trial, ms), "application/octet-stream", photo)
	if w.Code != want {
		c.t.Fatalf("time %d gave %d %s, want %d", ms, w.Code, w.Body, want)
	}
	return w.Body.String()
}

// standing writes the approved times of a trial as "1 Noor 61000, ...".
func standing(c *client, path string, trial int) string {
	c.t.Helper()
	out := []string{}
	for _, x := range c.call(200, "GET", path, nil)["trials"].([]any) {
		if x.(m)["id"] != float64(trial) {
			continue
		}
		for _, r := range x.(m)["times"].([]any) {
			out = append(out, fmt.Sprintf("%v %v %v", r.(m)["pos"], r.(m)["player"].(m)["name"], r.(m)["ms"]))
		}
	}
	return strings.Join(out, ", ")
}

func waiting(c *client) []any {
	c.t.Helper()
	list, _ := c.call(200, "GET", "/api/admin/state", nil)["trialsWaiting"].([]any)
	return list
}

func approve(admin *client) {
	admin.t.Helper()
	for _, x := range waiting(admin) {
		admin.call(200, "POST", fmt.Sprintf("/api/admin/trial-times/%v/approve", x.(m)["id"]), m{})
	}
}

func TestTrialTimesNeedApproval(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	admin.call(200, "POST", "/api/admin/trials", newTrial(1, "Zomer 01", false))

	sendTime(200, noor, 1, 61000, nil)
	if got := standing(noor, "/api/me", 1); got != "" {
		t.Errorf("a time counts before it is approved: %s", got)
	}
	old := waiting(admin)[0].(m)["id"]
	sendTime(200, noor, 1, 60500, testPhoto(3000, 40)) // replaces the first
	admin.call(409, "POST", fmt.Sprintf("/api/admin/trial-times/%v/approve", old), m{})
	list := waiting(admin)
	if len(list) != 1 || list[0].(m)["ms"] != 60500.0 || list[0].(m)["photo"] != true {
		t.Fatalf("waiting: %v", list)
	}
	path := fmt.Sprintf("/api/admin/trial-times/%v", list[0].(m)["id"])
	w := admin.raw("GET", path+"/photo", "", nil)
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" || bytes.Contains(w.Body.Bytes(), []byte("GEHEIM")) {
		t.Errorf("photo gave %d, or still has its notes", w.Code)
	}
	// Players approve nothing and see no photo or time that waits.
	noor.call(403, "POST", path+"/approve", m{})
	noor.call(403, "GET", path+"/photo", nil)
	noor.call(403, "POST", "/api/admin/trials/1/times", m{"player": ids[0], "ms": 1})
	at(t, h, pcAddr, pcHost).call(401, "POST", path+"/approve", m{})
	if got := tank.call(200, "GET", "/api/me", nil); len(got["myTrials"].([]any)) != 0 || strings.Contains(fmt.Sprint(got), "60500") {
		t.Error("someone else sees the time that waits")
	}

	admin.call(200, "POST", path+"/approve", m{})
	admin.call(404, "GET", path+"/photo", nil) // gone once it was looked at
	if got := standing(tank, "/api/me", 1); got != "1 Noor 60500" {
		t.Errorf("got %q", got)
	}
	if got := sendTime(409, noor, 1, 60500, nil); !strings.Contains(got, "trial_slower") {
		t.Error(got)
	}

	// A refused time leaves the last good one alone.
	sendTime(200, noor, 1, 1000, nil)
	path = fmt.Sprintf("/api/admin/trial-times/%v", waiting(admin)[0].(m)["id"])
	admin.call(409, "DELETE", path, nil)
	admin.call(200, "POST", path+"/refuse", m{})
	admin.call(409, "POST", path+"/approve", m{})
	if mine := noor.call(200, "GET", "/api/me", nil)["myTrials"].([]any); len(mine) != 1 || mine[0].(m)["refused"] != true {
		t.Errorf("mine: %v", mine)
	}
	noor.call(200, "DELETE", "/api/trials/1/time", nil)
	noor.call(409, "DELETE", "/api/trials/1/time", nil) // never the approved one
	if got := standing(noor, "/api/me", 1); got != "1 Noor 60500" {
		t.Errorf("got %q", got)
	}

	// The organiser fills in a better time while a slower one still waits.
	sendTime(200, noor, 1, 60000, nil)
	id := waiting(admin)[0].(m)["id"]
	admin.call(200, "POST", "/api/admin/trials/1/times", m{"player": ids[1], "ms": 59000})
	admin.call(200, "POST", fmt.Sprintf("/api/admin/trial-times/%v/approve", id), m{})
	admin.call(200, "POST", "/api/admin/trials/1/times", m{"player": ids[2], "ms": 60000})
	if got := standing(noor, "/api/me", 1); got != "1 Tank 59000, 2 Noor 60000, 2 Pixel 60000" {
		t.Errorf("got %q", got)
	}
}

func TestTrialInput(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor := login(t, h, codes[0])
	for key, value := range map[string]any{"track": " ", "note": strings.Repeat("x", 201), "gameId": "1"} {
		in := newTrial(1, "X", false)
		in[key] = value
		admin.call(400, "POST", "/api/admin/trials", in)
	}
	admin.call(404, "POST", "/api/admin/trials", newTrial(9, "X", false))
	noor.call(403, "POST", "/api/admin/trials", newTrial(1, "X", false))
	in := newTrial(1, "X", false)
	in["needPhoto"] = true
	admin.call(200, "POST", "/api/admin/trials", in)
	if got := sendTime(400, noor, 1, 5000, nil); !strings.Contains(got, "trial_photo") {
		t.Error(got)
	}
	for _, b := range [][]byte{[]byte("<svg onload=alert(1)>"), testGif(2)} {
		sendTime(400, noor, 1, 5000, b)
	}
	for _, ms := range []int{0, -5, maxTrialTime} {
		sendTime(400, noor, 1, ms, testPhoto(60, 40))
		admin.call(400, "POST", "/api/admin/trials/1/times", m{"player": ids[0], "ms": ms})
	}
	noor.call(400, "POST", "/api/trials/1/time?ms=1e3", nil)
	noor.call(400, "POST", "/api/trials/1/time", nil)
	sendTime(404, noor, 2, 5000, testPhoto(60, 40))
	sendTime(200, noor, 1, 5000, testPhoto(60, 40))
	admin.call(200, "PUT", "/api/admin/trials/1/closed", m{"on": true})
	admin.call(409, "PUT", "/api/admin/trials/1/closed", m{"on": true})
	sendTime(409, noor, 1, 4000, testPhoto(60, 40))
	approve(admin) // still possible for what was sent in time
	if got := standing(noor, "/api/me", 1); got != "1 Noor 5000" {
		t.Errorf("got %q", got)
	}
	for range maxTrials - 1 {
		admin.call(200, "POST", "/api/admin/trials", newTrial(1, "X", false))
	}
	admin.call(409, "POST", "/api/admin/trials", newTrial(1, "X", false))

	// Somebody who does not take part cannot send a time.
	admin.call(200, "PUT", fmt.Sprintf("/api/admin/players/%d/takes-part", ids[1]), m{"on": false})
	sendTime(409, login(t, h, codes[1]), 2, 5000, nil)
	admin.call(409, "POST", "/api/admin/trials/2/times", m{"player": ids[1], "ms": 1000})
	admin.call(409, "PUT", fmt.Sprintf("/api/admin/players/%d/takes-part", ids[0]), m{"on": false})
}

func TestTrialsAndTheLadder(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor := login(t, h, codes[0])
	admin.call(200, "POST", "/api/admin/trials", newTrial(1, "Zomer 01", false))
	for i, ms := range []int{60000, 61000, 61000, 62000} {
		admin.call(200, "POST", "/api/admin/trials/1/times", m{"player": ids[i], "ms": ms})
	}
	check := func(noorWant, tank, pixel, muis float64) {
		t.Helper()
		for name, want := range map[string]float64{"Noor": noorWant, "Tank": tank, "Pixel": pixel, "Muis": muis} {
			if got := points(t, noor, name); got != want {
				t.Errorf("%s has %v points, want %v", name, got, want)
			}
		}
	}
	admin.call(200, "PUT", "/api/admin/trials/1/closed", m{"on": true})
	check(0, 0, 0, 0) // not unless the organiser wants it
	admin.call(200, "PUT", "/api/admin/trials/1", newTrial(1, "Zomer 01", true))
	check(3, 2, 2, 0) // the places are 1, 2, 2 and 4
	admin.call(200, "PUT", "/api/admin/trials/1/closed", m{"on": false})
	check(0, 0, 0, 0) // only once it is over
	admin.call(200, "PUT", "/api/admin/trials/1/closed", m{"on": true})
	other := noor.call(200, "GET", "/api/me", nil)["ladders"].(m)["2"].([]any)[0].(m)
	if other["points"] != 0.0 {
		t.Error("the points also count for another game")
	}

	// Alone there is nobody to beat.
	admin.call(200, "POST", "/api/admin/trials", newTrial(1, "Alleen", true))
	admin.call(200, "POST", "/api/admin/trials/2/times", m{"player": ids[3], "ms": 1000})
	admin.call(200, "PUT", "/api/admin/trials/2/closed", m{"on": true})
	check(3, 2, 2, 0)

	// Off: gone from the pages, but the ladder of a finished trial stays.
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"trials"}})
	if me := noor.call(200, "GET", "/api/me", nil); len(me["trials"].([]any)) != 0 || me["myTrials"] != nil {
		t.Error("a part that is off still shows")
	}
	if waiting(admin) != nil || strings.Contains(fmt.Sprint(noor.call(200, "GET", "/api/hall", nil)), "Zomer 01") {
		t.Error("a part that is off still shows")
	}
	admin.call(403, "POST", "/api/admin/trials", newTrial(1, "X", false))
	admin.call(403, "POST", "/api/admin/trial-times/1/approve", m{})
	if got := sendTime(403, noor, 1, 5, nil); !strings.Contains(got, "part_off") {
		t.Error(got)
	}
	check(3, 2, 2, 0)
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{}})

	// Someone who leaves keeps the place, without the name.
	login(t, h, codes[1]).call(200, "DELETE", "/api/me", nil)
	if got := standing(noor, "/api/me", 1); got != "1 Noor 60000, 2  61000, 2 Pixel 61000, 4 Muis 62000" {
		t.Errorf("got %q", got)
	}
	hall := noor.call(200, "GET", "/api/hall", nil)["editions"].([]any)[0].(m)
	if len(hall["ladder"].([]any)) != 4 || !strings.Contains(fmt.Sprint(hall["honours"]), "Rocket League: Zomer 01") {
		t.Errorf("hall: %v", hall)
	}
}

func TestTrialsBelongToTheirEdition(t *testing.T) {
	s, _, h := newApp2(t)
	admin, ids, codes := setUp(t, h)
	noor := login(t, h, codes[0])
	admin.call(200, "POST", "/api/admin/trials", newTrial(1, "Zomer 01", true))
	admin.call(200, "POST", "/api/admin/trials", newTrial(2, "Hinder", false))
	sendTime(200, noor, 1, 60000, testPhoto(60, 40))
	id := waiting(admin)[0].(m)["id"]
	admin.call(200, "POST", "/api/admin/trials/1/times", m{"player": ids[1], "ms": 61000})
	admin.call(200, "POST", "/api/admin/trials/1/times", m{"player": ids[2], "ms": 62000})

	// Results are only for the main organiser to erase, and never by surprise.
	mate := at(t, h, pcAddr, pcHost)
	mate.call(200, "POST", "/api/admin/code", m{"code": admin.call(200, "POST", "/api/admin/admins", m{"name": "Mede"})["code"]})
	mate.call(403, "DELETE", "/api/admin/trials/1", nil)
	mate.call(200, "DELETE", "/api/admin/trials/2", nil)
	admin.call(409, "DELETE", "/api/admin/games/1", m{"matches": 0, "tournaments": 0})
	mate.call(403, "DELETE", "/api/admin/games/1", m{"matches": 0, "tournaments": 0, "trials": 1})

	admin.call(200, "POST", "/api/admin/editions", next("Zomer", 1, ids...))
	if n := len(noor.call(200, "GET", "/api/me", nil)["trials"].([]any)); n != 0 {
		t.Errorf("%d trials in the new edition", n)
	}
	admin.call(409, "POST", fmt.Sprintf("/api/admin/trial-times/%v/approve", id), m{})
	admin.call(404, "PUT", "/api/admin/trials/1/closed", m{"on": false})
	admin.call(404, "DELETE", "/api/admin/trials/1", nil)
	sendTime(404, noor, 1, 5000, nil)
	if got := standing(noor, "/api/editions/1", 1); got != "1 Tank 61000, 2 Pixel 62000" {
		t.Errorf("got %q", got)
	}
	var left int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM trial_times WHERE status <> 'ok' OR photo IS NOT NULL").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d times still wait in an old edition (%v)", left, err)
	}
	admin.call(200, "DELETE", "/api/admin/editions/1", m{"name": "Winter"})
	checkKeys(t, s)

	// A game takes its trials along once the organiser said yes to that.
	state := admin.call(200, "GET", "/api/admin/state", nil)
	game := int(state["games"].([]any)[0].(m)["id"].(float64))
	admin.call(200, "POST", "/api/admin/trials", newTrial(game, "Herfst", false))
	admin.call(200, "POST", "/api/admin/trials/3/times", m{"player": ids[1], "ms": 61000})
	if n := admin.call(200, "GET", "/api/admin/state", nil)["gameTrials"].(m)[fmt.Sprint(game)]; n != 1.0 {
		t.Errorf("gameTrials: %v", n)
	}
	admin.call(200, "DELETE", fmt.Sprintf("/api/admin/games/%d", game), m{"matches": 0, "tournaments": 0, "trials": 1})
	checkKeys(t, s)
}

func TestTrialOnTheBigScreen(t *testing.T) {
	h, admin, ids, codes := party(t)
	admin.call(200, "POST", "/api/admin/trials", newTrial(1, "Zomer 01", false))
	admin.call(200, "POST", "/api/admin/trials/1/times", m{"player": ids[1], "ms": 61000})
	sendTime(200, login(t, h, codes[0]), 1, 12345, nil)
	tv := at(t, h, lanAddr, lanHost)
	tv.header = http.Header{"Authorization": {"Bearer " + admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)}}
	if got := standing(tv, "/api/screen", 1); got != "1 Tank 61000" {
		t.Errorf("got %q", got)
	}
	if strings.Contains(tv.raw("GET", "/api/screen", "", nil).Body.String(), "12345") {
		t.Error("the big screen shows a time that is not approved")
	}
	if strings.Contains(at(t, h, lanAddr, lanHost).raw("GET", "/api/public", "", nil).Body.String(), "Zomer 01") {
		t.Error("anyone can see the trial")
	}
}
