package server

import (
	"database/sql"
	"log"
	"net/http"
	"strings"
)

// deleteParty erases the whole LAN party for good. The organiser types its name
// to confirm, so that one wrong click can never do this.
func (a *App) deleteParty(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	name, err := cleanText(in.Name, 40, false)
	if err != nil {
		return err
	}
	a.backups.mu.Lock()
	defer a.backups.mu.Unlock()
	if err := a.store.wipe(name); err != nil {
		return err
	}
	// From here on the party is gone, so problems only leave a warning.
	a.backups.setProblem("")
	if err := a.backups.forget(); err != nil {
		log.Printf("deleting old backups: %v", err)
		a.backups.setProblem("backup_left")
	}
	return a.done(w)
}

// wipe empties every table, also ones that are added later. What stays is the
// organisation itself: its name, logo and colours, the password, the
// other admins, and the logins of the organiser and those admins.
func (s *Store) wipe(name string) error {
	err := s.tx(func(tx *sql.Tx) error {
		var current string
		err := tx.QueryRow("SELECT name FROM editions WHERE active = 1").Scan(&current)
		if err == sql.ErrNoRows {
			return fail(http.StatusConflict, "no_edition")
		}
		if err != nil {
			return err
		}
		if !strings.EqualFold(name, current) {
			return bad("wrong_name")
		}
		tables, err := tableNames(tx)
		if err != nil {
			return err
		}
		// The tables point to each other; check that only at the end.
		if _, err := tx.Exec("PRAGMA defer_foreign_keys = ON"); err != nil {
			return err
		}
		for _, table := range tables {
			q := `DELETE FROM "` + table + `"`
			switch table {
			case "admins", "admin_sessions":
				continue
			case "org":
				q = "UPDATE org SET setup_done = 0, screen_token = ''"
			case "sso_links":
				q += " WHERE admin_id IS NULL"
			case "sessions":
				q += " WHERE kind <> 'admin'"
			}
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// The party is gone. This also clears what is left of it in the files.
	for _, q := range []string{"VACUUM", "PRAGMA wal_checkpoint(TRUNCATE)"} {
		if _, err := s.db.Exec(q); err != nil {
			log.Printf("cleaning up after deleting a LAN party: %v", err)
		}
	}
	return s.clearFiles(nil)
}

func tableNames(tx *sql.Tx) ([]string, error) {
	rows, err := tx.Query("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}
