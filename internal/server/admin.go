package server

import (
	"crypto/rand"
	"database/sql"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"rsc.io/qr"
)

const (
	maxPlayers = 200
	maxGames   = 40
	maxMatches = 2000
)

func (s *Store) adminHash() (h string, err error) {
	err = s.db.QueryRow("SELECT admin_hash FROM org").Scan(&h)
	return
}

func (a *App) adminStatus(w http.ResponseWriter, r *http.Request) error {
	owner, err := a.isOwner(r)
	if err != nil {
		return err
	}
	co, err := a.store.coAdmin(r)
	if err != nil {
		return err
	}
	here := fromThisPC(r)
	out := map[string]any{"here": here, "loggedIn": owner || co != nil, "sso": a.offered(r)}
	if here { // nobody else needs to know
		h, err := a.store.adminHash()
		if err != nil {
			return err
		}
		out["passwordSet"] = h != ""
	}
	return writeJSON(w, http.StatusOK, out)
}

type passwordInput struct {
	Password string `json:"password"`
}

// adminFirstPassword only works while there is no password.
func (a *App) adminFirstPassword(w http.ResponseWriter, r *http.Request) error {
	var in passwordInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if n := utf8.RuneCountInString(in.Password); n < minPassword || len(in.Password) > maxPassword {
		return bad("password_length")
	}
	if h, err := a.store.adminHash(); err != nil {
		return err
	} else if h != "" {
		return fail(http.StatusConflict, "password_set")
	}
	res, err := a.store.db.Exec("UPDATE org SET admin_hash = ? WHERE admin_hash = ''", hashPassword(in.Password))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fail(http.StatusConflict, "password_set")
	}
	if err := a.store.startSession(w, r, "admin", 0); err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) adminLogin(w http.ResponseWriter, r *http.Request) error {
	var in passwordInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !a.adminTries.take("admin") {
		return fail(http.StatusTooManyRequests, "too_many")
	}
	h, err := a.store.adminHash()
	if err != nil {
		return err
	}
	if h == "" || len(in.Password) > maxPassword || !checkPassword(h, in.Password) {
		return fail(http.StatusUnauthorized, "bad_password")
	}
	a.adminTries.ok("admin")
	if err := a.endCoAdmin(w, r); err != nil {
		return err
	}
	if err := a.store.startSession(w, r, "admin", 0); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) adminLogout(w http.ResponseWriter, r *http.Request) error {
	if err := a.store.endSession(w, r, adminCookie); err != nil {
		return err
	}
	if err := a.endCoAdmin(w, r); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) adminState(w http.ResponseWriter, r *http.Request) error {
	out, _, err := a.party()
	if err != nil {
		return err
	}
	players, absent := []player{}, []player{}
	if e := out["edition"].(*edition); e != nil {
		if players, err = a.store.participants(e.ID); err != nil {
			return err
		}
		if absent, err = a.store.absent(e.ID); err != nil {
			return err
		}
		if out["signup"], err = a.signupState(e); err != nil {
			return err
		}
		if out["servers"], err = a.store.gameServers(out["org"].(org), e.ID, 0); err != nil {
			return err
		}
		if !out["org"].(org).off("trials") {
			if out["trialsWaiting"], err = a.store.trialAsks(e.ID, 0); err != nil {
				return err
			}
		}
		if out["gameTrials"], err = a.store.gameTrials(e.ID); err != nil { // also when the part is off
			return err
		}
	} else if players, err = a.store.players(false); err != nil {
		return err
	}
	out["players"], out["absent"] = players, absent
	if out["editions"], err = a.store.editionsForAdmin(); err != nil {
		return err
	}
	if out["statuses"], err = a.store.statuses(); err != nil {
		return err
	}
	var token string
	if err := a.store.db.QueryRow("SELECT screen_token FROM org").Scan(&token); err != nil {
		return err
	}
	out["screenToken"] = token
	if out["album"], err = a.albumState(); err != nil {
		return err
	}
	out["addresses"] = LANAddresses()
	out["port"] = a.port
	out["version"] = a.version
	out["outsideURL"] = a.outsideURL()
	out["outsideTemporary"] = a.outsideURL() != a.ownURL()
	owner, err := a.isOwner(r)
	if err != nil {
		return err
	}
	out["owner"] = owner
	out["discordAnnouncements"] = a.discord.now().Announcements // whoever types one should know
	out["lights"] = a.lightsNow(owner)
	out["cast"] = a.castAdmin(owner)
	out["machine"] = a.machineNow()
	if owner {
		if out["admins"], err = a.store.admins(); err != nil {
			return err
		}
		out["outside"] = a.outsideNow()
		out["quick"] = a.quickState()
		out["outsidePort"] = a.OutsidePort()
		out["ssoKeys"] = a.ssoIDs()
		out["discord"] = a.discordState()
	} else if co, err := a.store.coAdmin(r); err != nil {
		return err
	} else if co != nil {
		if out["sso"], err = a.linked(r, "admin_id", co.ID); err != nil {
			return err
		}
	}
	return writeJSON(w, http.StatusOK, out)
}

func (a *App) saveOrg(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name   string `json:"name"`
		Lang   string `json:"lang"`
		Brand  string `json:"brand"`
		Accent string `json:"accent"`
		Plate  string `json:"plate"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	name, err := cleanText(in.Name, 40, true)
	if err != nil {
		return err
	}
	in.Brand, in.Accent = strings.ToLower(in.Brand), strings.ToLower(in.Accent)
	if !langs[in.Lang] || !plates[in.Plate] || !colorRE.MatchString(in.Brand) || !colorRE.MatchString(in.Accent) {
		return bad("bad_request")
	}
	if _, err := a.store.db.Exec("UPDATE org SET name = ?, lang = ?, brand = ?, accent = ?, plate = ?",
		name, in.Lang, in.Brand, in.Accent, in.Plate); err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) saveLogo(w http.ResponseWriter, r *http.Request) error {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxLogoBytes))
	if err != nil {
		return bad("bad_image")
	}
	png, err := cleanLogo(data)
	if err != nil {
		return bad("bad_image")
	}
	if _, err := a.store.db.Exec("UPDATE org SET logo = ?, logo_version = ?", png, time.Now().Unix()); err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) deleteLogo(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.store.db.Exec("UPDATE org SET logo = NULL, logo_version = 0"); err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) saveEdition(w http.ResponseWriter, r *http.Request) error {
	var in editionInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := in.clean(); err != nil {
		return err
	}
	lat, lon := in.spot()
	err := a.store.tx(func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRow("SELECT id FROM editions WHERE active = 1").Scan(&id)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err := editionNameFree(tx, id, in.Name); err != nil {
			return err
		}
		if id != 0 {
			_, err = tx.Exec("UPDATE editions SET name = ?, date_from = ?, date_to = ?, place = ?, lat = ?, lon = ? WHERE id = ?", in.Name, in.From, in.To, in.Place, lat, lon, id)
			return err
		}
		if _, err := tx.Exec("INSERT INTO editions (name, date_from, date_to, place, lat, lon) VALUES (?,?,?,?,?,?)", in.Name, in.From, in.To, in.Place, lat, lon); err != nil {
			return err
		}
		_, err = tx.Exec("INSERT INTO edition_players SELECT e.id, p.id FROM editions e, players p WHERE e.active = 1 AND p.deleted = 0")
		return err
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) needEdition() (*edition, error) {
	e, err := a.store.edition()
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, fail(http.StatusConflict, "no_edition")
	}
	return e, nil
}

func (a *App) setupDone(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.needEdition(); err != nil {
		return err
	}
	if _, err := a.store.db.Exec("UPDATE org SET setup_done = 1, screen_token = CASE screen_token WHEN '' THEN ? ELSE screen_token END",
		rand.Text()); err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) renewScreenLink(w http.ResponseWriter, r *http.Request) error {
	if _, err := a.store.db.Exec("UPDATE org SET screen_token = ?", rand.Text()); err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) saveAnnouncement(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	text, err := cleanText(in.Text, 120, false)
	if err != nil {
		return err
	}
	if _, err := a.needEdition(); err != nil {
		return err
	}
	res, err := a.store.db.Exec("UPDATE editions SET announcement = ?1 WHERE active = 1 AND announcement <> ?1", text)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 && text != "" {
		a.pushNews()
	}
	return a.done(w)
}

// qr returns a QR code as an SVG path. It is drawn here, so that an invite
// never leaves this PC.
func (a *App) qr(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Text == "" || len(in.Text) > 300 {
		return bad("too_long")
	}
	c, err := qr.Encode(in.Text, qr.M)
	if err != nil {
		return bad("too_long")
	}
	return writeJSON(w, http.StatusOK, qrPath(c))
}

// qrPath is a QR code as the path of a drawing.
func qrPath(c *qr.Code) map[string]any {
	var sb strings.Builder
	for y := range c.Size {
		for x := range c.Size {
			if c.Black(x, y) {
				sb.WriteString("M" + strconv.Itoa(x) + " " + strconv.Itoa(y) + "h1v1h-1z")
			}
		}
	}
	return map[string]any{"size": c.Size, "path": sb.String()}
}

func (a *App) addPlayer(w http.ResponseWriter, r *http.Request) error {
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
	err = a.store.tx(func(tx *sql.Tx) (err error) {
		id, err = createPlayer(tx, name, hashSecret(normalizeCode(code)))
		return err
	})
	if err != nil {
		return err
	}
	a.hub.changed()
	return writeJSON(w, http.StatusOK, map[string]any{"id": id, "code": code})
}

// createPlayer adds someone to the active edition. codeHash is nil when there is
// no code yet, and then nobody can log in as this player.
func createPlayer(tx *sql.Tx, name string, codeHash any) (id int64, err error) {
	var total, same int
	if err := tx.QueryRow("SELECT COUNT(*), COUNT(CASE WHEN name_key = ? THEN 1 END) FROM players WHERE deleted = 0",
		strings.ToLower(name)).Scan(&total, &same); err != nil {
		return 0, err
	}
	if same > 0 {
		return 0, fail(http.StatusConflict, "name_taken")
	}
	if total >= maxPlayers {
		return 0, fail(http.StatusConflict, "too_many_items")
	}
	res, err := tx.Exec("INSERT INTO players (name, name_key, code_hash, created) VALUES (?,?,?,?)",
		name, strings.ToLower(name), codeHash, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	if id, err = res.LastInsertId(); err != nil {
		return 0, err
	}
	return id, joinEdition(tx, id)
}

// renewCode makes the old code useless and logs that player out everywhere.
func (a *App) renewCode(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	code := newCode()
	err = a.store.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec("UPDATE players SET code_hash = ? WHERE id = ? AND deleted = 0", hashSecret(normalizeCode(code)), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errNotFound
		}
		if _, err := tx.Exec("DELETE FROM sso_links WHERE player_id = ?", id); err != nil {
			return err
		}
		// Whoever signed up can no longer pick up a code with their own link.
		if _, err := tx.Exec("UPDATE signups SET token_hash = NULL WHERE player_id = ?", id); err != nil {
			return err
		}
		_, err = tx.Exec("DELETE FROM sessions WHERE player_id = ?", id)
		return err
	})
	if err != nil {
		return err
	}
	a.hub.changed()
	return writeJSON(w, http.StatusOK, map[string]any{"id": id, "code": code})
}

func (a *App) removePlayer(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := a.store.deletePlayer(id); err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) addMatch(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		GameID   int64   `json:"gameId"`
		BestOf   int     `json:"bestOf"`
		StartsAt string  `json:"startsAt"`
		A        []int64 `json:"a"`
		B        []int64 `json:"b"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !validBestOf(in.BestOf) {
		return bad("bad_request")
	}
	if _, err := time.Parse("2006-01-02T15:04", in.StartsAt); err != nil {
		return bad("bad_dates")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var mode string
		err := tx.QueryRow("SELECT mode FROM games WHERE id = ? AND edition_id = ? AND hidden = 0", in.GameID, e.ID).Scan(&mode)
		if err == sql.ErrNoRows {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if len(in.A) == 0 || len(in.B) == 0 || (mode == "solo" && (len(in.A) != 1 || len(in.B) != 1)) {
			return bad("bad_sides")
		}
		var total int
		if err := tx.QueryRow("SELECT COUNT(*) FROM matches WHERE edition_id = ?", e.ID).Scan(&total); err != nil {
			return err
		}
		if total >= maxMatches {
			return fail(http.StatusConflict, "too_many_items")
		}
		res, err := tx.Exec("INSERT INTO matches (edition_id, game_id, best_of, starts_at) VALUES (?,?,?,?)", e.ID, in.GameID, in.BestOf, in.StartsAt)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		seen := map[int64]bool{}
		for side, ids := range map[string][]int64{"a": in.A, "b": in.B} {
			for _, pid := range ids {
				if seen[pid] {
					return bad("bad_sides")
				}
				seen[pid] = true
				res, err := tx.Exec("INSERT INTO match_players (match_id, player_id, side) SELECT ?, p.id, ? FROM players p JOIN edition_players ep ON ep.player_id = p.id WHERE p.id = ? AND p.deleted = 0 AND ep.edition_id = ?", id, side, pid, e.ID)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n != 1 {
					return bad("bad_sides")
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// changeMatch runs an organiser's change on one match of the active edition.
func (a *App) changeMatch(w http.ResponseWriter, r *http.Request, change func(tx *sql.Tx, id int64, status string, bestOf int) error) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var status string
		var bestOf int
		err := tx.QueryRow(`SELECT m.status, m.best_of FROM matches m JOIN editions e ON e.id = m.edition_id
			WHERE m.id = ? AND e.active = 1`, id).Scan(&status, &bestOf)
		if err == sql.ErrNoRows {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if err := change(tx, id, status, bestOf); err != nil {
			return err
		}
		return syncMatch(tx, id)
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) deleteMatch(w http.ResponseWriter, r *http.Request) error {
	return a.changeMatch(w, r, func(tx *sql.Tx, id int64, _ string, _ int) error {
		res, err := tx.Exec("DELETE FROM matches WHERE id = ? AND tournament_id IS NULL", id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fail(http.StatusConflict, "tour_match")
		}
		return nil
	})
}

func (a *App) adminStart(w http.ResponseWriter, r *http.Request) error {
	return a.changeMatch(w, r, func(tx *sql.Tx, id int64, status string, _ int) error {
		if status != "planned" {
			return errChanged
		}
		_, err := tx.Exec("UPDATE matches SET status = 'live' WHERE id = ?", id)
		return err
	})
}

func (a *App) adminScore(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		A int `json:"a"`
		B int `json:"b"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	return a.changeMatch(w, r, func(tx *sql.Tx, id int64, status string, bestOf int) error {
		if status != "live" && status != "reported" {
			return errChanged
		}
		need := bestOf/2 + 1
		if in.A < 0 || in.B < 0 || in.A > need || in.B > need || (in.A == need && in.B == need) {
			return bad("bad_score")
		}
		_, err := tx.Exec("UPDATE matches SET score_a = ?, score_b = ? WHERE id = ?", in.A, in.B, id)
		return err
	})
}

// adminConfirm ends a match: with the full score, or else with the winner that
// the players reported.
func (a *App) adminConfirm(w http.ResponseWriter, r *http.Request) error {
	return a.changeMatch(w, r, func(tx *sql.Tx, id int64, status string, bestOf int) error {
		if status != "live" && status != "reported" {
			return errChanged
		}
		var sa, sb int
		if err := tx.QueryRow("SELECT score_a, score_b FROM matches WHERE id = ?", id).Scan(&sa, &sb); err != nil {
			return err
		}
		if win := scoreWinner(sa, sb, bestOf); win != "" {
			_, err := tx.Exec("UPDATE matches SET status = 'done', winner = ?, finished_at = ? WHERE id = ?", win, now(), id)
			return err
		}
		if status == "reported" {
			return finishReported(tx, id)
		}
		return bad("not_finished")
	})
}

func (a *App) adminReopen(w http.ResponseWriter, r *http.Request) error {
	return a.changeMatch(w, r, func(tx *sql.Tx, id int64, status string, _ int) error {
		if status != "done" && status != "reported" {
			return errChanged
		}
		var stopped int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM matches m JOIN tournament_teams tt ON tt.id IN (m.team_a, m.team_b)
			WHERE m.id = ? AND tt.out <> 0`, id).Scan(&stopped); err != nil {
			return err
		}
		if stopped > 0 {
			return fail(http.StatusConflict, "tour_out")
		}
		return backToLive(tx, id)
	})
}
