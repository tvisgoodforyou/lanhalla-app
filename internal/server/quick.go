package server

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The quick way to let players at home join: a temporary tunnel of Cloudflare,
// without a domain or an account. Lanhalla runs cloudflared, a separate program
// that comes along, and Cloudflare picks a new address each time. It delivers on
// the same port as the tunnel with an own domain, so the same rules hold.
//
// It is never opened by itself, also not after a restart: the address would be
// another one, and nobody at home would know it.

const quickPatience = time.Minute // how long making the address may take

// quickZone is a name of Cloudflare that always exists.
const quickZone = "api.trycloudflare.com:443"

var quickRetry = 5 * time.Second // between visits to an address that does not work yet

// quickRun is one temporary tunnel, from the button until it stops. Its host is
// guarded by the lock of outside.
type quickRun struct {
	cancel context.CancelFunc
	done   chan struct{}
	host   string // "" until cloudflared is connected
	ready  bool   // the address works, so people may see it
}

type quick struct {
	exe     string // cloudflared
	run     *quickRun
	ready   func(ctx context.Context, host string) error // quickReady, except in tests
	problem string                                       // why the last one stopped, when nobody asked for that
}

func quickExe() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	name := "cloudflared"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(exe), "tunnel", name)
}

// quickState is what the main organiser sees.
func (a *App) quickState() map[string]string {
	o := &a.outside
	o.mu.Lock()
	defer o.mu.Unlock()
	state := "off"
	if o.quick.run != nil {
		state = "starting"
		if o.quick.run.host != "" {
			state = "waiting"
		}
		if o.quick.run.ready {
			state = "on"
		}
	}
	return map[string]string{"state": state, "problem": o.quick.problem}
}

func (a *App) saveQuick(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		On bool `json:"on"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.On {
		if err := a.startQuick(); err != nil {
			return err
		}
	} else {
		a.stopQuick()
	}
	return a.done(w)
}

func (a *App) startQuick() error {
	o := &a.outside
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.quick.run != nil {
		return nil
	}
	if o.set.On || o.closed {
		return fail(http.StatusConflict, "outside_one")
	}
	if _, err := os.Stat(o.quick.exe); err != nil {
		return fail(http.StatusConflict, "quick_missing")
	}
	if err := a.openDoor(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := &quickRun{cancel: cancel, done: make(chan struct{})}
	o.quick.run, o.quick.problem = run, ""
	go func() {
		defer close(run.done)
		err := a.runQuick(ctx, run)
		o.mu.Lock()
		if ctx.Err() == nil { // it stopped by itself
			log.Printf("quick tunnel: %v", err)
			o.quick.problem = "quick_start"
			if errors.Is(err, errQuickStopped) {
				o.quick.problem = "quick_stopped"
			}
		}
		cancel()
		o.quick.run = nil
		a.closeDoor()
		o.mu.Unlock()
		a.hub.changed()
	}()
	return nil
}

// stopQuick returns when the tunnel program is gone and the door is closed.
func (a *App) stopQuick() {
	a.outside.mu.Lock()
	run := a.outside.quick.run
	a.outside.quick.problem = ""
	a.outside.mu.Unlock()
	if run != nil {
		run.cancel()
		<-run.done
	}
}

// The address stands in a table in the output. Without the bars around it, an
// address in an error message would match too.
var quickHostRE = regexp.MustCompile(`\|\s+https://([a-z0-9-]+\.trycloudflare\.com)\s+\|`)

var errQuickStopped = errors.New("cloudflared stopped")

// quickReady visits the new address the way a player at home would, but without
// asking the DNS of this network. Cloudflare can take minutes to publish a new
// name, and a router that asks too early remembers that it does not exist. So we
// go straight to Cloudflare, and nobody gets to see the address before it works.
func (a *App) quickReady(ctx context.Context, host string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c := http.Client{
		Transport: &http.Transport{
			DisableKeepAlives: true,
			// Every address of Cloudflare answers for every name of Cloudflare. The
			// certificate is still checked for the name of the tunnel.
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return new(net.Dialer).DialContext(ctx, network, quickZone)
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/api/public", nil)
	if err != nil {
		return err
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("X-App") != "Lanhalla" {
		return fmt.Errorf("Cloudflare answers %d", res.StatusCode)
	}
	// The name servers of Cloudflare themselves remember nothing. When this
	// network does not let us ask them, the visit above has to do.
	servers, err := net.DefaultResolver.LookupNS(ctx, "trycloudflare.com")
	if err != nil || len(servers) == 0 {
		return nil
	}
	r := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, net.JoinHostPort(servers[0].Host, "53"))
	}}
	var missing *net.DNSError
	if _, err := r.LookupNetIP(ctx, "ip4", host+"."); errors.As(err, &missing) && missing.IsNotFound {
		return err
	}
	return nil
}

// waitQuick marks the address as ready once it works.
func (a *App) waitQuick(ctx context.Context, run *quickRun) {
	for {
		if a.outside.quick.ready(ctx, run.host) == nil {
			a.outside.mu.Lock()
			run.ready = true
			a.outside.mu.Unlock()
			a.hub.changed()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(quickRetry):
		}
	}
}

// runQuick runs cloudflared until it stops or ctx ends.
func (a *App) runQuick(ctx context.Context, run *quickRun) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// A file of our own, because cloudflared would otherwise use the settings of
	// another tunnel on this PC.
	file := filepath.Join(a.store.dir, "tunnel.yml")
	if err := os.WriteFile(file, []byte("# Made by Lanhalla and replaced at each start.\nno-autoupdate: true\n"), 0o600); err != nil {
		return err
	}
	// http2 goes out over TCP only, so no program has to listen on the network.
	cmd := exec.CommandContext(ctx, a.outside.quick.exe, "tunnel", "--config", file, "--no-autoupdate", "--no-prechecks", "--management-diagnostics=false", "--protocol", "http2",
		"--metrics", "127.0.0.1:0", "--url", "http://127.0.0.1:"+strconv.Itoa(a.OutsidePort()))
	cmd.Dir = a.store.dir
	cmd.Env = slices.DeleteFunc(os.Environ(), func(s string) bool { return strings.HasPrefix(strings.ToUpper(s), "TUNNEL_") })
	out, in := io.Pipe()
	cmd.Stdout, cmd.Stderr = in, in
	cmd.WaitDelay = 2 * time.Second
	release, err := startTied(cmd)
	if err != nil {
		return err
	}
	defer release()
	ended := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		in.Close()
		ended <- err
	}()
	late := time.AfterFunc(quickPatience, cancel)
	defer late.Stop()

	host, last, registered := "", "", false
	lines := bufio.NewScanner(out)
	for lines.Scan() {
		line := lines.Text()
		if m := quickHostRE.FindStringSubmatch(line); m != nil && host == "" {
			host = m[1]
		}
		if host != "" && strings.Contains(line, "Registered tunnel connection") {
			registered = true
			if late.Stop() {
				a.outside.mu.Lock()
				run.host = host
				a.outside.mu.Unlock()
				a.hub.changed()
				go a.waitQuick(ctx, run)
			}
			break
		}
		last = line
	}
	// From here on the output can hold the addresses that visitors open, with
	// the secret of a link in it. So it is not kept or shown.
	io.Copy(io.Discard, out)
	err = <-ended
	if registered {
		return fmt.Errorf("%w: %v", errQuickStopped, err)
	}
	return errors.New("cloudflared did not start: " + last)
}
