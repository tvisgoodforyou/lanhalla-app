package server

import (
	"database/sql"
	"net/http"
	"strings"
)

// Game servers are the places where the matches are played. The organiser fills
// in where a game is played, for the whole LAN party or for one tournament.
// Lanhalla only shows that text: it never connects to a server.

const maxGameServers = 40

// serverTables is part of the migrations: never change it once released.
//
// The password is one that players share, like that of the Wi-Fi, so it is with
// the rest of the data and also in a backup. A server of a tournament goes with
// the tournament: its password should not become visible to everyone.
const serverTables = `
CREATE TABLE game_servers (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  game_id INTEGER NOT NULL REFERENCES games(id) ON DELETE CASCADE,
  tournament_id INTEGER REFERENCES tournaments(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  address TEXT NOT NULL,
  password TEXT NOT NULL,
  note TEXT NOT NULL
);
CREATE INDEX game_servers_game ON game_servers(game_id);
CREATE INDEX game_servers_tournament ON game_servers(tournament_id);
`

type gameServer struct {
	ID           int64  `json:"id"`
	GameID       int64  `json:"gameId"`
	Game         string `json:"game"`
	TournamentID int64  `json:"tournamentId"` // 0 means for every match of the game
	Tournament   string `json:"tournament"`
	Name         string `json:"name"`
	Address      string `json:"address"`
	Password     string `json:"password"`
	Note         string `json:"note"`
}

func (a *App) gameServerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/servers", a.admin(a.addGameServer))
	mux.HandleFunc("PUT /api/admin/servers/{id}", a.admin(a.saveGameServer))
	mux.HandleFunc("DELETE /api/admin/servers/{id}", a.admin(a.deleteGameServer))
}

// gameServers lists the servers with their passwords, so only for the organiser
// (player 0) or for one player. They are not in party(), because the big screen
// and OBS get that too. A player sees the servers of games when taking part in
// the edition, and those of a tournament when playing in it.
func (s *Store) gameServers(o org, edition, player int64) ([]gameServer, error) {
	if o.off("servers") {
		return []gameServer{}, nil
	}
	q := `SELECT s.id, s.game_id, g.name, COALESCE(t.id, 0), COALESCE(t.name, ''), s.name, s.address, s.password, s.note
		FROM game_servers s JOIN games g ON g.id = s.game_id LEFT JOIN tournaments t ON t.id = s.tournament_id WHERE s.edition_id = ?1`
	args := []any{edition}
	if o.off("tournaments") {
		q += " AND s.tournament_id IS NULL"
	}
	if player != 0 {
		q += ` AND EXISTS (SELECT 1 FROM edition_players WHERE edition_id = ?1 AND player_id = ?2)
			AND (s.tournament_id IS NULL OR EXISTS (SELECT 1 FROM tournament_players tp JOIN tournament_teams tt ON tt.id = tp.team_id
				WHERE tt.tournament_id = s.tournament_id AND tt.out = 0 AND tp.player_id = ?2))`
		args = append(args, player)
	}
	return query(s, func(r *sql.Rows, x *gameServer) error {
		return r.Scan(&x.ID, &x.GameID, &x.Game, &x.TournamentID, &x.Tournament, &x.Name, &x.Address, &x.Password, &x.Note)
	}, q+" ORDER BY g.id, s.tournament_id, s.id", args...)
}

// readGameServer reads and checks a server that was typed.
func readGameServer(w http.ResponseWriter, r *http.Request) (x gameServer, err error) {
	if err = readJSON(w, r, &x); err != nil {
		return
	}
	if x.Name, err = cleanText(x.Name, 40, true); err != nil {
		return
	}
	if x.Address, err = cleanText(x.Address, 120, true); err != nil {
		return
	}
	if x.Note, err = cleanText(x.Note, 200, false); err != nil {
		return
	}
	// Spaces inside a password count, so it is only checked and not tidied up.
	x.Password = strings.TrimSpace(x.Password)
	flat := strings.ReplaceAll(x.Password, " ", "_")
	if clean, err := cleanText(flat, 64, false); err != nil {
		return x, err
	} else if clean != flat {
		return x, bad("bad_text")
	}
	return x, nil
}

// place checks what the server is for. The game of a tournament is always that
// of the tournament itself.
func (x *gameServer) place(tx *sql.Tx, edition int64) (tournament any, err error) {
	if x.TournamentID != 0 {
		tournament = x.TournamentID
		err = tx.QueryRow("SELECT game_id FROM tournaments WHERE id = ? AND edition_id = ?", x.TournamentID, edition).Scan(&x.GameID)
	} else {
		err = tx.QueryRow("SELECT id FROM games WHERE id = ? AND edition_id = ?", x.GameID, edition).Scan(&x.GameID)
	}
	if err == sql.ErrNoRows {
		err = errNotFound
	}
	return
}

func (a *App) addGameServer(w http.ResponseWriter, r *http.Request) error {
	x, err := readGameServer(w, r)
	if err != nil {
		return err
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		tournament, err := x.place(tx, e.ID)
		if err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO game_servers (edition_id, game_id, tournament_id, name, address, password, note)
			SELECT ?1, ?2, ?3, ?4, ?5, ?6, ?7 WHERE (SELECT COUNT(*) FROM game_servers WHERE edition_id = ?1) < ?8`,
			e.ID, x.GameID, tournament, x.Name, x.Address, x.Password, x.Note, maxGameServers)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fail(http.StatusConflict, "too_many_items")
		}
		return nil
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) saveGameServer(w http.ResponseWriter, r *http.Request) error {
	x, err := readGameServer(w, r)
	if err != nil {
		return err
	}
	return a.changeGameServer(w, r, func(tx *sql.Tx, id, edition int64) (sql.Result, error) {
		tournament, err := x.place(tx, edition)
		if err != nil {
			return nil, err
		}
		return tx.Exec("UPDATE game_servers SET game_id = ?, tournament_id = ?, name = ?, address = ?, password = ?, note = ? WHERE id = ? AND edition_id = ?",
			x.GameID, tournament, x.Name, x.Address, x.Password, x.Note, id, edition)
	})
}

func (a *App) deleteGameServer(w http.ResponseWriter, r *http.Request) error {
	return a.changeGameServer(w, r, func(tx *sql.Tx, id, edition int64) (sql.Result, error) {
		return tx.Exec("DELETE FROM game_servers WHERE id = ? AND edition_id = ?", id, edition)
	})
}

// changeGameServer runs a change on one server of the active edition.
func (a *App) changeGameServer(w http.ResponseWriter, r *http.Request, change func(tx *sql.Tx, id, edition int64) (sql.Result, error)) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		res, err := change(tx, id, e.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// copyGameServers takes the servers of the games along to the next edition,
// after the games themselves. Tournaments do not come along.
func copyGameServers(tx *sql.Tx, from, to int64) error {
	_, err := tx.Exec(`INSERT INTO game_servers (edition_id, game_id, name, address, password, note)
		SELECT ?1, new.id, s.name, s.address, s.password, s.note FROM game_servers s
		JOIN games old ON old.id = s.game_id JOIN games new ON new.edition_id = ?1 AND new.name = old.name
		WHERE s.edition_id = ?2 AND s.tournament_id IS NULL ORDER BY s.id`, to, from)
	return err
}
