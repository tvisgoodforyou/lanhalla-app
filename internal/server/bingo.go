package server

import (
	"database/sql"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

const (
	maxBingoTasks = 100
	maxBingoText  = 80
)

// bingoTables is part of the migrations: never change it once released.
//
// Everyone has their own card. A task that the organiser removes stays, as
// retired, on the cards where it was already done.
const bingoTables = `
CREATE TABLE bingo (
  edition_id INTEGER PRIMARY KEY REFERENCES editions(id),
  size INTEGER NOT NULL CHECK (size IN (3,4)),
  started TEXT NOT NULL DEFAULT '' -- empty: not started yet
);
CREATE TABLE bingo_tasks (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  text TEXT NOT NULL,
  retired INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE bingo_cells (
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  player_id INTEGER NOT NULL REFERENCES players(id),
  pos INTEGER NOT NULL,
  task_id INTEGER NOT NULL REFERENCES bingo_tasks(id),
  marked TEXT NOT NULL DEFAULT '',          -- when it was done
  witness_id INTEGER REFERENCES players(id), -- who saw it
  PRIMARY KEY (edition_id, player_id, pos),
  UNIQUE (edition_id, player_id, task_id)
);
`

type bingoTask struct {
	ID   int64  `json:"id"`
	Text string `json:"text"`
}

type bingoCell struct {
	player  int64
	pos     int
	Task    int64   `json:"task"`
	Text    string  `json:"text"`
	Marked  string  `json:"marked"`
	Witness *player `json:"witness"`
	Line    bool    `json:"line"` // part of a full row, column or diagonal
}

type bingoRow struct {
	Player player `json:"player"`
	Done   int    `json:"done"`
	Bingo  string `json:"bingo"` // when the first line was full, or empty
	Full   string `json:"full"`  // when the whole card was full, or empty
}

// bingoTick is a task that someone says they did.
type bingoTick struct {
	Player  player  `json:"player"`
	Task    int64   `json:"task"`
	Text    string  `json:"text"`
	Marked  string  `json:"marked"`
	Witness *player `json:"witness"`
}

type bingoGame struct {
	size    int
	started string
	cards   map[int64][]bingoCell
}

func (a *App) bingoRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/bingo", a.player(a.bingoCard))
	mux.HandleFunc("POST /api/bingo/mark", a.player(a.bingoMark))
	mux.HandleFunc("POST /api/bingo/undo", a.player(a.bingoUndo))
	mux.HandleFunc("GET /api/admin/bingo", a.admin(a.bingoAdmin))
	mux.HandleFunc("PUT /api/admin/bingo", a.admin(a.bingoSwitch))
	mux.HandleFunc("POST /api/admin/bingo/undo", a.admin(a.bingoAdminUndo))
	mux.HandleFunc("POST /api/admin/bingo/tasks", a.admin(a.addBingoTasks))
	mux.HandleFunc("PUT /api/admin/bingo/tasks/{id}", a.admin(a.saveBingoTask))
	mux.HandleFunc("DELETE /api/admin/bingo/tasks/{id}", a.admin(a.deleteBingoTask))
}

// bingoLines lists the rows, the columns and the two diagonals of a card.
func bingoLines(size int) [][]int {
	var out [][]int
	down, up := []int{}, []int{}
	for i := range size {
		row, col := []int{}, []int{}
		for j := range size {
			row, col = append(row, i*size+j), append(col, j*size+i)
		}
		out = append(out, row, col)
		down, up = append(down, i*size+i), append(up, i*size+size-1-i)
	}
	return append(out, down, up)
}

// bingoScore finds the full lines on a card. A line is full from its last tick.
func bingoScore(size int, cells []bingoCell) (row bingoRow) {
	marked := make([]string, size*size)
	at := make([]*bingoCell, size*size)
	for i := range cells {
		c := &cells[i]
		c.Line = false
		marked[c.pos], at[c.pos] = c.Marked, c
		if c.Marked != "" {
			row.Done++
		}
	}
	for _, line := range bingoLines(size) {
		last := ""
		for _, pos := range line {
			if marked[pos] == "" {
				last = ""
				break
			}
			last = max(last, marked[pos])
		}
		if last == "" {
			continue
		}
		for _, pos := range line {
			at[pos].Line = true
		}
		if row.Bingo == "" || last < row.Bingo {
			row.Bingo = last
		}
	}
	if row.Done == size*size {
		row.Full = slices.Max(marked)
	}
	return row
}

func (s *Store) bingo(edition int64) (*bingoGame, error) {
	g := &bingoGame{size: 4, cards: map[int64][]bingoCell{}}
	err := s.db.QueryRow("SELECT size, started FROM bingo WHERE edition_id = ?", edition).Scan(&g.size, &g.started)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	cells, err := query(s, func(r *sql.Rows, c *bingoCell) error {
		var id sql.NullInt64
		var name, clan sql.NullString
		var gone sql.NullBool
		if err := r.Scan(&c.player, &c.pos, &c.Task, &c.Text, &c.Marked, &id, &name, &clan, &gone); err != nil {
			return err
		}
		if id.Valid {
			c.Witness = &player{ID: id.Int64, Name: name.String, Clan: clan.String, Deleted: gone.Bool}
		}
		return nil
	}, `SELECT c.player_id, c.pos, c.task_id, t.text, c.marked, w.id, w.name, w.clan, w.deleted FROM bingo_cells c
		JOIN bingo_tasks t ON t.id = c.task_id LEFT JOIN players w ON w.id = c.witness_id
		WHERE c.edition_id = ? ORDER BY c.player_id, c.pos`, edition)
	if err != nil {
		return nil, err
	}
	for _, c := range cells {
		g.cards[c.player] = append(g.cards[c.player], c)
	}
	return g, nil
}

// standing ranks the cards: who had bingo first, and then who did the most.
func (g *bingoGame) standing(people []player) []bingoRow {
	out := []bingoRow{}
	for _, p := range people {
		if cells := g.cards[p.ID]; cells != nil {
			row := bingoScore(g.size, cells)
			row.Player = p
			out = append(out, row)
		}
	}
	slices.SortStableFunc(out, func(x, y bingoRow) int {
		switch {
		case (x.Bingo == "") != (y.Bingo == ""):
			if x.Bingo != "" {
				return -1
			}
			return 1
		case x.Bingo != y.Bingo:
			return strings.Compare(x.Bingo, y.Bingo)
		}
		return y.Done - x.Done
	})
	return out
}

// ticks lists what was done, the newest first.
func (g *bingoGame) ticks(people []player, keep func(bingoCell) bool) []bingoTick {
	out := []bingoTick{}
	for _, p := range people {
		for _, c := range g.cards[p.ID] {
			if c.Marked != "" && keep(c) {
				out = append(out, bingoTick{p, c.Task, c.Text, c.Marked, c.Witness})
			}
		}
	}
	slices.SortStableFunc(out, func(x, y bingoTick) int { return strings.Compare(y.Marked, x.Marked) })
	return out
}

// dealBingo gives a player a card, if they take part, the bingo runs and
// they have none yet.
func (s *Store) dealBingo(edition, who int64) error {
	return s.tx(func(tx *sql.Tx) error {
		var size, have int
		err := tx.QueryRow(`SELECT b.size FROM bingo b JOIN edition_players ep ON ep.edition_id = b.edition_id
			WHERE b.edition_id = ? AND ep.player_id = ? AND b.started <> ''`, edition, who).Scan(&size)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		if err := tx.QueryRow("SELECT COUNT(*) FROM bingo_cells WHERE edition_id = ? AND player_id = ?", edition, who).Scan(&have); err != nil || have > 0 {
			return err
		}
		tasks, err := activeBingoTasks(tx, edition)
		if err != nil || len(tasks) < size*size {
			return err
		}
		for pos, i := range rand.Perm(len(tasks))[:size*size] {
			if _, err := tx.Exec("INSERT INTO bingo_cells (edition_id, player_id, pos, task_id) VALUES (?,?,?,?)", edition, who, pos, tasks[i].ID); err != nil {
				return err
			}
		}
		return nil
	})
}

func activeBingoTasks(q queryer, edition int64) ([]bingoTask, error) {
	return list(q, func(r *sql.Rows, t *bingoTask) error { return r.Scan(&t.ID, &t.Text) },
		"SELECT id, text FROM bingo_tasks WHERE edition_id = ? AND retired = 0 ORDER BY id", edition)
}

func (a *App) bingoCard(w http.ResponseWriter, _ *http.Request, p *player) error {
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	if err := a.store.dealBingo(e.ID, p.ID); err != nil {
		return err
	}
	g, err := a.store.bingo(e.ID)
	if err != nil {
		return err
	}
	people, err := a.store.participants(e.ID)
	if err != nil {
		return err
	}
	standing := g.standing(people) // also finds the lines on the card
	card := g.cards[p.ID]
	if card == nil {
		card = []bingoCell{}
	}
	return writeJSON(w, http.StatusOK, map[string]any{
		"size": g.size, "running": g.started != "", "card": card, "standing": standing,
		"people": slices.DeleteFunc(slices.Clone(people), func(x player) bool { return x.ID == p.ID }),
		"seen":   g.ticks(people, func(c bingoCell) bool { return c.Witness != nil && c.Witness.ID == p.ID }),
	})
}

// bingoMark ticks a task on the player's own card. Someone else has to have
// seen it, and can take the tick away again.
func (a *App) bingoMark(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Task    int64 `json:"task"`
		Witness int64 `json:"witness"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Witness == p.ID {
		return bad("bingo_witness")
	}
	if !a.toolPosts.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var one int
		err := tx.QueryRow("SELECT 1 FROM edition_players WHERE edition_id = ? AND player_id = ?", e.ID, in.Witness).Scan(&one)
		if err == sql.ErrNoRows {
			return bad("bingo_witness")
		}
		if err != nil {
			return err
		}
		return oneChanged(tx.Exec("UPDATE bingo_cells SET marked = ?, witness_id = ? WHERE edition_id = ? AND player_id = ? AND task_id = ? AND marked = ''",
			now(), in.Witness, e.ID, p.ID, in.Task))
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// oneChanged reports that the page was out of date when nothing changed.
func oneChanged(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return errChanged
	}
	return nil
}

const untick = "UPDATE bingo_cells SET marked = '', witness_id = NULL WHERE edition_id = ? AND player_id = ? AND task_id = ? AND marked <> ''"

type bingoUndoInput struct {
	Player int64 `json:"player"`
	Task   int64 `json:"task"`
}

// bingoUndo takes a tick away: your own, or one that you are said to have seen.
func (a *App) bingoUndo(w http.ResponseWriter, r *http.Request, p *player) error {
	var in bingoUndoInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	if err := oneChanged(a.store.db.Exec(untick+" AND (player_id = ? OR witness_id = ?)", e.ID, in.Player, in.Task, p.ID, p.ID)); err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) bingoAdminUndo(w http.ResponseWriter, r *http.Request) error {
	var in bingoUndoInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	if err := oneChanged(a.store.db.Exec(untick, e.ID, in.Player, in.Task)); err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) bingoAdmin(w http.ResponseWriter, _ *http.Request) error {
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	g, err := a.store.bingo(e.ID)
	if err != nil {
		return err
	}
	people, err := a.store.participants(e.ID)
	if err != nil {
		return err
	}
	tasks, err := activeBingoTasks(a.store.db, e.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{
		"size": g.size, "running": g.started != "", "tasks": tasks, "standing": g.standing(people),
		"ticks": g.ticks(people, func(bingoCell) bool { return true }),
	})
}

// bingoSwitch starts the bingo, or stops it. Stopping erases the cards, and
// keeps the tasks.
func (a *App) bingoSwitch(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Size    int  `json:"size"`
		Running bool `json:"running"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Size != 3 && in.Size != 4 {
		return bad("bad_request")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var running bool
		if err := tx.QueryRow("SELECT COUNT(*) FROM bingo WHERE edition_id = ? AND started <> ''", e.ID).Scan(&running); err != nil {
			return err
		}
		if running == in.Running {
			return errChanged
		}
		if !in.Running {
			for _, q := range []string{
				"DELETE FROM bingo_cells WHERE edition_id = ?",
				"DELETE FROM bingo_tasks WHERE edition_id = ? AND retired = 1",
				"UPDATE bingo SET started = '' WHERE edition_id = ?",
			} {
				if _, err := tx.Exec(q, e.ID); err != nil {
					return err
				}
			}
			return nil
		}
		tasks, err := activeBingoTasks(tx, e.ID)
		if err != nil {
			return err
		}
		if len(tasks) < in.Size*in.Size {
			return fail(http.StatusConflict, "bingo_few")
		}
		_, err = tx.Exec("INSERT INTO bingo (edition_id, size, started) VALUES (?1,?2,?3) ON CONFLICT (edition_id) DO UPDATE SET size = ?2, started = ?3", e.ID, in.Size, now())
		return err
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// addBingoTasks adds one or more tasks. Tasks that are already there are left
// out, so that adding the ready-made ones twice does no harm.
func (a *App) addBingoTasks(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Texts []string `json:"texts"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.Texts) == 0 || len(in.Texts) > maxBingoTasks {
		return bad("bad_request")
	}
	for i, x := range in.Texts {
		var err error
		if in.Texts[i], err = cleanText(x, maxBingoText, true); err != nil {
			return err
		}
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		tasks, err := activeBingoTasks(tx, e.ID)
		if err != nil {
			return err
		}
		have := map[string]bool{}
		for _, t := range tasks {
			have[strings.ToLower(t.Text)] = true
		}
		for _, x := range in.Texts {
			k := strings.ToLower(x)
			if have[k] {
				if len(in.Texts) == 1 {
					return fail(http.StatusConflict, "bingo_double")
				}
				continue
			}
			have[k] = true
			if len(have) > maxBingoTasks {
				return fail(http.StatusConflict, "too_many_items")
			}
			if _, err := tx.Exec("INSERT INTO bingo_tasks (edition_id, text) VALUES (?,?)", e.ID, x); err != nil {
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

// saveBingoTask changes the words of a task, also on the cards.
func (a *App) saveBingoTask(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Text string `json:"text"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	text, err := cleanText(in.Text, maxBingoText, true)
	if err != nil {
		return err
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		tasks, err := activeBingoTasks(tx, e.ID)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(tasks, func(t bingoTask) bool { return t.ID != id && strings.EqualFold(t.Text, text) }) {
			return fail(http.StatusConflict, "bingo_double")
		}
		return oneChanged(tx.Exec("UPDATE bingo_tasks SET text = ? WHERE id = ? AND edition_id = ? AND retired = 0", text, id, e.ID))
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// deleteBingoTask removes a task. While the bingo runs, cards on which it was
// not done yet get another one, and cards on which it was done keep it.
func (a *App) deleteBingoTask(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		if err := oneChanged(tx.Exec("UPDATE bingo_tasks SET retired = 1 WHERE id = ? AND edition_id = ? AND retired = 0", id, e.ID)); err != nil {
			return err
		}
		var size int
		err := tx.QueryRow("SELECT size FROM bingo WHERE edition_id = ? AND started <> ''", e.ID).Scan(&size)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		tasks, err := activeBingoTasks(tx, e.ID)
		if err != nil {
			return err
		}
		// With enough tasks left, there is always one that is not on a card yet.
		if len(tasks) < size*size {
			return fail(http.StatusConflict, "bingo_keep")
		}
		if _, err := tx.Exec(`UPDATE bingo_cells SET task_id = (SELECT t.id FROM bingo_tasks t WHERE t.edition_id = ?1 AND t.retired = 0
			AND t.id NOT IN (SELECT o.task_id FROM bingo_cells o WHERE o.edition_id = ?1 AND o.player_id = bingo_cells.player_id)
			ORDER BY RANDOM() LIMIT 1) WHERE edition_id = ?1 AND task_id = ?2 AND marked = ''`, e.ID, id); err != nil {
			return err
		}
		_, err = tx.Exec("DELETE FROM bingo_tasks WHERE id = ?1 AND NOT EXISTS (SELECT 1 FROM bingo_cells WHERE task_id = ?1)", id)
		return err
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// bingoNow is what a player sees on the first page while the bingo runs.
func (s *Store) bingoNow(edition, who int64) (map[string]int, error) {
	var size, done int
	err := s.db.QueryRow(`SELECT b.size, (SELECT COUNT(*) FROM bingo_cells c WHERE c.edition_id = b.edition_id AND c.player_id = ? AND c.marked <> '')
		FROM bingo b WHERE b.edition_id = ? AND b.started <> ''`, who, edition).Scan(&size, &done)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return map[string]int{"done": done, "of": size * size}, nil
}

// screenBingo is the last player with a bingo, for the big screen.
func (s *Store) screenBingo(edition int64) (*bingoRow, error) {
	g, err := s.bingo(edition)
	if err != nil {
		return nil, err
	}
	people, err := s.participants(edition)
	if err != nil {
		return nil, err
	}
	var last *bingoRow
	for _, row := range g.standing(people) {
		if row.Bingo != "" {
			row.Player.Photo = 0 // photos are not on the big screen
			last = &row
		}
	}
	return last, nil
}

func deleteBingoOf(tx *sql.Tx, id int64) error {
	_, err := tx.Exec("DELETE FROM bingo_cells WHERE player_id = ?", id)
	return err
}
