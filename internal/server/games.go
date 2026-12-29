package server

import (
	"database/sql"
	"net/http"
	"strings"
)

// gameHidden is part of the migrations: never change it once released.
const gameHidden = `ALTER TABLE games ADD COLUMN hidden INTEGER NOT NULL DEFAULT 0;`

// readGame reads and checks a game that was typed. Names are unique within the
// LAN party.
func readGame(w http.ResponseWriter, r *http.Request) (game, error) {
	var g game
	if err := readJSON(w, r, &g); err != nil {
		return g, err
	}
	name, err := cleanText(g.Name, 32, true)
	if err != nil {
		return g, err
	}
	if g.Mode != "solo" && g.Mode != "team" {
		return g, bad("bad_request")
	}
	g.Name = name
	return g, nil
}

func gameNameFree(tx *sql.Tx, edition, id int64, name string) error {
	rows, err := tx.Query("SELECT name FROM games WHERE edition_id = ? AND id <> ?", edition, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var other string
		if err := rows.Scan(&other); err != nil {
			return err
		}
		if strings.ToLower(other) == strings.ToLower(name) {
			return bad("name_taken")
		}
	}
	return rows.Err()
}

func (a *App) addGame(w http.ResponseWriter, r *http.Request) error {
	g, err := readGame(w, r)
	if err != nil {
		return err
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow("SELECT COUNT(*) FROM games WHERE edition_id = ?", e.ID).Scan(&n); err != nil {
			return err
		}
		if n >= maxGames {
			return fail(http.StatusConflict, "too_many_items")
		}
		if err := gameNameFree(tx, e.ID, 0, g.Name); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO games (edition_id, name, mode) VALUES (?,?,?)", e.ID, g.Name, g.Mode)
		return err
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// changeGame runs f on one game, with how many matches and tournaments it has.
func (a *App) changeGame(w http.ResponseWriter, r *http.Request, f func(tx *sql.Tx, old game, edition int64, matches, tournaments int) error) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		old := game{ID: id}
		var matches, tournaments int
		err := tx.QueryRow(`SELECT name, mode, hidden, (SELECT COUNT(*) FROM matches WHERE game_id = games.id),
			(SELECT COUNT(*) FROM tournaments WHERE game_id = games.id) FROM games WHERE id = ? AND edition_id = ?`, id, e.ID).
			Scan(&old.Name, &old.Mode, &old.Hidden, &matches, &tournaments)
		if err == sql.ErrNoRows {
			return errNotFound
		}
		if err != nil {
			return err
		}
		return f(tx, old, e.ID, matches, tournaments)
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// saveGame changes the name, and hides a game or shows it again. A hidden game
// keeps its results, but cannot be picked for something new.
func (a *App) saveGame(w http.ResponseWriter, r *http.Request) error {
	g, err := readGame(w, r)
	if err != nil {
		return err
	}
	return a.changeGame(w, r, func(tx *sql.Tx, old game, edition int64, matches, tournaments int) error {
		if g.Mode != old.Mode && matches+tournaments > 0 {
			return fail(http.StatusConflict, "game_used")
		}
		if err := gameNameFree(tx, edition, old.ID, g.Name); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE games SET name = ?, mode = ?, hidden = ? WHERE id = ?", g.Name, g.Mode, g.Hidden, old.ID)
		return err
	})
}

// deleteGame erases a game with all its matches, tournaments and time trials. The page sends
// the numbers that the organiser said yes to, so that nothing else goes along.
// Only the main organiser can erase results.
func (a *App) deleteGame(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Matches     int `json:"matches"`
		Tournaments int `json:"tournaments"`
		Trials      int `json:"trials"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	owner, err := a.isOwner(r)
	if err != nil {
		return err
	}
	return a.changeGame(w, r, func(tx *sql.Tx, old game, _ int64, matches, tournaments int) error {
		var trials int
		if err := tx.QueryRow("SELECT COUNT(*) FROM trials WHERE game_id = ?", old.ID).Scan(&trials); err != nil {
			return err
		}
		if matches+tournaments+trials > 0 && !owner {
			return fail(http.StatusForbidden, "only_owner")
		}
		if in.Matches != matches || in.Tournaments != tournaments || in.Trials != trials {
			return errChanged
		}
		if err := dropVotesOnGame(tx, old.ID); err != nil {
			return err
		}
		for _, q := range []string{"DELETE FROM tournaments WHERE game_id = ?", "DELETE FROM matches WHERE game_id = ?", "DELETE FROM games WHERE id = ?"} {
			if _, err := tx.Exec(q, old.ID); err != nil {
				return err
			}
		}
		return nil
	})
}
