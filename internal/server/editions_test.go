package server

import (
	"database/sql"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
)

func newApp2(t *testing.T) (*Store, *App, http.Handler) {
	t.Helper()
	s, err := OpenStore(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	a := New(s, 8420, "test")
	t.Cleanup(a.Shutdown)
	return s, a, a.Handler()
}

// win plays one 1v1 match that the first player wins, and returns its address.
func win(admin *client, game, a, b int) string {
	admin.t.Helper()
	admin.call(200, "POST", "/api/admin/matches", m{"gameId": game, "bestOf": 1, "startsAt": "2027-02-19T20:00", "a": []int{a}, "b": []int{b}})
	ms := admin.call(200, "GET", "/api/admin/state", nil)["matches"].([]any)
	id := 0
	for _, x := range ms {
		id = max(id, int(x.(m)["id"].(float64)))
	}
	url := fmt.Sprintf("/api/admin/matches/%d", id)
	admin.call(200, "POST", url+"/start", m{})
	admin.call(200, "PUT", url+"/score", m{"a": 1, "b": 0})
	admin.call(200, "POST", url+"/confirm", m{})
	return url
}

func next(name string, after int, players ...int) m {
	return m{"name": name, "from": "2028-02-19", "to": "2028-02-21", "place": "Zaal", "pin": m{"lat": 51.05, "lon": 3.72}, "after": after, "players": players}
}

func names(list any) (out string) {
	for _, x := range list.([]any) {
		out += x.(m)["name"].(string) + " "
	}
	return
}

func checkKeys(t *testing.T, s *Store) {
	t.Helper()
	rows, err := s.db.Query("PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Error("something points to a row that is gone")
	}
}

func TestNextEdition(t *testing.T) {
	s, _, h := newApp2(t)
	admin, ids, codes := setUp(t, h)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	old := win(admin, 1, ids[0], ids[1])
	win(admin, 1, ids[0], ids[2])
	admin.call(200, "POST", "/api/admin/matches", m{"gameId": 1, "bestOf": 1, "startsAt": "2027-02-19T22:00", "a": ids[:1], "b": ids[1:2]})
	admin.call(200, "POST", "/api/admin/streams", m{"title": "Oud", "link": "https://youtu.be/dQw4w9WgXcQ", "visibility": "public"})
	photo := addTo(tank, "photo", testPhoto(60, 40))
	tank.call(200, "POST", "/api/food", m{"title": "Friet", "minutes": 0, "menu": []string{}})
	tank.call(200, "POST", "/api/draws", m{"kind": "pick", "title": "Wiel", "players": ids, "options": []string{}, "teams": 0})

	// While it is the current edition and not over, nobody is champion yet.
	first := noor.call(200, "GET", "/api/hall", nil)["editions"].([]any)[0].(m)
	if first["over"] != false || len(first["champions"].([]any)) != 0 {
		t.Errorf("a champion too early: %v", first)
	}

	// Only the main organiser can start one, and a second click does nothing.
	noor.call(403, "POST", "/api/admin/editions", next("Zomer", 1))
	mate := at(t, h, pcAddr, pcHost)
	mate.call(200, "POST", "/api/admin/code", m{"code": admin.call(200, "POST", "/api/admin/admins", m{"name": "Mede"})["code"]})
	mate.call(403, "POST", "/api/admin/editions", next("Zomer", 1))
	mate.call(403, "DELETE", "/api/admin/editions/1", m{"name": "Winter"})
	admin.call(400, "POST", "/api/admin/editions", next(" winter", 1))
	admin.call(409, "DELETE", "/api/admin/editions/1", m{"name": "Winter"})
	closed := 0
	before := editionClosers
	editionClosers = append(slices.Clone(before), func(_ *sql.Tx, e int64) error { closed += int(e); return nil })
	defer func() { editionClosers = before }()
	admin.call(200, "POST", "/api/admin/editions", next("Zomer", 1, ids[:3]...))
	admin.call(409, "POST", "/api/admin/editions", next("Herfst", 1))
	if closed != 1 {
		t.Errorf("closers ran for %d", closed)
	}

	// The new one starts empty, with the same games and who was picked.
	state := admin.call(200, "GET", "/api/admin/state", nil)
	if names(state["games"]) != "Rocket League CS2 " || names(state["players"]) != "Noor Pixel Tank " || names(state["absent"]) != "Muis " ||
		len(state["matches"].([]any)) != 0 || len(state["streams"].([]any)) != 0 || state["edition"].(m)["name"] != "Zomer" || state["edition"].(m)["pin"].(m)["lat"] != 51.05 {
		t.Errorf("wrong state: %v", state)
	}
	if points(t, noor, "Noor") != 0 {
		t.Error("points came along")
	}
	if me := noor.call(200, "GET", "/api/me", nil); me["album"].(m)["count"].(float64) != 0 || len(me["food"].([]any)) != 0 {
		t.Error("photos or orders came along")
	}
	if n := len(noor.call(200, "GET", "/api/album?wall=photo", nil)["items"].([]any)); n != 0 {
		t.Error("the new album is not empty")
	}

	// The old one can be seen, and cannot be changed.
	past := noor.call(200, "GET", "/api/editions/1", nil)
	if len(past["matches"].([]any)) != 3 || past["ladders"].(m)["0"].([]any)[0].(m)["points"].(float64) != 6 {
		t.Errorf("wrong old edition: %v", past)
	}
	if admin.call(200, "GET", "/api/admin/editions/1", nil)["photos"].(float64) != 1 {
		t.Error("the photo is not counted")
	}
	noor.call(404, "GET", "/api/editions/9", nil)
	at(t, h, lanAddr, lanHost).call(401, "GET", "/api/editions/1", nil)
	at(t, h, lanAddr, lanHost).call(401, "GET", "/api/hall", nil)
	if n := len(noor.call(200, "GET", "/api/album?wall=photo&edition=1", nil)["items"].([]any)); n != 1 {
		t.Errorf("%d old photos", n)
	}
	if w := noor.raw("GET", photo+"/file", "", nil); w.Code != 200 {
		t.Errorf("the old photo gave %d", w.Code)
	}
	if w := noor.raw("GET", "/api/album.zip?edition=1", "", nil); w.Code != 200 || w.Body.Len() < 200 {
		t.Errorf("the old zip gave %d", w.Code)
	}
	noor.call(404, "GET", "/api/album?wall=photo&edition=x", nil)
	noor.call(404, "POST", "/api/matches/3/start", m{})
	admin.call(404, "POST", "/api/admin/matches/3/start", m{})
	admin.call(404, "POST", old+"/reopen", m{})
	admin.call(404, "DELETE", old, nil)
	admin.call(404, "DELETE", "/api/admin/streams/1", nil)
	admin.call(404, "DELETE", "/api/admin/draws/1", nil)
	admin.call(404, "DELETE", "/api/admin/games/1", m{"matches": 3, "tournaments": 0})
	tank.call(404, "PUT", "/api/food/1/line", m{"item": "Friet", "qty": 1})

	// Who does not take part cannot be picked until someone adds them.
	muis := login(t, h, codes[3])
	muis.call(200, "GET", "/api/me", nil)
	bad := m{"gameId": 3, "bestOf": 1, "startsAt": "2028-02-19T20:00", "a": ids[3:], "b": ids[:1]}
	admin.call(400, "POST", "/api/admin/matches", bad)
	muis.call(403, "PUT", fmt.Sprintf("/api/admin/players/%d/takes-part", ids[3]), m{"on": true})
	mate.call(200, "PUT", fmt.Sprintf("/api/admin/players/%d/takes-part", ids[3]), m{"on": true})
	admin.call(200, "POST", "/api/admin/matches", bad)
	admin.call(409, "PUT", fmt.Sprintf("/api/admin/players/%d/takes-part", ids[3]), m{"on": false})
	admin.call(200, "PUT", fmt.Sprintf("/api/admin/players/%d/takes-part", ids[2]), m{"on": false})
	win(admin, 3, ids[1], ids[0])
	checkKeys(t, s)

	hall := noor.call(200, "GET", "/api/hall", nil)
	es := hall["editions"].([]any)
	if es[0].(m)["name"] != "Zomer" || names(es[1].(m)["champions"]) != "Noor " || es[1].(m)["photos"].(float64) != 1 {
		t.Errorf("wrong hall: %v", es)
	}
	top := hall["players"].([]any)[0].(m)
	if top["name"] != "Noor" || top["points"].(float64) != 6 || top["titles"].(float64) != 1 || top["editions"].(float64) != 2 {
		t.Errorf("wrong top: %v", top)
	}

	// A champion who leaves stays champion, without the name.
	noor.call(200, "DELETE", "/api/me", nil)
	e := tank.call(200, "GET", "/api/hall", nil)["editions"].([]any)[1].(m)
	if c := e["champions"].([]any); len(c) != 1 || c[0].(m)["deleted"] != true || c[0].(m)["name"] != "" {
		t.Errorf("wrong champion: %v", c)
	}
}

func TestDeleteEdition(t *testing.T) {
	s, _, h := newApp2(t)
	admin, ids, codes := setUp(t, h)
	tank := login(t, h, codes[1])
	win(admin, 1, ids[0], ids[1])
	fill := func(game int) {
		admin.call(200, "POST", "/api/admin/tournaments", tourInput(game, 0, 0, ids...))
		addTo(tank, "photo", testPhoto(60, 40))
		tank.call(200, "POST", "/api/food", m{"title": "Friet", "minutes": 0, "menu": []string{"Mayo"}})
		tank.call(200, "POST", "/api/draws", m{"kind": "pick", "title": "Wiel", "players": ids, "options": []string{}, "teams": 0})
		admin.call(200, "POST", "/api/admin/streams", m{"title": "S", "link": "https://youtu.be/dQw4w9WgXcQ", "visibility": "public"})
	}
	count := func(table, where string) (n int) {
		t.Helper()
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM "` + table + `" WHERE ` + where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return
	}
	fill(1)
	chat := newChat(tank, "direct", m{"player": ids[0]})
	tank.call(200, "POST", chat+"/messages", m{"text": "Tot volgend jaar"})
	admin.call(200, "POST", "/api/admin/editions", next("Zomer", 1, ids...))
	before := map[string]int{}
	var tables []string
	if err := s.tx(func(tx *sql.Tx) (err error) { tables, err = tableNames(tx); return }); err != nil {
		t.Fatal(err)
	}
	for _, x := range tables {
		before[x] = count(x, "1 = 1")
	}
	fill(3)

	// The active one goes, and the one before it is back as it was.
	admin.call(400, "DELETE", "/api/admin/editions/2", m{"name": "Winter"})
	admin.call(200, "DELETE", "/api/admin/editions/2", m{"name": "zomer "})
	checkKeys(t, s)
	before["editions"], before["games"], before["edition_players"] = 1, 2, 4
	for _, x := range tables {
		if n := count(x, "1 = 1"); n != before[x] {
			t.Errorf("%s: %d rows, want %d", x, n, before[x])
		}
	}
	if n := len(filesIn(t, s.filesDir())); n != 1 {
		t.Errorf("%d files left, want 1", n)
	}
	if e := admin.call(200, "GET", "/api/admin/state", nil)["edition"].(m); e["name"] != "Winter" || points(t, tank, "Noor") != 3 {
		t.Errorf("wrong edition: %v", e)
	}

	// An old one goes, and the active one stays.
	admin.call(200, "POST", "/api/admin/editions", next("Herfst", 1, ids...))
	admin.call(200, "DELETE", "/api/admin/editions/1", m{"name": "Winter"})
	checkKeys(t, s)
	for _, x := range []string{"matches", "tournaments", "tournament_teams", "album_items", "food_rounds", "food_menu", "draws", "draw_entries", "streams"} {
		if n := count(x, "1 = 1"); n != 0 {
			t.Errorf("%s: %d rows left", x, n)
		}
	}
	if count("players", "deleted = 0") != 4 || count("messages", "kind = 'message'") != 1 || count("editions", "active = 1 AND name = 'Herfst'") != 1 {
		t.Error("players, chats or the other edition are gone")
	}

	// Deleting everything also takes the old ones.
	admin.call(200, "POST", "/api/admin/editions", next("Lente", 3, ids...))
	admin.call(200, "DELETE", "/api/admin/party", m{"name": "Lente"})
	if count("editions", "1 = 1")+count("players", "1 = 1") != 0 {
		t.Error("an old edition is left")
	}
}

// What was there before this version belongs to the only edition, with everyone.
func TestEditionsUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	all := migrations
	defer func() { migrations = all }()
	i := 0
	for migrations[i] != editionTables {
		i++
	}
	migrations = all[:i]
	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO editions (name, date_from, date_to) VALUES ('Winter', '2027-02-19', '2027-02-21');
		INSERT INTO players (name, name_key, created, deleted) VALUES ('Noor', 'noor', '2027-01-01T00:00:00Z', 0), ('', NULL, '2027-01-01T00:00:00Z', 1);
		INSERT INTO games (edition_id, name, mode) VALUES (1, 'Rocket League', 'solo');
		INSERT INTO matches (edition_id, game_id, best_of, starts_at, status, winner) VALUES (1, 1, 1, '2027-02-19T20:00', 'done', 'b');
		INSERT INTO match_players VALUES (1, 1, 'a'), (1, 2, 'b')`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	migrations = all
	if s, err = OpenStore(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if ps, err := s.participants(1); err != nil || len(ps) != 1 || ps[0].Name != "Noor" {
		t.Errorf("got %v %v", ps, err)
	}
	if ms, err := s.matches(1); err != nil || len(ms) != 1 || !ms[0].B[0].Deleted {
		t.Errorf("got %v %v", ms, err)
	}
}
