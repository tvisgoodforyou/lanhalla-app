package server

import (
	"strings"
	"testing"
)

func TestPartsTurnOffAndOn(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor := login(t, h, codes[0])
	paths := map[string]string{"chat": "/api/chats", "album": "/api/album?wall=photo", "wheel": "/api/draws", "food": "/api/food", "costs": "/api/costs", "fame": "/api/hall", "bingo": "/api/bingo", "quiz": "/api/quiz", "awards": "/api/awards", "shame": "/api/shame", "nextgame": "/api/nextgame", "guesses": "/api/guesses", "music": "/api/music", "recap": "/api/recap"}
	admin.call(200, "POST", "/api/admin/tournaments", tourInput(1, 0, 0, ids...))
	noor.call(200, "POST", "/api/food", m{"title": "Friet", "minutes": 30, "menu": []string{}})
	works := func(path string) {
		t.Helper()
		noor.call(200, "GET", path, nil)
	}
	count := func(key string) int { return len(noor.call(200, "GET", "/api/me", nil)[key].([]any)) }

	noor.call(403, "PUT", "/api/admin/parts", m{"off": []string{"chat"}})
	admin.call(400, "PUT", "/api/admin/parts", m{"off": []string{"ladder"}})
	for part, path := range paths {
		works(path)
		admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{part, part}})
		if got := noor.call(403, "GET", path, nil)["error"]; got != "part_off" {
			t.Errorf("%s: %v", part, got)
		}
		noor.call(403, "GET", strings.Split(path, "?")[0]+"/1", nil)
	}
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"awards", "food", "tournaments"}})
	if noor.call(200, "GET", "/api/me", nil)["awards"] != nil {
		t.Error("awards that are off still show")
	}
	admin.call(403, "POST", "/api/admin/tournaments", tourInput(1, 0, 0, ids...))
	if count("food") != 0 || count("tournaments") != 0 {
		t.Error("a part that is off still shows")
	}
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{}})
	if count("food") != 1 || count("tournaments") != 1 {
		t.Error("the data did not come back")
	}
	for _, path := range paths {
		works(path)
	}
}
