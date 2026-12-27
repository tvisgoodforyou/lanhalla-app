package server

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Web push: a message goes to the push service of the maker of the browser,
// which wakes up the phone. The message is locked with keys that only that
// browser has (RFC 8291), so the push service cannot read it.

const (
	pushSize   = 512 // every message is made this long, so its length tells nothing
	pushKeyFor = 12 * time.Hour
)

var b64 = base64.RawURLEncoding

// cleanEndpoint accepts only addresses of the known push services. The server
// sends requests there, so a player may not pick any other place.
func cleanEndpoint(s string) (*url.URL, bool) {
	if len(s) > 1000 {
		return nil, false
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || len(u.Path) < 2 {
		return nil, false
	}
	// Host still has the port in it, so an address with a port is refused.
	switch h := u.Host; {
	case h == "fcm.googleapis.com", h == "updates.push.services.mozilla.com",
		strings.HasSuffix(h, ".push.apple.com"), strings.HasSuffix(h, ".notify.windows.com"):
		return u, true
	}
	return nil, false
}

// sealPush locks a message for one browser. key and salt are new for each message.
func sealPush(plain, browserKey, auth []byte, key *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	to, err := ecdh.P256().NewPublicKey(browserKey)
	if err != nil {
		return nil, err
	}
	shared, err := key.ECDH(to)
	if err != nil {
		return nil, err
	}
	from := key.PublicKey().Bytes()
	ikm, err := hkdf.Key(sha256.New, shared, auth, "WebPush: info\x00"+string(browserKey)+string(from), 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := binary.BigEndian.AppendUint32(bytes.Clone(salt), 4096)
	out = append(append(out, byte(len(from))), from...)
	return gcm.Seal(out, nonce, plain, nil), nil
}

// pushToken signs who sends the message, for one push service (RFC 8292).
func pushToken(key *ecdsa.PrivateKey, audience, subject string, expires time.Time) (string, error) {
	claims, err := json.Marshal(map[string]any{"aud": audience, "exp": expires.Unix(), "sub": subject})
	if err != nil {
		return "", err
	}
	text := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(text))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return text + "." + b64.EncodeToString(sig), nil
}

var errPushGone = errors.New("this browser no longer takes messages")

// post hands one message to the push service of a browser.
func (p *pusher) post(ctx context.Context, sub pushSub, payload []byte, subject string, life time.Duration) error {
	u, ok := cleanEndpoint(sub.endpoint)
	if !ok {
		return errPushGone
	}
	if len(payload) >= pushSize {
		return errors.New("message too long")
	}
	plain := make([]byte, pushSize) // the text, a 2, and zeros
	plain[copy(plain, payload)] = 2
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	body, err := sealPush(plain, sub.key, sub.auth, key, salt)
	if err != nil {
		return errPushGone
	}
	token, public, err := p.token("https://"+u.Host, subject)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "vapid t="+token+", k="+public)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(life.Seconds())))
	req.Header.Set("Urgency", "high") // a locked phone saves the others for later
	res, err := p.http.Do(req)
	if err != nil {
		// The error holds the whole address, which is a secret of that browser.
		return errors.New(u.Host + " cannot be reached")
	}
	res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return errPushGone
	case res.StatusCode >= 300:
		return errors.New(u.Host + " answered " + res.Status)
	}
	return nil
}

type signedToken struct {
	text, subject string
	until         time.Time
}

// token returns the signature for a push service and the public key. Apple wants
// the same one to be used for at least an hour.
func (p *pusher) token(audience, subject string) (string, string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key, err := p.loadKey()
	if err != nil {
		return "", "", err
	}
	t := p.tokens[audience]
	if t.subject != subject || time.Until(t.until) < time.Hour {
		t = signedToken{subject: subject, until: time.Now().Add(pushKeyFor)}
		if t.text, err = pushToken(key, audience, subject, t.until); err != nil {
			return "", "", err
		}
		p.tokens[audience] = t
	}
	return t.text, p.public, nil
}

// newPushKey makes the key of this server.
func newPushKey() (*ecdsa.PrivateKey, error) { return ecdsa.GenerateKey(elliptic.P256(), rand.Reader) }
