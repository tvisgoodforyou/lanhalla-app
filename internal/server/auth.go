package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	adminCookie   = "lanhalla_admin"
	playerCookie  = "lanhalla_player"
	adminSession  = 12 * time.Hour
	playerSession = 30 * 24 * time.Hour
	minPassword   = 10
	maxPassword   = 200
)

// Password hashing. The settings are above the OWASP minimum for Argon2id
// (19 MiB, 2 passes). hashMu keeps parallel logins from using much memory.
const (
	argonTime   = 3
	argonMemory = 64 * 1024
	argonPrefix = "argon2id-t3-m64$"
)

var hashMu sync.Mutex

func derive(password string, salt []byte) []byte {
	hashMu.Lock()
	defer hashMu.Unlock()
	return argon2.IDKey([]byte(password), salt, argonTime, argonMemory, 1, 32)
}

func hashPassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	e := base64.RawStdEncoding
	return argonPrefix + e.EncodeToString(salt) + "$" + e.EncodeToString(derive(password, salt))
}

func checkPassword(stored, password string) bool {
	rest, ok := strings.CutPrefix(stored, argonPrefix)
	if !ok {
		return false
	}
	s, k, ok := strings.Cut(rest, "$")
	if !ok {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(s)
	key, err2 := base64.RawStdEncoding.DecodeString(k)
	if err1 != nil || err2 != nil || len(key) != 32 {
		return false
	}
	return subtle.ConstantTimeCompare(key, derive(password, salt)) == 1
}

// Random secrets are stored as a hash only, so a copy of the database does not
// contain anything you can log in with.
func hashSecret(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// codeAlphabet leaves out I, L, O and U, which are easily misread.
const codeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// newCode returns an invite code with 60 random bits, such as 7KQ2-M9XD-4TRA.
func newCode() string {
	b := make([]byte, 12)
	rand.Read(b)
	var sb strings.Builder
	for i, c := range b {
		if i > 0 && i%4 == 0 {
			sb.WriteByte('-')
		}
		sb.WriteByte(codeAlphabet[c&31])
	}
	return sb.String()
}

// normalizeCode accepts lower case, spaces and commonly misread characters.
// It returns "" when the input cannot be a code.
func normalizeCode(s string) string {
	if len(s) > 64 {
		return ""
	}
	var sb strings.Builder
	for _, c := range strings.ToUpper(s) {
		switch c {
		case ' ', '-', '\t', '\n', '\r':
			continue
		case 'O':
			c = '0'
		case 'I', 'L':
			c = '1'
		}
		if !strings.ContainsRune(codeAlphabet, c) {
			return ""
		}
		sb.WriteRune(c)
	}
	if sb.Len() != 12 {
		return ""
	}
	return sb.String()
}

func (s *Store) startSession(w http.ResponseWriter, r *http.Request, kind string, playerID int64) error {
	token := rand.Text() + rand.Text()
	name, life := adminCookie, adminSession
	var pid any
	if kind == "player" {
		name, life, pid = playerCookie, playerSession, playerID
	}
	now := time.Now()
	if _, err := s.db.Exec("DELETE FROM sessions WHERE expires < ?", now.Unix()); err != nil {
		return err
	}
	if _, err := s.db.Exec("INSERT INTO sessions (token_hash, kind, player_id, expires) VALUES (?,?,?,?)",
		hashSecret(token), kind, pid, now.Add(life).Unix()); err != nil {
		return err
	}
	setCookie(w, r, name, token, life)
	return nil
}

// setCookie sets a login cookie; a negative life removes it. A cookie from the
// https address never travels over an unprotected connection.
func setCookie(w http.ResponseWriter, r *http.Request, name, value string, life time.Duration) {
	age := int(life.Seconds())
	if life < 0 {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: age,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: isOutside(r)})
}

func (s *Store) endSession(w http.ResponseWriter, r *http.Request, name string) error {
	setCookie(w, r, name, "", -1)
	c, err := r.Cookie(name)
	if err != nil {
		return nil
	}
	_, err = s.db.Exec("DELETE FROM sessions WHERE token_hash = ?", hashSecret(c.Value))
	return err
}

func (s *Store) isAdmin(r *http.Request) (bool, error) {
	c, err := r.Cookie(adminCookie)
	if err != nil {
		return false, nil
	}
	var n int
	err = s.db.QueryRow("SELECT COUNT(*) FROM sessions WHERE token_hash = ? AND kind = 'admin' AND expires > ?",
		hashSecret(c.Value), time.Now().Unix()).Scan(&n)
	return n == 1, err
}

// sessionPlayer returns the logged-in player, or nil.
func (s *Store) sessionPlayer(r *http.Request) (*player, error) {
	c, err := r.Cookie(playerCookie)
	if err != nil {
		return nil, nil
	}
	ps, err := query(s, scanPlayer, `SELECT p.id, p.name, p.clan, p.photo_version, p.deleted, p.created FROM sessions s JOIN players p ON p.id = s.player_id
		WHERE s.token_hash = ? AND s.kind = 'player' AND s.expires > ? AND p.deleted = 0`,
		hashSecret(c.Value), time.Now().Unix())
	if err != nil || len(ps) == 0 {
		return nil, err
	}
	return &ps[0], nil
}

func (s *Store) playerByCode(code string) (int64, error) {
	var id int64
	err := s.db.QueryRow("SELECT id FROM players WHERE code_hash = ? AND deleted = 0", hashSecret(code)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// limiter blocks an address after too many failed logins.
type limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	seen   map[string][]time.Time
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{max: max, window: window, seen: map[string][]time.Time{}}
}

// take counts an attempt before it is checked, so that parallel requests cannot
// slip past the limit. It reports false when the address is blocked.
func (l *limiter) take(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cut := time.Now().Add(-l.window)
	for k, ts := range l.seen {
		for len(ts) > 0 && ts[0].Before(cut) {
			ts = ts[1:]
		}
		if len(ts) == 0 {
			delete(l.seen, k)
		} else {
			l.seen[k] = ts
		}
	}
	if len(l.seen[key]) >= l.max {
		return false
	}
	l.seen[key] = append(l.seen[key], time.Now())
	return true
}

// ok forgets the attempts of an address after a good login.
func (l *limiter) ok(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.seen, key)
}
