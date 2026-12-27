package server

import (
	"database/sql"
	"errors"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"time"
)

const (
	maxTournaments = 20
	maxTourTeams   = 64
	maxGroups      = 8
	maxGroupSize   = 10
	maxAdvance     = 4
)

// tournamentTables is part of the migrations: never change it once released.
//
// Tournament matches are ordinary matches. A knock-out match is only made once
// both teams are known.
const tournamentTables = `
CREATE TABLE tournaments (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  game_id INTEGER NOT NULL REFERENCES games(id),
  name TEXT NOT NULL,
  group_count INTEGER NOT NULL,
  advance INTEGER NOT NULL,
  best_of_group INTEGER NOT NULL,
  best_of INTEGER NOT NULL,
  third INTEGER NOT NULL,
  starts_at TEXT NOT NULL,
  minutes INTEGER NOT NULL
);
CREATE TABLE tournament_teams (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  tournament_id INTEGER NOT NULL REFERENCES tournaments(id) ON DELETE CASCADE,
  seed INTEGER NOT NULL DEFAULT 0,
  group_no INTEGER NOT NULL DEFAULT 0,
  out INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX tournament_teams_tournament ON tournament_teams(tournament_id);
CREATE TABLE tournament_players (
  team_id INTEGER NOT NULL REFERENCES tournament_teams(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id),
  PRIMARY KEY (team_id, player_id)
);
CREATE INDEX tournament_players_player ON tournament_players(player_id);
ALTER TABLE matches ADD COLUMN tournament_id INTEGER REFERENCES tournaments(id) ON DELETE CASCADE;
ALTER TABLE matches ADD COLUMN stage TEXT NOT NULL DEFAULT '';
ALTER TABLE matches ADD COLUMN group_no INTEGER NOT NULL DEFAULT 0;
ALTER TABLE matches ADD COLUMN round INTEGER NOT NULL DEFAULT 0;
ALTER TABLE matches ADD COLUMN slot INTEGER NOT NULL DEFAULT 0;
ALTER TABLE matches ADD COLUMN team_a INTEGER NOT NULL DEFAULT 0;
ALTER TABLE matches ADD COLUMN team_b INTEGER NOT NULL DEFAULT 0;
ALTER TABLE matches ADD COLUMN walkover INTEGER NOT NULL DEFAULT 0;
CREATE UNIQUE INDEX one_match_per_place ON matches(tournament_id, stage, group_no, round, slot) WHERE tournament_id IS NOT NULL;
`

// queryer is the database or a transaction. Inside a transaction, always use
// the transaction: there is only one connection.
type queryer interface {
	Query(string, ...any) (*sql.Rows, error)
}

func list[T any](q queryer, scan func(*sql.Rows, *T) error, text string, args ...any) ([]T, error) {
	rows, err := q.Query(text, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var v T
		if err := scan(rows, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// loadTournaments reads the tournaments for which the condition holds.
func loadTournaments(q queryer, where string, arg int64) ([]tournament, error) {
	ts, err := list(q, func(r *sql.Rows, t *tournament) error {
		return r.Scan(&t.ID, &t.GameID, &t.Game, &t.Name, &t.Groups, &t.Advance, &t.BestOfGroup, &t.BestOf, &t.Third, &t.StartsAt, &t.Minutes)
	}, `SELECT t.id, t.game_id, g.name, t.name, t.group_count, t.advance, t.best_of_group, t.best_of, t.third, t.starts_at, t.minutes
		FROM tournaments t JOIN games g ON g.id = t.game_id WHERE `+where+` ORDER BY t.id DESC`, arg)
	if err != nil {
		return nil, err
	}
	type member struct {
		team int64
		player
	}
	for i := range ts {
		t := &ts[i]
		t.Teams, err = list(q, func(r *sql.Rows, x *tourTeam) error {
			x.Players = []player{}
			return r.Scan(&x.ID, &x.Seed, &x.Group, &x.Out)
		}, "SELECT id, seed, group_no, out FROM tournament_teams WHERE tournament_id = ? ORDER BY seed, id", t.ID)
		if err != nil {
			return nil, err
		}
		members, err := list(q, func(r *sql.Rows, m *member) error { return r.Scan(&m.team, &m.ID, &m.Name, &m.Clan, &m.Deleted) },
			`SELECT tp.team_id, p.id, p.name, p.clan, p.deleted FROM tournament_players tp
			JOIN tournament_teams tt ON tt.id = tp.team_id JOIN players p ON p.id = tp.player_id
			WHERE tt.tournament_id = ? ORDER BY tp.rowid`, t.ID)
		if err != nil {
			return nil, err
		}
		for _, m := range members {
			team := t.team(m.team)
			team.Players = append(team.Players, m.player)
		}
	}
	return ts, nil
}

func loadTourMatches(q queryer, id int64) ([]tourMatch, error) {
	return list(q, func(r *sql.Rows, m *tourMatch) error {
		return r.Scan(&m.ID, &m.Stage, &m.Group, &m.Round, &m.Slot, &m.A, &m.B, &m.Status, &m.Winner, &m.ScoreA, &m.ScoreB, &m.StartsAt, &m.Walkover)
	}, `SELECT id, stage, group_no, round, slot, team_a, team_b, status, winner, score_a, score_b, starts_at, walkover
		FROM matches WHERE tournament_id = ? ORDER BY id`, id)
}

type tournamentView struct {
	tournament
	tourPlan
}

func (s *Store) tournaments(edition int64) (out []tournamentView, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		out, err = loadTournamentViews(tx, edition)
		return err
	})
	return
}

// loadTournamentViews needs a transaction, for teams that fit with the matches.
func loadTournamentViews(tx *sql.Tx, edition int64) ([]tournamentView, error) {
	ts, err := loadTournaments(tx, "t.edition_id = ?", edition)
	if err != nil {
		return nil, err
	}
	out := make([]tournamentView, len(ts))
	for i, t := range ts {
		ms, err := loadTourMatches(tx, t.ID)
		if err != nil {
			return nil, err
		}
		out[i] = tournamentView{t, t.plan(ms, time.Now())}
	}
	return out, nil
}

func insertTourMatch(tx *sql.Tx, t *tournament, m tourMatch) error {
	bestOf := t.BestOf
	if m.Stage == stageGroup {
		bestOf = t.BestOfGroup
	}
	res, err := tx.Exec(`INSERT INTO matches (edition_id, game_id, best_of, starts_at, tournament_id, stage, group_no, round, slot, team_a, team_b)
		SELECT edition_id, game_id, ?, ?, id, ?, ?, ?, ?, ?, ? FROM tournaments WHERE id = ?`,
		bestOf, m.StartsAt, m.Stage, m.Group, m.Round, m.Slot, m.A, m.B, t.ID)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	for side, team := range map[string]int64{"a": m.A, "b": m.B} {
		if _, err := tx.Exec(`INSERT INTO match_players (match_id, player_id, side)
			SELECT ?, player_id, ? FROM tournament_players WHERE team_id = ? ORDER BY rowid`, id, side, team); err != nil {
			return err
		}
	}
	return nil
}

// drawTeams shuffles the teams, divides them over the groups and makes the first
// matches. Nothing may have been played yet.
func drawTeams(tx *sql.Tx, id int64) error {
	if _, err := tx.Exec("DELETE FROM matches WHERE tournament_id = ?", id); err != nil {
		return err
	}
	ts, err := loadTournaments(tx, "t.id = ?", id)
	if err != nil {
		return err
	}
	if len(ts) != 1 {
		return errNotFound
	}
	t := &ts[0]
	rand.Shuffle(len(t.Teams), func(i, j int) { t.Teams[i], t.Teams[j] = t.Teams[j], t.Teams[i] })
	groups := make([][]int64, t.Groups)
	for i, team := range t.Teams {
		group := 0
		if t.Groups > 0 {
			group = i%t.Groups + 1
			groups[group-1] = append(groups[group-1], team.ID)
		}
		if _, err := tx.Exec("UPDATE tournament_teams SET seed = ?, group_no = ? WHERE id = ?", i+1, group, team.ID); err != nil {
			return err
		}
	}
	for g, teams := range groups {
		for r, pairs := range roundRobin(len(teams)) {
			for slot, pair := range pairs {
				if err := insertTourMatch(tx, t, tourMatch{Stage: stageGroup, Group: g + 1, Round: r + 1, Slot: slot,
					A: teams[pair[0]], B: teams[pair[1]], StartsAt: t.startOf(r, time.Time{})}); err != nil {
					return err
				}
			}
		}
	}
	return syncTournament(tx, id)
}

// syncTournament brings the matches in line with the results: it makes the next
// knock-out matches, and takes back the ones that are no longer right after a
// correction. When such a match has already been started, the correction itself
// is refused.
func syncTournament(tx *sql.Tx, id int64) error {
	for range 100 { // each turn settles at least one match; far fewer are needed
		ts, err := loadTournaments(tx, "t.id = ?", id)
		if err != nil {
			return err
		}
		if len(ts) != 1 {
			return errNotFound
		}
		t := &ts[0]
		ms, err := loadTourMatches(tx, id)
		if err != nil {
			return err
		}
		changed := false
		for _, m := range ms {
			if m.Status == "done" {
				continue
			}
			winner := ""
			if t.team(m.A).Out != outNo {
				winner = "b"
			} else if t.team(m.B).Out != outNo {
				winner = "a"
			}
			if winner != "" {
				if _, err := tx.Exec(`UPDATE matches SET status = 'done', walkover = 1, winner = ?, score_a = 0, score_b = 0,
					reported_by = '', finished_at = ? WHERE id = ?`, winner, now(), m.ID); err != nil {
					return err
				}
				changed = true
			}
		}
		if changed {
			continue
		}
		p := t.plan(ms, time.Now())
		nodes := []node{}
		for _, r := range p.Rounds {
			nodes = append(nodes, r.Nodes...)
		}
		if p.Third != nil {
			nodes = append(nodes, *p.Third)
		}
		for _, n := range nodes {
			if n.match != nil && n.MatchID == 0 { // made for other teams
				if n.match.Status != "planned" && !n.match.Walkover {
					return fail(http.StatusConflict, "tour_next_started")
				}
				if _, err := tx.Exec("DELETE FROM matches WHERE id = ?", n.match.ID); err != nil {
					return err
				}
				changed = true
			} else if n.match == nil && n.A.Team != 0 && n.B.Team != 0 {
				if err := insertTourMatch(tx, t, tourMatch{Stage: n.stage, Round: n.round, Slot: n.slot,
					A: n.A.Team, B: n.B.Team, StartsAt: n.StartsAt}); err != nil {
					return err
				}
				changed = true
			}
		}
		if !changed {
			return nil
		}
	}
	return errors.New("the tournament does not settle")
}

// syncMatch does the same for the tournament of a match, if it has one.
func syncMatch(tx *sql.Tx, match int64) error {
	var id sql.NullInt64
	err := tx.QueryRow("SELECT tournament_id FROM matches WHERE id = ?", match).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !id.Valid) {
		return nil
	}
	if err != nil {
		return err
	}
	return syncTournament(tx, id.Int64)
}

func validBestOf(n int) bool { return n == 1 || n == 3 || n == 5 || n == 7 }

func (a *App) addTournament(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name        string    `json:"name"`
		GameID      int64     `json:"gameId"`
		Teams       [][]int64 `json:"teams"`
		Groups      int       `json:"groups"`
		Advance     int       `json:"advance"`
		BestOfGroup int       `json:"bestOfGroup"`
		BestOf      int       `json:"bestOf"`
		Third       bool      `json:"third"`
		StartsAt    string    `json:"startsAt"`
		Minutes     int       `json:"minutes"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	name, err := cleanText(in.Name, 40, true)
	if err != nil {
		return err
	}
	if _, err := time.Parse(timeLayout, in.StartsAt); err != nil {
		return bad("bad_dates")
	}
	n := len(in.Teams)
	if n < 2 || n > maxTourTeams {
		return bad("tour_teams")
	}
	if !validBestOf(in.BestOf) || !validBestOf(in.BestOfGroup) || in.Minutes < 5 || in.Minutes > 600 || in.Groups < 0 || in.Groups > maxGroups {
		return bad("bad_request")
	}
	if in.Groups == 0 {
		in.Advance = 0
	} else if smallest := n / in.Groups; smallest < 2 || (n+in.Groups-1)/in.Groups > maxGroupSize ||
		in.Advance < 1 || in.Advance > min(smallest, maxAdvance) || in.Groups*in.Advance < 2 {
		return bad("tour_groups")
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
		var total int
		if err := tx.QueryRow("SELECT COUNT(*) FROM tournaments WHERE edition_id = ?", e.ID).Scan(&total); err != nil {
			return err
		}
		if total >= maxTournaments {
			return fail(http.StatusConflict, "too_many_items")
		}
		res, err := tx.Exec(`INSERT INTO tournaments (edition_id, game_id, name, group_count, advance, best_of_group, best_of, third, starts_at, minutes)
			VALUES (?,?,?,?,?,?,?,?,?,?)`, e.ID, in.GameID, name, in.Groups, in.Advance, in.BestOfGroup, in.BestOf, in.Third, in.StartsAt, in.Minutes)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		seen := map[int64]bool{}
		for _, players := range in.Teams {
			if len(players) == 0 || (mode == "solo" && len(players) != 1) {
				return bad("bad_sides")
			}
			res, err := tx.Exec("INSERT INTO tournament_teams (tournament_id) VALUES (?)", id)
			if err != nil {
				return err
			}
			team, err := res.LastInsertId()
			if err != nil {
				return err
			}
			for _, pid := range players {
				if seen[pid] {
					return bad("bad_sides")
				}
				seen[pid] = true
				res, err := tx.Exec("INSERT INTO tournament_players (team_id, player_id) SELECT ?, p.id FROM players p JOIN edition_players ep ON ep.player_id = p.id WHERE p.id = ? AND p.deleted = 0 AND ep.edition_id = ?", team, pid, e.ID)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n != 1 {
					return bad("bad_sides")
				}
			}
		}
		if err := drawTeams(tx, id); err != nil {
			return err
		}
		if err := tx.QueryRow("SELECT COUNT(*) FROM matches WHERE edition_id = ?", e.ID).Scan(&total); err != nil {
			return err
		}
		if total > maxMatches {
			return fail(http.StatusConflict, "too_many_items")
		}
		return nil
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// changeTournament runs an organiser's change on a tournament of the active edition.
func (a *App) changeTournament(w http.ResponseWriter, r *http.Request, change func(tx *sql.Tx, t *tournament, p tourPlan) error) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		ts, err := loadTournaments(tx, "t.edition_id IN (SELECT id FROM editions WHERE active = 1) AND t.id = ?", id)
		if err != nil {
			return err
		}
		if len(ts) != 1 {
			return errNotFound
		}
		ms, err := loadTourMatches(tx, id)
		if err != nil {
			return err
		}
		return change(tx, &ts[0], ts[0].plan(ms, time.Now()))
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) deleteTournament(w http.ResponseWriter, r *http.Request) error {
	return a.changeTournament(w, r, func(tx *sql.Tx, t *tournament, _ tourPlan) error {
		_, err := tx.Exec("DELETE FROM tournaments WHERE id = ?", t.ID)
		return err
	})
}

// redraw makes a new draw, as long as nobody has started playing.
func (a *App) redraw(w http.ResponseWriter, r *http.Request) error {
	return a.changeTournament(w, r, func(tx *sql.Tx, t *tournament, p tourPlan) error {
		if p.Started || slices.ContainsFunc(t.Teams, func(x tourTeam) bool { return x.Out != outNo }) {
			return errChanged
		}
		return drawTeams(tx, t.ID)
	})
}

// withdrawTeam takes a team out: its open and coming matches go to the opponents.
func (a *App) withdrawTeam(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("team"), 10, 64)
	if err != nil {
		return errNotFound
	}
	return a.changeTournament(w, r, func(tx *sql.Tx, t *tournament, p tourPlan) error {
		team := t.team(id)
		if team == nil {
			return errNotFound
		}
		if team.Out != outNo || p.Finished {
			return errChanged
		}
		return takeOut(tx, t, p, team)
	})
}

func takeOut(tx *sql.Tx, t *tournament, p tourPlan, team *tourTeam) error {
	out := outLater
	if team.Group > 0 && !p.Groups[team.Group-1].Done {
		out = outInGroup
	}
	if _, err := tx.Exec("UPDATE tournament_teams SET out = ? WHERE id = ?", out, team.ID); err != nil {
		return err
	}
	return syncTournament(tx, t.ID)
}

// leaveTournaments is for a player whose account is deleted. The rest of the
// team plays on; a team without anyone else is taken out.
func leaveTournaments(tx *sql.Tx, playerID int64) error {
	ts, err := loadTournaments(tx, `t.id IN (SELECT tt.tournament_id FROM tournament_teams tt
		JOIN tournament_players tp ON tp.team_id = tt.id WHERE tp.player_id = ?)`, playerID)
	if err != nil {
		return err
	}
	for i := range ts {
		t := &ts[i]
		for j := range t.Teams {
			team := &t.Teams[j]
			if !slices.ContainsFunc(team.Players, func(p player) bool { return p.ID == playerID }) {
				continue
			}
			if len(team.Players) > 1 {
				if _, err := tx.Exec("DELETE FROM tournament_players WHERE team_id = ? AND player_id = ?", team.ID, playerID); err != nil {
					return err
				}
				if _, err := tx.Exec(`DELETE FROM match_players WHERE player_id = ?
					AND match_id IN (SELECT id FROM matches WHERE tournament_id = ? AND status <> 'done')`, playerID, t.ID); err != nil {
					return err
				}
				continue
			}
			if team.Out != outNo {
				continue
			}
			ms, err := loadTourMatches(tx, t.ID)
			if err != nil {
				return err
			}
			if err := takeOut(tx, t, t.plan(ms, time.Now()), team); err != nil {
				return err
			}
		}
	}
	return nil
}
