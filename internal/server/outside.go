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
	set outsideSettings
	srv *http.Server // nil while the door is closed
}

type outsideKey struct{}

// outsideReady is false as long as joining from home is not part of Lanhalla
// yet. Then it cannot be turned on in any way, also not by an old outside.json,
// and the management page does not show it.
var outsideReady = false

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
	if !outsideReady {
		return nil
	}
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
	if set.On && !outsideReady {
		return errNotFound
	}
	if set.On && set.Host == "" {
		return bad("bad_host")
	}
	if set.On && o.srv == nil {
		// Only this PC can reach this port, so only the tunnel program can.
		ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(a.OutsidePort()))
		if err != nil {
			log.Println("outside:", err)
			o.set = outsideSettings{Host: set.Host}
			return fail(http.StatusConflict, "outside_port")
		}
		srv := NewHTTPServer(a.Handler())
		srv.BaseContext = func(net.Listener) context.Context { return context.WithValue(context.Background(), outsideKey{}, true) }
		go srv.Serve(ln)
		o.srv = srv
	}
	if !set.On && o.srv != nil {
		o.srv.Close() // also ends the connections that are open now
		o.srv = nil
	}
	o.set = set
	return nil
}

func (a *App) outsideNow() outsideSettings {
	a.outside.mu.Lock()
	defer a.outside.mu.Unlock()
	return a.outside.set
}

// outsideURL is the address for players at home, or "" while that is off.
func (a *App) outsideURL() string {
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
	if !outsideReady {
		return errNotFound
	}
	var in outsideSettings
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	set := outsideSettings{On: in.On, Host: cleanHost(in.Host)}
	if set.Host == "" && (in.On || strings.TrimSpace(in.Host) != "") {
		return bad("bad_host")
	}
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
	return a.done(w)
}

// testOutside visits the own web address, the way a player at home would.
func (a *App) testOutside(w http.ResponseWriter, r *http.Request) error {
	if !outsideReady {
		return errNotFound
	}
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
	set := a.outsideNow()
	h := w.Header()
	h.Set("X-Robots-Tag", "noindex, nofollow")
	if !set.On || strings.ToLower(hostOnly(r.Host)) != set.Host || !clientIP(r).IsValid() {
		http.Error(w, "Lanhalla: wrong address", http.StatusForbidden)
		return false
	}
	switch r.Header.Get("X-Forwarded-Proto") {
	case "https":
		h.Set("Strict-Transport-Security", "max-age=2592000")
		return true
	case "http":
		if r.Method == http.MethodGet {
			http.Redirect(w, r, "https://"+set.Host+"/", http.StatusPermanentRedirect)
			return false
		}
	}
	http.Error(w, "Lanhalla: https only", http.StatusForbidden)
	return false
}
