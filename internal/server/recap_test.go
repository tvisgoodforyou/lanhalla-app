package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func pick(what string, id int, on bool) m {
	return m{"edition": 1, "what": what, "id": id, "on": on}
}

func recapText(c *client, path string) string {
	return asText(c.call(200, "GET", path, nil)["recap"])
}

// fullRecap makes a LAN party with something for every part of the recap, where
// nothing is picked yet.
func fullRecap(t *testing.T) (a *App, h http.Handler, admin *client, ids []int, codes []string) {
	_, a, h = newApp2(t)
	admin, ids, codes = setUp(t, h)
	for range 2 {
		win(admin, 1, ids[0], ids[1])
	}
	admin.call(200, "PUT", "/api/admin/edition", m{"name": "Winter", "from": "2020-02-19", "to": "2020-02-21", "place": "Geheime Garage"})
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	addTo(tank, "photo", testPhoto(60, 40))
	addTo(noor, "meme", testPhoto(40, 60))
	noor.call(200, "POST", "/api/shame", m{"about": ids[1], "text": "viel van de stoel"})
	noor.call(200, "POST", "/api/shame", m{"about": ids[1], "text": "gaf muis de schuld"})
	noor.call(200, "POST", newChat(noor, "direct", m{"player": ids[1]})+"/messages", m{"text": "GEHEIMbericht"})
	tank.call(200, "POST", "/api/eggs", m{"key": "logo"})
	admin.call(200, "POST", "/api/admin/awards", m{"preset": "mvp", "title": ""})
	admin.call(200, "PUT", "/api/admin/awards/state", m{"state": "voting"})
	noor.call(200, "PUT", "/api/awards/1/vote", m{"player": ids[1]})
	admin.call(200, "PUT", "/api/admin/awards/state", m{"state": "closed"})
	return
}

func TestRecapOnlyHoldsWhatWasPicked(t *testing.T) {
	_, h, admin, ids, codes := fullRecap(t)
	const url = "/api/admin/recap"
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])

	// At first there are results, but no names, photos or blunders.
	r := admin.call(200, "GET", url, nil)["recap"].(m)
	if r["matches"] != 2.0 || r["photoCount"] != 2.0 || len(r["ladder"].([]any)) != 1 || len(r["champions"].([]any)) != 1 || len(r["photos"].([]any)) != 0 {
		t.Errorf("wrong start: %v", r)
	}
	if text := asText(r); strings.Contains(text, "Noor") || strings.Contains(text, "Tank") || strings.Contains(text, "stoel") || strings.Contains(text, "mvp") {
		t.Errorf("something goes along that nobody picked: %s", text)
	}

	admin.call(200, "PUT", url, pick("name", ids[0], true))
	admin.call(200, "PUT", url, pick("name", ids[0], true)) // a second click changes nothing
	for id := 1; id <= 2; id++ {
		admin.call(200, "PUT", url, pick("photo", id, true))
		admin.call(200, "PUT", url, pick("blunder", id, true))
	}
	admin.call(200, "PUT", url, pick("stats", 0, true))
	text := recapText(admin, url)
	if !strings.Contains(text, "Noor") || strings.Contains(text, "Tank") || strings.Contains(text, "stoel") || strings.Contains(text, "lost") {
		t.Errorf("only Noor goes along: %s", text)
	}
	admin.call(200, "PUT", url, pick("name", ids[1], true))
	text = recapText(admin, url)
	if !strings.Contains(text, "stoel") || !strings.Contains(text, "lost") || strings.Contains(text, "schuld") { // Muis was not picked
		t.Errorf("wrong blunders: %s", text)
	}
	if strings.Contains(text, "mvp") {
		t.Error("an award whose winner was not shown yet")
	}
	admin.call(200, "POST", "/api/admin/awards/1/show", m{})
	admin.call(200, "PUT", url, pick("everyone", 0, true))
	text = recapText(admin, url)
	for _, want := range []string{"mvp", "schuld", "stoel", "Noor", "Tank"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing: %s", want, text)
		}
	}
	for _, never := range []string{"GEHEIMbericht", "Garage", "logo", "badge"} {
		if strings.Contains(text, never) {
			t.Errorf("%q is in it: %s", never, text)
		}
	}

	// A part that is off is not in it.
	for part, gone := range map[string]string{"awards": "mvp", "shame": "stoel", "album": `"height"`} {
		admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{part}})
		if strings.Contains(recapText(admin, url), gone) {
			t.Errorf("%s is off but still there", part)
		}
	}
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"album"}})
	admin.call(403, "PUT", url, pick("photo", 1, true))
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{}})

	// Someone who stays out of it wins from what the organiser picked.
	tank.call(200, "PUT", "/api/recap/off", m{"on": true})
	text = recapText(admin, url)
	if strings.Contains(text, "Tank") || strings.Contains(text, "stoel") || strings.Contains(text, "lost") || strings.Count(text, `"height"`) != 1 {
		t.Errorf("Tank stays out of it: %s", text)
	}
	admin.call(409, "PUT", url, pick("name", ids[1], true))
	admin.call(200, "PUT", url, pick("everyone", 0, true))
	if strings.Contains(recapText(admin, url), "Tank") {
		t.Error("everyone includes Tank")
	}

	// What was reported waits, and what was deleted is gone.
	tank.call(200, "POST", "/api/album/2/report", m{})
	if strings.Contains(recapText(admin, url), `"height"`) {
		t.Error("a reported photo goes along")
	}
	noor.call(200, "DELETE", "/api/me", nil)
	if strings.Contains(recapText(admin, url), "Noor") {
		t.Error("a deleted player goes along")
	}
}

func TestRecapRights(t *testing.T) {
	_, h, admin, ids, codes := fullRecap(t)
	const url = "/api/admin/recap"
	noor := login(t, h, codes[0])
	noor.call(403, "GET", url, nil)
	noor.call(403, "PUT", url, pick("open", 0, true))
	at(t, h, lanAddr, lanHost).call(401, "GET", "/api/recap", nil)
	at(t, h, pcAddr, pcHost).call(401, "GET", url, nil)
	admin.call(400, "PUT", url, pick("chat", 1, true))
	admin.call(404, "PUT", url, m{"edition": 9, "what": "open", "id": 0, "on": true})
	admin.call(404, "GET", url+"?edition=9", nil)
	admin.call(409, "PUT", url, pick("name", 99, true))
	admin.call(409, "PUT", url, pick("photo", 99, true))

	// Players see nothing before the organiser opens it.
	if got := noor.call(200, "GET", "/api/recap?edition=1", nil); got["recap"] != nil {
		t.Errorf("too early: %v", got)
	}
	admin.call(200, "PUT", url, pick("open", 0, true))
	if noor.call(200, "GET", "/api/recap", nil)["recap"] == nil || noor.call(200, "GET", "/api/me", nil)["recap"] != true {
		t.Error("an open recap does not show")
	}

	// The big screen: only what is on it now, and only with the right key.
	token := admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)
	tv := at(t, h, lanAddr, lanHost)
	bearer(tv, token)
	now := func() any { return tv.call(200, "GET", "/api/screen", nil)["recap"] }
	if now() != nil {
		t.Error("on the screen too early")
	}
	admin.call(200, "PUT", url, pick("photo", 1, true))
	admin.call(200, "PUT", url, pick("screen", 0, true))
	src := now().(m)["photos"].([]any)[0].(m)["src"].(string)
	open := at(t, h, lanAddr, lanHost)
	get := func(path string) int { return open.raw("GET", path, "", nil).Code }
	if get(src) != 200 || get("/api/screen/recap/1") != 401 || get(strings.Replace(src, "/1?", "/2?", 1)) != 401 {
		t.Error("the photo of the screen has the wrong rights")
	}
	album := tv.call(200, "GET", "/api/screen/album", nil)["items"].([]any)[0].(m)["src"].(string)
	if get(strings.Replace(album, "/album/", "/recap/", 1)) != 401 {
		t.Error("a key of the album opens the recap")
	}
	admin.call(200, "PUT", url, pick("photo", 1, false))
	if get(src) != 404 {
		t.Error("a photo that was taken out is still there")
	}

	// The next edition: off the screen, but still to be seen.
	admin.call(200, "POST", "/api/admin/editions", next("Zomer", 1, ids...))
	if now() != nil {
		t.Error("still on the screen")
	}
	if got := noor.call(200, "GET", "/api/recap", nil); got["edition"] != 1.0 || got["recap"] == nil {
		t.Errorf("the recap of the old edition is gone: %v", got)
	}
}

func TestRecapShowsTournamentWinner(t *testing.T) {
	_, admin, ids, _ := party(t)
	admin.call(200, "POST", "/api/admin/tournaments", tourInput(1, 0, 0, ids...))
	cups := func() []any { return admin.call(200, "GET", "/api/admin/recap", nil)["recap"].(m)["cups"].([]any) }
	if len(cups()) != 0 {
		t.Error("a winner too early")
	}
	for open := openMatches(admin); len(open) > 0; open = openMatches(admin) {
		played := false
		for _, x := range open {
			if len(x["a"].([]any)) > 0 && len(x["b"].([]any)) > 0 {
				play(admin, x, need(x), 0)
				played = true
				break
			}
		}
		if !played {
			t.Fatal("no match can be played")
		}
	}
	admin.call(200, "PUT", "/api/admin/recap", pick("everyone", 0, true))
	if got := cups(); len(got) != 1 || got[0].(m)["winners"].([]any)[0].(m)["name"] == "" {
		t.Errorf("wrong winner: %v", got)
	}
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"tournaments"}})
	if len(cups()) != 0 {
		t.Error("tournaments are off but still there")
	}
}

func TestRecapPhotoLimit(t *testing.T) {
	a, _, admin, ids, _ := fullRecap(t)
	for i := range maxRecapPhotos {
		if _, err := a.store.db.Exec("INSERT INTO album_items (edition_id, player_id, wall, kind, file, size, width, height, created) VALUES (1, ?, 'photo', 'photo', ?, 1, 1, 1, '')", ids[0], fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
		admin.call(200, "PUT", "/api/admin/recap", pick("photo", 3+i, true))
	}
	admin.call(409, "PUT", "/api/admin/recap", pick("photo", 1, true))
	admin.call(200, "PUT", "/api/admin/recap", pick("photo", 3, false))
	admin.call(200, "PUT", "/api/admin/recap", pick("photo", 1, true))
}

func TestMentions(t *testing.T) {
	for text, want := range map[string]bool{"Jo viel": true, "door jo.": true, "Jordan": false, "banjo": false, "Jordan en JO": true, "": false} {
		if mentions(text, "Jo") != want {
			t.Errorf("%q", text)
		}
	}
	if mentions("iets", "") {
		t.Error("an empty name")
	}
}
