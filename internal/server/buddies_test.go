package server

import (
	"fmt"
	"testing"
)

func TestBuddies(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor, tank, pixel := login(t, h, codes[0]), login(t, h, codes[1]), login(t, h, codes[2])
	set := func(c *client, want, id int, on bool) {
		t.Helper()
		c.call(want, "PUT", fmt.Sprintf("/api/buddies/%d", id), m{"on": on})
	}
	block := func(c *client, id int, on bool) {
		t.Helper()
		c.call(200, "PUT", fmt.Sprintf("/api/blocks/%d", id), m{"on": on})
	}
	// see checks the buddies, the asked players and the requests of someone.
	see := func(c *client, want string) {
		t.Helper()
		r := c.call(200, "GET", "/api/chats", nil)["buddies"].(m)
		if got := fmt.Sprint(r["buddies"], r["asked"], r["requests"]); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}

	// Asking twice changes nothing, and nobody can say yes for someone else.
	set(noor, 200, ids[1], true)
	set(noor, 200, ids[1], true)
	see(noor, "[] [2] []")
	see(tank, "[] [] [1]")
	see(pixel, "[] [] []")
	set(tank, 200, ids[0], true)
	see(noor, "[2] [] []")
	see(tank, "[1] [] []")
	see(pixel, "[] [] []")
	set(noor, 200, ids[1], true) // already buddies
	see(tank, "[1] [] []")

	// Either of the two can end it, and a request can be refused or taken back.
	set(tank, 200, ids[0], false)
	see(noor, "[] [] []")
	set(noor, 200, ids[1], true)
	set(tank, 200, ids[0], false)
	see(noor, "[] [] []")
	set(noor, 200, ids[1], true)
	set(noor, 200, ids[1], false)
	see(tank, "[] [] []")

	set(noor, 400, ids[0], true)
	set(noor, 404, 99, true)
	at(t, h, lanAddr, lanHost).call(401, "PUT", fmt.Sprintf("/api/buddies/%d", ids[0]), m{"on": true})

	// Blocking ends it. A new request of the blocked player stays unseen.
	set(noor, 200, ids[1], true)
	set(tank, 200, ids[0], true)
	block(noor, ids[1], true)
	see(noor, "[] [] []")
	see(tank, "[] [] []")
	set(tank, 200, ids[0], true)
	see(tank, "[] [1] []")
	see(noor, "[] [] []")
	set(noor, 409, ids[1], true)
	see(tank, "[] [1] []")
	block(noor, ids[1], false)
	see(noor, "[] [] [2]")

	// A request that was already there is hidden too, and a deleted player is gone.
	block(noor, ids[1], true)
	see(noor, "[] [] []")
	set(pixel, 200, ids[0], true)
	set(noor, 200, ids[2], true)
	see(noor, "[3] [] []")
	admin.call(200, "DELETE", fmt.Sprintf("/api/admin/players/%d", ids[2]), nil)
	see(noor, "[] [] []")
	set(noor, 404, ids[2], true)
}

func TestDeletedPlayerLeavesNoBuddies(t *testing.T) {
	a, h := newApp(t)
	_, ids, codes := setUp(t, h)
	noor, tank := login(t, h, codes[0]), login(t, h, codes[1])
	noor.call(200, "PUT", fmt.Sprintf("/api/buddies/%d", ids[1]), m{"on": true})
	tank.call(200, "PUT", fmt.Sprintf("/api/buddies/%d", ids[2]), m{"on": true})
	tank.call(200, "DELETE", "/api/me", nil)
	var n int
	if err := a.store.db.QueryRow("SELECT COUNT(*) FROM buddies").Scan(&n); err != nil || n != 0 {
		t.Errorf("%d rows left, %v", n, err)
	}
}

func TestBuddiesTurnedOff(t *testing.T) {
	h, admin, ids, codes := party(t)
	noor := login(t, h, codes[0])
	path := fmt.Sprintf("/api/buddies/%d", ids[1])
	noor.call(200, "PUT", path, m{"on": true})
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{"buddies"}})
	noor.call(403, "PUT", path, m{"on": false})
	if got := noor.call(200, "GET", "/api/chats", nil)["buddies"]; got != nil {
		t.Errorf("still shows %v", got)
	}
	admin.call(200, "PUT", "/api/admin/parts", m{"off": []string{}})
	if got := noor.call(200, "GET", "/api/chats", nil)["buddies"].(m)["asked"]; len(got.([]any)) != 1 {
		t.Errorf("the data did not come back: %v", got)
	}
}
