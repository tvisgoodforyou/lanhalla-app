package server

import (
	"cmp"
	"database/sql"
	"net/http"
	"slices"
	"strconv"
)

const maxGuessesDone = 10 // how many finished matches a player gets back

// Players say who will win a match. Each right guess is one point, in a ranking
// of its own. It is only for fun: nothing can be put in, won or lost.
//
// guesses is part of the migrations: never change it once released. Points are
// never stored, but counted from the results. So a result that is corrected, or
// a match that is deleted, is right by itself.
const guessTables = `
CREATE TABLE guesses (
  match_id INTEGER NOT NULL REFERENCES matches(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id),
  side TEXT NOT NULL CHECK (side IN ('a','b')),
  PRIMARY KEY (match_id, player_id)
);
CREATE INDEX guesses_player ON guesses(player_id);
`

func init() { honourSources = append(honourSources, guessHonours) }

type guessRow struct {
	Pos   int `json:"pos"`
	Right int `json:"right"`
	Of    int `json:"of"`
	player
}

// guessMatch is a match with what was guessed. How many chose each side stays
// secret until the match starts, so that nobody just follows the others.
type guessMatch struct {
	match
	Mine  string `json:"mine"`
	Count int    `json:"count"`
	ForA  int    `json:"forA"`
	ForB  int    `json:"forB"`
}

func (a *App) guessRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/guesses", a.asPlayer(a.listGuesses))
	mux.HandleFunc("PUT /api/guesses/{id}", a.player(a.saveGuess))
	mux.HandleFunc("GET /api/admin/guesses", a.asAdmin(a.listGuesses))
}

// guessRanking counts the right guesses of everyone who takes part. A win
// because the other side stopped does not count: nobody played.
func (s *Store) guessRanking(edition int64) ([]guessRow, error) {
	rows, err := query(s, func(r *sql.Rows, x *guessRow) error {
		return r.Scan(&x.ID, &x.Name, &x.Clan, &x.Photo, &x.Right, &x.Of)
	}, `SELECT p.id, p.name, p.clan, p.photo_version, SUM(g.side = m.winner) AS good, COUNT(*)
		FROM guesses g JOIN matches m ON m.id = g.match_id JOIN players p ON p.id = g.player_id
		JOIN edition_players ep ON ep.edition_id = m.edition_id AND ep.player_id = p.id
		WHERE m.edition_id = ? AND m.status = 'done' AND m.walkover = 0 AND p.deleted = 0
		GROUP BY p.id ORDER BY good DESC, p.name_key, p.id`, edition)
	for i := range rows {
		rows[i].Pos = i + 1
		if i > 0 && rows[i-1].Right == rows[i].Right {
			rows[i].Pos = rows[i-1].Pos
		}
	}
	return rows, err
}

// guessMatches adds the guesses to the matches of an edition.
func (s *Store) guessMatches(edition, viewer int64) ([]guessMatch, error) {
	matches, err := s.matches(edition)
	if err != nil {
		return nil, err
	}
	type tally struct {
		match int64
		a, b  int
		mine  string
	}
	tallies, err := query(s, func(r *sql.Rows, x *tally) error { return r.Scan(&x.match, &x.a, &x.b, &x.mine) },
		`SELECT g.match_id, SUM(g.side = 'a'), SUM(g.side = 'b'), COALESCE(MAX(CASE WHEN g.player_id = ? THEN g.side END), '')
		FROM guesses g JOIN matches m ON m.id = g.match_id
		JOIN edition_players ep ON ep.edition_id = m.edition_id AND ep.player_id = g.player_id
		WHERE m.edition_id = ? GROUP BY g.match_id`, viewer, edition)
	if err != nil {
		return nil, err
	}
	of := map[int64]tally{}
	for _, x := range tallies {
		of[x.match] = x
	}
	out := make([]guessMatch, len(matches))
	for i, m := range matches {
		x := of[m.ID]
		out[i] = guessMatch{match: m, Mine: x.mine, Count: x.a + x.b}
		if m.Status != "planned" {
			out[i].ForA, out[i].ForB = x.a, x.b
		}
	}
	return out, nil
}

func plays(m match, id int64) bool {
	return slices.ContainsFunc(slices.Concat(m.A, m.B), func(p player) bool { return p.ID == id })
}

func (s *Store) takesPart(edition, id int64) (in bool, err error) {
	err = s.db.QueryRow("SELECT EXISTS (SELECT 1 FROM edition_players WHERE edition_id = ? AND player_id = ?)", edition, id).Scan(&in)
	return
}

// guessTodo is how many matches still wait for a guess of this player.
func (s *Store) guessTodo(edition, viewer int64) (n int, err error) {
	err = s.db.QueryRow(`SELECT COUNT(*) FROM matches m JOIN edition_players ep ON ep.edition_id = m.edition_id AND ep.player_id = ?1
		WHERE m.edition_id = ?2 AND m.status = 'planned'
		AND NOT EXISTS (SELECT 1 FROM guesses g WHERE g.match_id = m.id AND g.player_id = ?1)
		AND NOT EXISTS (SELECT 1 FROM match_players mp WHERE mp.match_id = m.id AND mp.player_id = ?1)`, viewer, edition).Scan(&n)
	return
}

func (a *App) listGuesses(w http.ResponseWriter, _ *http.Request, who int64) error {
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	all, err := a.store.guessMatches(e.ID, who)
	if err != nil {
		return err
	}
	ranking, err := a.store.guessRanking(e.ID)
	if err != nil {
		return err
	}
	in := false
	if who != 0 {
		if in, err = a.store.takesPart(e.ID, who); err != nil {
			return err
		}
	}
	open, busy, done := []guessMatch{}, []guessMatch{}, []guessMatch{}
	for _, m := range all {
		switch {
		case m.Status == "planned":
			if who == 0 || in && !plays(m.match, who) {
				open = append(open, m)
			}
		case m.Status != "done":
			busy = append(busy, m)
		case m.Mine != "":
			done = append(done, m)
		}
	}
	slices.SortStableFunc(done, func(x, y guessMatch) int { return cmp.Compare(y.FinishedAt, x.FinishedAt) })
	done = done[:min(len(done), maxGuessesDone)]
	return writeJSON(w, http.StatusOK, map[string]any{"me": who, "in": in, "open": open, "busy": busy, "done": done, "ranking": ranking})
}

// saveGuess keeps, changes or takes back a guess, until the match starts. Nobody
// guesses on a match they play in: losing on purpose must never pay.
func (a *App) saveGuess(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Side string `json:"side"` // empty takes the guess back
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Side != "" && in.Side != "a" && in.Side != "b" {
		return bad("bad_request")
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if !a.toolPosts.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var status string
		var takesPart, own bool
		err := tx.QueryRow(`SELECT m.status, EXISTS (SELECT 1 FROM edition_players WHERE edition_id = m.edition_id AND player_id = ?1),
			EXISTS (SELECT 1 FROM match_players WHERE match_id = m.id AND player_id = ?1)
			FROM matches m JOIN editions e ON e.id = m.edition_id WHERE m.id = ?2 AND e.active = 1`, p.ID, id).Scan(&status, &takesPart, &own)
		if err == sql.ErrNoRows {
			return errNotFound
		}
		if err != nil {
			return err
		}
		switch {
		case !takesPart:
			return fail(http.StatusForbidden, "guess_not_in")
		case own:
			return fail(http.StatusForbidden, "guess_own")
		case status != "planned":
			return fail(http.StatusConflict, "guess_closed")
		}
		if in.Side == "" {
			_, err = tx.Exec("DELETE FROM guesses WHERE match_id = ? AND player_id = ?", id, p.ID)
		} else {
			_, err = tx.Exec("INSERT INTO guesses (match_id, player_id, side) VALUES (?,?,?) ON CONFLICT DO UPDATE SET side = excluded.side", id, p.ID, in.Side)
		}
		return err
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// screenGuesses is for the big screen: the best ten, and what was guessed on
// the matches that are being played.
func (s *Store) screenGuesses(edition int64) (map[string]any, error) {
	ranking, err := s.guessRanking(edition)
	if err != nil {
		return nil, err
	}
	all, err := s.guessMatches(edition, 0)
	if err != nil {
		return nil, err
	}
	busy := map[int64][2]int{}
	for _, m := range all {
		if (m.Status == "live" || m.Status == "reported") && m.Count > 0 {
			busy[m.ID] = [2]int{m.ForA, m.ForB}
		}
	}
	return map[string]any{"ranking": ranking[:min(len(ranking), 10)], "busy": busy}, nil
}

// guessHonours gives the best guessers a place in the Hall of Fame, once the
// edition is closed.
func guessHonours(s *Store, edition int64) ([]honour, error) {
	out := []honour{}
	o, err := s.org()
	if err != nil || o.off("guesses") {
		return out, err
	}
	e, err := s.editionByID(edition)
	if err != nil || e.Active {
		return out, err
	}
	ranking, err := s.guessRanking(edition)
	for _, r := range ranking {
		if r.Pos == 1 && r.Right > 0 {
			out = append(out, honour{Player: r.player, Kind: "award", Code: "guessBest"})
		}
	}
	if len(out) > maxTied {
		out = out[:0]
	}
	return out, err
}
