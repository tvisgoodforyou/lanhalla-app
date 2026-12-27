package server

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestMoments(t *testing.T) {
	a, h := newApp(t)
	admin, ids, _ := setUp(t, h)
	got := make(chan moment, 50)
	a.moments.on(func(n moment) { got <- n })
	expect := func(want ...string) {
		t.Helper()
		if err := a.moments.check(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond) // the server may be telling it already
		have := []string{}
		for len(got) > 0 {
			n := <-got
			s := n.Kind
			if n.Final {
				s += " final"
			}
			if n.Again {
				s += " again"
			}
			if n.Kind == momentChampion {
				s += " " + n.Winners[0].Name
			}
			have = append(have, s+n.Text)
		}
		if !slices.Equal(have, want) {
			t.Fatalf("got %q, want %q", have, want)
		}
	}
	say := func(s string) { admin.call(200, "PUT", "/api/admin/announcement", m{"text": s}) }
	expect()

	in := tourInput(1, 0, 0, ids[0], ids[1])
	admin.call(200, "POST", "/api/admin/tournaments", in)
	say("Pizza!")
	expect("announcementPizza!")
	say("")
	expect()

	final := openMatches(admin)[0]
	first := final["a"].([]any)[0].(m)["name"].(string)
	second := final["b"].([]any)[0].(m)["name"].(string)
	url := fmt.Sprintf("/api/admin/matches/%v", final["id"])
	admin.call(200, "POST", url+"/start", m{})
	expect("started final")
	admin.call(200, "PUT", url+"/score", m{"a": 2, "b": 0})
	expect()
	admin.call(200, "POST", url+"/confirm", m{})
	expect("result final", "champion "+first)
	admin.call(200, "POST", url+"/reopen", m{})
	expect()
	admin.call(200, "PUT", url+"/score", m{"a": 1, "b": 2})
	admin.call(200, "POST", url+"/confirm", m{})
	expect("result final again", "champion again "+second)

	// Putting back a backup brings back old news, and that stays quiet.
	admin.call(200, "POST", "/api/admin/backups", m{})
	name := admin.call(200, "GET", "/api/admin/backups", nil)["items"].([]any)[0].(m)["name"].(string)
	admin.call(200, "POST", url+"/reopen", m{})
	expect()
	admin.call(200, "POST", "/api/admin/backups/"+name+"/restore", m{})
	expect()
	admin.call(200, "POST", "/api/admin/login", m{"password": "een lang wachtwoord"})

	// A team that stops loses its match, without anyone touching that match.
	admin.call(200, "POST", "/api/admin/tournaments", in)
	expect()
	team := tour(admin)["teams"].([]any)[0].(m)["id"]
	admin.call(200, "POST", fmt.Sprintf("/api/admin/tournaments/%v/teams/%v/withdraw", tour(admin)["id"], team), m{})
	time.Sleep(50 * time.Millisecond)
	if err := a.moments.check(); err != nil || len(got) != 2 {
		t.Fatalf("a walkover gave %d moments, %v", len(got), err)
	}
	if n := <-got; n.Kind != momentResult || !n.Match.Walkover {
		t.Fatalf("got %+v", n)
	}
	<-got

	admin.call(200, "DELETE", "/api/admin/party", m{"name": "Winter"})
	expect()
}
