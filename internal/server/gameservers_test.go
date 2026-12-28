package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func serverNames(c *client, path string) string {
	c.t.Helper()
	names := []string{}
	for _, x := range c.call(200, "GET", path, nil)["servers"].([]any) {
		names = append(names, x.(m)["name"].(string))
	}
	return strings.Join(names, ",")
}

func newServer(game, tournament int, name string) m {
	return m{"gameId": game, "tournamentId": tournament, "name": name, "address": "192.168.1.50:27015", "password": "GEHEIM  ww", "note": "Mod 2.1"}
}

// A password is only for the people who play there.
func TestGameServersOnlyForWhoPlaysThere(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor, muis := login(t, h, codes[0]), login(t, h, codes[3])
	admin.call(200, "POST", "/api/admin/tournaments", tourInput(1, 0, 0, ids[:3]...))
	admin.call(200, "POST", "/api/admin/servers", newServer(2, 0, "Open"))
	admin.call(200, "POST", "/api/admin/servers", newServer(2, 1, "Cup")) // the game is that of the tournament
	see := func(c *client, path, want string) {
		t.Helper()
		if got := serverNames(c, path); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
	see(admin, "/api/admin/state", "Cup,Open")
	see(noor, "/api/me", "Cup,Open")
	see(muis, "/api/me", "Open")
	cup := noor.call(200, "GET", "/api/me", nil)["servers"].([]any)[0].(m)
	if cup["gameId"] != 1.0 || cup["tournamentId"] != 1.0 || cup["password"] != "GEHEIM  ww" {
		t.Errorf("wrong server: %v", cup)
	}

	// Never on the big screen, in OBS, on the login page or in an old edition.
	tv := at(t, h, lanAddr, lanHost)
	tv.header = http.Header{"Authorization": {"Bearer " + admin.call(200, "GET", "/api/admin/state", nil)["screenToken"].(string)}}
	for path, c := range map[string]*client{"/api/screen": tv, "/api/public": at(t, h, lanAddr, lanHost), "/api/editions/1": noor, "/api/hall": noor} {
		c.call(200, "GET", path, nil)
		if body := c.raw("GET", path, "", nil).Body.String(); strings.Contains(body, "GEHEIM") || strings.Contains(body, "27015") {
			t.Errorf("%s shows a server", path)
		}
	}

	// A team that stopped, and a player who does not take part, see less.
	team := admin.call(200, "GET", "/api/admin/state", nil)["tournaments"].([]any)[0].(m)["teams"].([]any)
	for _, x := range team {
		if x.(m)["players"].([]any)[0].(m)["name"] == "Noor" {
			admin.call(200, "POST", fmt.Sprintf("/api/admin/tournaments/1/teams/%v/withdraw", x.(m)["id"]), m{})
		}
	}
	see(noor, "/api/me", "Open")
	admin.call(200, "PUT", fmt.Sprintf("/api/admin/players/%d/takes-part", ids[3]), m{"on": false})
	see(muis, "/api/me", "")

	// Parts that are off.
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"tournaments"}})
	see(admin, "/api/admin/state", "Open")
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"servers"}})
	see(admin, "/api/admin/state", "")
	see(login(t, h, codes[1]), "/api/me", "")
	admin.call(403, "POST", "/api/admin/servers", newServer(1, 0, "X"))
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{}})

	// With the tournament, its server goes too.
	admin.call(200, "DELETE", "/api/admin/tournaments/1", nil)
	see(admin, "/api/admin/state", "Open")
}

func TestGameServersChange(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor := login(t, h, codes[0])
	noor.call(403, "POST", "/api/admin/servers", newServer(1, 0, "X"))
	at(t, h, pcAddr, pcHost).call(401, "POST", "/api/admin/servers", newServer(1, 0, "X"))
	admin.call(404, "POST", "/api/admin/servers", newServer(9, 0, "X"))
	admin.call(404, "POST", "/api/admin/servers", newServer(1, 9, "X"))
	for key, value := range map[string]string{"name": " ", "address": "", "password": "a\nb", "note": strings.Repeat("x", 201)} {
		in := newServer(1, 0, "X")
		in[key] = value
		admin.call(400, "POST", "/api/admin/servers", in)
	}
	admin.call(200, "POST", "/api/admin/servers", newServer(1, 0, "Een"))
	admin.call(200, "PUT", "/api/admin/servers/1", newServer(2, 0, "Twee"))
	admin.call(404, "PUT", "/api/admin/servers/2", newServer(2, 0, "Twee"))
	admin.call(200, "POST", "/api/admin/tournaments", tourInput(1, 0, 0, ids...))
	admin.call(200, "POST", "/api/admin/servers", newServer(1, 1, "Cup"))

	// The next edition gets the servers of its games, and the old ones are fixed.
	admin.call(200, "POST", "/api/admin/editions", next("Zomer", 1, ids...))
	if got := serverNames(noor, "/api/me"); got != "Twee" {
		t.Errorf("got %q", got)
	}
	admin.call(404, "DELETE", "/api/admin/servers/1", nil)
	admin.call(200, "DELETE", "/api/admin/servers/3", nil)

	for i := range maxGameServers {
		admin.call(200, "POST", "/api/admin/servers", newServer(3, 0, fmt.Sprint(i)))
	}
	admin.call(409, "POST", "/api/admin/servers", newServer(3, 0, "X"))
	admin.call(200, "DELETE", "/api/admin/games/3", m{"matches": 0, "tournaments": 0})
	if got := serverNames(admin, "/api/admin/state"); got != "" {
		t.Errorf("got %q", got)
	}
}
