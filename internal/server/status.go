package server

import (
	"database/sql"
	"net/http"
	"slices"
	"strconv"
	"time"
)

// statusColumns is part of the migrations: never change it once released.
//
// status is one of statusKinds, or empty. status_until is the moment it ends by
// itself, and empty when it stays until the player changes it.
const statusColumns = `
ALTER TABLE players ADD COLUMN status TEXT NOT NULL DEFAULT '';
ALTER TABLE players ADD COLUMN status_note TEXT NOT NULL DEFAULT '';
ALTER TABLE players ADD COLUMN status_until TEXT NOT NULL DEFAULT '';
`

const maxStatusNote = 40

var (
	statusKinds   = []string{"available", "gaming", "busy", "eating", "away", "sleeping"}
	statusMinutes = []int{0, 30, 60, 120, 240, 480} // 0 means no end time
)

// playerStatus is what a player chose to show. The server never guesses it from
// what someone does.
type playerStatus struct {
	Kind  string `json:"kind"`
	Note  string `json:"note"`
	Until string `json:"until"`
}

// statuses returns the status of everyone who has one now. Only players and the
// organiser may see it, so it is not part of the player that the big screen gets.
func (s *Store) statuses() (map[int64]playerStatus, error) {
	type row struct {
		id int64
		playerStatus
	}
	rows, err := query(s, func(r *sql.Rows, x *row) error { return r.Scan(&x.id, &x.Kind, &x.Note, &x.Until) },
		`SELECT id, status, status_note, status_until FROM players
		WHERE deleted = 0 AND status <> '' AND (status_until = '' OR status_until > ?)`, now())
	out := map[int64]playerStatus{}
	for _, x := range rows {
		out[x.id] = x.playerStatus
	}
	return out, err
}

// saveStatus sets the status of the player who asks, or clears it.
func (a *App) saveStatus(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Kind    string `json:"kind"` // empty means no status
		Note    string `json:"note"`
		Minutes int    `json:"minutes"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !a.profiles.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	if !slices.Contains(statusMinutes, in.Minutes) || (in.Kind != "" && !slices.Contains(statusKinds, in.Kind)) {
		return bad("bad_request")
	}
	note, err := cleanText(in.Note, maxStatusNote, false)
	if err != nil {
		return err
	}
	until := ""
	if in.Kind == "" {
		note = ""
	} else if in.Minutes > 0 {
		until = stamp(time.Now().Add(time.Duration(in.Minutes) * time.Minute))
	}
	if _, err := a.store.db.Exec("UPDATE players SET status = ?, status_note = ?, status_until = ? WHERE id = ? AND deleted = 0",
		in.Kind, note, until, p.ID); err != nil {
		return err
	}
	a.watchStatus(until)
	return a.done(w)
}

// watchStatus refreshes all pages at the moment a status ends by itself.
func (a *App) watchStatus(until string) {
	if t, err := time.Parse(time.RFC3339, until); err == nil {
		time.AfterFunc(time.Until(t)+50*time.Millisecond, a.hub.changed)
	}
}

// watchAllStatuses does that for what was set before a restart.
func (a *App) watchAllStatuses() error {
	all, err := a.store.statuses()
	for _, s := range all {
		a.watchStatus(s.Until)
	}
	return err
}
