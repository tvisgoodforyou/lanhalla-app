package server

import (
	"database/sql"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

const maxAwards = 20

// Awards are voted for at the end of a LAN party. All awards of an edition go
// through the same steps: draft, voting and closed. Then the organiser shows the
// winners one by one. Who voted for whom is erased as soon as the voting ends.
const awardTables = `
CREATE TABLE award_rounds (
  edition_id INTEGER PRIMARY KEY REFERENCES editions(id),
  state TEXT NOT NULL CHECK (state IN ('draft','voting','closed'))
);
CREATE TABLE awards (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  preset TEXT NOT NULL DEFAULT '', -- a ready-made award; the page translates its name
  title TEXT NOT NULL DEFAULT '',  -- the name of any other award
  shown TEXT NOT NULL DEFAULT ''   -- when the winner was shown; empty is not yet
);
CREATE TABLE award_votes (
  award_id INTEGER NOT NULL REFERENCES awards(id) ON DELETE CASCADE,
  voter_id INTEGER NOT NULL REFERENCES players(id),
  player_id INTEGER NOT NULL REFERENCES players(id),
  PRIMARY KEY (award_id, voter_id)
);
CREATE TABLE award_winners (
  award_id INTEGER NOT NULL REFERENCES awards(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id),
  PRIMARY KEY (award_id, player_id)
);
` + shameTables

// awardPresets are the ready-made awards, in the order of the page.
var awardPresets = []string{"mvp", "fair", "comeback", "funny", "helper", "awake", "rage", "snack"}

func init() {
	editionClosers = append(editionClosers, finishAwards)
	honourSources = append(honourSources, awardHonours)
}

type awardWin struct {
	ID      int64    `json:"id"`
	Preset  string   `json:"preset"`
	Title   string   `json:"title"`
	Shown   string   `json:"shown"`
	Winners []player `json:"winners"` // more than one when they tie, none when nobody voted
}

type award struct {
	awardWin
	Mine int64 `json:"mine"` // the player that the viewer voted for
}

func (a *App) awardRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/awards", a.asPlayer(a.listAwards))
	mux.HandleFunc("PUT /api/awards/{id}/vote", a.player(a.vote))
	mux.HandleFunc("GET /api/admin/awards", a.asAdmin(a.listAwards))
	mux.HandleFunc("POST /api/admin/awards", a.admin(a.addAward))
	mux.HandleFunc("PUT /api/admin/awards/state", a.admin(a.moveAwards))
	mux.HandleFunc("DELETE /api/admin/awards/{id}", a.admin(a.deleteAward))
	mux.HandleFunc("POST /api/admin/awards/{id}/show", a.admin(a.showAward))
}

func awardState(q interface {
	QueryRow(string, ...any) *sql.Row
}, edition int64) (state string, err error) {
	err = q.QueryRow("SELECT state FROM award_rounds WHERE edition_id = ?", edition).Scan(&state)
	if err == sql.ErrNoRows {
		return "draft", nil
	}
	return
}

// awards lists the awards of an edition. A winner stays out of it until the
// organiser has shown it, also for the organiser, who may be playing too.
func (s *Store) awards(edition, viewer int64) ([]award, error) {
	list, err := query(s, func(r *sql.Rows, x *award) error {
		x.Winners = []player{}
		return r.Scan(&x.ID, &x.Preset, &x.Title, &x.Shown, &x.Mine)
	}, `SELECT a.id, a.preset, a.title, a.shown, COALESCE(v.player_id, 0) FROM awards a
		LEFT JOIN award_votes v ON v.award_id = a.id AND v.voter_id = ? WHERE a.edition_id = ? ORDER BY a.id`, viewer, edition)
	if err != nil {
		return nil, err
	}
	type win struct {
		award int64
		player
	}
	wins, err := query(s, func(r *sql.Rows, x *win) error {
		return r.Scan(&x.award, &x.ID, &x.Name, &x.Clan, &x.Photo, &x.Deleted)
	}, `SELECT w.award_id, p.id, p.name, p.clan, p.photo_version, p.deleted FROM award_winners w
		JOIN awards a ON a.id = w.award_id JOIN players p ON p.id = w.player_id
		WHERE a.edition_id = ? AND a.shown <> '' ORDER BY p.name_key, p.id`, edition)
	if err != nil {
		return nil, err
	}
	for _, x := range wins {
		i := slices.IndexFunc(list, func(a award) bool { return a.ID == x.award })
		if i >= 0 {
			list[i].Winners = append(list[i].Winners, x.player)
		}
	}
	return list, nil
}

// awardWinners gives the awards of an edition whose winner has been shown.
func (s *Store) awardWinners(edition int64) ([]awardWin, error) {
	list, err := s.awards(edition, 0)
	out := []awardWin{}
	for _, x := range list {
		if x.Shown != "" {
			out = append(out, x.awardWin)
		}
	}
	return out, err
}

// awardHonours puts the winners in the Hall of Fame.
func awardHonours(s *Store, edition int64) ([]honour, error) {
	wins, err := s.awardWinners(edition)
	out := []honour{}
	for _, x := range wins {
		h := honour{Kind: "award", Title: x.Title}
		if x.Preset != "" {
			h.Code = "award_" + x.Preset
		}
		for _, h.Player = range x.Winners {
			out = append(out, h)
		}
	}
	return out, err
}

// awardNews is what the first page of a player needs: is there a vote, and how
// many awards still wait for a choice of this player?
func (s *Store) awardNews(edition, viewer int64) (map[string]any, error) {
	state, err := awardState(s.db, edition)
	if err != nil {
		return nil, err
	}
	var todo, shown int
	err = s.db.QueryRow(`SELECT COALESCE(SUM(v.player_id IS NULL), 0), COALESCE(SUM(a.shown <> ''), 0) FROM awards a
		LEFT JOIN award_votes v ON v.award_id = a.id AND v.voter_id = ? WHERE a.edition_id = ?`, viewer, edition).Scan(&todo, &shown)
	return map[string]any{"state": state, "todo": todo, "shown": shown}, err
}

// screenAward is the award that was shown last, for the big screen.
func (s *Store) screenAward(edition int64) (*awardWin, error) {
	list, err := s.awardWinners(edition)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	last := slices.MaxFunc(list, func(x, y awardWin) int { return strings.Compare(x.Shown, y.Shown) })
	return &last, nil
}

func (a *App) listAwards(w http.ResponseWriter, _ *http.Request, who int64) error {
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	state, err := awardState(a.store.db, e.ID)
	if err != nil {
		return err
	}
	list, err := a.store.awards(e.ID, who)
	if err != nil {
		return err
	}
	people, err := a.store.participants(e.ID)
	if err != nil {
		return err
	}
	var voters int
	if err := a.store.db.QueryRow("SELECT COUNT(DISTINCT v.voter_id) FROM award_votes v JOIN awards a ON a.id = v.award_id WHERE a.edition_id = ?", e.ID).Scan(&voters); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"state": state, "awards": list, "people": people, "voters": voters, "me": who, "presets": awardPresets})
}

func (a *App) addAward(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Preset string `json:"preset"`
		Title  string `json:"title"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	title, err := cleanText(in.Title, 60, in.Preset == "")
	if err != nil {
		return err
	}
	if in.Preset != "" && (title != "" || !slices.Contains(awardPresets, in.Preset)) {
		return bad("bad_request")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		state, err := awardState(tx, e.ID)
		if err != nil {
			return err
		}
		if state == "closed" {
			return errChanged
		}
		now, err := list(tx, func(r *sql.Rows, x *awardWin) error { return r.Scan(&x.Preset, &x.Title) },
			"SELECT preset, title FROM awards WHERE edition_id = ?", e.ID)
		if err != nil {
			return err
		}
		if len(now) >= maxAwards {
			return fail(http.StatusConflict, "too_many_items")
		}
		if slices.ContainsFunc(now, func(x awardWin) bool { return x.Preset == in.Preset && strings.EqualFold(x.Title, title) }) {
			return fail(http.StatusConflict, "name_taken")
		}
		_, err = tx.Exec("INSERT INTO awards (edition_id, preset, title) VALUES (?,?,?)", e.ID, in.Preset, title)
		return err
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) deleteAward(w http.ResponseWriter, r *http.Request) error {
	return a.oneStream(w, r, "DELETE FROM awards WHERE edition_id = (SELECT id FROM editions WHERE active = 1) AND id = ?")
}

// moveAwards starts the voting, ends it, or starts all over again.
func (a *App) moveAwards(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		State string `json:"state"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	from, ok := map[string]string{"voting": "draft", "closed": "voting", "draft": "closed"}[in.State]
	if !ok {
		return bad("bad_request")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		state, err := awardState(tx, e.ID)
		if err != nil {
			return err
		}
		if state != from {
			return errChanged // another admin was first
		}
		switch in.State {
		case "voting":
			var n int
			if err := tx.QueryRow("SELECT COUNT(*) FROM awards WHERE edition_id = ?", e.ID).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return bad("award_none")
			}
		case "closed":
			return countVotes(tx, e.ID)
		case "draft":
			for _, q := range []string{
				"DELETE FROM award_winners WHERE award_id IN (SELECT id FROM awards WHERE edition_id = ?)",
				"UPDATE awards SET shown = '' WHERE edition_id = ?",
			} {
				if _, err := tx.Exec(q, e.ID); err != nil {
					return err
				}
			}
		}
		return setAwardState(tx, e.ID, in.State)
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

func setAwardState(tx *sql.Tx, edition int64, state string) error {
	_, err := tx.Exec("INSERT INTO award_rounds (edition_id, state) VALUES (?,?) ON CONFLICT (edition_id) DO UPDATE SET state = excluded.state", edition, state)
	return err
}

// countVotes ends the voting. It keeps the winners and erases every vote.
func countVotes(tx *sql.Tx, edition int64) error {
	for _, q := range []string{
		`INSERT INTO award_winners (award_id, player_id)
			SELECT award_id, player_id FROM (
				SELECT v.award_id, v.player_id, RANK() OVER (PARTITION BY v.award_id ORDER BY COUNT(*) DESC) AS pos
				FROM award_votes v JOIN awards a ON a.id = v.award_id
				JOIN edition_players ep ON ep.edition_id = a.edition_id AND ep.player_id = v.player_id
				WHERE a.edition_id = ? GROUP BY v.award_id, v.player_id)
			WHERE pos = 1`,
		"DELETE FROM award_votes WHERE award_id IN (SELECT id FROM awards WHERE edition_id = ?)",
	} {
		if _, err := tx.Exec(q, edition); err != nil {
			return err
		}
	}
	return setAwardState(tx, edition, "closed")
}

// finishAwards is for an edition that ends: it counts a vote that is still open
// and shows every winner. Awards that nobody could vote for stay a draft.
func finishAwards(tx *sql.Tx, edition int64) error {
	state, err := awardState(tx, edition)
	if err != nil || state == "draft" {
		return err
	}
	if state == "voting" {
		if err := countVotes(tx, edition); err != nil {
			return err
		}
	}
	_, err = tx.Exec("UPDATE awards SET shown = ? WHERE edition_id = ? AND shown = ''", now(), edition)
	return err
}

func (a *App) showAward(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	res, err := a.store.db.Exec(`UPDATE awards SET shown = ? WHERE id = ? AND shown = '' AND edition_id IN
		(SELECT r.edition_id FROM award_rounds r JOIN editions e ON e.id = r.edition_id WHERE r.state = 'closed' AND e.active = 1)`, now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errChanged
	}
	return a.done(w)
}

// vote sets the choice of a player for one award; 0 takes it back.
func (a *App) vote(w http.ResponseWriter, r *http.Request, p *player) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Player int64 `json:"player"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Player == p.ID {
		return bad("award_self")
	}
	if !a.toolPosts.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var state string
		err := tx.QueryRow(`SELECT COALESCE(r.state, 'draft') FROM awards a JOIN editions e ON e.id = a.edition_id
			LEFT JOIN award_rounds r ON r.edition_id = e.id WHERE a.id = ? AND e.active = 1`, id).Scan(&state)
		if err == sql.ErrNoRows {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if state != "voting" {
			return fail(http.StatusConflict, "award_closed")
		}
		if err := needPlayer(tx, p.ID); err != nil {
			return err
		}
		if in.Player == 0 {
			_, err := tx.Exec("DELETE FROM award_votes WHERE award_id = ? AND voter_id = ?", id, p.ID)
			return err
		}
		if err := needPlayer(tx, in.Player); err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO award_votes (award_id, voter_id, player_id) VALUES (?,?,?)
			ON CONFLICT (award_id, voter_id) DO UPDATE SET player_id = excluded.player_id`, id, p.ID, in.Player)
		return err
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// needPlayer refuses someone who does not take part in the active edition, or
// has left in the meantime.
func needPlayer(tx *sql.Tx, id int64) error {
	var one int
	err := tx.QueryRow(`SELECT 1 FROM edition_players ep JOIN editions e ON e.id = ep.edition_id JOIN players p ON p.id = ep.player_id
		WHERE e.active = 1 AND p.deleted = 0 AND p.id = ?`, id).Scan(&one)
	if err == sql.ErrNoRows {
		return errChanged
	}
	return err
}

// deleteAwardsOf erases the votes by and for a player, and everything on the
// Wall of Shame by or about them. An award they won stays, without the name.
func deleteAwardsOf(tx *sql.Tx, id int64) error {
	for _, q := range []string{
		"DELETE FROM award_votes WHERE voter_id = ?1 OR player_id = ?1",
		"DELETE FROM shame_laughs WHERE player_id = ?1",
		"DELETE FROM shame_posts WHERE author_id = ?1 OR about_id = ?1",
		"DELETE FROM shame_off WHERE player_id = ?1",
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	return nil
}
