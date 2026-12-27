package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"
)

// The light show: lamps react to what happens at the LAN party, and then go
// back to how they were. It is off until the main organiser turns it on.
//
// Fast flashes can cause a seizure in people with photosensitive epilepsy. So a
// lamp changes at most once every lightStep, always with a fade. WCAG allows
// three flashes per second; this is one change every three seconds.

const (
	lightStep = 3 * time.Second
	lightFade = 1500 * time.Millisecond
	lightGap  = 100 * time.Millisecond // between two lamps: Hue takes about 10 orders per second
	maxLamps  = 20
	// Lamps that could not be reached are put back later, but not after this.
	lampMemory = time.Hour
)

// The light shows. A final is first red for the losers, and then a party.
const (
	showStarted = "started"
	showResult  = "result"
	showLost    = "lost"
	showParty   = "champion"
)

type scene struct {
	hue, saturation float64
	brightness      int
}

// No red here: that is for the losers, and it is the riskiest colour to change to.
var partyHues = []float64{45, 280, 190, 120, 320, 220}

// scenes returns what each lamp shows, step by step.
func scenes(show string, lamp int) []scene {
	switch show {
	case showStarted:
		return []scene{{220, 0.9, 60}}
	case showResult:
		return []scene{{130, 0.9, 60}}
	case showLost:
		return []scene{{0, 1, 35}, {0, 1, 35}}
	}
	out := make([]scene, 8)
	for i := range out {
		out[i] = scene{partyHues[(i+lamp)%len(partyHues)], 0.9, 80}
	}
	return out
}

// lightsConfig belongs to this PC, and has the key of the box with lamps. So it
// is in a file of its own and never in the database, a backup or an answer.
type lightsConfig struct {
	On      bool            `json:"on"`
	Kind    string          `json:"kind"` // empty: not connected
	Host    string          `json:"host"`
	Key     string          `json:"key"`
	Cert    string          `json:"cert"`
	Lamps   []string        `json:"lamps"`
	Moments map[string]bool `json:"moments"`
	// How the lamps were before the show that is on now. It is kept in the
	// file, so that they also go back after a power cut.
	Before   map[string]lampWas `json:"before,omitempty"`
	BeforeAt time.Time          `json:"beforeAt,omitzero"`
}

type lights struct {
	file    string
	changed func()
	unit    time.Duration // one second, or less in a test
	wake    chan struct{}
	done    chan struct{}

	pairMu sync.Mutex // one attempt to connect at a time
	pair   pairing

	mu      sync.Mutex
	cfg     lightsConfig
	queue   []string
	forced  bool // the queue is a test: play it also when the light show is off
	cancel  context.CancelFunc
	busy    bool // a show is on, or the lamps are being put back
	problem string
}

var (
	lampKeyRE = regexp.MustCompile(`^[!-~]{8,1000}$`)
	lampIDRE  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,120}$`)
)

func loadLights(file string, changed func()) *lights {
	l := &lights{file: file, changed: changed, unit: time.Second, wake: make(chan struct{}, 1), done: make(chan struct{})}
	b, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(b, &l.cfg)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("lights.json: %v", err)
		l.cfg = lightsConfig{}
	}
	if _, ok := boxPorts[l.cfg.Kind]; !ok {
		l.cfg = lightsConfig{}
	}
	return l
}

// save needs the lock.
func (l *lights) save(next lightsConfig) error {
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := os.WriteFile(l.file, b, 0o600); err != nil {
		return err
	}
	l.cfg = next
	return nil
}

func (l *lights) time(d time.Duration) time.Duration {
	return time.Duration(float64(d) / float64(time.Second) * float64(l.unit))
}

// ---------- what happens ----------

// moment is told about everything at the LAN party. It never waits for a lamp.
func (l *lights) moment(m moment) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.cfg.On || m.Again { // a correction is no reason for a party
		return
	}
	want := l.cfg.Moments
	switch {
	case m.Kind == momentStarted && want[showStarted]:
		l.add(showStarted)
	case m.Kind == momentResult && m.Final && want[showParty]:
		if !m.Match.Walkover {
			l.add(showLost)
		}
	case m.Kind == momentResult && want[showResult] && !m.Match.Walkover:
		l.add(showResult)
	case m.Kind == momentChampion && want[showParty]:
		l.add(showParty)
	}
}

// add needs the lock. What is already waiting is not added again.
func (l *lights) add(show string) {
	if slices.Contains(l.queue, show) {
		return
	}
	l.queue = append(l.queue, show)
	poke(l.wake)
}

// stop ends the show at once. The lamps then go back to how they were.
func (l *lights) stop() {
	l.queue, l.forced = nil, false
	if l.cancel != nil {
		l.cancel()
	}
}

// run plays the shows one by one, until the server stops.
func (l *lights) run(ctx context.Context) {
	defer close(l.done)
	for {
		l.work(ctx)
		var again <-chan time.Time
		l.mu.Lock()
		if len(l.cfg.Before) > 0 {
			again = time.After(l.time(30 * time.Second))
		}
		l.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-l.wake:
		case <-again:
		}
	}
}

func (l *lights) work(ctx context.Context) {
	l.mu.Lock()
	idle := len(l.queue) == 0 && len(l.cfg.Before) == 0
	l.busy = !idle
	l.mu.Unlock()
	if idle {
		return
	}
	l.changed()
	for ctx.Err() == nil {
		l.mu.Lock()
		if len(l.queue) == 0 || len(l.cfg.Lamps) == 0 || !(l.cfg.On || l.forced) {
			l.queue, l.forced = nil, false
			l.mu.Unlock()
			break
		}
		show := l.queue[0]
		l.queue = l.queue[1:]
		cfg := l.cfg
		playing, cancel := context.WithCancel(ctx)
		l.cancel = cancel
		l.mu.Unlock()
		err := l.play(playing, cfg, show)
		stopped := playing.Err() != nil
		cancel()
		l.mu.Lock()
		l.cancel = nil
		if !stopped {
			l.setProblem(err)
		}
		l.mu.Unlock()
	}
	l.putAllBack()
	l.mu.Lock()
	l.busy = false
	l.mu.Unlock()
	l.changed()
}

// setProblem needs the lock.
func (l *lights) setProblem(err error) {
	l.problem = ""
	if err != nil {
		log.Printf("lights: %v", err)
		var e apiError
		errors.As(lampError(err), &e)
		l.problem = e.code
	}
}

func (l *lights) play(ctx context.Context, cfg lightsConfig, show string) error {
	box, c := openBox(cfg.Kind, cfg.Host, cfg.Key, cfg.Cert)
	defer c.http.CloseIdleConnections()
	all, err := box.lamps(ctx)
	if err != nil {
		return err
	}
	chosen := slices.DeleteFunc(all, func(x lamp) bool { return !slices.Contains(cfg.Lamps, x.ID) })
	if len(chosen) == 0 {
		return errLampNone
	}
	if err := l.remember(chosen); err != nil {
		return err
	}
	steps := make([][]scene, len(chosen))
	for i := range chosen {
		steps[i] = scenes(show, i)
	}
	for step := range steps[0] {
		var failed error
		worked := false
		for i, x := range chosen {
			s := steps[i][step]
			if step > 0 && s == steps[i][step-1] {
				worked = true
				continue
			}
			if err := box.show(ctx, x, look{s.hue, s.saturation, s.brightness, lightFade}); err != nil {
				failed = err
				if !worked && i >= 2 { // the box itself is gone: do not wait for all lamps
					break
				}
			} else {
				worked = true
			}
			if err := sleep(ctx, l.time(lightGap)); err != nil {
				return err
			}
		}
		if !worked {
			return failed
		}
		if err := sleep(ctx, l.time(lightStep)); err != nil {
			return err
		}
	}
	return nil
}

// remember saves how the lamps are, unless a show has already changed them.
func (l *lights) remember(chosen []lamp) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	next := l.cfg
	next.Before = map[string]lampWas{}
	for _, x := range chosen {
		next.Before[x.ID] = x.was
	}
	if time.Since(l.cfg.BeforeAt) < lampMemory {
		for id, was := range l.cfg.Before {
			next.Before[id] = was
		}
	}
	next.BeforeAt = time.Now()
	return l.save(next)
}

// putAllBack also works while the server stops, and then takes 5 seconds at most.
func (l *lights) putAllBack() {
	l.mu.Lock()
	cfg := l.cfg
	l.mu.Unlock()
	if len(cfg.Before) == 0 {
		return
	}
	left := map[string]lampWas{}
	var failed error
	if time.Since(cfg.BeforeAt) < lampMemory {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		box, c := openBox(cfg.Kind, cfg.Host, cfg.Key, cfg.Cert)
		defer c.http.CloseIdleConnections()
		// A lamp that was off first gets its old colour. Otherwise it would
		// still be in party mode when someone turns it on tomorrow.
		each := func(do func(id string, was lampWas) error) {
			for id, was := range cfg.Before {
				if _, bad := left[id]; bad {
					continue
				}
				if err := do(id, was); err != nil && !errors.Is(err, errLampGone) {
					left[id], failed = was, err
				}
				sleep(ctx, l.time(lightGap))
			}
		}
		each(func(id string, was lampWas) error { return box.putBack(ctx, id, was.Look) })
		sleep(ctx, l.time(backFade))
		each(func(id string, was lampWas) error {
			if was.On {
				return nil
			}
			return box.off(ctx, id)
		})
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	next := l.cfg
	next.Before = left
	if err := l.save(next); err != nil {
		log.Printf("lights.json: %v", err)
	}
	if failed != nil {
		l.setProblem(failed)
	}
}

// ---------- for the management page ----------

var errLampNone = fail(http.StatusConflict, "lights_none")

func (a *App) lightRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/lights/find", a.owner(a.findLights))
	mux.HandleFunc("POST /api/admin/lights/connect", a.owner(a.connectLights))
	mux.HandleFunc("GET /api/admin/lights/lamps", a.owner(a.listLamps))
	mux.HandleFunc("PUT /api/admin/lights", a.owner(a.saveLights))
	mux.HandleFunc("DELETE /api/admin/lights", a.owner(a.deleteLights))
	mux.HandleFunc("POST /api/admin/lights/test", a.owner(a.testLights))
	mux.HandleFunc("POST /api/admin/lights/stop", a.admin(a.stopLights))
}

// lightsNow never has the key. Other admins only see whether it is on.
func (a *App) lightsNow(owner bool) map[string]any {
	l := a.lights
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[string]any{"on": l.cfg.On, "busy": l.busy}
	if owner {
		moments := map[string]bool{}
		for _, name := range []string{showStarted, showResult, showParty} {
			moments[name] = l.cfg.Moments[name]
		}
		out["kind"], out["host"], out["problem"], out["moments"] = l.cfg.Kind, l.cfg.Host, l.problem, moments
		out["lamps"] = append([]string{}, l.cfg.Lamps...)
	}
	return out
}

// findLights asks Philips Hue for the address of the bridge in this network.
// It is the only thing that goes to the internet, and only after a click.
func (a *App) findLights(w http.ResponseWriter, r *http.Request) error {
	var in struct{}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://discovery.meethue.com/", nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Lanhalla")
	res, err := a.sso.http.Do(req)
	if err != nil {
		return fail(http.StatusConflict, "lights_not_found")
	}
	defer res.Body.Close()
	hosts, err := foundBridges(res)
	if err != nil || len(hosts) == 0 {
		return fail(http.StatusConflict, "lights_not_found")
	}
	return writeJSON(w, http.StatusOK, map[string]any{"hosts": hosts})
}

func foundBridges(res *http.Response) ([]string, error) {
	var found []struct {
		IP string `json:"internalipaddress"`
	}
	if res.StatusCode != http.StatusOK {
		return nil, errors.New("no answer")
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&found); err != nil {
		return nil, err
	}
	out := []string{}
	for _, x := range found {
		if ip, err := netip.ParseAddr(x.IP); err == nil && ip.IsPrivate() {
			out = append(out, ip.String())
		}
	}
	return out, nil
}

func (a *App) connectLights(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Kind string `json:"kind"`
		Host string `json:"host"`
		Key  string `json:"key"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	host, err := boxAddress(in.Kind, in.Host)
	if err != nil {
		return err
	}
	l := a.lights
	l.pairMu.Lock()
	defer l.pairMu.Unlock()
	l.mu.Lock()
	connected := l.cfg.Kind != ""
	l.mu.Unlock()
	if connected {
		return errChanged
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	key, cert, err := connectBox(ctx, in.Kind, host, in.Key, &l.pair)
	if err != nil {
		if e := lampError(err); e != err {
			log.Printf("lights: %v", err)
			err = e
		}
		return err
	}
	l.mu.Lock()
	l.problem = ""
	err = l.save(lightsConfig{Kind: in.Kind, Host: host, Key: key, Cert: cert, Moments: map[string]bool{showResult: true, showParty: true}})
	l.mu.Unlock()
	if err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) listLamps(w http.ResponseWriter, r *http.Request) error {
	a.lights.mu.Lock()
	cfg := a.lights.cfg
	a.lights.mu.Unlock()
	if cfg.Kind == "" {
		return errNotFound
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	box, c := openBox(cfg.Kind, cfg.Host, cfg.Key, cfg.Cert)
	defer c.http.CloseIdleConnections()
	lamps, err := box.lamps(ctx)
	if err != nil {
		return lampError(err)
	}
	return writeJSON(w, http.StatusOK, map[string]any{"lamps": lamps})
}

func (a *App) saveLights(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		On      bool            `json:"on"`
		Lamps   []string        `json:"lamps"`
		Moments map[string]bool `json:"moments"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	slices.Sort(in.Lamps)
	in.Lamps = slices.Compact(in.Lamps)
	if len(in.Lamps) > maxLamps {
		return bad("lights_many")
	}
	for _, id := range in.Lamps {
		if !lampIDRE.MatchString(id) {
			return bad("bad_request")
		}
	}
	for name := range in.Moments {
		if name != showStarted && name != showResult && name != showParty {
			return bad("bad_request")
		}
	}
	if in.On && len(in.Lamps) == 0 {
		return errLampNone
	}
	l := a.lights
	l.mu.Lock()
	next := l.cfg
	next.On, next.Lamps, next.Moments = in.On, in.Lamps, in.Moments
	err := errNotFound
	if l.cfg.Kind != "" {
		err = l.save(next)
	}
	if err == nil && !in.On {
		l.stop()
	}
	l.mu.Unlock()
	if err != nil {
		return err
	}
	return a.done(w)
}

// stopLights ends the show and turns the light show off, until the main
// organiser turns it on again.
func (a *App) stopLights(w http.ResponseWriter, r *http.Request) error {
	var in struct{}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	l := a.lights
	l.mu.Lock()
	l.stop()
	next := l.cfg
	next.On = false
	err := l.save(next)
	l.mu.Unlock()
	if err != nil {
		return err
	}
	return a.done(w)
}

// deleteLights forgets the box and its key, once the lamps are back.
func (a *App) deleteLights(w http.ResponseWriter, r *http.Request) error {
	l := a.lights
	l.mu.Lock()
	l.stop()
	l.cfg.On = false // nothing new starts while we wait
	l.mu.Unlock()
	for range 80 {
		l.mu.Lock()
		busy := l.busy || len(l.queue) > 0
		l.mu.Unlock()
		if !busy || sleep(r.Context(), 100*time.Millisecond) != nil {
			break
		}
	}
	l.mu.Lock()
	l.problem = ""
	err := l.save(lightsConfig{})
	l.mu.Unlock()
	if err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) testLights(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Show string `json:"show"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	l := a.lights
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.cfg.Lamps) == 0 {
		return errLampNone
	}
	if l.busy || len(l.queue) > 0 {
		return errChanged
	}
	l.forced = true
	switch in.Show {
	case showStarted, showResult:
		l.add(in.Show)
	case showParty:
		l.add(showLost)
		l.add(showParty)
	default:
		l.forced = false
		return bad("bad_request")
	}
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) lightsFile() string { return filepath.Join(a.store.dir, "lights.json") }
