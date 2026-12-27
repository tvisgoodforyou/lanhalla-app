package server

import "testing"

func TestOnlyTheOwnerStopsLanhalla(t *testing.T) {
	a, h := newApp(t)
	admin, _, codes := setUp(t, h)
	stopped := func() bool {
		select {
		case <-a.Quit():
			return true
		default:
			return false
		}
	}
	mate := at(t, h, pcAddr, pcHost)
	mate.call(200, "POST", "/api/admin/code", m{"code": admin.call(200, "POST", "/api/admin/admins", m{"name": "Mede"})["code"]})
	mate.call(403, "POST", "/api/admin/quit", m{})
	at(t, h, pcAddr, pcHost).call(401, "POST", "/api/admin/quit", m{})
	login(t, h, codes[0]).call(403, "POST", "/api/admin/quit", m{})
	// The cookie of the organiser is worth nothing on another device.
	away := at(t, h, lanAddr, lanHost)
	away.cookies = admin.cookies
	away.call(403, "POST", "/api/admin/quit", m{})
	if stopped() {
		t.Fatal("someone else stopped Lanhalla")
	}
	admin.call(200, "POST", "/api/admin/quit", m{})
	if !stopped() {
		t.Fatal("Lanhalla did not stop")
	}
	admin.call(200, "POST", "/api/admin/quit", m{}) // a second click does no harm
}
