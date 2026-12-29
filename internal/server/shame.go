package server

import (
	"database/sql"
	"net/http"
	"slices"
	"strconv"
)

const (
	maxShame    = 200 // per edition
	maxShameOwn = 20  // per author, so that nobody fills the wall alone
	maxTied     = 3   // a record that more players share says nothing
)

// The Wall of Shame is a joke among friends, never anonymous. Whoever it is
// about can take a post away, or stay off the wall altogether.
const shameTables = `
CREATE TABLE shame_posts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  about_id INTEGER NOT NULL REFERENCES players(id),
  author_id INTEGER REFERENCES players(id), -- empty for the organiser
  text TEXT NOT NULL,
  created TEXT NOT NULL
);
CREATE TABLE shame_laughs (
  post_id INTEGER NOT NULL REFERENCES shame_posts(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id),
  PRIMARY KEY (post_id, player_id)
);
CREATE TABLE shame_off (player_id INTEGER PRIMARY KEY REFERENCES players(id));
`

type shamePost struct {
	ID      int64   `json:"id"`
	About   player  `json:"about"`
	By      *player `json:"by"` // nil for the organiser
	Text    string  `json:"text"`
	Created string  `json:"created"`
	Laughs  int     `json:"laughs"`
	Mine    bool    `json:"mine"` // the viewer laughed
}

// shameStat is one funny record, such as the most matches lost.
type shameStat struct {
	Kind    string   `json:"kind"`
	N       int      `json:"n"`
	Players []player `json:"players"`
}

func (a *App) shameRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/shame", a.asPlayer(a.listShame))
	mux.HandleFunc("POST /api/shame", a.asPlayer(a.addShame))
	mux.HandleFunc("DELETE /api/shame/{id}", a.asPlayer(a.deleteShame))
	mux.HandleFunc("PUT /api/shame/{id}/laugh", a.player(a.laugh))
	mux.HandleFunc("PUT /api/shame/off", a.player(a.shameOff))
	mux.HandleFunc("GET /api/admin/shame", a.asAdmin(a.listShame))
	mux.HandleFunc("POST /api/admin/shame", a.asAdmin(a.addShame))
	mux.HandleFunc("DELETE /api/admin/shame/{id}", a.asAdmin(a.deleteShame))
}

func (s *Store) shamePosts(edition, viewer int64) ([]shamePost, error) {
	return query(s, func(r *sql.Rows, x *shamePost) error {
		var by sql.NullInt64
		var name, clan sql.NullString
		if err := r.Scan(&x.ID, &x.Text, &x.Created, &x.About.ID, &x.About.Name, &x.About.Clan, &x.About.Photo, &by, &name, &clan, &x.Laughs, &x.Mine); err != nil {
			return err
		}
		if by.Valid {
			x.By = &player{ID: by.Int64, Name: name.String, Clan: clan.String}
		}
		return nil
	}, `SELECT s.id, s.text, s.created, p.id, p.name, p.clan, p.photo_version, b.id, b.name, b.clan,
		(SELECT COUNT(*) FROM shame_laughs l WHERE l.post_id = s.id),
		EXISTS (SELECT 1 FROM shame_laughs l WHERE l.post_id = s.id AND l.player_id = ?)
		FROM shame_posts s JOIN players p ON p.id = s.about_id LEFT JOIN players b ON b.id = s.author_id
		WHERE s.edition_id = ? AND s.about_id NOT IN (SELECT player_id FROM shame_off) ORDER BY s.id DESC`, viewer, edition)
}

// shameStats finds the funny records among these players. Matches that were won
// because the other side stopped do not count: nobody played.
func shameStats(players []player, matches []match, eaten map[int64]int) []shameStat {
	lost, streak, worst, zero := map[int64]int{}, map[int64]int{}, map[int64]int{}, map[int64]int{}
	played := []match{}
	for _, m := range matches {
		if m.Status == "done" && !m.Walkover {
			played = append(played, m)
		}
	}
	slices.SortStableFunc(played, func(x, y match) int {
		if x.FinishedAt < y.FinishedAt {
			return -1
		}
		if x.FinishedAt > y.FinishedAt {
			return 1
		}
		return 0
	})
	for _, m := range played {
		winners, losers := m.A, m.B
		if m.Winner == "b" {
			winners, losers = m.B, m.A
		}
		for _, p := range winners {
			streak[p.ID] = 0
		}
		for _, p := range losers {
			lost[p.ID]++
			streak[p.ID]++
			worst[p.ID] = max(worst[p.ID], streak[p.ID])
			if m.BestOf > 1 && max(m.ScoreA, m.ScoreB) > 0 && min(m.ScoreA, m.ScoreB) == 0 {
				zero[p.ID]++
			}
		}
	}
	out := []shameStat{}
	for _, x := range []struct {
		kind  string
		least int // below this it is no record yet
		count map[int64]int
	}{{"lost", 2, lost}, {"streak", 2, worst}, {"zero", 1, zero}, {"eaten", 3, eaten}} {
		s := shameStat{Kind: x.kind, Players: []player{}}
		for _, p := range players {
			n := x.count[p.ID]
			if n < x.least || n < s.N {
				continue
			}
			if n > s.N {
				s.N, s.Players = n, nil
			}
			s.Players = append(s.Players, p)
		}
		if n := len(s.Players); n > 0 && n <= maxTied {
			out = append(out, s)
		}
	}
	return out
}

// shameRecords gives the funny records of an edition, the players who can be on
// the wall, and the ones who stay off it.
func (a *App) shameRecords(o org, edition int64) (stats []shameStat, people []player, off []int64, err error) {
	off, err = query(a.store, func(r *sql.Rows, id *int64) error { return r.Scan(id) }, "SELECT player_id FROM shame_off")
	if err != nil {
		return nil, nil, nil, err
	}
	people, err = a.store.participants(edition)
	if err != nil {
		return nil, nil, nil, err
	}
	people = slices.DeleteFunc(people, func(p player) bool { return slices.Contains(off, p.ID) })
	matches, err := a.store.matches(edition)
	if err != nil {
		return nil, nil, nil, err
	}
	type portion struct {
		player int64
		n      int
	}
	food, err := query(a.store, func(r *sql.Rows, x *portion) error { return r.Scan(&x.player, &x.n) },
		"SELECT l.player_id, SUM(l.qty) FROM food_lines l JOIN food_rounds f ON f.id = l.round_id WHERE f.edition_id = ? GROUP BY l.player_id", edition)
	if err != nil {
		return nil, nil, nil, err
	}
	eaten := map[int64]int{}
	if !o.off("food") {
		for _, x := range food {
			eaten[x.player] = x.n
		}
	}
	return shameStats(people, matches, eaten), people, off, nil
}

func (a *App) listShame(w http.ResponseWriter, _ *http.Request, who int64) error {
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	posts, err := a.store.shamePosts(e.ID, who)
	if err != nil {
		return err
	}
	o, err := a.store.org()
	if err != nil {
		return err
	}
	stats, people, off, err := a.shameRecords(o, e.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"posts": posts, "stats": stats, "people": people, "me": who, "off": slices.Contains(off, who)})
}

func (a *App) addShame(w http.ResponseWriter, r *http.Request, who int64) error {
	var in struct {
		About int64  `json:"about"`
		Text  string `json:"text"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	text, err := cleanText(in.Text, 140, false)
	if err != nil {
		return err
	}
	if text == "" {
		return bad("chat_empty")
	}
	if !a.toolPosts.take(strconv.FormatInt(who, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		if err := needPlayer(tx, in.About); err != nil {
			return err
		}
		var off bool
		var all, own int
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM shame_off WHERE player_id = ?1), COUNT(*), COUNT(CASE WHEN author_id = ?2 THEN 1 END)
			FROM shame_posts WHERE edition_id = ?3`, in.About, who, e.ID).Scan(&off, &all, &own); err != nil {
			return err
		}
		if off {
			return fail(http.StatusConflict, "shame_off")
		}
		if all >= maxShame || own >= maxShameOwn {
			return fail(http.StatusConflict, "too_many_items")
		}
		_, err := tx.Exec("INSERT INTO shame_posts (edition_id, about_id, author_id, text, created) VALUES (?,?,?,?,?)", e.ID, in.About, orNull(who), text, now())
		return err
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// deleteShame is for whoever the post is about, whoever wrote it, and the
// organiser.
func (a *App) deleteShame(w http.ResponseWriter, r *http.Request, who int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var about int64
		var author sql.NullInt64
		err := tx.QueryRow("SELECT s.about_id, s.author_id FROM shame_posts s JOIN editions e ON e.id = s.edition_id WHERE s.id = ? AND e.active = 1", id).Scan(&about, &author)
		if err == sql.ErrNoRows {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if who != 0 && about != who && author.Int64 != who {
			return fail(http.StatusForbidden, "shame_not_yours")
		}
		_, err = tx.Exec("DELETE FROM shame_posts WHERE id = ?", id)
		return err
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) laugh(w http.ResponseWriter, r *http.Request, p *player) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	on, err := a.readOn(w, r, p)
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var one int
		err := tx.QueryRow(`SELECT 1 FROM shame_posts s JOIN editions e ON e.id = s.edition_id
			WHERE s.id = ? AND e.active = 1 AND s.about_id NOT IN (SELECT player_id FROM shame_off)`, id).Scan(&one)
		if err == sql.ErrNoRows {
			return errNotFound
		}
		if err != nil {
			return err
		}
		q := "DELETE FROM shame_laughs WHERE post_id = ? AND player_id = ?"
		if on {
			q = "INSERT OR IGNORE INTO shame_laughs (post_id, player_id) VALUES (?,?)"
		}
		_, err = tx.Exec(q, id, p.ID)
		return err
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// shameOff keeps a player off the wall: no posts about them and no records.
// What was there already comes back when they change their mind.
func (a *App) shameOff(w http.ResponseWriter, r *http.Request, p *player) error {
	on, err := a.readOn(w, r, p)
	if err != nil {
		return err
	}
	q := "DELETE FROM shame_off WHERE player_id = ?"
	if on {
		q = "INSERT OR IGNORE INTO shame_off (player_id) VALUES (?)"
	}
	if _, err := a.store.db.Exec(q, p.ID); err != nil {
		return err
	}
	return a.done(w)
}

// readOn reads a switch that a player flips.
func (a *App) readOn(w http.ResponseWriter, r *http.Request, p *player) (bool, error) {
	var in struct {
		On bool `json:"on"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return false, err
	}
	if !a.toolPosts.take(strconv.FormatInt(p.ID, 10)) {
		return false, fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	return in.On, nil
}
