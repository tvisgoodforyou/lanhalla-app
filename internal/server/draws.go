package server

import (
	"database/sql"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	keptDraws  = 30 // older spins and teams disappear by themselves
	maxLots    = 20
	maxOptions = 50
	maxTeams   = 20
	drawFresh  = 12 * time.Hour // how long the first page of a player shows a draw
	newsDraws  = 3              // and how many at once
)

// drawQuiet keeps a draw off the first page of the players until the wheel on
// the big screen stopped turning.
var drawQuiet = 8 * time.Second

const drawTables = `
CREATE TABLE draws (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  kind TEXT NOT NULL CHECK (kind IN ('pick','teams','lots')),
  title TEXT NOT NULL,
  player_id INTEGER REFERENCES players(id), -- who did the draw; empty for the organiser
  created TEXT NOT NULL
);
CREATE TABLE draw_entries (
  draw_id INTEGER NOT NULL REFERENCES draws(id) ON DELETE CASCADE,
  pos INTEGER NOT NULL,
  player_id INTEGER REFERENCES players(id), -- empty for a typed option
  text TEXT NOT NULL DEFAULT '',
  grp INTEGER NOT NULL DEFAULT 0,           -- pick: 1 is the winner; teams: the number of the team
  gets_id INTEGER REFERENCES players(id),   -- lots: whose name this player drew
  PRIMARY KEY (draw_id, pos)
);
`

type drawEntry struct {
	Name    string `json:"name"`
	Deleted bool   `json:"deleted,omitempty"`
	Group   int    `json:"group"`
}

type drawing struct {
	ID      int64       `json:"id"`
	Kind    string      `json:"kind"`
	Title   string      `json:"title"`
	By      *player     `json:"by"` // nil for the organiser
	Created string      `json:"created"`
	Entries []drawEntry `json:"entries"`
	You     *player     `json:"you,omitempty"` // the name that the viewer drew
}

// actor lets one handler serve both players and the organiser, who is 0.
type actor func(w http.ResponseWriter, r *http.Request, who int64) error

func (a *App) asPlayer(h actor) http.HandlerFunc {
	return a.player(func(w http.ResponseWriter, r *http.Request, p *player) error { return h(w, r, p.ID) })
}

func (a *App) asAdmin(h actor) http.HandlerFunc {
	return a.admin(func(w http.ResponseWriter, r *http.Request) error { return h(w, r, 0) })
}

// orNull stores the organiser as an empty player.
func orNull(who int64) any {
	if who == 0 {
		return nil
	}
	return who
}

func (a *App) drawRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/draws", a.asPlayer(a.listDraws))
	mux.HandleFunc("POST /api/draws", a.asPlayer(a.addDraw))
	mux.HandleFunc("GET /api/admin/draws", a.asAdmin(a.listDraws))
	mux.HandleFunc("POST /api/admin/draws", a.asAdmin(a.addDraw))
	// Only the organiser can delete a draw, so that nobody hides a result
	// they do not like.
	mux.HandleFunc("DELETE /api/admin/draws/{id}", a.admin(a.deleteDraw))
}

// draws lists the draws of an edition, the newest first. Who drew whom in a
// secret draw stays out of it, except for the viewer's own name.
func (s *Store) draws(edition, viewer int64) ([]drawing, error) {
	list, err := query(s, func(r *sql.Rows, d *drawing) error {
		var by, you sql.NullInt64
		var byName, youName sql.NullString
		var byGone, youGone sql.NullBool
		d.Entries = []drawEntry{}
		if err := r.Scan(&d.ID, &d.Kind, &d.Title, &d.Created, &by, &byName, &byGone, &you, &youName, &youGone); err != nil {
			return err
		}
		if by.Valid {
			d.By = &player{ID: by.Int64, Name: byName.String, Deleted: byGone.Bool}
		}
		if you.Valid {
			d.You = &player{ID: you.Int64, Name: youName.String, Deleted: youGone.Bool}
		}
		return nil
	}, `SELECT d.id, d.kind, d.title, d.created, b.id, b.name, b.deleted, y.id, y.name, y.deleted FROM draws d
		LEFT JOIN players b ON b.id = d.player_id
		LEFT JOIN draw_entries mine ON mine.draw_id = d.id AND d.kind = 'lots' AND mine.player_id = ?
		LEFT JOIN players y ON y.id = mine.gets_id
		WHERE d.edition_id = ? ORDER BY d.id DESC`, viewer, edition)
	if err != nil {
		return nil, err
	}
	idx := map[int64]int{}
	for i, d := range list {
		idx[d.ID] = i
	}
	type row struct {
		draw int64
		drawEntry
	}
	rows, err := query(s, func(r *sql.Rows, x *row) error { return r.Scan(&x.draw, &x.Name, &x.Deleted, &x.Group) },
		`SELECT e.draw_id, COALESCE(p.name, e.text), COALESCE(p.deleted, 0), e.grp FROM draw_entries e
		JOIN draws d ON d.id = e.draw_id LEFT JOIN players p ON p.id = e.player_id
		WHERE d.edition_id = ? ORDER BY e.draw_id, e.pos`, edition)
	if err != nil {
		return nil, err
	}
	for _, x := range rows {
		if i, ok := idx[x.draw]; ok {
			list[i].Entries = append(list[i].Entries, x.drawEntry)
		}
	}
	return list, nil
}

func (a *App) listDraws(w http.ResponseWriter, _ *http.Request, who int64) error {
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	list, err := a.store.draws(e.ID, who)
	if err != nil {
		return err
	}
	people, err := a.store.participants(e.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"draws": list, "people": people})
}

// screenDraw is the newest draw of the organiser, for the big screen. Draws of
// players stay on their phones, so nobody can take over the screen.
func (s *Store) screenDraw(edition int64) (*drawing, error) {
	list, err := s.draws(edition, 0)
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(list, func(d drawing) bool { return d.By == nil }); i >= 0 {
		return &list[i], nil
	}
	return nil, nil
}

// drawNote is a draw on the first page of a player. A secret draw never says
// here whose name it is.
type drawNote struct {
	ID      int64  `json:"id"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Group   int    `json:"group"` // of the viewer: 1 is the winner of a pick, or the number of the team
	Name    string `json:"name"`  // pick: who or what came out
	Deleted bool   `json:"deleted,omitempty"`
}

// drawNews gives the last draws that matter to this player: those with their
// name in it, and those of the organiser between things instead of people. Who
// did the draw saw the result already.
func (s *Store) drawNews(edition, viewer int64) ([]drawNote, error) {
	at := time.Now()
	return query(s, func(r *sql.Rows, d *drawNote) error {
		return r.Scan(&d.ID, &d.Kind, &d.Title, &d.Group, &d.Name, &d.Deleted)
	}, `SELECT d.id, d.kind, d.title, COALESCE(mine.grp, 0), COALESCE(p.name, won.text, ''), COALESCE(p.deleted, 0) FROM draws d
		LEFT JOIN draw_entries mine ON mine.draw_id = d.id AND mine.player_id = ?1
		LEFT JOIN draw_entries won ON won.draw_id = d.id AND d.kind = 'pick' AND won.grp = 1
		LEFT JOIN players p ON p.id = won.player_id
		WHERE d.edition_id = ?2 AND d.created > ?3 AND d.created <= ?4 AND d.player_id IS NOT ?1
		AND (mine.draw_id IS NOT NULL OR (d.kind = 'pick' AND d.player_id IS NULL
			AND NOT EXISTS (SELECT 1 FROM draw_entries x WHERE x.draw_id = d.id AND x.player_id IS NOT NULL)))
		ORDER BY d.id DESC LIMIT ?5`, viewer, edition, stamp(at.Add(-drawFresh)), stamp(at.Add(-drawQuiet)), newsDraws)
}

func (a *App) addDraw(w http.ResponseWriter, r *http.Request, who int64) error {
	var in struct {
		Kind    string   `json:"kind"`
		Title   string   `json:"title"`
		Players []int64  `json:"players"`
		Options []string `json:"options"`
		Teams   int      `json:"teams"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	title, err := cleanText(in.Title, 60, false)
	if err != nil {
		return err
	}
	if len(in.Players) > maxPlayers || len(in.Options) > maxOptions {
		return bad("too_long")
	}
	type entry struct {
		player any
		text   string
		grp    int
		gets   any
	}
	var list []entry
	seen := map[int64]bool{}
	for _, id := range in.Players {
		if seen[id] {
			return bad("bad_request")
		}
		seen[id] = true
		list = append(list, entry{player: id})
	}
	typed := map[string]bool{}
	for _, o := range in.Options {
		if o, err = cleanText(o, 40, true); err != nil {
			return err
		}
		if k := strings.ToLower(o); typed[k] {
			return bad("name_taken")
		} else {
			typed[k] = true
		}
		list = append(list, entry{text: o})
	}
	n := len(list)
	if n < 2 {
		return bad("draw_few")
	}
	winner := 0
	switch in.Kind {
	case "pick":
		winner = rand.IntN(n)
		list[winner].grp = 1
	case "teams":
		if in.Teams < 2 || in.Teams > maxTeams || in.Teams > n {
			return bad("draw_teams")
		}
		for i, at := range rand.Perm(n) {
			list[at].grp = i%in.Teams + 1
		}
	case "lots":
		if len(in.Options) > 0 {
			return bad("bad_request")
		}
		if n < 3 {
			return bad("draw_lots_few") // with two, everyone knows who has whom
		}
		// One random circle: nobody can draw their own name.
		order := rand.Perm(n)
		for i, at := range order {
			list[at].gets = list[order[(i+1)%n]].player
		}
	default:
		return bad("bad_request")
	}
	if !a.toolPosts.take(strconv.FormatInt(who, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	var id int64
	err = a.store.tx(func(tx *sql.Tx) error {
		if in.Kind == "lots" {
			var lots int
			if err := tx.QueryRow("SELECT COUNT(*) FROM draws WHERE edition_id = ? AND kind = 'lots'", e.ID).Scan(&lots); err != nil {
				return err
			}
			if lots >= maxLots {
				return fail(http.StatusConflict, "too_many_items")
			}
		}
		for pid := range seen {
			var one int
			err := tx.QueryRow("SELECT 1 FROM players p JOIN edition_players ep ON ep.player_id = p.id WHERE p.id = ? AND p.deleted = 0 AND ep.edition_id = ?", pid, e.ID).Scan(&one)
			if err == sql.ErrNoRows {
				return errChanged
			}
			if err != nil {
				return err
			}
		}
		res, err := tx.Exec("INSERT INTO draws (edition_id, kind, title, player_id, created) VALUES (?,?,?,?,?)", e.ID, in.Kind, title, orNull(who), now())
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		for i, x := range list {
			if _, err := tx.Exec("INSERT INTO draw_entries (draw_id, pos, player_id, text, grp, gets_id) VALUES (?,?,?,?,?,?)",
				id, i, x.player, x.text, x.grp, x.gets); err != nil {
				return err
			}
		}
		_, err = tx.Exec(`DELETE FROM draws WHERE edition_id = ?1 AND kind <> 'lots' AND id NOT IN
			(SELECT id FROM draws WHERE edition_id = ?1 AND kind <> 'lots' ORDER BY id DESC LIMIT ?2)`, e.ID, keptDraws)
		return err
	})
	if err != nil {
		return err
	}
	a.hub.changed()
	time.AfterFunc(drawQuiet+50*time.Millisecond, a.hub.changed) // see drawNews
	return writeJSON(w, http.StatusOK, map[string]any{"id": id, "winner": winner})
}

func (a *App) deleteDraw(w http.ResponseWriter, r *http.Request) error {
	return a.oneStream(w, r, "DELETE FROM draws WHERE edition_id = (SELECT id FROM editions WHERE active = 1) AND id = ?")
}
