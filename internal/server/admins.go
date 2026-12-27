package server

import (
	"crypto/rand"
	"database/sql"
	"net/http"
	"strings"
	"time"
)

// There is one main organiser, with the password, who only works on the server
// PC. Other admins get their own code. They have separate tables and a separate
// cookie, so that no mistake can turn their login into that of the main organiser.
const adminTables = `
CREATE TABLE admins (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  name_key TEXT NOT NULL UNIQUE,
  code_hash TEXT NOT NULL UNIQUE
);
CREATE TABLE admin_sessions (
  token_hash TEXT PRIMARY KEY,
  admin_id INTEGER NOT NULL REFERENCES admins(id) ON DELETE CASCADE,
  expires INTEGER NOT NULL
);
`

const (
	coAdminCookie  = "lanhalla_coadmin"
	coAdminSession = 3 * 24 * time.Hour // a weekend
	maxAdmins      = 20
)

func (s *Store) admins() ([]person, error) {
	return query(s, func(r *sql.Rows, p *person) error { return r.Scan(&p.ID, &p.Name) }, "SELECT id, name FROM admins ORDER BY name_key")
}

// coAdmin returns the admin who is logged in with a code, or nil.
func (s *Store) coAdmin(r *http.Request) (*person, error) {
	c, err := r.Cookie(coAdminCookie)
	if err != nil {
		return nil, nil
	}
	ps, err := query(s, func(r *sql.Rows, p *person) error { return r.Scan(&p.ID, &p.Name) },
		"SELECT a.id, a.name FROM admin_sessions s JOIN admins a ON a.id = s.admin_id WHERE s.token_hash = ? AND s.expires > ?",
		hashSecret(c.Value), time.Now().Unix())
	if err != nil || len(ps) == 0 {
		return nil, err
	}
	return &ps[0], nil
}

// isOwner is true for the main organiser, on the server PC only.
func (a *App) isOwner(r *http.Request) (bool, error) {
	if !fromThisPC(r) {
		return false, nil
	}
	return a.store.isAdmin(r)
}

func (a *App) coAdminLogin(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Code string `json:"code"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	key := "admin " + clientIP(r).String()
	if !a.codeTries.take(key) {
		return fail(http.StatusTooManyRequests, "too_many")
	}
	code := normalizeCode(in.Code)
	if code == "" {
		return fail(http.StatusUnauthorized, "bad_code")
	}
	var id int64
	err := a.store.db.QueryRow("SELECT id FROM admins WHERE code_hash = ?", hashSecret(code)).Scan(&id)
	if err == sql.ErrNoRows {
		return fail(http.StatusUnauthorized, "bad_code")
	}
	if err != nil {
		return err
	}
	a.codeTries.ok(key)
	if err := a.startCoAdmin(w, r, id); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) startCoAdmin(w http.ResponseWriter, r *http.Request, id int64) error {
	// Whoever takes over this browser does not keep the rights of the main organiser.
	if err := a.store.endSession(w, r, adminCookie); err != nil {
		return err
	}
	now := time.Now()
	if _, err := a.store.db.Exec("DELETE FROM admin_sessions WHERE expires < ?", now.Unix()); err != nil {
		return err
	}
	token := rand.Text() + rand.Text()
	if _, err := a.store.db.Exec("INSERT INTO admin_sessions (token_hash, admin_id, expires) VALUES (?,?,?)",
		hashSecret(token), id, now.Add(coAdminSession).Unix()); err != nil {
		return err
	}
	setCookie(w, r, coAdminCookie, token, coAdminSession)
	return nil
}

func (a *App) endCoAdmin(w http.ResponseWriter, r *http.Request) error {
	c, err := r.Cookie(coAdminCookie)
	if err != nil {
		return nil
	}
	setCookie(w, r, coAdminCookie, "", -1)
	_, err = a.store.db.Exec("DELETE FROM admin_sessions WHERE token_hash = ?", hashSecret(c.Value))
	return err
}

func (a *App) addAdmin(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	name, err := cleanText(in.Name, 24, true)
	if err != nil {
		return err
	}
	code := newCode()
	var id int64
	err = a.store.tx(func(tx *sql.Tx) error {
		var total, same int
		if err := tx.QueryRow("SELECT COUNT(*), COUNT(CASE WHEN name_key = ? THEN 1 END) FROM admins", strings.ToLower(name)).Scan(&total, &same); err != nil {
			return err
		}
		if same > 0 {
			return fail(http.StatusConflict, "name_taken")
		}
		if total >= maxAdmins {
			return fail(http.StatusConflict, "too_many_items")
		}
		res, err := tx.Exec("INSERT INTO admins (name, name_key, code_hash) VALUES (?,?,?)", name, strings.ToLower(name), hashSecret(normalizeCode(code)))
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"id": id, "code": code})
}

// renewAdminCode makes the old code useless and logs that admin out everywhere.
func (a *App) renewAdminCode(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	code := newCode()
	err = a.store.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec("UPDATE admins SET code_hash = ? WHERE id = ?", hashSecret(normalizeCode(code)), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errNotFound
		}
		if _, err := tx.Exec("DELETE FROM sso_links WHERE admin_id = ?", id); err != nil {
			return err
		}
		_, err = tx.Exec("DELETE FROM admin_sessions WHERE admin_id = ?", id)
		return err
	})
	if err != nil {
		return err
	}
	a.hub.changed()
	return writeJSON(w, http.StatusOK, map[string]any{"id": id, "code": code})
}

// removeAdmin also ends the sessions of that admin.
func (a *App) removeAdmin(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	res, err := a.store.db.Exec("DELETE FROM admins WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	return a.done(w)
}
