package server

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	maxRounds     = 100
	shownRounds   = 10
	maxMenu       = 60
	maxOrderLines = 20
	maxQty        = 20
)

const foodTables = `
CREATE TABLE food_rounds (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  title TEXT NOT NULL,
  player_id INTEGER REFERENCES players(id), -- who started it; empty for the organiser
  ends_at TEXT NOT NULL DEFAULT '',         -- empty: open until someone closes it
  closed INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE food_menu (
  round_id INTEGER NOT NULL REFERENCES food_rounds(id) ON DELETE CASCADE,
  pos INTEGER NOT NULL,
  name TEXT NOT NULL,
  PRIMARY KEY (round_id, pos)
);
CREATE TABLE food_lines (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  round_id INTEGER NOT NULL REFERENCES food_rounds(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id),
  item TEXT NOT NULL,
  item_key TEXT NOT NULL,
  qty INTEGER NOT NULL,
  UNIQUE (round_id, player_id, item_key)
);
`

type foodLine struct {
	Player   string `json:"player"`
	PlayerID int64  `json:"playerId"`
	Item     string `json:"item"`
	Qty      int    `json:"qty"`
}

type foodRound struct {
	ID     int64      `json:"id"`
	Title  string     `json:"title"`
	By     *player    `json:"by"`   // nil for the organiser
	Mine   bool       `json:"mine"` // the viewer may close, reopen and delete it
	EndsAt string     `json:"endsAt"`
	Open   bool       `json:"open"`
	Menu   []string   `json:"menu"`
	Lines  []foodLine `json:"lines"`
	Split  bool       `json:"split"` // someone added what it cost
}

func (a *App) foodRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/food", a.asPlayer(a.listFood))
	mux.HandleFunc("POST /api/food", a.asPlayer(a.addFood))
	mux.HandleFunc("PUT /api/food/{id}/open", a.asPlayer(a.openFood))
	mux.HandleFunc("DELETE /api/food/{id}", a.asPlayer(a.deleteFood))
	mux.HandleFunc("PUT /api/food/{id}/line", a.player(a.orderFood))
	mux.HandleFunc("GET /api/admin/food", a.asAdmin(a.listFood))
	mux.HandleFunc("POST /api/admin/food", a.asAdmin(a.addFood))
	mux.HandleFunc("PUT /api/admin/food/{id}/open", a.asAdmin(a.openFood))
	mux.HandleFunc("DELETE /api/admin/food/{id}", a.asAdmin(a.deleteFood))
}

// foodOpen is the SQL for "still open". It needs the time as its argument.
const foodOpen = "f.closed = 0 AND (f.ends_at = '' OR f.ends_at > ?)"

// food lists the open orders and the latest closed ones, the newest first.
func (s *Store) food(edition, viewer int64) ([]foodRound, error) {
	list, err := query(s, func(r *sql.Rows, f *foodRound) error {
		var by sql.NullInt64
		var name sql.NullString
		var gone sql.NullBool
		f.Menu, f.Lines = []string{}, []foodLine{}
		if err := r.Scan(&f.ID, &f.Title, &f.EndsAt, &f.Open, &f.Split, &by, &name, &gone); err != nil {
			return err
		}
		if by.Valid {
			f.By = &player{ID: by.Int64, Name: name.String, Deleted: gone.Bool}
		}
		f.Mine = viewer == 0 || by.Int64 == viewer
		return nil
	}, "SELECT f.id, f.title, f.ends_at, "+foodOpen+` AS is_open, EXISTS (SELECT 1 FROM expenses x WHERE x.food_id = f.id), p.id, p.name, p.deleted FROM food_rounds f
		LEFT JOIN players p ON p.id = f.player_id WHERE f.edition_id = ? ORDER BY is_open DESC, f.id DESC`, now(), edition)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if i >= shownRounds && !list[i].Open {
			list = list[:i]
			break
		}
		f := &list[i]
		if f.Menu, err = query(s, func(r *sql.Rows, m *string) error { return r.Scan(m) },
			"SELECT name FROM food_menu WHERE round_id = ? ORDER BY pos", f.ID); err != nil {
			return nil, err
		}
		if f.Lines, err = query(s, func(r *sql.Rows, l *foodLine) error { return r.Scan(&l.Player, &l.PlayerID, &l.Item, &l.Qty) },
			`SELECT p.name, p.id, l.item, l.qty FROM food_lines l JOIN players p ON p.id = l.player_id
			WHERE l.round_id = ? ORDER BY p.name_key, l.id`, f.ID); err != nil {
			return nil, err
		}
	}
	return list, nil
}

type openRound struct {
	ID     int64  `json:"id"`
	Title  string `json:"title"`
	EndsAt string `json:"endsAt"`
}

// openFoodRounds is the short version for the front page and the big screen.
func (s *Store) openFoodRounds(edition int64) ([]openRound, error) {
	return query(s, func(r *sql.Rows, f *openRound) error { return r.Scan(&f.ID, &f.Title, &f.EndsAt) },
		"SELECT f.id, f.title, f.ends_at FROM food_rounds f WHERE "+foodOpen+" AND f.edition_id = ? ORDER BY f.id DESC", now(), edition)
}

// foodOrdered lists the open orders in which this player already chose something.
func (s *Store) foodOrdered(edition, who int64) ([]int64, error) {
	return query(s, func(r *sql.Rows, id *int64) error { return r.Scan(id) },
		"SELECT f.id FROM food_rounds f WHERE "+foodOpen+" AND f.edition_id = ? AND EXISTS (SELECT 1 FROM food_lines l WHERE l.round_id = f.id AND l.player_id = ?)", now(), edition, who)
}

// watchFood refreshes all pages at the moment an order closes by itself.
func (a *App) watchFood(endsAt string) {
	if t, err := time.Parse(time.RFC3339, endsAt); err == nil {
		time.AfterFunc(time.Until(t)+50*time.Millisecond, a.hub.changed)
	}
}

// watchAllFood does that for the orders that were open before a restart.
func (a *App) watchAllFood() error {
	e, err := a.store.edition()
	if err != nil || e == nil {
		return err
	}
	list, err := a.store.openFoodRounds(e.ID)
	for _, f := range list {
		a.watchFood(f.EndsAt)
	}
	return err
}

func (a *App) listFood(w http.ResponseWriter, _ *http.Request, who int64) error {
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	list, err := a.store.food(e.ID, who)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"rounds": list, "me": who})
}

func (a *App) addFood(w http.ResponseWriter, r *http.Request, who int64) error {
	var in struct {
		Title   string   `json:"title"`
		Minutes int      `json:"minutes"` // 0 means no end time
		Menu    []string `json:"menu"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	title, err := cleanText(in.Title, 40, true)
	if err != nil {
		return err
	}
	if in.Minutes < 0 || in.Minutes > 24*60 {
		return bad("bad_request")
	}
	if len(in.Menu) > maxMenu {
		return bad("too_long")
	}
	menu := []string{}
	seen := map[string]bool{}
	for _, x := range in.Menu {
		if x, err = cleanText(x, 60, false); err != nil {
			return err
		}
		if k := strings.ToLower(x); x != "" && !seen[k] {
			seen[k] = true
			menu = append(menu, x)
		}
	}
	if !a.toolPosts.take(strconv.FormatInt(who, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	ends := ""
	if in.Minutes > 0 {
		ends = stamp(time.Now().Add(time.Duration(in.Minutes) * time.Minute))
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var total, mine int
		if err := tx.QueryRow("SELECT COUNT(*), COUNT(CASE WHEN f.player_id = ? AND "+foodOpen+" THEN 1 END) FROM food_rounds f WHERE f.edition_id = ?",
			who, now(), e.ID).Scan(&total, &mine); err != nil {
			return err
		}
		if who != 0 && mine > 0 {
			return fail(http.StatusConflict, "food_one")
		}
		if total >= maxRounds {
			return fail(http.StatusConflict, "too_many_items")
		}
		res, err := tx.Exec("INSERT INTO food_rounds (edition_id, title, player_id, ends_at) VALUES (?,?,?,?)", e.ID, title, orNull(who), ends)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		for i, x := range menu {
			if _, err := tx.Exec("INSERT INTO food_menu (round_id, pos, name) VALUES (?,?,?)", id, i, x); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	a.watchFood(ends)
	return a.done(w)
}

// ownFood runs a change on an order for the one who started it, or for the
// organiser.
func (a *App) ownFood(w http.ResponseWriter, r *http.Request, who int64, change func(tx *sql.Tx, id int64) error) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var by sql.NullInt64
		err := tx.QueryRow("SELECT f.player_id FROM food_rounds f JOIN editions e ON e.id = f.edition_id WHERE f.id = ? AND e.active = 1", id).Scan(&by)
		if err == sql.ErrNoRows {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if who != 0 && by.Int64 != who {
			return fail(http.StatusForbidden, "food_not_yours")
		}
		return change(tx, id)
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) openFood(w http.ResponseWriter, r *http.Request, who int64) error {
	var in struct {
		Open bool `json:"open"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	return a.ownFood(w, r, who, func(tx *sql.Tx, id int64) error {
		// An order that is opened again stays open until someone closes it.
		_, err := tx.Exec("UPDATE food_rounds SET closed = ?, ends_at = '' WHERE id = ?", !in.Open, id)
		return err
	})
}

func (a *App) deleteFood(w http.ResponseWriter, r *http.Request, who int64) error {
	return a.ownFood(w, r, who, func(tx *sql.Tx, id int64) error {
		_, err := tx.Exec("DELETE FROM food_rounds WHERE id = ?", id)
		return err
	})
}

// orderFood sets how many of one thing a player wants; 0 takes it off the list.
func (a *App) orderFood(w http.ResponseWriter, r *http.Request, p *player) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Item string `json:"item"`
		Qty  int    `json:"qty"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	item, err := cleanText(in.Item, 60, true)
	if err != nil {
		return err
	}
	if in.Qty < 0 || in.Qty > maxQty {
		return bad("bad_request")
	}
	if !a.toolPosts.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	key := strings.ToLower(item)
	err = a.store.tx(func(tx *sql.Tx) error {
		var open bool
		err := tx.QueryRow("SELECT "+foodOpen+" FROM food_rounds f JOIN editions e ON e.id = f.edition_id WHERE f.id = ? AND e.active = 1", now(), id).Scan(&open)
		if err == sql.ErrNoRows {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if !open {
			return fail(http.StatusConflict, "food_closed")
		}
		if in.Qty == 0 {
			_, err := tx.Exec("DELETE FROM food_lines WHERE round_id = ? AND player_id = ? AND item_key = ?", id, p.ID, key)
			return err
		}
		if _, err := tx.Exec(`INSERT INTO food_lines (round_id, player_id, item, item_key, qty) VALUES (?,?,?,?,?)
			ON CONFLICT (round_id, player_id, item_key) DO UPDATE SET qty = excluded.qty`, id, p.ID, item, key, in.Qty); err != nil {
			return err
		}
		var lines int
		if err := tx.QueryRow("SELECT COUNT(*) FROM food_lines WHERE round_id = ? AND player_id = ?", id, p.ID).Scan(&lines); err != nil {
			return err
		}
		if lines > maxOrderLines {
			return fail(http.StatusConflict, "too_many_items")
		}
		return nil
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// deleteToolsOf erases what a player ordered, and the spins and teams they
// made. Orders and secret draws that others take part in stay, without the name.
func deleteToolsOf(tx *sql.Tx, id int64) error {
	for _, q := range []string{
		"DELETE FROM food_lines WHERE player_id = ?",
		"DELETE FROM draws WHERE player_id = ? AND kind <> 'lots'",
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	return nil
}
