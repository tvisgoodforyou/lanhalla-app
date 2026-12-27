package server

// SPOILERS: this file and eggs.json hold the secret achievements. Whoever
// wants to find them during the LAN party should stop reading here.
//
// Pages only get the texts of what a player has found, never the others.

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// achievementTables is part of the migrations: never change it once released.
//
// An achievement is for good, whatever happens in later editions. It remembers
// in which edition it was found.
const achievementTables = `
CREATE TABLE achievements (
  player_id INTEGER NOT NULL REFERENCES players(id),
  key TEXT NOT NULL,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  earned TEXT NOT NULL,
  seen INTEGER NOT NULL DEFAULT 0, -- 1 once the page has told the player
  PRIMARY KEY (player_id, key)
);
`

// eggHonours tells the Hall of Fame how many a player found, never which ones.
func eggHonours(s *Store, edition int64) ([]honour, error) {
	return query(s, func(r *sql.Rows, h *honour) error {
		h.Kind = "badge"
		return r.Scan(&h.Player.ID, &h.Player.Name, &h.Player.Clan, &h.Player.Photo, &h.Count)
	}, `SELECT p.id, p.name, p.clan, p.photo_version, COUNT(*) FROM achievements a JOIN players p ON p.id = a.player_id
		WHERE a.edition_id = ? GROUP BY p.id ORDER BY COUNT(*) DESC, p.name_key`, edition)
}

func init() { honourSources = append(honourSources, eggHonours) }

type eggText struct {
	Icon  string    `json:"icon"`
	Title [5]string `json:"title"`
	Text  [5]string `json:"text"`
}

//go:embed eggs.json
var eggsJSON []byte

var eggTexts = func() (out map[string]eggText) {
	if err := json.Unmarshal(eggsJSON, &out); err != nil {
		panic(err)
	}
	return out
}()

// eggFacts is what the rules look at.
type eggFacts struct {
	s       *Store
	p       *player
	edition *edition
	matches []match // of this edition
	now     time.Time
}

// count runs a query with the edition as ?1 and the player as ?2.
func (f *eggFacts) count(q string) (n int, err error) {
	err = f.s.db.QueryRow(q, f.edition.ID, f.p.ID).Scan(&n)
	return
}

type egg struct {
	key string
	// found is nil for something that a player finds in the page itself.
	found func(f *eggFacts) (bool, error)
}

func atLeast(n int, q string) func(*eggFacts) (bool, error) {
	return func(f *eggFacts) (bool, error) {
		got, err := f.count(q)
		return got >= n, err
	}
}

func inMatches(rule func(won []bool, played []match) bool) func(*eggFacts) (bool, error) {
	return func(f *eggFacts) (bool, error) {
		won, played := f.results()
		return rule(won, played), nil
	}
}

// results are the matches that the player really played, in order.
func (f *eggFacts) results() (won []bool, played []match) {
	mine := func(p player) bool { return p.ID == f.p.ID }
	for _, m := range f.matches {
		if m.Status == "done" && !m.Walkover && (slices.ContainsFunc(m.A, mine) || slices.ContainsFunc(m.B, mine)) {
			played = append(played, m)
		}
	}
	slices.SortStableFunc(played, func(x, y match) int { return strings.Compare(x.FinishedAt, y.FinishedAt) })
	for _, m := range played {
		won = append(won, slices.ContainsFunc(m.A, mine) == (m.Winner == "a"))
	}
	return won, played
}

// hasRun looks for these results right after each other.
func hasRun(won []bool, want ...bool) bool {
	for i := 0; i+len(want) <= len(won); i++ {
		if slices.Equal(won[i:i+len(want)], want) {
			return true
		}
	}
	return false
}

func (f *eggFacts) bingoRow() (bingoRow, error) {
	g, err := f.s.bingo(f.edition.ID)
	if err != nil || g.cards[f.p.ID] == nil {
		return bingoRow{}, err
	}
	return bingoScore(g.size, g.cards[f.p.ID]), nil
}

var eggList = []egg{
	{key: "logo"},
	{key: "ship"},
	{key: "retro"},
	{"night", func(f *eggFacts) (bool, error) {
		// The party ends in the night after its last day. That night still counts.
		day := f.now.AddDate(0, 0, -1).Format(time.DateOnly)
		return f.now.Hour() >= 3 && f.now.Hour() < 5 && day >= f.edition.From && day <= f.edition.To, nil
	}},
	{"noob", func(f *eggFacts) (bool, error) { return strings.EqualFold(f.p.Clan, "noob"), nil }},
	{"streak", inMatches(func(won []bool, _ []match) bool { return hasRun(won, true, true, true) })},
	{"comeback", inMatches(func(won []bool, _ []match) bool { return hasRun(won, false, false, false, true) })},
	{"keepgoing", inMatches(func(won []bool, _ []match) bool { return len(won) >= 5 && !slices.Contains(won, true) })},
	{"sweep", inMatches(func(won []bool, played []match) bool {
		for i, m := range played {
			if won[i] && m.BestOf >= 3 && min(m.ScoreA, m.ScoreB) == 0 && max(m.ScoreA, m.ScoreB) > 0 {
				return true
			}
		}
		return false
	})},
	// Spins that someone starts for themselves do not count.
	{"wheel", atLeast(2, `SELECT COUNT(*) FROM draw_entries e JOIN draws d ON d.id = e.draw_id
		WHERE d.edition_id = ?1 AND d.kind = 'pick' AND e.grp = 1 AND e.player_id = ?2 AND d.player_id IS NOT ?2`)},
	{"hungry", atLeast(3, `SELECT COUNT(DISTINCT l.round_id) FROM food_lines l JOIN food_rounds r ON r.id = l.round_id
		WHERE r.edition_id = ?1 AND l.player_id = ?2`)},
	{"bingo", func(f *eggFacts) (bool, error) { row, err := f.bingoRow(); return row.Bingo != "", err }},
	{"fullcard", func(f *eggFacts) (bool, error) { row, err := f.bingoRow(); return row.Full != "", err }},
	{"witness", atLeast(5, "SELECT COUNT(*) FROM bingo_cells WHERE edition_id = ?1 AND witness_id = ?2 AND marked <> ''")},
	{"photo", atLeast(3, `SELECT COALESCE(MAX(n), 0) FROM (SELECT COUNT(*) AS n FROM album_reactions r JOIN album_items i ON i.id = r.item_id
		WHERE i.edition_id = ?1 AND i.player_id = ?2 AND r.player_id <> ?2 GROUP BY i.id)`)},
}

type foundEgg struct {
	Key     string `json:"key"`
	Edition string `json:"edition"`
	Earned  string `json:"earned"`
	Fresh   bool   `json:"fresh"`
	eggText
}

func (s *Store) foundEggs(who int64) ([]foundEgg, error) {
	list, err := query(s, func(r *sql.Rows, x *foundEgg) error {
		var seen bool
		err := r.Scan(&x.Key, &x.Edition, &x.Earned, &seen)
		x.Fresh, x.eggText = !seen, eggTexts[x.Key]
		return err
	}, "SELECT a.key, e.name, a.earned, a.seen FROM achievements a JOIN editions e ON e.id = a.edition_id WHERE a.player_id = ? ORDER BY a.earned DESC, a.key", who)
	// One that a later version no longer has, stays out of the list.
	return slices.DeleteFunc(list, func(x foundEgg) bool { return x.Icon == "" }), err
}

func (s *Store) foundEgg(edition, who int64, key string) error {
	_, err := s.db.Exec("INSERT INTO achievements (player_id, key, edition_id, earned) VALUES (?,?,?,?) ON CONFLICT DO NOTHING", who, key, edition, now())
	return err
}

// eggs gives a player what they have found, after a look at what is new.
func (a *App) eggs(p *player, e *edition, matches []match) (map[string]any, error) {
	found, err := a.store.foundEggs(p.ID)
	if err != nil {
		return nil, err
	}
	takesPart := false
	if e != nil {
		people, err := a.store.participants(e.ID)
		if err != nil {
			return nil, err
		}
		takesPart = slices.ContainsFunc(people, func(x player) bool { return x.ID == p.ID })
	}
	if takesPart {
		f := &eggFacts{a.store, p, e, matches, time.Now()}
		added := false
		for _, x := range eggList {
			if x.found == nil || slices.ContainsFunc(found, func(have foundEgg) bool { return have.Key == x.key }) {
				continue
			}
			ok, err := x.found(f)
			if err != nil {
				return nil, err
			}
			if ok {
				if err := a.store.foundEgg(e.ID, p.ID, x.key); err != nil {
					return nil, err
				}
				added = true
			}
		}
		if added {
			if found, err = a.store.foundEggs(p.ID); err != nil {
				return nil, err
			}
		}
	}
	return map[string]any{"total": len(eggList), "found": found}, nil
}

// claimEgg is for what someone finds in the page itself. The server cannot
// see whether they really did, so nothing else may depend on it.
func (a *App) claimEgg(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Key string `json:"key"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !slices.ContainsFunc(eggList, func(x egg) bool { return x.key == in.Key && x.found == nil }) {
		return bad("bad_request")
	}
	if !a.toolPosts.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	if err := a.store.foundEgg(e.ID, p.ID, in.Key); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true}) // nobody else has to know
}

func (a *App) eggsSeen(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Keys []string `json:"keys"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.Keys) > len(eggList) {
		return bad("bad_request")
	}
	for _, k := range in.Keys {
		if _, err := a.store.db.Exec("UPDATE achievements SET seen = 1 WHERE player_id = ? AND key = ?", p.ID, k); err != nil {
			return err
		}
	}
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) eggRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/eggs", a.player(a.claimEgg))
	mux.HandleFunc("POST /api/eggs/seen", a.player(a.eggsSeen))
}

func deleteEggsOf(tx *sql.Tx, id int64) error {
	_, err := tx.Exec("DELETE FROM achievements WHERE player_id = ?", id)
	return err
}
