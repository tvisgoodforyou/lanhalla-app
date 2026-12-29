package server

import (
	"database/sql"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"time"
)

// A vote on the next game: the organiser picks games from the list, every player
// chooses one, and the big screen shows the result. When games tie, the
// organiser lets chance decide or starts a new round between those games.
//
// While people vote, nobody sees which game is ahead, only how many voted. Who
// chose what is erased as soon as the voting stops.

const (
	keptVotes = 20               // the older ones go
	voteFresh = 60 * time.Minute // how long the first page of a player shows the result
)

// nextGameTables is part of the migrations: never change it once released.
//
// state is 'open' while people vote, 'tie' when more than one game won, and then
// 'closed'. There is only one vote at a time that is not closed.
const nextGameTables = `
CREATE TABLE game_votes (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  state TEXT NOT NULL CHECK (state IN ('open','tie','closed')),
  round INTEGER NOT NULL DEFAULT 1,
  lot INTEGER NOT NULL DEFAULT 0, -- chance decided a tie
  changed TEXT NOT NULL           -- when the state last changed
);
CREATE UNIQUE INDEX game_votes_busy ON game_votes(edition_id) WHERE state <> 'closed';
CREATE TABLE game_vote_options (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  vote_id INTEGER NOT NULL REFERENCES game_votes(id) ON DELETE CASCADE,
  game_id INTEGER NOT NULL REFERENCES games(id) ON DELETE CASCADE,
  votes INTEGER NOT NULL DEFAULT 0, -- filled in when the voting stops
  won INTEGER NOT NULL DEFAULT 0,
  UNIQUE (vote_id, game_id)
);
CREATE INDEX game_vote_options_game ON game_vote_options(game_id);
CREATE TABLE game_vote_ballots (
  vote_id INTEGER NOT NULL REFERENCES game_votes(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id),
  option_id INTEGER NOT NULL REFERENCES game_vote_options(id) ON DELETE CASCADE,
  PRIMARY KEY (vote_id, player_id)
);
CREATE INDEX game_vote_ballots_option ON game_vote_ballots(option_id);
`

func init() {
	editionClosers = append(editionClosers, dropOpenGameVote)
}

type gameVoteOption struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Votes int    `json:"votes"` // 0 as long as the vote is open
	Won   bool   `json:"won"`   // more than one in a tie
}

type gameVote struct {
	ID      int64            `json:"id"`
	State   string           `json:"state"`
	Round   int              `json:"round"`
	Lot     bool             `json:"lot"`
	Changed string           `json:"changed"`
	Voters  int              `json:"voters"` // only while the vote is open
	Mine    int64            `json:"mine"`   // the option that the viewer chose
	Options []gameVoteOption `json:"options"`
}

func (a *App) nextGameRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/nextgame", a.asPlayer(a.listGameVotes))
	mux.HandleFunc("PUT /api/nextgame/{id}/vote", a.player(a.voteGame))
	mux.HandleFunc("GET /api/admin/nextgame", a.asAdmin(a.listGameVotes))
	mux.HandleFunc("POST /api/admin/nextgame", a.admin(a.startGameVote))
	mux.HandleFunc("POST /api/admin/nextgame/{id}/stop", a.admin(a.stopGameVote))
	mux.HandleFunc("POST /api/admin/nextgame/{id}/settle", a.admin(a.settleGameVote))
	mux.HandleFunc("DELETE /api/admin/nextgame/{id}", a.admin(a.deleteGameVote))
}

// gameVotes lists the last votes of an edition, the newest first.
func (s *Store) gameVotes(edition, viewer int64, limit int) ([]gameVote, error) {
	list, err := query(s, func(r *sql.Rows, v *gameVote) error {
		v.Options = []gameVoteOption{}
		return r.Scan(&v.ID, &v.State, &v.Round, &v.Lot, &v.Changed, &v.Voters, &v.Mine)
	}, `SELECT v.id, v.state, v.round, v.lot, v.changed,
		(SELECT COUNT(*) FROM game_vote_ballots b JOIN edition_players ep ON ep.player_id = b.player_id AND ep.edition_id = v.edition_id WHERE b.vote_id = v.id),
		COALESCE((SELECT option_id FROM game_vote_ballots WHERE vote_id = v.id AND player_id = ?), 0)
		FROM game_votes v WHERE v.edition_id = ? ORDER BY v.id DESC LIMIT ?`, viewer, edition, limit)
	if err != nil {
		return nil, err
	}
	type row struct {
		vote int64
		gameVoteOption
	}
	rows, err := query(s, func(r *sql.Rows, x *row) error { return r.Scan(&x.vote, &x.ID, &x.Name, &x.Votes, &x.Won) },
		`SELECT o.vote_id, o.id, g.name, o.votes, o.won FROM game_vote_options o
		JOIN game_votes v ON v.id = o.vote_id JOIN games g ON g.id = o.game_id
		WHERE v.edition_id = ? ORDER BY o.votes DESC, o.id`, edition)
	if err != nil {
		return nil, err
	}
	for _, x := range rows {
		if i := slices.IndexFunc(list, func(v gameVote) bool { return v.ID == x.vote }); i >= 0 {
			list[i].Options = append(list[i].Options, x.gameVoteOption)
		}
	}
	return list, nil
}

// lastGameVote is for the first page of a player and for the big screen: the
// newest vote, or nil when there is none.
func (s *Store) lastGameVote(edition, viewer int64) (*gameVote, error) {
	list, err := s.gameVotes(edition, viewer, 1)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// gameVoteNews leaves out a result that is no longer news.
func (s *Store) gameVoteNews(edition, viewer int64) (*gameVote, error) {
	v, err := s.lastGameVote(edition, viewer)
	if err != nil || v == nil || (v.State == "closed" && v.Changed < stamp(time.Now().Add(-voteFresh))) {
		return nil, err
	}
	return v, nil
}

func (a *App) listGameVotes(w http.ResponseWriter, _ *http.Request, who int64) error {
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	votes, err := a.store.gameVotes(e.ID, who, keptVotes)
	if err != nil {
		return err
	}
	games, err := a.store.games(e.ID)
	if err != nil {
		return err
	}
	people, err := a.store.participants(e.ID)
	if err != nil {
		return err
	}
	games = slices.DeleteFunc(games, func(g game) bool { return g.Hidden })
	return writeJSON(w, http.StatusOK, map[string]any{"votes": votes, "games": games, "people": len(people)})
}

func (a *App) startGameVote(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Games []int64 `json:"games"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	slices.Sort(in.Games)
	in.Games = slices.Compact(in.Games)
	if len(in.Games) < 2 {
		return bad("nextgame_few")
	}
	if len(in.Games) > maxGames {
		return bad("too_long")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var busy bool
		if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM game_votes WHERE edition_id = ? AND state <> 'closed')", e.ID).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return errChanged // another admin was first
		}
		res, err := tx.Exec("INSERT INTO game_votes (edition_id, state, changed) VALUES (?, 'open', ?)", e.ID, now())
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		for _, g := range in.Games {
			res, err := tx.Exec("INSERT INTO game_vote_options (vote_id, game_id) SELECT ?, id FROM games WHERE id = ? AND edition_id = ? AND hidden = 0", id, g, e.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return errChanged // the game was just hidden or deleted
			}
		}
		_, err = tx.Exec(`DELETE FROM game_votes WHERE edition_id = ?1 AND id NOT IN
			(SELECT id FROM game_votes WHERE edition_id = ?1 ORDER BY id DESC LIMIT ?2)`, e.ID, keptVotes)
		return err
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// changeGameVote runs f on a vote of the active edition that is in this state.
func (a *App) changeGameVote(w http.ResponseWriter, r *http.Request, state string, f func(tx *sql.Tx, id int64) error) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		if err := gameVoteIs(tx, id, state, errChanged); err != nil {
			return err
		}
		return f(tx, id)
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

func gameVoteIs(tx *sql.Tx, id int64, state string, otherwise error) error {
	var is string
	err := tx.QueryRow("SELECT v.state FROM game_votes v JOIN editions e ON e.id = v.edition_id WHERE v.id = ? AND e.active = 1", id).Scan(&is)
	if err == sql.ErrNoRows {
		return errNotFound
	}
	if err == nil && is != state {
		return otherwise
	}
	return err
}

// stopGameVote counts the votes and erases who chose what. Without any votes
// there is no winner.
func (a *App) stopGameVote(w http.ResponseWriter, r *http.Request) error {
	return a.changeGameVote(w, r, "open", func(tx *sql.Tx, id int64) error {
		for _, q := range []string{
			`UPDATE game_vote_options SET votes = (SELECT COUNT(*) FROM game_vote_ballots b
				JOIN game_votes v ON v.id = b.vote_id
				JOIN edition_players ep ON ep.player_id = b.player_id AND ep.edition_id = v.edition_id
				WHERE b.option_id = game_vote_options.id) WHERE vote_id = ?1`,
			"UPDATE game_vote_options SET won = votes > 0 AND votes = (SELECT MAX(votes) FROM game_vote_options WHERE vote_id = ?1) WHERE vote_id = ?1",
			"DELETE FROM game_vote_ballots WHERE vote_id = ?1",
		} {
			if _, err := tx.Exec(q, id); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`UPDATE game_votes SET changed = ?2, state = CASE WHEN
			(SELECT SUM(won) FROM game_vote_options WHERE vote_id = ?1) > 1 THEN 'tie' ELSE 'closed' END WHERE id = ?1`, id, now())
		return err
	})
}

// settleGameVote ends a tie: by chance, or with a new round between the games
// that tied. The server draws; the big screen only shows what came out.
func (a *App) settleGameVote(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		How string `json:"how"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.How != "chance" && in.How != "again" {
		return bad("bad_request")
	}
	return a.changeGameVote(w, r, "tie", func(tx *sql.Tx, id int64) error {
		if in.How == "again" {
			for _, q := range []string{
				"DELETE FROM game_vote_options WHERE vote_id = ? AND won = 0",
				"UPDATE game_vote_options SET votes = 0, won = 0 WHERE vote_id = ?",
			} {
				if _, err := tx.Exec(q, id); err != nil {
					return err
				}
			}
			_, err := tx.Exec("UPDATE game_votes SET state = 'open', round = round + 1, changed = ? WHERE id = ?", now(), id)
			return err
		}
		tied, err := list(tx, func(r *sql.Rows, x *int64) error { return r.Scan(x) }, "SELECT id FROM game_vote_options WHERE vote_id = ? AND won = 1 ORDER BY id", id)
		if err != nil {
			return err
		}
		if len(tied) == 0 {
			return errChanged
		}
		if _, err := tx.Exec("UPDATE game_vote_options SET won = (id = ?) WHERE vote_id = ?", tied[rand.IntN(len(tied))], id); err != nil {
			return err
		}
		_, err = tx.Exec("UPDATE game_votes SET state = 'closed', lot = 1, changed = ? WHERE id = ?", now(), id)
		return err
	})
}

func (a *App) deleteGameVote(w http.ResponseWriter, r *http.Request) error {
	return a.oneStream(w, r, "DELETE FROM game_votes WHERE edition_id = (SELECT id FROM editions WHERE active = 1) AND id = ?")
}

// voteGame sets the choice of a player; 0 takes it back.
func (a *App) voteGame(w http.ResponseWriter, r *http.Request, p *player) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Option int64 `json:"option"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !a.toolPosts.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		if err := gameVoteIs(tx, id, "open", fail(http.StatusConflict, "award_closed")); err != nil {
			return err
		}
		if err := needPlayer(tx, p.ID); err != nil {
			return err
		}
		if in.Option == 0 {
			_, err := tx.Exec("DELETE FROM game_vote_ballots WHERE vote_id = ? AND player_id = ?", id, p.ID)
			return err
		}
		res, err := tx.Exec(`INSERT INTO game_vote_ballots (vote_id, player_id, option_id)
			SELECT vote_id, ?, id FROM game_vote_options WHERE id = ? AND vote_id = ?
			ON CONFLICT (vote_id, player_id) DO UPDATE SET option_id = excluded.option_id`, p.ID, in.Option, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errChanged // a new round started without this game
		}
		return nil
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// dropOpenGameVote is for an edition that ends: a vote without a result has no
// use any more.
func dropOpenGameVote(tx *sql.Tx, edition int64) error {
	_, err := tx.Exec("DELETE FROM game_votes WHERE edition_id = ? AND state <> 'closed'", edition)
	return err
}

// dropVotesOnGame is for a game that is erased. A vote without one of its games
// would tell a wrong result, so it goes along.
func dropVotesOnGame(tx *sql.Tx, game int64) error {
	_, err := tx.Exec("DELETE FROM game_votes WHERE id IN (SELECT vote_id FROM game_vote_options WHERE game_id = ?)", game)
	return err
}

// deleteGameVotesOf erases the choice of a player in a vote that is open.
func deleteGameVotesOf(tx *sql.Tx, id int64) error {
	_, err := tx.Exec("DELETE FROM game_vote_ballots WHERE player_id = ?", id)
	return err
}
