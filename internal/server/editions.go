package server

import (
	"database/sql"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"
)

// An edition is one LAN party of the organisation: one weekend, or one year.
// Exactly one edition is active; everything new goes there. The earlier ones
// can only be looked at. Players and chats belong to the organisation and go on.
//
// How a feature belongs to an edition:
//   - its main table has "edition_id INTEGER NOT NULL REFERENCES editions(id)",
//     and the tables below that point to it with ON DELETE CASCADE. Deleting an
//     edition then takes them along (eraseEdition finds them by that column);
//   - lists ask for one edition; changes only work in the active one
//     (needEdition, or "JOIN editions e ... AND e.active = 1");
//   - what must happen when the next edition starts goes in editionClosers;
//   - what players earned, for the Hall of Fame, goes in honourSources.

// editionTables is part of the migrations: never change it once released.
//
// edition_players says who takes part. Before this version, that was everyone.
const editionTables = `
CREATE TABLE edition_players (
  edition_id INTEGER NOT NULL REFERENCES editions(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id) ON DELETE CASCADE,
  PRIMARY KEY (edition_id, player_id)
);
CREATE INDEX edition_players_player ON edition_players(player_id);
INSERT INTO edition_players SELECT e.id, p.id FROM editions e, players p WHERE p.deleted = 0;
`

const maxEditions = 100

// editionClosers run when the next edition starts, before the old one closes and
// in the same transaction. The number is the old edition.
var editionClosers []func(tx *sql.Tx, edition int64) error

// honourSources tell what players earned in an edition. The Hall of Fame and the
// history of a player show all of it.
var honourSources []func(s *Store, edition int64) ([]honour, error)

// openDebtsOf counts what is still to be paid in an edition, to warn before it
// is deleted. The costs fill this in.
var openDebtsOf func(s *Store, edition int64) (int, error)

// honour is something a player earned in an edition.
type honour struct {
	Player player `json:"player"`
	Kind   string `json:"kind"`  // "award", or "badge" for a secret achievement
	Code   string `json:"code"`  // the page shows the text with this name, unless there is a title
	Title  string `json:"title"` // typed by a person
	Count  int    `json:"count"` // for badges: how many, because which ones is a secret
}

// participants are the players who take part in an edition, sorted by name.
func (s *Store) participants(edition int64) ([]player, error) {
	return query(s, scanPlayer, `SELECT p.id, p.name, p.clan, p.photo_version, p.deleted, p.created FROM players p
		JOIN edition_players ep ON ep.player_id = p.id WHERE ep.edition_id = ? AND p.deleted = 0 ORDER BY p.name_key, p.id`, edition)
}

// absent are the players of other editions, who do not take part in this one.
func (s *Store) absent(edition int64) ([]player, error) {
	return query(s, scanPlayer, `SELECT id, name, clan, photo_version, deleted, created FROM players
		WHERE deleted = 0 AND id NOT IN (SELECT player_id FROM edition_players WHERE edition_id = ?) ORDER BY name_key, id`, edition)
}

// editions lists all editions, the newest first.
func (s *Store) editions() ([]edition, error) {
	return query(s, scanEdition, editionColumns+" ORDER BY date_from DESC, id DESC")
}

// editionsForAdmin adds how many debts are open in each edition.
func (s *Store) editionsForAdmin() ([]edition, error) {
	list, err := s.editions()
	if err != nil || openDebtsOf == nil {
		return list, err
	}
	for i := range list {
		if list[i].Debts, err = openDebtsOf(s, list[i].ID); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// joinEdition lets a player take part in the active edition.
func joinEdition(tx *sql.Tx, player int64) error {
	_, err := tx.Exec(`INSERT INTO edition_players SELECT e.id, p.id FROM editions e, players p
		WHERE e.active = 1 AND p.id = ? AND p.deleted = 0 ON CONFLICT DO NOTHING`, player)
	return err
}

type editionInput struct {
	Name  string `json:"name"`
	From  string `json:"from"`
	To    string `json:"to"`
	Place string `json:"place"`
	Pin   *pin   `json:"pin"`
}

// spot gives the pin as it goes into the database: empty when nobody chose one.
func (in *editionInput) spot() (lat, lon any) {
	if in.Pin == nil {
		return nil, nil
	}
	return in.Pin.Lat, in.Pin.Lon
}

func (in *editionInput) clean() (err error) {
	if in.Name, err = cleanText(in.Name, 40, true); err != nil {
		return err
	}
	if in.Place, err = cleanText(in.Place, maxPlace, false); err != nil {
		return err
	}
	if in.Pin != nil {
		if err := in.Pin.clean(); err != nil {
			return err
		}
	}
	from, err1 := time.Parse(time.DateOnly, in.From)
	to, err2 := time.Parse(time.DateOnly, in.To)
	if err1 != nil || err2 != nil || to.Before(from) {
		return bad("bad_dates")
	}
	return nil
}

func editionNameFree(tx *sql.Tx, id int64, name string) error {
	names, err := list(tx, func(r *sql.Rows, n *string) error { return r.Scan(n) }, "SELECT name FROM editions WHERE id <> ?", id)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) }) {
		return bad("name_taken")
	}
	return nil
}

// newEdition closes the active edition and starts the next one, with the same
// games, their servers and the players who come along. Nothing of the old one changes.
func (a *App) newEdition(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		editionInput
		After   int64   `json:"after"` // the edition that was active on the page
		Players []int64 `json:"players"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := in.clean(); err != nil {
		return err
	}
	if len(in.Players) > maxPlayers {
		return bad("too_long")
	}
	lat, lon := in.spot()
	err := a.store.tx(func(tx *sql.Tx) error {
		if err := editionNameFree(tx, 0, in.Name); err != nil {
			return err
		}
		var total int
		if err := tx.QueryRow("SELECT COUNT(*) FROM editions").Scan(&total); err != nil {
			return err
		}
		if total >= maxEditions {
			return fail(http.StatusConflict, "too_many_items")
		}
		// So that a second click cannot start one more.
		var still bool
		if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM editions WHERE active = 1 AND id = ?)", in.After).Scan(&still); err != nil {
			return err
		}
		if !still {
			return errChanged
		}
		for _, closing := range editionClosers {
			if err := closing(tx, in.After); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("UPDATE editions SET active = 0 WHERE id = ?", in.After); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE matches SET on_stream = 0"); err != nil {
			return err
		}
		res, err := tx.Exec("INSERT INTO editions (name, date_from, date_to, place, lat, lon) VALUES (?,?,?,?,?,?)", in.Name, in.From, in.To, in.Place, lat, lon)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO games (edition_id, name, mode) SELECT ?, name, mode FROM games WHERE edition_id = ? AND hidden = 0 ORDER BY id", id, in.After); err != nil {
			return err
		}
		if err := copyGameServers(tx, in.After, id); err != nil {
			return err
		}
		for _, p := range in.Players {
			if err := joinEdition(tx, p); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// deleteEdition erases one edition for good: its matches, photos and all else.
// The players stay. The last one can only go with the whole party (deleteParty).
// When it was the active edition, the one before it becomes active again.
func (a *App) deleteEdition(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	name, err := cleanText(in.Name, 40, false)
	if err != nil {
		return err
	}
	var files []string
	err = a.store.tx(func(tx *sql.Tx) error {
		var current string
		var total int
		err := tx.QueryRow("SELECT name, (SELECT COUNT(*) FROM editions) FROM editions WHERE id = ?", id).Scan(&current, &total)
		if err == sql.ErrNoRows {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if !strings.EqualFold(name, current) {
			return bad("wrong_name")
		}
		if total < 2 {
			return errChanged
		}
		files, err = eraseEdition(tx, id)
		return err
	})
	if err != nil {
		return err
	}
	a.store.removeAlbumFiles(files)
	for _, q := range []string{"VACUUM", "PRAGMA wal_checkpoint(TRUNCATE)"} {
		if _, err := a.store.db.Exec(q); err != nil {
			log.Printf("cleaning up after deleting an edition: %v", err)
		}
	}
	return a.done(w)
}

// eraseEdition empties every table that has an edition_id, also ones that are
// added later, and returns the album files that can go.
func eraseEdition(tx *sql.Tx, id int64) ([]string, error) {
	// The tables point to each other; check that only at the end.
	if _, err := tx.Exec("PRAGMA defer_foreign_keys = ON"); err != nil {
		return nil, err
	}
	files, err := deleteAlbumItems(tx, "edition_id = ?", id)
	if err != nil {
		return nil, err
	}
	tables, err := tableNames(tx)
	if err != nil {
		return nil, err
	}
	for _, table := range tables {
		var has bool
		if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM pragma_table_info(?) WHERE name = 'edition_id')", table).Scan(&has); err != nil {
			return nil, err
		}
		if has {
			if _, err := tx.Exec(`DELETE FROM "`+table+`" WHERE edition_id = ?`, id); err != nil {
				return nil, err
			}
		}
	}
	if _, err := tx.Exec("DELETE FROM editions WHERE id = ?", id); err != nil {
		return nil, err
	}
	_, err = tx.Exec(`UPDATE editions SET active = 1 WHERE NOT EXISTS (SELECT 1 FROM editions WHERE active = 1)
		AND id = (SELECT id FROM editions ORDER BY date_from DESC, id DESC LIMIT 1)`)
	return files, err
}

// takePart lets a player join the active edition, or leave it again. Someone
// who already has a match there cannot leave.
func (a *App) takePart(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		On bool `json:"on"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		if in.On {
			// Someone who also signed up does not have to wait for an answer any more.
			if _, err := tx.Exec("UPDATE signups SET status = 'approved' WHERE edition_id = ? AND player_id = ?", e.ID, id); err != nil {
				return err
			}
			return joinEdition(tx, id)
		}
		var busy bool
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM match_players mp JOIN matches m ON m.id = mp.match_id WHERE m.edition_id = ?1 AND mp.player_id = ?2)
			OR EXISTS (SELECT 1 FROM tournament_players tp JOIN tournament_teams tt ON tt.id = tp.team_id JOIN tournaments t ON t.id = tt.tournament_id
				WHERE t.edition_id = ?1 AND tp.player_id = ?2)`, e.ID, id).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return fail(http.StatusConflict, "player_busy")
		}
		if err := leaveTrials(tx, e.ID, id); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM signups WHERE edition_id = ? AND player_id = ?", e.ID, id); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM edition_players WHERE edition_id = ? AND player_id = ?", e.ID, id)
		return err
	})
	if err != nil {
		return err
	}
	return a.done(w)
}
