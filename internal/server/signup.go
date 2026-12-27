package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Signing up before the LAN party. There are two ways in:
//   - a link with a secret key. Whoever has it fills in a page and gets a secret
//     of their own, with which that same person later sees the answer and picks
//     up a code. Nobody else ever sees that code, not even an admin;
//   - a list from an online form, loaded by an admin, for an organisation
//     without a web address. The admin then hands out the codes, as always.
//
// Nobody becomes a player before an admin says yes. The page never tells who
// else signed up, or that a name is already in use.

// signupTables is part of the migrations: never change it once released.
//
// days holds dates with commas, or the text from a list. token_hash is empty
// once the code has been picked up, and for people from a list.
const signupTables = `
CREATE TABLE signup_settings (
  edition_id INTEGER PRIMARY KEY REFERENCES editions(id) ON DELETE CASCADE,
  is_open INTEGER NOT NULL DEFAULT 0,
  until TEXT NOT NULL DEFAULT '',
  places INTEGER NOT NULL DEFAULT 0,
  ask_days INTEGER NOT NULL DEFAULT 1,
  ask_games INTEGER NOT NULL DEFAULT 1,
  ask_note INTEGER NOT NULL DEFAULT 1,
  link_key TEXT NOT NULL
);
CREATE TABLE signups (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  name_key TEXT NOT NULL,
  days TEXT NOT NULL DEFAULT '',
  games TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'new' CHECK (status IN ('new','approved','refused')),
  via TEXT NOT NULL CHECK (via IN ('link','player','list')),
  player_id INTEGER REFERENCES players(id) ON DELETE CASCADE,
  token_hash TEXT UNIQUE,
  created TEXT NOT NULL
);
CREATE INDEX signups_edition ON signups(edition_id);
CREATE INDEX signups_player ON signups(player_id);
`

const (
	maxSignups     = 300 // in one edition
	maxSignupRows  = 200 // in one list
	maxSignupDays  = 14  // a longer edition does not ask for days
	maxSignupMine  = 5   // people who sign up on one device
	maxSignupGames = 120
	maxSignupNote  = 200
)

func init() {
	// What people filled in was for that one edition.
	editionClosers = append(editionClosers, func(tx *sql.Tx, edition int64) error {
		_, err := tx.Exec("DELETE FROM signups WHERE edition_id = ?", edition)
		return err
	})
}

type signupAsk struct {
	Days  bool `json:"days"`
	Games bool `json:"games"`
	Note  bool `json:"note"`
}

type signupSettings struct {
	Open   bool      `json:"open"`
	Until  string    `json:"until"`  // the last day
	Places int       `json:"places"` // 0 means no limit
	Ask    signupAsk `json:"ask"`
	Key    string    `json:"key"`
}

// signup is what an admin sees of one person.
type signup struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Days    string `json:"days"`
	Games   string `json:"games"`
	Note    string `json:"note"`
	Status  string `json:"status"` // "new", "waiting", "approved" or "refused"
	Via     string `json:"via"`
	Player  int64  `json:"player"`
	Taken   bool   `json:"taken"`   // the name belongs to a player already
	Collect bool   `json:"collect"` // the code still has to be picked up
}

// signupSettings gives the settings of an edition, with a proposal when nobody
// saved any yet.
func (s *Store) signupSettings(e *edition) (set signupSettings, err error) {
	set = signupSettings{Until: e.From, Ask: signupAsk{true, true, true}}
	err = s.db.QueryRow("SELECT is_open, until, places, ask_days, ask_games, ask_note, link_key FROM signup_settings WHERE edition_id = ?", e.ID).
		Scan(&set.Open, &set.Until, &set.Places, &set.Ask.Days, &set.Ask.Games, &set.Ask.Note, &set.Key)
	if err == sql.ErrNoRows {
		err = nil
	}
	if signupDays(e) == nil {
		set.Ask.Days = false
	}
	return
}

func today() string { return time.Now().Format(time.DateOnly) }

// takes tells whether people can sign up at this moment.
func (set signupSettings) takes(e *edition) bool {
	return set.Open && today() <= set.Until && today() <= e.To
}

// signupDays lists the days of an edition, or nothing when there is no choice.
func signupDays(e *edition) (days []string) {
	from, err1 := time.Parse(time.DateOnly, e.From)
	to, err2 := time.Parse(time.DateOnly, e.To)
	if err1 != nil || err2 != nil {
		return nil
	}
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		if len(days) == maxSignupDays {
			return nil
		}
		days = append(days, d.Format(time.DateOnly))
	}
	if len(days) < 2 {
		return nil
	}
	return days
}

// signups lists everyone in the order in which they came. Who does not fit any
// more is waiting; that changes by itself when a place comes free.
func (s *Store) signups(edition int64, places int) ([]signup, error) {
	all, err := query(s, func(r *sql.Rows, x *signup) error {
		return r.Scan(&x.ID, &x.Name, &x.Days, &x.Games, &x.Note, &x.Status, &x.Via, &x.Player, &x.Collect, &x.Taken)
	}, `SELECT id, name, days, games, note, status, via, COALESCE(player_id, 0), token_hash IS NOT NULL,
		EXISTS (SELECT 1 FROM players p WHERE p.name_key = signups.name_key AND p.deleted = 0) FROM signups WHERE edition_id = ? ORDER BY id`, edition)
	if err != nil || places == 0 {
		return all, err
	}
	joined, err := countPlayers(s.db, edition)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].Status == "new" {
			if joined++; joined > places {
				all[i].Status = "waiting"
			}
		}
	}
	return all, nil
}

type rowQueryer interface {
	QueryRow(q string, args ...any) *sql.Row
}

func countPlayers(from rowQueryer, edition int64) (n int, err error) {
	err = from.QueryRow("SELECT COUNT(*) FROM edition_players ep JOIN players p ON p.id = ep.player_id WHERE ep.edition_id = ? AND p.deleted = 0", edition).Scan(&n)
	return
}

// signupOpen tells a logged-in player who does not take part whether there is
// something to do on the sign-up page.
func (s *Store) signupOpen(e *edition, player int64) (bool, error) {
	var in, busy bool
	if err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM edition_players WHERE edition_id = ?1 AND player_id = ?2),
		EXISTS (SELECT 1 FROM signups WHERE edition_id = ?1 AND player_id = ?2)`, e.ID, player).Scan(&in, &busy); err != nil || in {
		return false, err
	}
	set, err := s.signupSettings(e)
	return busy || set.takes(e), err
}

// ---------- the page for whoever signs up ----------

func (a *App) signupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /inschrijven", a.page("inschrijven.html"))
	mux.HandleFunc("POST /api/signup/look", a.wrap(a.signupLook))
	mux.HandleFunc("POST /api/signup", a.wrap(a.signupSend))
	mux.HandleFunc("POST /api/signup/claim", a.wrap(a.signupClaim))
	mux.HandleFunc("POST /api/signup/withdraw", a.wrap(a.signupWithdraw))

	mux.HandleFunc("PUT /api/admin/signup", a.admin(a.saveSignup))
	mux.HandleFunc("POST /api/admin/signup/key", a.admin(a.renewSignupKey))
	mux.HandleFunc("POST /api/admin/signup/list", a.admin(a.loadSignups))
	mux.HandleFunc("POST /api/admin/signup/approve", a.admin(a.approveSignups))
	mux.HandleFunc("PUT /api/admin/signups/{id}", a.admin(a.renameSignup))
	mux.HandleFunc("POST /api/admin/signups/{id}/refuse", a.admin(a.refuseSignup))
	mux.HandleFunc("DELETE /api/admin/signups/{id}", a.admin(a.deleteSignup))
}

// mySignup is all that someone sees of their own sign-up.
type mySignup struct {
	Token  int    `json:"token"` // which of the secrets, or -1 for the player
	Name   string `json:"name"`
	Status string `json:"status"`
}

// signupLook tells what the page may show. Only someone with the right key, a
// secret of their own or a login learns more than the name and the colours.
func (a *App) signupLook(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Key    string   `json:"key"`
		Tokens []string `json:"tokens"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.Tokens) > maxSignupMine {
		return bad("bad_request")
	}
	if !a.signupLooks.take(clientIP(r).String()) {
		return fail(http.StatusTooManyRequests, "too_many")
	}
	o, err := a.store.org()
	if err != nil {
		return err
	}
	out := map[string]any{"org": o, "mine": []mySignup{}, "open": false}
	e, err := a.store.edition()
	if err != nil {
		return err
	}
	if e == nil || !o.SetupDone {
		return writeJSON(w, http.StatusOK, out)
	}
	set, err := a.store.signupSettings(e)
	if err != nil {
		return err
	}
	p, err := a.store.sessionPlayer(r)
	if err != nil {
		return err
	}
	all, err := a.store.signups(e.ID, set.Places)
	if err != nil {
		return err
	}
	mine := []mySignup{}
	add := func(token int, id int64) {
		if i := slices.IndexFunc(all, func(x signup) bool { return x.ID == id }); i >= 0 {
			mine = append(mine, mySignup{token, all[i].Name, all[i].Status})
		}
	}
	for i, token := range in.Tokens {
		id, err := signupByToken(a.store.db, token)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return err
		}
		add(i, id)
	}
	if p != nil {
		var joined bool
		if err := a.store.db.QueryRow("SELECT EXISTS (SELECT 1 FROM edition_players WHERE edition_id = ? AND player_id = ?)", e.ID, p.ID).Scan(&joined); err != nil {
			return err
		}
		out["me"] = map[string]any{"name": p.Name, "joined": joined}
		if i := slices.IndexFunc(all, func(x signup) bool { return x.Player == p.ID && x.Via == "player" }); i >= 0 {
			add(-1, all[i].ID)
		}
	}
	keyOK := set.rightKey(in.Key)
	out["mine"], out["key"] = mine, keyOK
	if keyOK || p != nil || len(mine) > 0 {
		// Not the place: that can be somebody's home. A player sees it later.
		out["edition"] = map[string]string{"name": e.Name, "from": e.From, "to": e.To}
	}
	if (keyOK || p != nil) && set.takes(e) {
		out["open"], out["until"], out["ask"], out["days"] = true, set.Until, set.Ask, signupDays(e)
		joined, err := countPlayers(a.store.db, e.ID)
		if err != nil {
			return err
		}
		for _, x := range all {
			if x.Status == "new" {
				joined++
			}
		}
		out["full"] = set.Places > 0 && joined >= set.Places
	}
	return writeJSON(w, http.StatusOK, out)
}

func (set signupSettings) rightKey(key string) bool {
	return set.Key != "" && subtle.ConstantTimeCompare([]byte(key), []byte(set.Key)) == 1
}

// signupByToken finds a sign-up in the active edition by the secret of the
// person who made it.
func signupByToken(from rowQueryer, token string) (id int64, err error) {
	err = from.QueryRow("SELECT s.id FROM signups s JOIN editions e ON e.id = s.edition_id WHERE e.active = 1 AND s.token_hash = ?", hashSecret(token)).Scan(&id)
	return
}

func (a *App) signupSend(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Key   string   `json:"key"`
		AsMe  bool     `json:"asMe"` // the player who is logged in, not somebody new
		Name  string   `json:"name"`
		Days  []string `json:"days"`
		Games string   `json:"games"`
		Note  string   `json:"note"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	o, err := a.store.org()
	if err != nil {
		return err
	}
	e, err := a.store.edition()
	if err != nil {
		return err
	}
	errClosed := fail(http.StatusForbidden, "signup_closed")
	if e == nil || !o.SetupDone {
		return errClosed
	}
	set, err := a.store.signupSettings(e)
	if err != nil {
		return err
	}
	var p *player
	if in.AsMe {
		if p, err = a.store.sessionPlayer(r); err != nil {
			return err
		}
		if p == nil {
			return fail(http.StatusUnauthorized, "login")
		}
		in.Name = p.Name
	} else if !set.rightKey(in.Key) {
		return errClosed // not a word about whether the key or the date is wrong
	}
	if !set.takes(e) {
		return errClosed
	}
	x := signup{Via: "link"}
	if x.Name, err = cleanText(in.Name, 24, true); err != nil {
		return err
	}
	if set.Ask.Days {
		days := signupDays(e)
		slices.Sort(in.Days)
		in.Days = slices.Compact(in.Days)
		if len(in.Days) == 0 {
			return bad("signup_days")
		}
		for _, d := range in.Days {
			if !slices.Contains(days, d) {
				return bad("bad_dates")
			}
		}
		x.Days = strings.Join(in.Days, ",")
	}
	if set.Ask.Games {
		if x.Games, err = cleanText(in.Games, maxSignupGames, false); err != nil {
			return err
		}
	}
	if set.Ask.Note {
		if x.Note, err = cleanText(in.Note, maxSignupNote, false); err != nil {
			return err
		}
	}
	// Counted only for a form that is right, so that a typing mistake costs nothing.
	if !a.signupPosts.take(clientIP(r).String()) {
		return fail(http.StatusTooManyRequests, "signup_many")
	}
	token := rand.Text()
	err = a.store.tx(func(tx *sql.Tx) error {
		if p != nil {
			token, x.Via = "", "player"
			var there bool
			if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM edition_players WHERE edition_id = ?1 AND player_id = ?2)
				OR EXISTS (SELECT 1 FROM signups WHERE edition_id = ?1 AND player_id = ?2)`, e.ID, p.ID).Scan(&there); err != nil {
				return err
			}
			if there {
				return errChanged
			}
			x.Player = p.ID
		}
		return addSignup(tx, e.ID, x, token)
	})
	if err != nil {
		return err
	}
	a.hub.changed()
	return writeJSON(w, http.StatusOK, map[string]string{"token": token})
}

func addSignup(tx *sql.Tx, edition int64, x signup, token string) error {
	var total int
	if err := tx.QueryRow("SELECT COUNT(*) FROM signups WHERE edition_id = ?", edition).Scan(&total); err != nil {
		return err
	}
	if total >= maxSignups {
		return fail(http.StatusConflict, "too_many_items")
	}
	var hash, player any
	if token != "" {
		hash = hashSecret(token)
	}
	if x.Player != 0 {
		player = x.Player
	}
	_, err := tx.Exec("INSERT INTO signups (edition_id, name, name_key, days, games, note, via, player_id, token_hash, created) VALUES (?,?,?,?,?,?,?,?,?,?)",
		edition, x.Name, strings.ToLower(x.Name), x.Days, x.Games, x.Note, x.Via, player, hash, now())
	return err
}

// signupClaim gives an approved person their code, once, and logs them in. The
// code is made at this moment, so until then it does not exist anywhere.
func (a *App) signupClaim(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Token string `json:"token"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !a.signupLooks.take(clientIP(r).String()) {
		return fail(http.StatusTooManyRequests, "too_many")
	}
	code := newCode()
	var player int64
	err := a.store.tx(func(tx *sql.Tx) error {
		id, err := signupByToken(tx, in.Token)
		if err == sql.ErrNoRows {
			return errNotFound
		}
		if err != nil {
			return err
		}
		var status string
		if err := tx.QueryRow("SELECT status, COALESCE(player_id, 0) FROM signups WHERE id = ?", id).Scan(&status, &player); err != nil {
			return err
		}
		if status != "approved" || player == 0 {
			return errChanged
		}
		if _, err := tx.Exec("UPDATE signups SET token_hash = NULL WHERE id = ?", id); err != nil {
			return err
		}
		res, err := tx.Exec("UPDATE players SET code_hash = ? WHERE id = ? AND deleted = 0 AND code_hash IS NULL", hashSecret(normalizeCode(code)), player)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errChanged
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Who signed up a friend as well stays logged in as themselves.
	p, err := a.store.sessionPlayer(r)
	if err != nil {
		return err
	}
	if p == nil {
		if err := a.store.startSession(w, r, "player", player); err != nil {
			return err
		}
	}
	a.hub.changed()
	return writeJSON(w, http.StatusOK, map[string]any{"code": code, "loggedIn": p == nil})
}

// signupWithdraw erases a sign-up at the wish of the person who made it. Once
// approved, that person is a player and can delete the account instead.
func (a *App) signupWithdraw(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Token string `json:"token"` // empty for the player who is logged in
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !a.signupLooks.take(clientIP(r).String()) {
		return fail(http.StatusTooManyRequests, "too_many")
	}
	where, arg := "token_hash = ?", any(hashSecret(in.Token))
	if in.Token == "" {
		p, err := a.store.sessionPlayer(r)
		if err != nil {
			return err
		}
		if p == nil {
			return fail(http.StatusUnauthorized, "login")
		}
		where, arg = "via = 'player' AND player_id = ?", p.ID
	}
	res, err := a.store.db.Exec("DELETE FROM signups WHERE status <> 'approved' AND edition_id = (SELECT id FROM editions WHERE active = 1) AND "+where, arg)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errChanged
	}
	return a.done(w)
}

// ---------- the management page ----------

func (a *App) signupState(e *edition) (map[string]any, error) {
	set, err := a.store.signupSettings(e)
	if err != nil {
		return nil, err
	}
	all, err := a.store.signups(e.ID, set.Places)
	if err != nil {
		return nil, err
	}
	return map[string]any{"set": set, "takes": set.takes(e), "over": today() > e.To, "days": signupDays(e), "list": all}, nil
}

func (a *App) saveSignup(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Open   bool      `json:"open"`
		Until  string    `json:"until"`
		Places int       `json:"places"`
		Ask    signupAsk `json:"ask"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	if in.Places < 0 || in.Places > maxPlayers {
		return bad("signup_places")
	}
	if _, err := time.Parse(time.DateOnly, in.Until); err != nil {
		return bad("bad_dates")
	}
	if in.Open && today() > e.To {
		return fail(http.StatusConflict, "signup_over")
	}
	if in.Open && (in.Until < today() || in.Until > e.To) {
		return bad("signup_until")
	}
	_, err = a.store.db.Exec(`INSERT INTO signup_settings (edition_id, is_open, until, places, ask_days, ask_games, ask_note, link_key) VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT (edition_id) DO UPDATE SET is_open = excluded.is_open, until = excluded.until, places = excluded.places,
		ask_days = excluded.ask_days, ask_games = excluded.ask_games, ask_note = excluded.ask_note`,
		e.ID, in.Open, in.Until, in.Places, in.Ask.Days, in.Ask.Games, in.Ask.Note, rand.Text())
	if err != nil {
		return err
	}
	return a.done(w)
}

// renewSignupKey makes the link that is going around useless. Who already
// signed up keeps their own link.
func (a *App) renewSignupKey(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.store.db.Exec("UPDATE signup_settings SET link_key = ? WHERE edition_id = (SELECT id FROM editions WHERE active = 1)", rand.Text()); err != nil {
		return err
	}
	return a.done(w)
}

// loadSignups adds people from a list. Someone who is there already is skipped,
// so that a list that has grown can simply be loaded again.
func (a *App) loadSignups(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Rows []struct {
			Name  string `json:"name"`
			Days  string `json:"days"`
			Games string `json:"games"`
			Note  string `json:"note"`
		} `json:"rows"`
	}
	if err := readBigJSON(w, r, &in, 1<<20); err != nil {
		return err
	}
	if len(in.Rows) == 0 || len(in.Rows) > maxSignupRows {
		return bad("signup_rows")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	if today() > e.To {
		return fail(http.StatusConflict, "signup_over")
	}
	added := 0
	err = a.store.tx(func(tx *sql.Tx) error {
		for _, row := range in.Rows {
			x := signup{Via: "list", Name: cut(row.Name, 24), Days: cut(row.Days, maxSignupGames), Games: cut(row.Games, maxSignupGames), Note: cut(row.Note, maxSignupNote)}
			if x.Name == "" {
				continue
			}
			var there bool
			if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM signups WHERE edition_id = ?1 AND name_key = ?2) OR EXISTS (SELECT 1 FROM players p
				JOIN edition_players ep ON ep.player_id = p.id WHERE ep.edition_id = ?1 AND p.name_key = ?2 AND p.deleted = 0)`, e.ID, strings.ToLower(x.Name)).Scan(&there); err != nil {
				return err
			}
			if there {
				continue
			}
			if err := addSignup(tx, e.ID, x, ""); err != nil {
				return err
			}
			added++
		}
		return nil
	})
	if err != nil {
		return err
	}
	a.hub.changed()
	return writeJSON(w, http.StatusOK, map[string]int{"added": added, "skipped": len(in.Rows) - added})
}

// cut makes text from a list fit: shorter, on one line, and without characters
// that cannot be seen.
func cut(s string, maxLen int) string {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s, "")), " ")
	s = strings.Map(func(c rune) rune {
		if _, err := cleanText(string(c), 1, false); err != nil {
			return -1
		}
		return c
	}, s)
	if utf8.RuneCountInString(s) > maxLen {
		s = string([]rune(s)[:maxLen])
	}
	return strings.TrimSpace(s)
}

// approveSignups lets people take part. Someone from a list gets a code for the
// admin to hand out; the others pick up their own.
func (a *App) approveSignups(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		IDs []int64 `json:"ids"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.IDs) == 0 || len(in.IDs) > maxSignups {
		return bad("bad_request")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	set, err := a.store.signupSettings(e)
	if err != nil {
		return err
	}
	type fresh struct {
		ID   int64  `json:"id"`
		Code string `json:"code"`
	}
	codes, left := []fresh{}, 0
	for _, id := range in.IDs {
		var got fresh
		err := a.store.tx(func(tx *sql.Tx) (err error) {
			got.ID, got.Code, err = approveSignup(tx, e.ID, id, set.Places)
			return err
		})
		if e, ok := err.(apiError); ok && len(in.IDs) > 1 && e.status == http.StatusConflict {
			left++ // the others can still go on
			continue
		}
		if err != nil {
			return err
		}
		if got.Code != "" {
			codes = append(codes, got)
		}
	}
	a.hub.changed()
	return writeJSON(w, http.StatusOK, map[string]any{"codes": codes, "left": left})
}

func approveSignup(tx *sql.Tx, edition, id int64, places int) (player int64, code string, err error) {
	var name, status, via string
	err = tx.QueryRow("SELECT name, status, via, COALESCE(player_id, 0) FROM signups WHERE id = ? AND edition_id = ?", id, edition).Scan(&name, &status, &via, &player)
	if err == sql.ErrNoRows {
		return 0, "", errNotFound
	}
	if err != nil {
		return 0, "", err
	}
	if status == "approved" {
		return 0, "", errChanged
	}
	joined, err := countPlayers(tx, edition)
	if err != nil {
		return 0, "", err
	}
	if places > 0 && joined >= places {
		return 0, "", fail(http.StatusConflict, "signup_full")
	}
	if player == 0 {
		err = tx.QueryRow("SELECT id FROM players WHERE name_key = ? AND deleted = 0", strings.ToLower(name)).Scan(&player)
		if err != nil && err != sql.ErrNoRows {
			return 0, "", err
		}
		if player != 0 && via == "link" {
			// Anyone can type a name. The account behind it is never handed out for that.
			return 0, "", fail(http.StatusConflict, "signup_name")
		}
	}
	if player == 0 {
		var hash any
		if via == "list" {
			code = newCode()
			hash = hashSecret(normalizeCode(code))
		}
		if player, err = createPlayer(tx, name, hash); err != nil {
			return 0, "", err
		}
	} else if err := joinEdition(tx, player); err != nil {
		return 0, "", err
	}
	_, err = tx.Exec("UPDATE signups SET status = 'approved', player_id = ? WHERE id = ?", player, id)
	return player, code, err
}

// changeSignup runs one change on someone who is not approved.
func (a *App) changeSignup(w http.ResponseWriter, r *http.Request, set string, args ...any) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	res, err := a.store.db.Exec(set+" WHERE status <> 'approved' AND edition_id = (SELECT id FROM editions WHERE active = 1) AND id = ?", append(args, id)...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errChanged
	}
	return a.done(w)
}

func (a *App) renameSignup(w http.ResponseWriter, r *http.Request) error {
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
	return a.changeSignup(w, r, "UPDATE signups SET name = ?, name_key = ?", name, strings.ToLower(name))
}

// refuseSignup keeps only the name, so that the person can see the answer.
func (a *App) refuseSignup(w http.ResponseWriter, r *http.Request) error {
	return a.changeSignup(w, r, "UPDATE signups SET status = 'refused', days = '', games = '', note = ''")
}

func (a *App) deleteSignup(w http.ResponseWriter, r *http.Request) error {
	return a.changeSignup(w, r, "DELETE FROM signups")
}

// ---------- afterwards ----------

// watchSignups erases what people filled in, once the LAN party is over.
func (a *App) watchSignups(ctx context.Context) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		if err := a.eraseSignups(today()); err != nil {
			log.Printf("sign-ups: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (a *App) eraseSignups(day string) error {
	res, err := a.store.db.Exec("DELETE FROM signups WHERE edition_id IN (SELECT id FROM editions WHERE active = 0 OR date_to < ?)", day)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	a.hub.changed()
	_, err = a.store.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	return err
}

// readBigJSON is readJSON for a list, which can be longer than a form.
func readBigJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	return decodeJSON(r, json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)), v)
}
