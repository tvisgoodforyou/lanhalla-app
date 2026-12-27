package server

import "testing"

func TestGamesChangeHideDelete(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor := login(t, h, codes[0])
	games := func() []any { return admin.call(200, "GET", "/api/admin/state", nil)["games"].([]any) }
	match := m{"gameId": 1, "bestOf": 1, "startsAt": "2027-02-19T20:00", "a": ids[:1], "b": ids[1:2]}

	admin.call(400, "POST", "/api/admin/games", m{"name": "rocket league", "mode": "solo"}) // taken
	admin.call(400, "POST", "/api/admin/games", m{"name": " ", "mode": "solo"})
	admin.call(400, "POST", "/api/admin/games", m{"name": "Quake", "mode": "coop"})
	noor.call(403, "POST", "/api/admin/games", m{"name": "Quake", "mode": "solo"})
	admin.call(200, "POST", "/api/admin/games", m{"name": "Qauke", "mode": "solo"})
	admin.call(200, "PUT", "/api/admin/games/3", m{"name": "Quake", "mode": "team"})
	admin.call(400, "PUT", "/api/admin/games/3", m{"name": "CS2", "mode": "team"}) // taken
	admin.call(200, "DELETE", "/api/admin/games/3", m{"matches": 0, "tournaments": 0})
	admin.call(404, "DELETE", "/api/admin/games/3", m{"matches": 0, "tournaments": 0})

	admin.call(200, "POST", "/api/admin/matches", match)
	admin.call(200, "POST", "/api/admin/matches/1/start", m{})
	admin.call(200, "PUT", "/api/admin/matches/1/score", m{"a": 1, "b": 0})
	admin.call(200, "POST", "/api/admin/matches/1/confirm", m{})
	admin.call(200, "POST", "/api/admin/tournaments", tourInput(1, 0, 0, ids...))
	won := points(t, noor, "Noor")
	if won == 0 {
		t.Fatal("no points to test with")
	}

	// A new name keeps everything; the type is fixed once there are matches.
	admin.call(200, "PUT", "/api/admin/games/1", m{"name": "Rocket League 2", "mode": "solo"})
	admin.call(409, "PUT", "/api/admin/games/1", m{"name": "Rocket League 2", "mode": "team"})

	// A hidden game keeps its results, but takes nothing new.
	admin.call(200, "PUT", "/api/admin/games/1", m{"name": "Rocket League 2", "mode": "solo", "hidden": true})
	admin.call(404, "POST", "/api/admin/matches", match)
	admin.call(404, "POST", "/api/admin/tournaments", tourInput(1, 0, 0, ids...))
	if points(t, noor, "Noor") != won {
		t.Error("hiding a game changed the ladder")
	}

	// Results only go when the main organiser agreed to exactly these numbers.
	n := 0
	for _, x := range admin.call(200, "GET", "/api/admin/state", nil)["matches"].([]any) {
		if x.(m)["gameId"] == 1.0 {
			n++
		}
	}
	mate := at(t, h, pcAddr, pcHost)
	mate.call(200, "POST", "/api/admin/code", m{"code": admin.call(200, "POST", "/api/admin/admins", m{"name": "Mede"})["code"]})
	mate.call(403, "DELETE", "/api/admin/games/1", m{"matches": n, "tournaments": 1})
	admin.call(409, "DELETE", "/api/admin/games/1", m{"matches": 0, "tournaments": 0})
	admin.call(409, "DELETE", "/api/admin/games/1", m{"matches": n - 1, "tournaments": 1})
	admin.call(200, "DELETE", "/api/admin/games/1", m{"matches": n, "tournaments": 1})
	state := admin.call(200, "GET", "/api/admin/state", nil)
	if len(games()) != 1 || len(state["matches"].([]any)) != 0 || len(state["tournaments"].([]any)) != 0 || points(t, noor, "Noor") != 0 {
		t.Error("something of the game stayed")
	}
	mate.call(200, "DELETE", "/api/admin/games/2", m{"matches": 0, "tournaments": 0}) // unused: every admin
}
