package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Players at home come in through a tunnel: a program of a tunnel service runs
// on this PC and passes on what arrives at the organiser's own web address. To
// the server those visitors look like this PC itself. That is why the tunnel has
// its own port: everything that comes in there counts as outside, whatever the
// request says about itself. The normal port refuses requests from a tunnel.

// outsideSettings belong to this PC. They are kept in a file of their own, not
// in the database, so that they are not part of a copy of the party.
type outsideSettings struct {
	On   bool   `json:"on"`
	Host string `json:"host"`
}

type outside struct {
	mu  sync.Mutex
	set outsideSettings // the own domain
	srv *http.Server    // nil while the door is closed

	quick  quick // the other way: see quick.go
	closed bool  // Lanhalla is stopping
}

type outsideKey struct{}

func isOutside(r *http.Request) bool { return r.Context().Value(outsideKey{}) != nil }

// OutsidePort is where the tunnel has to deliver.
func (a *App) OutsidePort() int { return a.port + 1 }

func (a *App) outsideFile() string { return filepath.Join(a.store.dir, "outside.json") }

// NewHTTPServer sets the time limits that every door of Lanhalla uses.
func NewHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
}

// OpenOutside opens the door for the tunnel again when it was open before.
func (a *App) OpenOutside() error {
	b, err := os.ReadFile(a.outsideFile())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var set outsideSettings
	if err := json.Unmarshal(b, &set); err != nil {
		return err
	}
	if set.Host != "" && cleanHost(set.Host) != set.Host {
		return errors.New("outside.json: bad host")
	}
	return a.applyOutside(set)
}

func (a *App) applyOutside(set outsideSettings) error {
	o := &a.outside
	o.mu.Lock()
	defer o.mu.Unlock()
	if set.On && set.Host == "" {
		return bad("bad_host")
	}
	if set.On {
		if o.quick.run != nil {
			return fail(http.StatusConflict, "outside_one")
		}
		if err := a.openDoor(); err != nil {
			o.set = outsideSettings{Host: set.Host}
			return err
		}
	} else if o.quick.run == nil {
		a.closeDoor()
	}
	o.set = set
	return nil
}

// openDoor needs the lock, and so does closeDoor.
func (a *App) openDoor() error {
	o := &a.outside
	if o.srv != nil {
		return nil
	}
	// Only this PC can reach this port, so only the tunnel program can.
	ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(a.OutsidePort()))
	if err != nil {
		log.Println("outside:", err)
		return fail(http.StatusConflict, "outside_port")
	}
	srv := NewHTTPServer(a.Handler())
	srv.BaseContext = func(net.Listener) context.Context { return context.WithValue(context.Background(), outsideKey{}, true) }
	go srv.Serve(ln)
	o.srv = srv
	return nil
}

func (a *App) closeDoor() {
	if o := &a.outside; o.srv != nil {
		o.srv.Close() // also ends the connections that are open now
		o.srv = nil
	}
}

func (a *App) outsideNow() outsideSettings {
	a.outside.mu.Lock()
	defer a.outside.mu.Unlock()
	return a.outside.set
}

// outsideHost is the name that visitors from outside have to use now. It is ""
// while nobody can come in.
func (a *App) outsideHost() string {
	o := &a.outside
	o.mu.Lock()
	defer o.mu.Unlock()
	switch {
	case o.quick.run != nil:
		return o.quick.run.host
	case o.set.On:
		return o.set.Host
	}
	return ""
}

// outsideURL is the address for players at home, or "" while that is off. It can
// be a temporary one: see ownURL.
func (a *App) outsideURL() string {
	if a.quickState()["state"] == "waiting" {
		return "" // it does not work yet
	}
	if host := a.outsideHost(); host != "" {
		return "https://" + host
	}
	return ""
}

// ownURL is the address on the own domain, or "" while that is off. What has to
// keep working after a restart needs this one: notifications, and logging in
// with Google or Discord.
func (a *App) ownURL() string {
	if set := a.outsideNow(); set.On {
		return "https://" + set.Host
	}
	return ""
}

var hostRE = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)

// cleanHost accepts a pasted web address and keeps the name. It returns "" when
// that is not a full domain name.
func cleanHost(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimSuffix(strings.TrimPrefix(s, "https://"), "/")
	if len(s) > 253 || !hostRE.MatchString(s) {
		return ""
	}
	return s
}

func (a *App) saveOutside(w http.ResponseWriter, r *http.Request) error {
	var in outsideSettings
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	set := outsideSettings{On: in.On, Host: cleanHost(in.Host)}
	if set.Host == "" && (in.On || strings.TrimSpace(in.Host) != "") {
		return bad("bad_host")
	}
	before := a.outsideNow()
	b, err := json.Marshal(set)
	if err != nil {
		return err
	}
	if err := a.applyOutside(set); err != nil {
		return err
	}
	if err := os.WriteFile(a.outsideFile(), b, 0o600); err != nil {
		return err
	}
	if set.Host != "" && set.Host != before.Host {
		// Phones signed up on the old address, where nobody can log in any more.
		if _, err := a.store.db.Exec("DELETE FROM push_devices"); err != nil {
			return err
		}
	}
	return a.done(w)
}

// testOutside visits the own web address, the way a player at home would.
func (a *App) testOutside(w http.ResponseWriter, r *http.Request) error {
	url := a.outsideURL()
	if url == "" {
		return fail(http.StatusConflict, "outside_unreachable")
	}
	c := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, url+"/api/public", nil)
	if err != nil {
		return err
	}
	res, err := c.Do(req)
	if err != nil {
		return fail(http.StatusConflict, "outside_unreachable")
	}
	res.Body.Close()
	switch {
	case res.Header.Get("X-App") != "Lanhalla":
		return fail(http.StatusConflict, "outside_tunnel")
	case res.StatusCode != http.StatusOK:
		return fail(http.StatusConflict, "outside_wrong_port")
	}
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// fromTunnel recognises what a tunnel or proxy adds to a request.
func fromTunnel(r *http.Request) bool {
	for _, h := range []string{"Cf-Connecting-Ip", "Cf-Ray", "X-Forwarded-For", "X-Forwarded-Host", "Forwarded"} {
		if len(r.Header.Values(h)) > 0 {
			return true
		}
	}
	return false
}

// clientIP is the address to count attempts by. Only what comes in through the
// tunnel may name another address, because the tunnel service fills that in.
func clientIP(r *http.Request) netip.Addr {
	if !isOutside(r) {
		return remoteIP(r)
	}
	vs := r.Header.Values("Cf-Connecting-Ip")
	if len(vs) != 1 {
		return netip.Addr{}
	}
	ip, err := netip.ParseAddr(vs[0])
	if err != nil || ip.Zone() != "" {
		return netip.Addr{}
	}
	ip = ip.Unmap()
	if ip.Is6() { // one home has a whole /64 of addresses
		return netip.PrefixFrom(ip, 64).Masked().Addr()
	}
	return ip
}

// guardOutside checks a request from the tunnel. It reports whether to go on.
func (a *App) guardOutside(w http.ResponseWriter, r *http.Request) bool {
	host := a.outsideHost()
	h := w.Header()
	h.Set("X-Robots-Tag", "noindex, nofollow")
	if host == "" || strings.ToLower(hostOnly(r.Host)) != host || !clientIP(r).IsValid() {
		http.Error(w, "Lanhalla: wrong address", http.StatusForbidden)
		return false
	}
	switch r.Header.Get("X-Forwarded-Proto") {
	case "https":
		h.Set("Strict-Transport-Security", "max-age=2592000")
		return true
	case "http":
		if r.Method == http.MethodGet {
			http.Redirect(w, r, "https://"+host+"/", http.StatusPermanentRedirect)
			return false
		}
	}
	http.Error(w, "Lanhalla: https only", http.StatusForbidden)
	return false
}
