package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNeighbours(t *testing.T) {
	list := func(port int, own ...string) []string {
		var p []netip.Prefix
		for _, s := range own {
			p = append(p, netip.MustParsePrefix(s))
		}
		return neighbours(p, port)
	}
	home := list(8420, "192.168.1.10/24")
	if len(home) != 253 || home[0] != "192.168.1.1:8420" || home[252] != "192.168.1.254:8420" || slices.Contains(home, "192.168.1.10:8420") {
		t.Error("a home network:", len(home), home[0])
	}
	if got := list(8420, "192.168.1.10/24", "192.168.1.11/24"); len(got) != 252 {
		t.Error("Wi-Fi and a cable in the same network:", len(got))
	}
	if got := list(8420, "10.0.1.5/22"); len(got) != 1021 || got[0] != "10.0.0.1:8420" {
		t.Error("a large network:", len(got))
	}
	if got := list(8420, "10.20.30.40/8"); len(got) != 253 || got[0] != "10.20.30.1:8420" {
		t.Error("a huge network:", len(got))
	}
	if got := list(9000, "192.168.1.10/30"); !slices.Equal(got, []string{"127.0.0.1:8420", "192.168.1.9:9000", "192.168.1.9:8420"}) {
		t.Error("another port:", got)
	}
	if got := list(8420); len(got) != 0 {
		t.Error("no network:", got)
	}
}

func TestAskNeighbours(t *testing.T) {
	serve := func(h http.HandlerFunc) string {
		s := httptest.NewServer(h)
		t.Cleanup(s.Close)
		return strings.TrimPrefix(s.URL, "http://")
	}
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1") // must not be used
	_, app := newApp(t)
	real := httptest.NewServer(app)
	defer real.Close()
	lanhalla := strings.TrimPrefix(real.URL, "http://")
	other := serve(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("Lanhalla")) })
	redirect := serve(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, real.URL+"/api/public", 302) })
	silent := serve(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })

	if got := askNeighbours(context.Background(), []string{"127.0.0.1:1", other, redirect, lanhalla}); got != lanhalla {
		t.Errorf("found %q", got)
	}
	if got := askNeighbours(context.Background(), []string{"127.0.0.1:1", other, redirect}); got != "" {
		t.Errorf("not a Lanhalla: %q", got)
	}
	if got := askNeighbours(context.Background(), nil); got != "" {
		t.Errorf("nothing to ask: %q", got)
	}
	// A device that keeps the line open does not keep Lanhalla from starting.
	ctx, stop := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer stop()
	start := time.Now()
	if got := askNeighbours(ctx, []string{silent}); got != "" || time.Since(start) > 5*time.Second {
		t.Errorf("a silent device: %q after %v", got, time.Since(start))
	}
}
