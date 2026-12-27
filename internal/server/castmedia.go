package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"log"
	gomaps "maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// This file starts and stops MediaMTX and keeps an eye on it.

const (
	castBroadcast = "uitzending" // the path of the broadcast in MediaMTX
	castPoll      = time.Second
	castSilence   = 4 * time.Second  // a player without new pictures is gone
	castRetry     = 10 * time.Second // after MediaMTX stopped by itself
)

// The ports, counted from cast.port. Only castUDP is open to the network.
const (
	castHTTP = iota
	castAPI
	castUDP
	castRTMP
)

func castPath(id int64) string { return "speler-" + strconv.FormatInt(id, 10) }

func (c *cast) addr(port int) string { return "127.0.0.1:" + strconv.Itoa(c.port+port) }

func (c *cast) mediaURL(path string) string { return "http://" + c.addr(castHTTP) + "/" + path }
func (c *cast) apiURL(path string) string   { return "http://" + c.addr(castAPI) + "/v3/" + path }

// ask sends a request to MediaMTX, with the password of this run.
func (c *cast) ask(ctx context.Context, method, url, contentType string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	req.SetBasicAuth("lanhalla", c.pass)
	c.mu.Unlock()
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return c.http.Do(req)
}

// mediaConfig turns off everything that Lanhalla does not use. MediaMTX only
// listens to this PC, except for the pictures themselves (UDP), which are
// encrypted and only accepted after a question through Lanhalla.
//
// The stream keys are not in this file: Lanhalla tells them after the start.
func (c *cast) mediaConfig(pass, studio string, hosts []string) string {
	list, _ := json.Marshal(hosts)
	return fmt.Sprintf(`# Made by Lanhalla and replaced at each start.
logLevel: warn
rtsp: false
hls: false
srt: false
moq: false
metrics: false
pprof: false
playback: false
api: true
apiAddress: %s
rtmp: true
rtmpAddress: %s
webrtc: true
webrtcAddress: %s
webrtcAllowOrigins: []
webrtcLocalUDPAddress: :%d
webrtcIPsFromInterfaces: false
webrtcAdditionalHosts: %s
authMethod: internal
authInternalUsers:
  - user: lanhalla
    pass: %s
    ips: [127.0.0.1]
    permissions:
      - action: api
      - action: publish
        path: ~^speler-
      - action: read
        path: ~^speler-
  - user: studio
    pass: %s
    ips: [127.0.0.1]
    permissions:
      - action: publish
        path: %s
paths:
  "~^speler-[0-9]+$": {}
`, c.addr(castAPI), c.addr(castRTMP), c.addr(castHTTP), c.port+castUDP, list, pass, studio, castBroadcast)
}

func castHosts() []string {
	if hosts := LANAddresses(); len(hosts) > 0 {
		return hosts
	}
	return []string{"127.0.0.1"} // no network: still works on this PC
}

// runCast keeps MediaMTX running while the game view is on.
func (a *App) runCast(ctx context.Context) {
	c := a.cast
	defer close(c.done)
	for ctx.Err() == nil {
		c.mu.Lock()
		on := c.cfg.On
		if !on {
			c.problem = ""
		}
		c.mu.Unlock()
		wait := make(<-chan time.Time)
		if on {
			err := a.runMedia(ctx)
			c.mu.Lock()
			c.running, c.director.shown, c.director.online = false, nil, nil
			clear(c.targets)
			c.problem = ""
			if err != nil {
				log.Printf("cast: %v", err)
				c.problem = "cast_stopped"
				wait = time.After(castRetry)
			}
			again := err == nil && c.cfg.On
			c.mu.Unlock()
			c.changed()
			if again {
				continue
			}
		}
		select {
		case <-ctx.Done():
		case <-c.wake:
		case <-wait:
		}
	}
}

// runMedia returns nil when MediaMTX was stopped on purpose.
func (a *App) runMedia(ctx context.Context) error {
	c := a.cast
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	hosts := castHosts()
	c.mu.Lock()
	c.pass, c.newKeys = rand.Text(), true
	conf := c.mediaConfig(c.pass, c.cfg.Studio, hosts)
	c.mu.Unlock()
	file := filepath.Join(filepath.Dir(c.file), "mediamtx.yml")
	if err := os.WriteFile(file, []byte(conf), 0o600); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, c.exe, file)
	cmd.Dir = filepath.Dir(c.file)
	// Settings from outside must not change what is in the file.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(s string) bool { return strings.HasPrefix(strings.ToUpper(s), "MTX_") })
	out, in := io.Pipe()
	cmd.Stdout, cmd.Stderr = in, in
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return err
	}
	release := tieToUs(cmd.Process)
	defer release()
	go c.logMedia(out)
	ended := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		in.Close()
		ended <- err
	}()
	stop := func() error {
		cancel()
		<-ended
		return nil
	}

	started := time.Now()
	bytesSeen := map[int64]uint64{}
	lastNew := map[int64]time.Time{}
	tick := time.NewTicker(castPoll)
	defer tick.Stop()
	for n := 0; ; n++ {
		select {
		case <-ctx.Done():
			return stop()
		case err := <-ended:
			return fmt.Errorf("MediaMTX stopped: %v", err)
		case <-c.wake:
		case <-tick.C:
		}
		c.mu.Lock()
		on, was := c.cfg.On, c.running
		c.mu.Unlock()
		// Another network address: players could not reach MediaMTX any more.
		if !on || (n%10 == 9 && !slices.Equal(hosts, castHosts())) {
			return stop()
		}
		got, broadcast, err := c.paths(ctx)
		if err != nil {
			if was || time.Since(started) > 15*time.Second {
				stop()
				return fmt.Errorf("MediaMTX does not answer: %w", err)
			}
			continue // it is still starting
		}
		if err := c.tellKeys(ctx); err != nil {
			stop()
			return err
		}
		now, online := time.Now(), []int64{}
		for id, n := range got {
			if n != bytesSeen[id] {
				bytesSeen[id], lastNew[id] = n, now
			}
			if now.Sub(lastNew[id]) < castSilence {
				online = append(online, id)
			}
		}
		matches, err := a.store.castMatches()
		if err != nil {
			log.Printf("cast: %v", err)
		}
		targets := map[string]string{}
		if broadcast {
			targets = c.targetStates(ctx)
		}
		c.mu.Lock()
		before := fmt.Sprint(c.running, c.director.online, c.targets)
		c.running, c.targets = true, targets
		c.problem = ""
		changed := c.director.step(online, matches, c.cfg.Two, time.Duration(c.cfg.Seconds)*time.Second, now)
		changed = changed || before != fmt.Sprint(true, c.director.online, targets)
		c.mu.Unlock()
		if changed {
			c.changed()
		}
	}
}

// getJSON reads one answer of the API of MediaMTX.
func (c *cast) getJSON(ctx context.Context, path string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	res, err := c.ask(ctx, http.MethodGet, c.apiURL(path), "", nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(v)
}

// paths returns the players who are connected, with how much they have sent, and
// whether OBS is broadcasting.
func (c *cast) paths(ctx context.Context) (players map[int64]uint64, broadcast bool, err error) {
	var list struct {
		Items []struct {
			Name   string `json:"name"`
			Online bool   `json:"online"`
			Bytes  uint64 `json:"inboundBytes"`
		} `json:"items"`
	}
	if err := c.getJSON(ctx, "paths/list?itemsPerPage=1000", &list); err != nil {
		return nil, false, err
	}
	players = map[int64]uint64{}
	for _, x := range list.Items {
		if x.Name == castBroadcast {
			broadcast = x.Online
		}
		number, player := strings.CutPrefix(x.Name, "speler-")
		if id, err := strconv.ParseInt(number, 10, 64); player && err == nil && x.Online {
			players[id] = x.Bytes
		}
	}
	return players, broadcast, nil
}

// tellKeys gives MediaMTX the stream keys. Without any, a broadcast goes nowhere.
func (c *cast) tellKeys(ctx context.Context) error {
	c.mu.Lock()
	if !c.newKeys {
		c.mu.Unlock()
		return nil
	}
	c.newKeys = false
	forward := []map[string]string{}
	for _, p := range castPlatforms {
		if key := c.cfg.Keys[p.name]; key != "" {
			forward = append(forward, map[string]string{"dest": p.dest + key})
		}
	}
	c.mu.Unlock()
	body, err := json.Marshal(map[string]any{"forward": forward})
	if err != nil {
		return err
	}
	res, err := c.ask(ctx, http.MethodPost, c.apiURL("config/paths/replace/"+castBroadcast), "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	res.Body.Close() // its text could hold a key, so only the number is used
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("MediaMTX refused the broadcast settings: %d", res.StatusCode)
	}
	return nil
}

// targetStates tells for each platform whether the broadcast arrives there.
func (c *cast) targetStates(ctx context.Context) map[string]string {
	var list struct {
		Items []struct {
			State string `json:"state"`
		} `json:"items"`
	}
	out := map[string]string{}
	if c.getJSON(ctx, "paths/forward-dests/list?path="+castBroadcast, &list) != nil {
		return out // nothing is being broadcast
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	i := 0
	for _, p := range castPlatforms {
		if c.cfg.Keys[p.name] != "" && i < len(list.Items) {
			out[p.name] = list.Items[i].State
			i++
		}
	}
	return out
}

// logMedia shows what MediaMTX reports, without any secret.
func (c *cast) logMedia(out io.Reader) {
	lines := bufio.NewScanner(out)
	for lines.Scan() {
		log.Print("mediamtx: " + c.hide(lines.Text()))
	}
	io.Copy(io.Discard, out) // a line that is too long must not block MediaMTX
}

func (c *cast) hide(line string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, secret := range append([]string{c.pass, c.cfg.Studio}, slices.Collect(gomaps.Values(c.cfg.Keys))...) {
		if secret != "" {
			line = strings.ReplaceAll(line, secret, "***")
		}
	}
	return line
}
