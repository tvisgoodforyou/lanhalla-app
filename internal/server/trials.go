package server

import (
	"database/sql"
	"io"
	"net/http"
	"strconv"
)

// Time trials: everyone plays the same course and the fastest time counts.
// Players send in their own time, with a photo if they like. It counts once an
// admin has approved it; until then the last approved time stays.

const (
	maxTrials      = 40 // per edition
	maxTrialTime   = 24 * 60 * 60 * 1000
	maxTrialPhoto  = 1280
	trialLadderMin = 2 // alone on a course there is nobody to beat
)

// trialPrizes are the points for the first places, when a trial counts for the
// ladder. The first gets as much as for a match won.
var trialPrizes = []int{pointsPerWin, 2, 1}

// trialTables is part of the migrations: never change it once released.
//
// Someone has at most one approved time per trial, and next to it at most one
// that waits or was refused. A photo is only there while the time waits.
const trialTables = `
CREATE TABLE trials (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  game_id INTEGER NOT NULL REFERENCES games(id) ON DELETE CASCADE,
  track TEXT NOT NULL,
  note TEXT NOT NULL,
  need_photo INTEGER NOT NULL,
  ladder INTEGER NOT NULL,          -- points for the ladder once it is closed
  closed TEXT NOT NULL DEFAULT ''   -- empty: still open
);
CREATE INDEX trials_game ON trials(game_id);
CREATE TABLE trial_times (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  trial_id INTEGER NOT NULL REFERENCES trials(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id),
  ms INTEGER NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('ok','waiting','refused')),
  photo BLOB,
  created TEXT NOT NULL
);
CREATE UNIQUE INDEX trial_times_best ON trial_times(trial_id, player_id) WHERE status = 'ok';
CREATE UNIQUE INDEX trial_times_asked ON trial_times(trial_id, player_id) WHERE status <> 'ok';
`

func init() {
	editionClosers = append(editionClosers, closeTrials)
	honourSources = append(honourSources, trialHonours)
}

type trialInput struct {
	GameID    int64  `json:"gameId"`
	Track     string `json:"track"`
	Note      string `json:"note"`
	NeedPhoto bool   `json:"needPhoto"`
	Ladder    bool   `json:"ladder"`
}

type trial struct {
	ID int64 `json:"id"`
	trialInput
	Game   string     `json:"game"`
	Closed string     `json:"closed"`
	Times  []trialRow `json:"times"` // the approved ones, the fastest first
}

type trialRow struct {
	trial  int64
	ID     int64  `json:"id"`
	Pos    int    `json:"pos"`
	Player player `json:"player"`
	MS     int64  `json:"ms"`
}

// trialAsk is a time that waits, or that was refused.
type trialAsk struct {
	ID      int64  `json:"id"`
	Trial   int64  `json:"trial"`
	Player  player `json:"player"`
	MS      int64  `json:"ms"`
	Refused bool   `json:"refused"`
	Photo   bool   `json:"photo"`
	Created string `json:"created"`
}

// ladderExtra is points for the ladder that do not come from a match.
type ladderExtra struct {
	player, game int64
	points       int
}

func (a *App) trialRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/trials/{id}/time", a.player(a.sendTrialTime))
	mux.HandleFunc("DELETE /api/trials/{id}/time", a.player(a.dropTrialTime))
	mux.HandleFunc("POST /api/admin/trials", a.admin(a.addTrial))
	mux.HandleFunc("PUT /api/admin/trials/{id}", a.admin(a.saveTrial))
	mux.HandleFunc("PUT /api/admin/trials/{id}/closed", a.admin(a.closeTrial))
	mux.HandleFunc("DELETE /api/admin/trials/{id}", a.admin(a.deleteTrial))
	mux.HandleFunc("POST /api/admin/trials/{id}/times", a.admin(a.addTrialTime))
	mux.HandleFunc("GET /api/admin/trial-times/{id}/photo", a.admin(a.trialPhoto))
	mux.HandleFunc("POST /api/admin/trial-times/{id}/approve", a.admin(a.approveTrialTime))
	mux.HandleFunc("POST /api/admin/trial-times/{id}/refuse", a.admin(a.refuseTrialTime))
	mux.HandleFunc("DELETE /api/admin/trial-times/{id}", a.admin(a.deleteTrialTime))
}

// ---------- reading ----------

// trials lists the trials of an edition with their standings, the open ones
// first and then the ones that closed last.
func (s *Store) trials(edition int64) ([]trial, error) {
	out, err := query(s, func(r *sql.Rows, t *trial) error {
		t.Times = []trialRow{}
		return r.Scan(&t.ID, &t.GameID, &t.Game, &t.Track, &t.Note, &t.NeedPhoto, &t.Ladder, &t.Closed)
	}, `SELECT t.id, t.game_id, g.name, t.track, t.note, t.need_photo, t.ladder, t.closed FROM trials t JOIN games g ON g.id = t.game_id
		WHERE t.edition_id = ? ORDER BY t.closed <> '', t.closed DESC, t.id DESC`, edition)
	if err != nil {
		return nil, err
	}
	rows, err := query(s, func(r *sql.Rows, x *trialRow) error {
		return r.Scan(&x.trial, &x.ID, &x.MS, &x.Player.ID, &x.Player.Name, &x.Player.Clan, &x.Player.Photo, &x.Player.Deleted)
	}, `SELECT x.trial_id, x.id, x.ms, p.id, p.name, p.clan, p.photo_version, p.deleted FROM trial_times x
		JOIN trials t ON t.id = x.trial_id JOIN players p ON p.id = x.player_id
		WHERE t.edition_id = ? AND x.status = 'ok' ORDER BY x.ms, x.created, x.id`, edition)
	if err != nil {
		return nil, err
	}
	for i := range out {
		t := &out[i]
		for _, x := range rows {
			if x.trial != t.ID {
				continue
			}
			x.Pos = len(t.Times) + 1
			if n := len(t.Times); n > 0 && t.Times[n-1].MS == x.MS {
				x.Pos = t.Times[n-1].Pos
			}
			t.Times = append(t.Times, x)
		}
	}
	return out, nil
}

// trialPoints are the points for the ladder. They stay when the part is turned
// off, like the matches of a tournament, so that no old champion changes.
func trialPoints(list []trial) []ladderExtra {
	out := []ladderExtra{}
	for _, t := range list {
		if !t.Ladder || t.Closed == "" || len(t.Times) < trialLadderMin {
			continue
		}
		for _, x := range t.Times {
			if x.Pos <= len(trialPrizes) {
				out = append(out, ladderExtra{x.Player.ID, t.GameID, trialPrizes[x.Pos-1]})
			}
		}
	}
	return out
}

// trialAsks lists the times that are not approved: of one player, also the
// refused ones, or for the organiser (player 0) those that wait.
func (s *Store) trialAsks(edition, who int64) ([]trialAsk, error) {
	return query(s, func(r *sql.Rows, x *trialAsk) error {
		return r.Scan(&x.ID, &x.Trial, &x.MS, &x.Refused, &x.Photo, &x.Created, &x.Player.ID, &x.Player.Name, &x.Player.Clan, &x.Player.Photo)
	}, `SELECT x.id, x.trial_id, x.ms, x.status = 'refused', x.photo IS NOT NULL, x.created, p.id, p.name, p.clan, p.photo_version
		FROM trial_times x JOIN trials t ON t.id = x.trial_id JOIN players p ON p.id = x.player_id
		WHERE t.edition_id = ?1 AND ((?2 = 0 AND x.status = 'waiting') OR (x.player_id = ?2 AND x.status <> 'ok')) ORDER BY x.id`, edition, who)
}

// gameTrials counts the trials of each game, to warn before a game is deleted.
func (s *Store) gameTrials(edition int64) (map[int64]int, error) {
	out := map[int64]int{}
	ids, err := query(s, func(r *sql.Rows, id *int64) error { return r.Scan(id) }, "SELECT game_id FROM trials WHERE edition_id = ?", edition)
	for _, id := range ids {
		out[id]++
	}
	return out, err
}

// trialHonours puts the winners in the Hall of Fame.
func trialHonours(s *Store, edition int64) ([]honour, error) {
	o, err := s.org()
	if err != nil || o.off("trials") {
		return nil, err
	}
	list, err := s.trials(edition)
	if err != nil {
		return nil, err
	}
	out := []honour{}
	for _, t := range list {
		for _, x := range t.Times {
			if t.Closed != "" && x.Pos == 1 {
				out = append(out, honour{Player: x.Player, Kind: "award", Title: t.Game + ": " + t.Track})
			}
		}
	}
	return out, nil
}

// ---------- players ----------

// sendTrialTime takes the time in the address and the photo, if any, as the
// body. It replaces what this player sent before and was not approved.
func (a *App) sendTrialTime(w http.ResponseWriter, r *http.Request, p *player) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	ms, err := strconv.ParseInt(r.URL.Query().Get("ms"), 10, 64)
	if err != nil || !okTrialTime(ms) {
		return bad("trial_time")
	}
	key := strconv.FormatInt(p.ID, 10)
	if !a.toolPosts.take(key) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxChatFile))
	if err != nil {
		return bad("bad_photo")
	}
	var photo any // empty without one
	if len(data) > 0 {
		if !a.chatFiles.take(key) {
			return fail(http.StatusTooManyRequests, "chat_slow_down")
		}
		f, err := cleanPicture(data, maxTrialPhoto)
		if err != nil || f.typ != "image/jpeg" {
			return bad("bad_photo")
		}
		photo = f.data
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var closed string
		var need bool
		var best sql.NullInt64
		err := tx.QueryRow(`SELECT t.closed, t.need_photo, (SELECT ms FROM trial_times WHERE trial_id = t.id AND player_id = ? AND status = 'ok')
			FROM trials t JOIN editions e ON e.id = t.edition_id WHERE t.id = ? AND e.active = 1`, p.ID, id).Scan(&closed, &need, &best)
		if err == sql.ErrNoRows {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if err := needPlayer(tx, p.ID); err != nil {
			return err
		}
		switch {
		case closed != "":
			return fail(http.StatusConflict, "trial_closed")
		case best.Valid && ms >= best.Int64:
			return fail(http.StatusConflict, "trial_slower")
		case need && photo == nil:
			return bad("trial_photo")
		}
		if err := dropAsk(tx, id, p.ID); err != nil {
			return err
		}
		_, err = tx.Exec("INSERT INTO trial_times (trial_id, player_id, ms, status, photo, created) VALUES (?,?,?,'waiting',?,?)", id, p.ID, ms, photo, now())
		return err
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

func okTrialTime(ms int64) bool { return ms > 0 && ms < maxTrialTime }

func dropAsk(tx *sql.Tx, trial, player int64) error {
	_, err := tx.Exec("DELETE FROM trial_times WHERE trial_id = ? AND player_id = ? AND status <> 'ok'", trial, player)
	return err
}

// dropTrialTime takes back a time that waits, or puts away a refused one. An
// approved time is a result: only an admin can take that away.
func (a *App) dropTrialTime(w http.ResponseWriter, r *http.Request, p *player) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := oneChanged(a.store.db.Exec("DELETE FROM trial_times WHERE trial_id = ? AND player_id = ? AND status <> 'ok'", id, p.ID)); err != nil {
		return err
	}
	return a.done(w)
}

// ---------- the organiser ----------

func readTrial(w http.ResponseWriter, r *http.Request) (in trialInput, err error) {
	if err = readJSON(w, r, &in); err != nil {
		return
	}
	if in.Track, err = cleanText(in.Track, 60, true); err != nil {
		return
	}
	in.Note, err = cleanText(in.Note, 200, false)
	return
}

func (a *App) addTrial(w http.ResponseWriter, r *http.Request) error {
	in, err := readTrial(w, r)
	if err != nil {
		return err
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow("SELECT COUNT(*) FROM trials WHERE edition_id = ?", e.ID).Scan(&n); err != nil {
			return err
		}
		if n >= maxTrials {
			return fail(http.StatusConflict, "too_many_items")
		}
		if err := trialGame(tx, in.GameID, e.ID, 0); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO trials (edition_id, game_id, track, note, need_photo, ladder) VALUES (?,?,?,?,?,?)",
			e.ID, in.GameID, in.Track, in.Note, in.NeedPhoto, in.Ladder)
		return err
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// trialGame refuses a game of another edition, and a hidden one unless the
// trial already had it.
func trialGame(tx *sql.Tx, game, edition, had int64) error {
	var one int
	err := tx.QueryRow("SELECT 1 FROM games WHERE id = ? AND edition_id = ? AND (hidden = 0 OR id = ?)", game, edition, had).Scan(&one)
	if err == sql.ErrNoRows {
		return errNotFound
	}
	return err
}

// changeTrial runs a change on one trial of the active edition.
func (a *App) changeTrial(w http.ResponseWriter, r *http.Request, change func(tx *sql.Tx, id, edition, game int64) error) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var edition, game int64
		err := tx.QueryRow("SELECT t.edition_id, t.game_id FROM trials t JOIN editions e ON e.id = t.edition_id WHERE t.id = ? AND e.active = 1", id).Scan(&edition, &game)
		if err == sql.ErrNoRows {
			return errNotFound
		}
		if err != nil {
			return err
		}
		return change(tx, id, edition, game)
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) saveTrial(w http.ResponseWriter, r *http.Request) error {
	in, err := readTrial(w, r)
	if err != nil {
		return err
	}
	return a.changeTrial(w, r, func(tx *sql.Tx, id, edition, game int64) error {
		if err := trialGame(tx, in.GameID, edition, game); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE trials SET game_id = ?, track = ?, note = ?, need_photo = ?, ladder = ? WHERE id = ?",
			in.GameID, in.Track, in.Note, in.NeedPhoto, in.Ladder, id)
		return err
	})
}

// closeTrial ends a trial or opens it again. Times that wait can still be
// approved afterwards.
func (a *App) closeTrial(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		On bool `json:"on"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	return a.changeTrial(w, r, func(tx *sql.Tx, id, _, _ int64) error {
		closed := ""
		if in.On {
			closed = now()
		}
		return oneChanged(tx.Exec("UPDATE trials SET closed = ? WHERE id = ? AND (closed <> '') <> ?", closed, id, in.On))
	})
}

// deleteTrial erases a trial. With results in it, only the main organiser can.
func (a *App) deleteTrial(w http.ResponseWriter, r *http.Request) error {
	owner, err := a.isOwner(r)
	if err != nil {
		return err
	}
	return a.changeTrial(w, r, func(tx *sql.Tx, id, _, _ int64) error {
		var used bool
		if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM trial_times WHERE trial_id = ? AND status = 'ok')", id).Scan(&used); err != nil {
			return err
		}
		if used && !owner {
			return fail(http.StatusForbidden, "only_owner")
		}
		_, err := tx.Exec("DELETE FROM trials WHERE id = ?", id)
		return err
	})
}

// addTrialTime is for a time that the organiser saw, so it counts at once. It
// may also be slower than the one before: then it is a correction.
func (a *App) addTrialTime(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Player int64 `json:"player"`
		MS     int64 `json:"ms"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !okTrialTime(in.MS) {
		return bad("trial_time")
	}
	return a.changeTrial(w, r, func(tx *sql.Tx, id, _, _ int64) error {
		if err := needPlayer(tx, in.Player); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM trial_times WHERE trial_id = ? AND player_id = ?", id, in.Player); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO trial_times (trial_id, player_id, ms, status, created) VALUES (?,?,?,'ok',?)", id, in.Player, in.MS, now())
		return err
	})
}

// trialTime finds one time in the active edition. A player who sends another
// time makes a new one, so nobody can approve a time they did not see.
func trialTime(tx *sql.Tx, id int64) (x trialAsk, status string, err error) {
	err = tx.QueryRow(`SELECT x.trial_id, x.player_id, x.ms, x.status FROM trial_times x JOIN trials t ON t.id = x.trial_id
		JOIN editions e ON e.id = t.edition_id WHERE x.id = ? AND e.active = 1`, id).Scan(&x.Trial, &x.Player.ID, &x.MS, &status)
	if err == sql.ErrNoRows {
		err = errChanged
	}
	return
}

func (a *App) changeTrialTime(w http.ResponseWriter, r *http.Request, change func(tx *sql.Tx, id int64, x trialAsk, status string) error) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		x, status, err := trialTime(tx, id)
		if err != nil {
			return err
		}
		return change(tx, id, x, status)
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) approveTrialTime(w http.ResponseWriter, r *http.Request) error {
	return a.changeTrialTime(w, r, func(tx *sql.Tx, id int64, x trialAsk, status string) error {
		if status != "waiting" {
			return errChanged
		}
		// The organiser may have filled in a better one in the meantime.
		if _, err := tx.Exec("DELETE FROM trial_times WHERE trial_id = ? AND player_id = ? AND status = 'ok' AND ms > ?", x.Trial, x.Player.ID, x.MS); err != nil {
			return err
		}
		var better bool
		if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM trial_times WHERE trial_id = ? AND player_id = ? AND status = 'ok')", x.Trial, x.Player.ID).Scan(&better); err != nil {
			return err
		}
		if better {
			return dropAsk(tx, x.Trial, x.Player.ID)
		}
		_, err := tx.Exec("UPDATE trial_times SET status = 'ok', photo = NULL WHERE id = ?", id)
		return err
	})
}

// refuseTrialTime keeps the time without the photo, so that the player sees
// what happened.
func (a *App) refuseTrialTime(w http.ResponseWriter, r *http.Request) error {
	return a.changeTrialTime(w, r, func(tx *sql.Tx, id int64, _ trialAsk, status string) error {
		if status != "waiting" {
			return errChanged
		}
		_, err := tx.Exec("UPDATE trial_times SET status = 'refused', photo = NULL WHERE id = ?", id)
		return err
	})
}

// deleteTrialTime takes away an approved time, to correct a mistake.
func (a *App) deleteTrialTime(w http.ResponseWriter, r *http.Request) error {
	return a.changeTrialTime(w, r, func(tx *sql.Tx, id int64, _ trialAsk, status string) error {
		if status != "ok" {
			return errChanged
		}
		_, err := tx.Exec("DELETE FROM trial_times WHERE id = ?", id)
		return err
	})
}

func (a *App) trialPhoto(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var photo []byte
	err = a.store.db.QueryRow(`SELECT x.photo FROM trial_times x JOIN trials t ON t.id = x.trial_id JOIN editions e ON e.id = t.edition_id
		WHERE x.id = ? AND e.active = 1 AND x.photo IS NOT NULL`, id).Scan(&photo)
	if err == sql.ErrNoRows {
		return errNotFound
	}
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(photo)))
	w.Write(photo) // a browser that goes away is not a fault of the server
	return nil
}

// ---------- what goes along with something else ----------

// closeTrials runs when the next edition starts. What nobody approved goes.
func closeTrials(tx *sql.Tx, edition int64) error {
	if _, err := tx.Exec("DELETE FROM trial_times WHERE status <> 'ok' AND trial_id IN (SELECT id FROM trials WHERE edition_id = ?)", edition); err != nil {
		return err
	}
	_, err := tx.Exec("UPDATE trials SET closed = ? WHERE edition_id = ? AND closed = ''", now(), edition)
	return err
}

// leaveTrials is for a player who does not take part in an edition after all.
// With an approved time that is not possible, just like with a match.
func leaveTrials(tx *sql.Tx, edition, player int64) error {
	var busy bool
	if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM trial_times x JOIN trials t ON t.id = x.trial_id WHERE t.edition_id = ? AND x.player_id = ? AND x.status = 'ok')",
		edition, player).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return fail(http.StatusConflict, "trial_busy")
	}
	_, err := tx.Exec("DELETE FROM trial_times WHERE player_id = ? AND trial_id IN (SELECT id FROM trials WHERE edition_id = ?)", player, edition)
	return err
}

// deleteTrialsOf erases the times of a player. In a trial that is over they
// stay, without the name, so that the places of others remain right.
func deleteTrialsOf(tx *sql.Tx, player int64) error {
	_, err := tx.Exec("DELETE FROM trial_times WHERE player_id = ? AND (status <> 'ok' OR trial_id IN (SELECT id FROM trials WHERE closed = ''))", player)
	return err
}
