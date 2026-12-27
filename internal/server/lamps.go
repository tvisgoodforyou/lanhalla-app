package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// This file talks to the box that the lamps are connected to. Everything stays
// on the local network. To add a brand, make a new lampBox and name it in
// boxPorts, openBox and connectBox. lights.go decides what the lamps do.

// lamp is a lamp that can take part. Only lamps that can be dimmed are listed.
type lamp struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Room  string `json:"room"`
	Color bool   `json:"color"`

	was lampWas
}

// lampWas is how a lamp was before the show. Look is up to the kind of box.
type lampWas struct {
	On   bool            `json:"on"`
	Look json.RawMessage `json:"look"`
}

// look is what a lamp has to show. A lamp without colour only gets the brightness.
type look struct {
	hue        float64 // degrees
	saturation float64 // 0 to 1
	brightness int     // percent
	fade       time.Duration
}

type lampBox interface {
	lamps(ctx context.Context) ([]lamp, error)
	show(ctx context.Context, l lamp, to look) error
	// putBack turns the lamp on with its old look; off turns it off.
	putBack(ctx context.Context, id string, old json.RawMessage) error
	off(ctx context.Context, id string) error
}

const (
	boxHue  = "hue"
	boxIKEA = "ikea"
	boxHA   = "homeassistant"

	backFade = 400 * time.Millisecond // for putting the old light back
)

// The port of each kind of box. Only Home Assistant may have another one.
var boxPorts = map[string]string{boxHue: "443", boxIKEA: "8443", boxHA: "8123"}

var (
	errLampButton  = fail(http.StatusConflict, "lights_button")
	errLampRefused = fail(http.StatusConflict, "lights_refused")
	errLampCert    = fail(http.StatusConflict, "lights_cert")
	errLampReach   = fail(http.StatusConflict, "lights_unreachable")
	errLampGone    = errors.New("this lamp no longer exists")
)

// lampError turns what went wrong into something the page can explain.
func lampError(err error) error {
	var e apiError
	if err == nil || errors.As(err, &e) {
		return err
	}
	return errLampReach
}

// boxAddress accepts only an IP address on the local network, never a name:
// names can be made to point somewhere else.
func boxAddress(kind, typed string) (string, error) {
	typed = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(typed), "http://"), "/")
	port, known := boxPorts[kind]
	if !known {
		return "", bad("bad_request")
	}
	if host, p, err := net.SplitHostPort(typed); err == nil && kind == boxHA {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil || n == 0 {
			return "", bad("lights_address")
		}
		typed, port = host, strconv.FormatUint(n, 10)
	}
	ip, err := netip.ParseAddr(typed)
	if err != nil || ip.Zone() != "" || !isLocalNetwork(ip.Unmap()) {
		return "", bad("lights_address")
	}
	return net.JoinHostPort(ip.Unmap().String(), port), nil
}

// boxClient is the connection with a box.
type boxClient struct {
	base   string
	header http.Header
	http   *http.Client
	cert   string // hash of the certificate it must have; the first one when empty
}

// newBoxClient makes a connection. A box on the local network has a certificate
// that no browser would trust. So we remember the one it had when it was
// connected, for which someone pressed its button, and accept no other.
func newBoxClient(base, cert string) *boxClient {
	c := &boxClient{base: base, header: http.Header{}, cert: cert}
	dialer := net.Dialer{Timeout: 3 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || !isLocalNetwork(ap.Addr().Unmap()) {
			return errors.New("not on the local network")
		}
		return nil
	}}
	c.http = &http.Client{
		Timeout:       4 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{ // without a proxy
			DialContext: dialer.DialContext, MaxConnsPerHost: 1, IdleConnTimeout: 3 * time.Second,
			TLSHandshakeTimeout: 3 * time.Second,
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true, // replaced by the check below
				VerifyConnection: func(s tls.ConnectionState) error {
					sum := sha256.Sum256(s.PeerCertificates[0].Raw)
					hash := hex.EncodeToString(sum[:])
					if c.cert == "" {
						c.cert = hash
					}
					if c.cert != hash {
						return errLampCert
					}
					return nil
				},
			},
		},
	}
	return c
}

// call sends JSON, or a form when in is url.Values, and reads JSON.
func (c *boxClient) call(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	kind := "application/json"
	if form, ok := in.(url.Values); ok {
		body, kind = []byte(form.Encode()), "application/x-www-form-urlencoded"
	} else if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	for try := 1; ; try++ {
		req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header = c.header.Clone()
		if in != nil {
			req.Header.Set("Content-Type", kind)
		}
		res, err := c.http.Do(req)
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
		res.Body.Close()
		if err != nil {
			return err
		}
		switch {
		case res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusServiceUnavailable:
			if try == 3 {
				return fmt.Errorf("the box with lamps is too busy: %d", res.StatusCode)
			}
			if err := sleep(ctx, time.Duration(try)*300*time.Millisecond); err != nil {
				return err
			}
			continue
		case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
			return errLampRefused
		case res.StatusCode == http.StatusNotFound:
			return errLampGone
		case res.StatusCode < 200 || res.StatusCode > 299:
			return fmt.Errorf("the box with lamps answered %d", res.StatusCode)
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal(b, out)
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func openBox(kind, host, key, cert string) (lampBox, *boxClient) {
	base := "https://" + host
	if kind == boxHA {
		base = "http://" + host
	}
	c := newBoxClient(base, cert)
	switch kind {
	case boxHue:
		c.header.Set("hue-application-key", key)
		return hueBox{c}, c
	case boxIKEA:
		c.header.Set("Authorization", "Bearer "+key)
		return ikeaBox{c}, c
	}
	c.header.Set("Authorization", "Bearer "+key)
	return haBox{c}, c
}

// pairing is a hub from IKEA of which someone still has to press the button.
type pairing struct {
	host, code, verifier, cert string
	since                      time.Time
}

// connectBox asks a box for a key. It returns errLampButton until someone has
// pressed the button on it, so ask again every few seconds. Home Assistant has
// no button: its user makes the key there.
func connectBox(ctx context.Context, kind, host, typed string, wait *pairing) (key, cert string, err error) {
	switch kind {
	case boxHue:
		c := newBoxClient("https://"+host, "")
		defer c.http.CloseIdleConnections()
		var out []struct {
			Error *struct {
				Type int `json:"type"`
			} `json:"error"`
			Success struct {
				Username string `json:"username"`
			} `json:"success"`
		}
		if err := c.call(ctx, http.MethodPost, "/api", map[string]string{"devicetype": "lanhalla#pc"}, &out); err != nil {
			return "", "", err
		}
		if len(out) == 1 && out[0].Error != nil && out[0].Error.Type == 101 {
			return "", "", errLampButton
		}
		if len(out) != 1 || out[0].Success.Username == "" {
			return "", "", errLampRefused
		}
		key, cert = out[0].Success.Username, c.cert
	case boxIKEA:
		if wait.host != host || time.Since(wait.since) > 55*time.Second {
			c := newBoxClient("https://"+host, "")
			defer c.http.CloseIdleConnections()
			verifier := rand.Text() + rand.Text()
			sum := sha256.Sum256([]byte(verifier))
			q := url.Values{"audience": {"homesmart.local"}, "response_type": {"code"}, "code_challenge_method": {"S256"},
				"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}}
			var out struct {
				Code string `json:"code"`
			}
			if err := c.call(ctx, http.MethodGet, "/v1/oauth/authorize?"+q.Encode(), nil, &out); err != nil {
				return "", "", err
			}
			*wait = pairing{host, out.Code, verifier, c.cert, time.Now()}
			return "", "", errLampButton
		}
		c := newBoxClient("https://"+host, wait.cert)
		defer c.http.CloseIdleConnections()
		var out struct {
			Token string `json:"access_token"`
		}
		err := c.call(ctx, http.MethodPost, "/v1/oauth/token", url.Values{"code": {wait.code}, "name": {"lanhalla"},
			"grant_type": {"authorization_code"}, "code_verifier": {wait.verifier}}, &out)
		if errors.Is(err, errLampRefused) {
			return "", "", errLampButton
		}
		if err != nil {
			return "", "", err
		}
		key, cert = out.Token, c.cert
		*wait = pairing{}
	default:
		key = strings.TrimSpace(typed)
	}
	if !lampKeyRE.MatchString(key) {
		return "", "", errLampRefused
	}
	box, c := openBox(kind, host, key, cert)
	defer c.http.CloseIdleConnections()
	if _, err := box.lamps(ctx); err != nil { // it has to work
		return "", "", err
	}
	return key, cert, nil
}

// ---------- Philips Hue: the bridge, with lamps of every brand that joined it ----------

type hueBox struct{ c *boxClient }

type hueXY struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type hueColor struct {
	XY hueXY `json:"xy"`
}

type hueDim struct {
	Brightness float64 `json:"brightness"`
}

type huePoint struct {
	Color hueColor `json:"color"`
}

type hueGradient struct {
	Points []huePoint `json:"points"`
	Mode   string     `json:"mode,omitempty"`
}

type hueTemp struct {
	Mirek *int `json:"mirek"`
}

// hueLook is the old look, in the form in which the bridge takes it back.
type hueLook struct {
	Dimming  *hueDim      `json:"dimming,omitempty"`
	Color    *hueColor    `json:"color,omitempty"`
	Temp     *hueTemp     `json:"color_temperature,omitempty"`
	Gradient *hueGradient `json:"gradient,omitempty"`
}

func (b hueBox) lamps(ctx context.Context) ([]lamp, error) {
	type ref struct {
		RID string `json:"rid"`
	}
	var lights struct {
		Data []struct {
			ID       string `json:"id"`
			Owner    ref    `json:"owner"`
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			On struct {
				On bool `json:"on"`
			} `json:"on"`
			hueLook
		} `json:"data"`
	}
	var rooms struct {
		Data []struct {
			Children []ref `json:"children"`
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		} `json:"data"`
	}
	if err := b.c.call(ctx, http.MethodGet, "/clip/v2/resource/light", nil, &lights); err != nil {
		return nil, err
	}
	if err := b.c.call(ctx, http.MethodGet, "/clip/v2/resource/room", nil, &rooms); err != nil {
		return nil, err
	}
	room := map[string]string{}
	for _, r := range rooms.Data {
		for _, c := range r.Children {
			room[c.RID] = r.Metadata.Name
		}
	}
	out := []lamp{}
	for _, x := range lights.Data {
		if x.Dimming == nil {
			continue
		}
		old := hueLook{Dimming: x.Dimming}
		switch {
		case x.Temp != nil && x.Temp.Mirek != nil: // null while the lamp shows a colour
			old.Temp = x.Temp
		case x.Gradient != nil && len(x.Gradient.Points) > 1:
			old.Gradient = x.Gradient
		case x.Color != nil:
			old.Color = x.Color
		}
		raw, err := json.Marshal(old)
		if err != nil {
			return nil, err
		}
		out = append(out, lamp{ID: x.ID, Name: x.Metadata.Name, Room: room[x.Owner.RID], Color: x.Color != nil, was: lampWas{x.On.On, raw}})
	}
	return out, nil
}

func (b hueBox) put(ctx context.Context, id string, on bool, more hueLook, fade time.Duration) error {
	return b.c.call(ctx, http.MethodPut, "/clip/v2/resource/light/"+url.PathEscape(id), struct {
		On       map[string]bool  `json:"on"`
		Dynamics map[string]int64 `json:"dynamics"`
		hueLook
	}{map[string]bool{"on": on}, map[string]int64{"duration": fade.Milliseconds()}, more}, nil)
}

func (b hueBox) show(ctx context.Context, l lamp, to look) error {
	next := hueLook{Dimming: &hueDim{float64(to.brightness)}}
	if l.Color {
		next.Color = &hueColor{toXY(to.hue, to.saturation)}
	}
	return b.put(ctx, l.ID, true, next, to.fade)
}

func (b hueBox) putBack(ctx context.Context, id string, old json.RawMessage) error {
	var l hueLook
	if err := json.Unmarshal(old, &l); err != nil {
		return err
	}
	return b.put(ctx, id, true, l, backFade)
}

func (b hueBox) off(ctx context.Context, id string) error {
	return b.put(ctx, id, false, hueLook{}, backFade)
}

// toXY gives a full colour the way Hue wants it: as a point in the CIE diagram.
func toXY(hue, saturation float64) hueXY {
	channel := func(n float64) float64 { // from HSV to linear light
		k := math.Mod(n+hue/60, 6)
		v := 1 - saturation*max(0, min(k, 4-k, 1))
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	r, g, b := channel(5), channel(3), channel(1)
	x := 0.4124*r + 0.3576*g + 0.1805*b
	y := 0.2126*r + 0.7152*g + 0.0722*b
	z := 0.0193*r + 0.1192*g + 0.9505*b
	round := func(f float64) float64 { return math.Round(f*10000) / 10000 }
	return hueXY{round(x / (x + y + z)), round(y / (x + y + z))}
}

// ---------- IKEA: the Dirigera hub ----------

// IKEA does not describe this for others. It follows what the open libraries
// for this hub found out, and an update of the hub can break it.
type ikeaBox struct{ c *boxClient }

type ikeaLook struct {
	Level      int      `json:"lightLevel"`
	Temp       *int     `json:"colorTemperature,omitempty"`
	Hue        *float64 `json:"colorHue,omitempty"`
	Saturation *float64 `json:"colorSaturation,omitempty"`
}

func (b ikeaBox) lamps(ctx context.Context) ([]lamp, error) {
	var devices []struct {
		ID         string `json:"id"`
		Type       string `json:"type"`
		Reachable  bool   `json:"isReachable"`
		Attributes struct {
			Name string `json:"customName"`
			On   bool   `json:"isOn"`
			Mode string `json:"colorMode"`
			ikeaLook
		} `json:"attributes"`
		Room struct {
			Name string `json:"name"`
		} `json:"room"`
	}
	if err := b.c.call(ctx, http.MethodGet, "/v1/devices", nil, &devices); err != nil {
		return nil, err
	}
	out := []lamp{}
	for _, x := range devices {
		if x.Type != "light" || !x.Reachable || x.Attributes.Level == 0 {
			continue
		}
		color := x.Attributes.Hue != nil && x.Attributes.Saturation != nil
		old := x.Attributes.ikeaLook
		if color && x.Attributes.Mode == "color" {
			old.Temp = nil
		} else {
			old.Hue, old.Saturation = nil, nil
		}
		raw, err := json.Marshal(old)
		if err != nil {
			return nil, err
		}
		out = append(out, lamp{ID: x.ID, Name: x.Attributes.Name, Room: x.Room.Name, Color: color, was: lampWas{x.Attributes.On, raw}})
	}
	return out, nil
}

// patch changes one thing: the hub does not take everything together.
func (b ikeaBox) patch(ctx context.Context, id string, attributes map[string]any, fade time.Duration) error {
	change := map[string]any{"attributes": attributes}
	if fade > 0 {
		change["transitionTime"] = fade.Milliseconds()
	}
	return b.c.call(ctx, http.MethodPatch, "/v1/devices/"+url.PathEscape(id), []any{change}, nil)
}

func (b ikeaBox) set(ctx context.Context, id string, to ikeaLook, fade time.Duration) error {
	if err := b.patch(ctx, id, map[string]any{"isOn": true}, 0); err != nil {
		return err
	}
	switch {
	case to.Hue != nil && to.Saturation != nil:
		if err := b.patch(ctx, id, map[string]any{"colorHue": *to.Hue, "colorSaturation": *to.Saturation}, fade); err != nil {
			return err
		}
	case to.Temp != nil:
		if err := b.patch(ctx, id, map[string]any{"colorTemperature": *to.Temp}, fade); err != nil {
			return err
		}
	}
	return b.patch(ctx, id, map[string]any{"lightLevel": to.Level}, fade)
}

func (b ikeaBox) show(ctx context.Context, l lamp, to look) error {
	next := ikeaLook{Level: to.brightness}
	if l.Color {
		next.Hue, next.Saturation = &to.hue, &to.saturation
	}
	return b.set(ctx, l.ID, next, to.fade)
}

func (b ikeaBox) putBack(ctx context.Context, id string, old json.RawMessage) error {
	var l ikeaLook
	if err := json.Unmarshal(old, &l); err != nil {
		return err
	}
	return b.set(ctx, id, l, backFade)
}

func (b ikeaBox) off(ctx context.Context, id string) error {
	return b.patch(ctx, id, map[string]any{"isOn": false}, 0)
}

// ---------- Home Assistant: every other brand, also Matter ----------

type haBox struct{ c *boxClient }

// What Home Assistant calls the colour of a lamp in each of its colour modes.
var haModes = map[string]string{"color_temp": "color_temp_kelvin", "hs": "hs_color", "xy": "xy_color", "rgb": "rgb_color",
	"rgbw": "rgbw_color", "rgbww": "rgbww_color"}

func (b haBox) lamps(ctx context.Context) ([]lamp, error) {
	var states []struct {
		ID         string                     `json:"entity_id"`
		State      string                     `json:"state"`
		Attributes map[string]json.RawMessage `json:"attributes"`
	}
	if err := b.c.call(ctx, http.MethodGet, "/api/states", nil, &states); err != nil {
		return nil, err
	}
	out := []lamp{}
	for _, x := range states {
		if !strings.HasPrefix(x.ID, "light.") || (x.State != "on" && x.State != "off") {
			continue
		}
		var name, mode string
		var modes []string
		json.Unmarshal(x.Attributes["friendly_name"], &name) // missing or odd: empty
		json.Unmarshal(x.Attributes["color_mode"], &mode)
		json.Unmarshal(x.Attributes["supported_color_modes"], &modes)
		dim, color := false, false
		for _, m := range modes {
			dim = dim || (m != "onoff" && m != "unknown")
			color = color || (haModes[m] != "" && m != "color_temp")
		}
		if !dim {
			continue
		}
		if name == "" {
			name = x.ID
		}
		// A lamp that is off does not tell its colour, so there is nothing to put back.
		old := map[string]json.RawMessage{}
		for _, key := range []string{"brightness", haModes[mode]} {
			if v := x.Attributes[key]; v != nil && string(v) != "null" {
				old[key] = v
			}
		}
		raw, err := json.Marshal(old)
		if err != nil {
			return nil, err
		}
		out = append(out, lamp{ID: x.ID, Name: name, Color: color, was: lampWas{x.State == "on", raw}})
	}
	return out, nil
}

func (b haBox) service(ctx context.Context, name, id string, fade time.Duration, more map[string]any) error {
	data := map[string]any{"entity_id": id, "transition": fade.Seconds()}
	for k, v := range more {
		data[k] = v
	}
	return b.c.call(ctx, http.MethodPost, "/api/services/light/"+name, data, nil)
}

func (b haBox) show(ctx context.Context, l lamp, to look) error {
	more := map[string]any{"brightness_pct": to.brightness}
	if l.Color {
		more["hs_color"] = []float64{to.hue, to.saturation * 100}
	}
	return b.service(ctx, "turn_on", l.ID, to.fade, more)
}

func (b haBox) putBack(ctx context.Context, id string, old json.RawMessage) error {
	var more map[string]any
	if err := json.Unmarshal(old, &more); err != nil {
		return err
	}
	if len(more) == 0 {
		return nil
	}
	return b.service(ctx, "turn_on", id, backFade, more)
}

func (b haBox) off(ctx context.Context, id string) error {
	return b.service(ctx, "turn_off", id, backFade, nil)
}
