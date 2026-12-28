package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Logging in with Google or Discord. The code stays the key: only someone who
// is logged in with a code can link an account, and only a linked account can
// log in. An unknown account never gets in.
//
// Google and Discord send people back to a fixed https address, so this works
// only through the address for joining from home.

// ssoTables is part of the migrations: never change it once released.
//
// subject is a hash of the account number. No name or e-mail address is stored.
const ssoTables = `
CREATE TABLE sso_links (
  provider TEXT NOT NULL,
  subject TEXT NOT NULL,
  player_id INTEGER REFERENCES players(id) ON DELETE CASCADE,
  admin_id INTEGER REFERENCES admins(id) ON DELETE CASCADE,
  CHECK ((player_id IS NULL) <> (admin_id IS NULL))
);
CREATE UNIQUE INDEX sso_player_account ON sso_links(provider, subject) WHERE player_id IS NOT NULL;
CREATE UNIQUE INDEX sso_admin_account ON sso_links(provider, subject) WHERE admin_id IS NOT NULL;
CREATE UNIQUE INDEX sso_player ON sso_links(provider, player_id) WHERE player_id IS NOT NULL;
CREATE UNIQUE INDEX sso_admin ON sso_links(provider, admin_id) WHERE admin_id IS NOT NULL;
`

const (
	ssoCookie  = "lanhalla_sso"
	ssoTime    = 10 * time.Minute
	maxPending = 1000
)

type ssoProvider struct {
	authURL, tokenURL, userURL string
	scope                      string
	idRE                       *regexp.Regexp
}

// Only the account number is used. Google does not offer less than "profile"
// next to "openid"; what else it sends is thrown away.
var ssoProviders = map[string]ssoProvider{
	"google": {authURL: "https://accounts.google.com/o/oauth2/v2/auth", tokenURL: "https://oauth2.googleapis.com/token",
		scope: "openid profile", idRE: regexp.MustCompile(`^[0-9a-z-]{5,150}\.apps\.googleusercontent\.com$`)},
	"discord": {authURL: "https://discord.com/oauth2/authorize", tokenURL: "https://discord.com/api/oauth2/token", userURL: "https://discord.com/api/users/@me",
		scope: "identify", idRE: regexp.MustCompile(`^[0-9]{15,25}$`)},
}

var ssoSecretRE = regexp.MustCompile(`^[!-~]{8,200}$`)

type ssoClient struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}

type sso struct {
	mu      sync.Mutex
	clients map[string]ssoClient  // what the organiser filled in
	pending map[string]ssoAttempt // by state
	http    *http.Client
}

// ssoAttempt is someone who is at Google or Discord right now.
type ssoAttempt struct {
	provider, verifier, nonce string
	browser                   string // hash of the cookie of the browser that started
	redirect                  string
	admin                     bool
	link                      int64  // the player or admin to link, 0 to log in
	session                   string // hash of the login that asked to link
	expires                   time.Time
}

// loadSSO reads the keys. They belong to this PC and are secret, so they are in
// a file of their own and never in the database, a backup or an answer.
func loadSSO(file string) *sso {
	s := &sso{clients: map[string]ssoClient{}, pending: map[string]ssoAttempt{}, http: &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	b, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(b, &s.clients)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("sso.json: %v", err)
	}
	if s.clients == nil {
		s.clients = map[string]ssoClient{}
	}
	for name, c := range s.clients {
		if p, ok := ssoProviders[name]; !ok || !p.idRE.MatchString(c.ID) || !ssoSecretRE.MatchString(c.Secret) {
			delete(s.clients, name)
		}
	}
	return s
}

func (a *App) ssoFile() string { return filepath.Join(a.store.dir, "sso.json") }

func (s *sso) client(name string) (ssoClient, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.clients[name]
	return c, ok
}

// offered lists the ways to log in that this visitor can use.
func (a *App) offered(r *http.Request) []string {
	out := []string{}
	if isOutside(r) && a.ownURL() != "" {
		for _, name := range []string{"google", "discord"} {
			if _, ok := a.sso.client(name); ok {
				out = append(out, name)
			}
		}
	}
	return out
}

// linked tells for each way to log in whether this player or admin linked it.
func (a *App) linked(r *http.Request, column string, id int64) (map[string]bool, error) {
	out := map[string]bool{}
	for _, name := range a.offered(r) {
		var n int
		if err := a.store.db.QueryRow("SELECT COUNT(*) FROM sso_links WHERE provider = ? AND "+column+" = ?", name, id).Scan(&n); err != nil {
			return nil, err
		}
		out[name] = n > 0
	}
	return out, nil
}

// ---------- keys, for the main organiser ----------

func (a *App) saveSSO(w http.ResponseWriter, r *http.Request) error {
	var in ssoClient
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	name := r.PathValue("provider")
	p, ok := ssoProviders[name]
	if !ok {
		return errNotFound
	}
	in.ID, in.Secret = strings.TrimSpace(in.ID), strings.TrimSpace(in.Secret)
	if !p.idRE.MatchString(in.ID) || !ssoSecretRE.MatchString(in.Secret) {
		return bad("sso_keys")
	}
	return a.changeSSO(w, func(m map[string]ssoClient) { m[name] = in })
}

func (a *App) deleteSSO(w http.ResponseWriter, r *http.Request) error {
	return a.changeSSO(w, func(m map[string]ssoClient) { delete(m, r.PathValue("provider")) })
}

func (a *App) changeSSO(w http.ResponseWriter, change func(map[string]ssoClient)) error {
	s := a.sso
	s.mu.Lock()
	defer s.mu.Unlock()
	next := map[string]ssoClient{}
	for k, v := range s.clients {
		next[k] = v
	}
	change(next)
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := os.WriteFile(a.ssoFile(), b, 0o600); err != nil {
		return err
	}
	s.clients = next
	return a.done(w)
}

// ssoIDs is what the management page may know: never the secrets.
func (a *App) ssoIDs() map[string]string {
	out := map[string]string{}
	for name := range ssoProviders {
		c, _ := a.sso.client(name)
		out[name] = c.ID
	}
	return out
}

// ---------- going to Google or Discord, and back ----------

func (a *App) ssoStart(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Admin bool `json:"admin"`
		Link  bool `json:"link"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	name := r.PathValue("provider")
	c, ok := a.sso.client(name)
	if !isOutside(r) || a.ownURL() == "" || !ok {
		return errNotFound
	}
	if !a.ssoTries.take(clientIP(r).String()) {
		return fail(http.StatusTooManyRequests, "too_many")
	}
	try := ssoAttempt{provider: name, admin: in.Admin, verifier: rand.Text() + rand.Text(), nonce: rand.Text(),
		redirect: a.ssoRedirect(name), expires: time.Now().Add(ssoTime)}
	if in.Link {
		cookie, id, err := a.whoLinks(r, in.Admin)
		if err != nil {
			return err
		}
		if id == 0 {
			return fail(http.StatusUnauthorized, "login")
		}
		try.link, try.session = id, hashSecret(cookie)
	}
	browser, state := rand.Text(), rand.Text()
	try.browser = hashSecret(browser)
	if !a.sso.add(state, try) {
		return fail(http.StatusServiceUnavailable, "sso_busy")
	}
	// Lax, because the browser comes back from another website. This cookie
	// only shows that it is the same browser; it is not a login.
	http.SetCookie(w, &http.Cookie{Name: ssoCookie, Value: browser, Path: "/api/sso/", MaxAge: int(ssoTime.Seconds()),
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	challenge := sha256.Sum256([]byte(try.verifier))
	q := url.Values{"response_type": {"code"}, "client_id": {c.ID}, "redirect_uri": {try.redirect}, "scope": {ssoProviders[name].scope}, "state": {state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"}}
	if name == "google" {
		q.Set("nonce", try.nonce)
		q.Set("prompt", "select_account")
	}
	return writeJSON(w, http.StatusOK, map[string]string{"url": ssoProviders[name].authURL + "?" + q.Encode()})
}

// whoLinks returns the login cookie and the ID of the player or admin.
func (a *App) whoLinks(r *http.Request, admin bool) (string, int64, error) {
	if admin {
		p, err := a.store.coAdmin(r)
		if err != nil || p == nil {
			return "", 0, err
		}
		c, _ := r.Cookie(coAdminCookie)
		return c.Value, p.ID, nil
	}
	p, err := a.store.sessionPlayer(r)
	if err != nil || p == nil {
		return "", 0, err
	}
	c, _ := r.Cookie(playerCookie)
	return c.Value, p.ID, nil
}

func (s *sso) add(state string, try ssoAttempt) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, v := range s.pending {
		if v.expires.Before(now) {
			delete(s.pending, k)
		}
	}
	if len(s.pending) >= maxPending {
		return false
	}
	s.pending[state] = try
	return true
}

// take returns an attempt once, and only to the browser that started it.
func (s *sso) take(r *http.Request, state string) (ssoAttempt, bool) {
	c, err := r.Cookie(ssoCookie)
	if err != nil {
		return ssoAttempt{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	try, ok := s.pending[state]
	if !ok || try.browser != hashSecret(c.Value) {
		return ssoAttempt{}, false
	}
	delete(s.pending, state)
	return try, try.provider == r.PathValue("provider") && try.expires.After(time.Now())
}

// ssoCallback is where Google or Discord sends the browser back to. It always
// ends on one of our own pages, with one word about how it went.
func (a *App) ssoCallback(w http.ResponseWriter, r *http.Request) error {
	if !isOutside(r) || a.ownURL() == "" {
		return errNotFound
	}
	q := r.URL.Query()
	try, ok := a.sso.take(r, q.Get("state"))
	http.SetCookie(w, &http.Cookie{Name: ssoCookie, Path: "/api/sso/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	result := "failed"
	switch {
	case !ok:
	case q.Get("code") == "":
		result = "cancelled"
	default:
		var err error
		if result, err = a.ssoFinish(w, r, try, q.Get("code")); err != nil {
			log.Printf("logging in with %s: %v", try.provider, err)
			result = "failed"
		}
	}
	page := "/"
	if try.admin {
		page = "/beheer"
	}
	http.Redirect(w, r, page+"#sso="+result, http.StatusSeeOther)
	return nil
}

func (a *App) ssoFinish(w http.ResponseWriter, r *http.Request, try ssoAttempt, code string) (string, error) {
	c, ok := a.sso.client(try.provider)
	if !ok {
		return "failed", nil // turned off in the meantime
	}
	account, err := a.sso.account(r.Context(), c, try, code)
	if err != nil {
		return "", err
	}
	subject := hashSecret(try.provider + ":" + account)
	column := "player_id"
	if try.admin {
		column = "admin_id"
	}
	if try.link != 0 {
		return a.ssoLink(try, column, subject)
	}
	var id int64
	err = a.store.db.QueryRow("SELECT "+column+" FROM sso_links WHERE provider = ? AND subject = ? AND "+column+" IS NOT NULL", try.provider, subject).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "unknown", nil
	}
	if err != nil {
		return "", err
	}
	if try.admin {
		return "ok", a.startCoAdmin(w, r, id)
	}
	return "ok", a.store.startSession(w, r, "player", id)
}

func (a *App) ssoLink(try ssoAttempt, column, subject string) (string, error) {
	result := "linked"
	err := a.store.tx(func(tx *sql.Tx) error {
		// The login that asked for this must still be good: a new code or a
		// removed player ends it.
		q := "SELECT COUNT(*) FROM sessions WHERE kind = 'player' AND token_hash = ? AND player_id = ? AND expires > ?"
		if try.admin {
			q = "SELECT COUNT(*) FROM admin_sessions WHERE token_hash = ? AND admin_id = ? AND expires > ?"
		}
		var n int
		if err := tx.QueryRow(q, try.session, try.link, time.Now().Unix()).Scan(&n); err != nil {
			return err
		}
		if n != 1 {
			result = "failed"
			return nil
		}
		if err := tx.QueryRow("SELECT COUNT(*) FROM sso_links WHERE provider = ? AND subject = ? AND "+column+" <> ?", try.provider, subject, try.link).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			result = "taken"
			return nil
		}
		if _, err := tx.Exec("DELETE FROM sso_links WHERE provider = ? AND "+column+" = ?", try.provider, try.link); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO sso_links (provider, subject, "+column+") VALUES (?,?,?)", try.provider, subject, try.link)
		return err
	})
	return result, err
}

// account trades the code for the account number at Google or Discord. The
// tokens are not kept.
func (s *sso) account(ctx context.Context, c ssoClient, try ssoAttempt, code string) (string, error) {
	req, err := tokenRequest(ctx, c, try, code)
	if err != nil {
		return "", err
	}
	var token struct {
		Access string `json:"access_token"`
		ID     string `json:"id_token"`
	}
	if err := s.getJSON(req, &token); err != nil {
		return "", err
	}
	if try.provider == "google" {
		return googleAccount(token.ID, c.ID, try.nonce, time.Now())
	}
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, ssoProviders[try.provider].userURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token.Access)
	var user struct {
		ID string `json:"id"`
	}
	if err := s.getJSON(req, &user); err != nil {
		return "", err
	}
	if !ssoProviders["discord"].idRE.MatchString(user.ID) {
		return "", errors.New("no account number")
	}
	return user.ID, nil
}

func tokenRequest(ctx context.Context, c ssoClient, try ssoAttempt, code string) (*http.Request, error) {
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {try.redirect}, "client_id": {c.ID},
		"client_secret": {c.Secret}, "code_verifier": {try.verifier}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ssoProviders[try.provider].tokenURL, strings.NewReader(form.Encode()))
	if err == nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return req, err
}

// testSSO asks for a token with a code that cannot be right. Google and Discord
// check the keys first, so the kind of refusal tells whether those are good.
func (a *App) testSSO(w http.ResponseWriter, r *http.Request) error {
	name := r.PathValue("provider")
	c, ok := a.sso.client(name)
	if !ok || a.ownURL() == "" {
		return errNotFound
	}
	req, err := tokenRequest(r.Context(), c, ssoAttempt{provider: name, redirect: a.ssoRedirect(name), verifier: rand.Text() + rand.Text()}, "test")
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Lanhalla")
	res, err := a.sso.http.Do(req)
	if err != nil {
		return fail(http.StatusConflict, "sso_unreachable")
	}
	defer res.Body.Close()
	var out struct {
		Error string `json:"error"`
	}
	json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&out)
	switch out.Error {
	case "invalid_grant":
		return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case "invalid_client", "unauthorized_client":
		return fail(http.StatusConflict, "sso_wrong_keys")
	case "redirect_uri_mismatch":
		return fail(http.StatusConflict, "sso_redirect")
	}
	return fail(http.StatusConflict, "sso_unclear")
}

func (a *App) ssoRedirect(name string) string {
	return a.ownURL() + "/api/sso/" + name + "/callback"
}

func (s *sso) getJSON(req *http.Request, v any) error {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Lanhalla")
	res, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %d", req.URL.Host, res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(v)
}

// googleAccount reads the ID token. It comes straight from Google over https, in
// answer to our own secret, so its origin is certain without its signature.
func googleAccount(token, client, nonce string, now time.Time) (string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", errors.New("no ID token")
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", errors.New("broken ID token")
	}
	var claims struct {
		Iss, Aud, Sub, Nonce string
		Exp                  int64
	}
	if err := json.Unmarshal(b, &claims); err != nil {
		return "", errors.New("broken ID token")
	}
	if (claims.Iss != "https://accounts.google.com" && claims.Iss != "accounts.google.com") || claims.Aud != client ||
		claims.Nonce != nonce || claims.Exp <= now.Unix() || claims.Sub == "" {
		return "", errors.New("an ID token that is not for us")
	}
	return claims.Sub, nil
}

// ---------- unlinking ----------

func (a *App) playerUnlink(w http.ResponseWriter, r *http.Request, p *player) error {
	return a.unlink(w, r, "player_id", p.ID)
}

func (a *App) adminUnlink(w http.ResponseWriter, r *http.Request) error {
	p, err := a.store.coAdmin(r)
	if err != nil {
		return err
	}
	if p == nil {
		return fail(http.StatusUnauthorized, "login")
	}
	return a.unlink(w, r, "admin_id", p.ID)
}

func (a *App) unlink(w http.ResponseWriter, r *http.Request, column string, id int64) error {
	if _, err := a.store.db.Exec("DELETE FROM sso_links WHERE provider = ? AND "+column+" = ?", r.PathValue("provider"), id); err != nil {
		return err
	}
	return a.done(w)
}
