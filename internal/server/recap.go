package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The recap looks back on one edition: results, awards, photos and blunders.
// The organiser can save it as a file and pass that on, so it may end up with
// anyone. That is why:
//   - names, photos and blunders only go along when an admin picked them;
//   - a player can stay out of it, and that wins from what an admin picks;
//   - it never holds chats, the place, captions, or who has achievements.
//
// Every page, the big screen and the file show what buildRecap makes. It is
// made again each time, so what is deleted, reported or turned off is gone.

const (
	maxRecapPhotos = 40 // the file has to stay small enough to send
	maxRecapPick   = 1000
	recapLadder    = 10
)

// recapTables is part of the migrations: never change it once released.
const recapTables = `
CREATE TABLE recaps (
  edition_id INTEGER PRIMARY KEY REFERENCES editions(id),
  open INTEGER NOT NULL DEFAULT 0,      -- the players can see it
  on_screen INTEGER NOT NULL DEFAULT 0, -- it is on the big screen now
  stats INTEGER NOT NULL DEFAULT 0      -- the funny statistics go along
);
CREATE TABLE recap_players ( -- whose name goes along
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  player_id INTEGER NOT NULL REFERENCES players(id),
  PRIMARY KEY (edition_id, player_id)
);
CREATE TABLE recap_photos (item_id INTEGER PRIMARY KEY REFERENCES album_items(id) ON DELETE CASCADE);
CREATE TABLE recap_blunders (post_id INTEGER PRIMARY KEY REFERENCES shame_posts(id) ON DELETE CASCADE);
CREATE TABLE recap_off (player_id INTEGER PRIMARY KEY REFERENCES players(id)); -- who stays out of it
`

func init() {
	editionClosers = append(editionClosers, func(tx *sql.Tx, _ int64) error {
		_, err := tx.Exec("UPDATE recaps SET on_screen = 0")
		return err
	})
}

func (a *App) recapRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/recap", a.player(a.playerRecap))
	mux.HandleFunc("PUT /api/recap/off", a.player(a.recapOff))
	mux.HandleFunc("GET /api/admin/recap", a.admin(a.adminRecap))
	mux.HandleFunc("PUT /api/admin/recap", a.admin(a.changeRecap))
	mux.HandleFunc("GET /api/screen/recap/{id}", a.wrap(a.screenRecapPhoto))
}

// recapWho is a player in the recap. Without a name it is just "a player".
type recapWho struct {
	Name string `json:"name"`
	Clan string `json:"clan,omitempty"`
}

type recapRow struct {
	recapWho
	Pos    int `json:"pos"`
	Points int `json:"points"`
}

type recapWin struct {
	Name    string     `json:"name"`
	Preset  string     `json:"preset,omitempty"` // the page translates its name
	Winners []recapWho `json:"winners"`
}

type recapStat struct {
	Kind    string     `json:"kind"`
	N       int        `json:"n"`
	Players []recapWho `json:"players"`
}

type recapBlunder struct {
	About recapWho `json:"about"`
	Text  string   `json:"text"`
}

type recapPhoto struct {
	ID     int64  `json:"id"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Src    string `json:"src,omitempty"` // for the big screen
}

type recap struct {
	Name      string         `json:"name"`
	From      string         `json:"from"`
	To        string         `json:"to"`
	Over      bool           `json:"over"`
	Players   int            `json:"players"`
	Matches   int            `json:"matches"`
	Photos    int            `json:"photoCount"`
	Champions []recapWho     `json:"champions"`
	Ladder    []recapRow     `json:"ladder"`
	Games     []recapWin     `json:"games"` // the best of each game, when there is more than one
	Cups      []recapWin     `json:"cups"`
	Trials    []recapWin     `json:"trials"`
	Fun       []recapWin     `json:"fun"` // the quiz and the predictions
	Awards    []recapWin     `json:"awards"`
	Stats     []recapStat    `json:"stats"`
	Blunders  []recapBlunder `json:"blunders"`
	Pictures  []recapPhoto   `json:"photos"`
}

// recapChoice is a line that an admin can pick. Why tells what is in the way.
type recapChoice struct {
	ID     int64  `json:"id"`
	Player player `json:"player"`
	Text   string `json:"text,omitempty"`
	On     bool   `json:"on"`
	Why    string `json:"why,omitempty"` // "off", "name" or "mention"
}

type recapState struct {
	Open     bool `json:"open"`
	OnScreen bool `json:"onScreen"`
	Stats    bool `json:"stats"`
}

func (s *Store) recapState(edition int64) (r recapState, err error) {
	err = s.db.QueryRow("SELECT open, on_screen, stats FROM recaps WHERE edition_id = ?", edition).Scan(&r.Open, &r.OnScreen, &r.Stats)
	if err == sql.ErrNoRows {
		err = nil
	}
	return
}

// recapNames lists who took part, and whose name goes along.
func (s *Store) recapNames(edition int64) ([]recapChoice, error) {
	return query(s, func(r *sql.Rows, x *recapChoice) error {
		var off bool
		if err := r.Scan(&x.ID, &x.Player.Name, &x.Player.Clan, &x.Player.Photo, &x.On, &off); err != nil {
			return err
		}
		x.Player.ID = x.ID
		if off {
			x.On, x.Why = false, "off"
		}
		return nil
	}, `SELECT p.id, p.name, p.clan, p.photo_version,
		EXISTS (SELECT 1 FROM recap_players r WHERE r.edition_id = ep.edition_id AND r.player_id = p.id),
		EXISTS (SELECT 1 FROM recap_off o WHERE o.player_id = p.id)
		FROM edition_players ep JOIN players p ON p.id = ep.player_id WHERE ep.edition_id = ? AND p.deleted = 0 ORDER BY p.name_key, p.id`, edition)
}

// recapBlunders lists the Wall of Shame of an edition, the funniest first. A
// blunder needs the name of whoever it is about, and may not mention someone
// whose name stays out.
func (s *Store) recapBlunders(edition int64, names []recapChoice) ([]recapChoice, error) {
	list, err := query(s, func(r *sql.Rows, x *recapChoice) error {
		return r.Scan(&x.ID, &x.Text, &x.On, &x.Player.ID, &x.Player.Name, &x.Player.Clan, &x.Player.Photo)
	}, `SELECT s.id, s.text, EXISTS (SELECT 1 FROM recap_blunders b WHERE b.post_id = s.id), p.id, p.name, p.clan, p.photo_version
		FROM shame_posts s JOIN players p ON p.id = s.about_id WHERE s.edition_id = ? AND s.about_id NOT IN (SELECT player_id FROM shame_off)
		ORDER BY (SELECT COUNT(*) FROM shame_laughs l WHERE l.post_id = s.id) DESC, s.id DESC`, edition)
	for i := range list {
		x := &list[i]
		if !slices.ContainsFunc(names, func(n recapChoice) bool { return n.On && n.ID == x.Player.ID }) {
			x.Why = "name"
		} else if slices.ContainsFunc(names, func(n recapChoice) bool { return !n.On && mentions(x.Text, n.Player.Name) }) {
			x.Why = "mention"
		}
	}
	return list, err
}

// mentions tells whether a name is in a text as a word of its own.
func mentions(text, name string) bool {
	text, name = strings.ToLower(text), strings.ToLower(name)
	letter := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for from := 0; name != ""; {
		i := strings.Index(text[from:], name)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(name)
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[end:])
		if !letter(before) && !letter(after) {
			return true
		}
		_, size := utf8.DecodeRuneInString(text[start:])
		from = start + size
	}
	return false
}

// recapPhotoOK says which items may go along at all. A video does not fit in
// the file, and what someone reported waits until the organiser has looked.
const recapPhotoOK = ` i.kind <> 'video' AND NOT EXISTS (SELECT 1 FROM album_reports r WHERE r.item_id = i.id)
	AND i.player_id NOT IN (SELECT player_id FROM recap_off) `

func (s *Store) recapPhotos(edition int64) ([]recapPhoto, error) {
	return query(s, func(r *sql.Rows, x *recapPhoto) error { return r.Scan(&x.ID, &x.Width, &x.Height) },
		"SELECT i.id, i.width, i.height FROM recap_photos p JOIN album_items i ON i.id = p.item_id WHERE i.edition_id = ? AND"+recapPhotoOK+"ORDER BY i.id LIMIT ?", edition, maxRecapPhotos)
}

func (a *App) buildRecap(o org, e edition) (*recap, error) {
	out := &recap{Name: e.Name, From: e.From, To: e.To, Over: !e.Active || time.Now().Format(time.DateOnly) > e.To,
		Champions: []recapWho{}, Ladder: []recapRow{}, Games: []recapWin{}, Cups: []recapWin{}, Trials: []recapWin{}, Fun: []recapWin{}, Awards: []recapWin{},
		Stats: []recapStat{}, Blunders: []recapBlunder{}, Pictures: []recapPhoto{}}
	state, err := a.store.recapState(e.ID)
	if err != nil {
		return nil, err
	}
	names, err := a.store.recapNames(e.ID)
	if err != nil {
		return nil, err
	}
	named := map[int64]recapWho{}
	for _, n := range names {
		if n.On {
			named[n.ID] = recapWho{n.Player.Name, n.Player.Clan}
		}
	}
	people := func(list []player) []recapWho {
		who := []recapWho{}
		for _, p := range list {
			who = append(who, named[p.ID])
		}
		return who
	}
	first := func(rows []ladderRow) []recapWho {
		who := []recapWho{}
		for _, r := range rows {
			if r.Pos == 1 && r.Points > 0 {
				who = append(who, named[r.ID])
			}
		}
		return who
	}

	res, err := a.results(o, &e, true)
	if err != nil {
		return nil, err
	}
	matches, ladders := res["matches"].([]match), res["ladders"].(map[int64][]ladderRow)
	out.Players = len(ladders[0])
	for _, m := range matches {
		if m.Status == "done" && !m.Walkover {
			out.Matches++
		}
	}
	for _, r := range ladders[0] {
		if r.Points > 0 && len(out.Ladder) < recapLadder {
			out.Ladder = append(out.Ladder, recapRow{named[r.ID], r.Pos, r.Points})
		}
	}
	if out.Over {
		out.Champions = first(ladders[0])
	}
	for _, g := range res["games"].([]game) {
		if who := first(ladders[g.ID]); len(who) > 0 {
			out.Games = append(out.Games, recapWin{Name: g.Name, Winners: who})
		}
	}
	if len(out.Games) < 2 {
		out.Games = []recapWin{} // the same as the ladder
	}
	for _, t := range res["tournaments"].([]tournamentView) {
		if team := t.team(t.Champion); team != nil {
			out.Cups = append(out.Cups, recapWin{Name: t.Name, Winners: people(team.Players)})
		}
	}
	for _, t := range res["trials"].([]trial) { // empty when the part is off
		who := []player{}
		for _, x := range t.Times {
			if x.Pos == 1 {
				who = append(who, x.Player)
			}
		}
		if t.Closed != "" && len(who) > 0 {
			out.Trials = append(out.Trials, recapWin{Name: t.Game + ": " + t.Track, Winners: people(who)})
		}
	}
	fun := func(kind string, who []player) {
		if len(who) > 0 && len(who) <= maxTied {
			out.Fun = append(out.Fun, recapWin{Preset: kind, Winners: people(who)})
		}
	}
	if !o.off("quiz") {
		q, err := a.store.quiz(e.ID, 0)
		if err != nil {
			return nil, err
		}
		who := []player{}
		for _, r := range q.Standing {
			if q.Phase == "done" && r.Pos == 1 && r.Points > 0 {
				who = append(who, r.Player)
			}
		}
		fun("quiz", who)
	}
	if !o.off("guesses") && out.Over {
		ranking, err := a.store.guessRanking(e.ID)
		if err != nil {
			return nil, err
		}
		who := []player{}
		for _, r := range ranking {
			if r.Pos == 1 && r.Right > 0 {
				who = append(who, r.player)
			}
		}
		fun("guesses", who)
	}
	if !o.off("awards") {
		wins, err := a.store.awardWinners(e.ID) // only what was shown to everyone
		if err != nil {
			return nil, err
		}
		for _, x := range wins {
			if len(x.Winners) > 0 {
				out.Awards = append(out.Awards, recapWin{x.Title, x.Preset, people(x.Winners)})
			}
		}
	}
	if !o.off("shame") {
		if state.Stats {
			stats, _, _, err := a.shameRecords(o, e.ID)
			if err != nil {
				return nil, err
			}
			for _, s := range stats {
				if !slices.ContainsFunc(s.Players, func(p player) bool { return named[p.ID].Name == "" }) {
					out.Stats = append(out.Stats, recapStat{s.Kind, s.N, people(s.Players)})
				}
			}
		}
		posts, err := a.store.recapBlunders(e.ID, names)
		if err != nil {
			return nil, err
		}
		for _, x := range posts {
			if x.On && x.Why == "" {
				out.Blunders = append(out.Blunders, recapBlunder{named[x.Player.ID], x.Text})
			}
		}
	}
	if !o.off("album") {
		if out.Photos, err = a.store.photosIn(e.ID); err != nil {
			return nil, err
		}
		if out.Pictures, err = a.store.recapPhotos(e.ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ---------- players ----------

func (s *Store) openRecaps() ([]edition, error) {
	return query(s, scanEdition, editionColumns+" WHERE id IN (SELECT edition_id FROM recaps WHERE open = 1) ORDER BY date_from DESC, id DESC")
}

// playerRecap shows the recap that the page asks for, or else the latest one.
func (a *App) playerRecap(w http.ResponseWriter, r *http.Request, p *player) error {
	open, err := a.store.openRecaps()
	if err != nil {
		return err
	}
	type small struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	list := []small{}
	for _, e := range open {
		list = append(list, small{e.ID, e.Name})
	}
	out := map[string]any{"list": list, "edition": 0, "recap": nil}
	if len(open) > 0 {
		id, _ := strconv.ParseInt(r.URL.Query().Get("edition"), 10, 64)
		i := max(0, slices.IndexFunc(open, func(e edition) bool { return e.ID == id }))
		o, err := a.store.org()
		if err != nil {
			return err
		}
		out["edition"] = open[i].ID
		if out["recap"], err = a.buildRecap(o, open[i]); err != nil {
			return err
		}
	}
	var off bool
	if err := a.store.db.QueryRow("SELECT EXISTS (SELECT 1 FROM recap_off WHERE player_id = ?)", p.ID).Scan(&off); err != nil {
		return err
	}
	out["off"] = off
	return writeJSON(w, http.StatusOK, out)
}

// recapOff keeps the name, the photos and the blunders of a player out of every
// recap, whatever an admin picks.
func (a *App) recapOff(w http.ResponseWriter, r *http.Request, p *player) error {
	on, err := a.readOn(w, r, p)
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		if !on {
			_, err := tx.Exec("DELETE FROM recap_off WHERE player_id = ?", p.ID)
			return err
		}
		if err := deleteRecapOf(tx, p.ID); err != nil { // whoever comes back is picked again
			return err
		}
		_, err := tx.Exec("INSERT INTO recap_off (player_id) VALUES (?)", p.ID)
		return err
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

func deleteRecapOf(tx *sql.Tx, id int64) error {
	for _, table := range []string{"recap_players", "recap_off"} {
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE player_id = ?", id); err != nil {
			return err
		}
	}
	return nil
}

// ---------- organiser ----------

func (a *App) adminRecap(w http.ResponseWriter, r *http.Request) error {
	e, err := a.albumEdition(r) // the one that the page asks for, or the active one
	if err != nil {
		return err
	}
	o, err := a.store.org()
	if err != nil {
		return err
	}
	state, err := a.store.recapState(e.ID)
	if err != nil {
		return err
	}
	names, err := a.store.recapNames(e.ID)
	if err != nil {
		return err
	}
	type pick struct {
		ID int64 `json:"id"`
		On bool  `json:"on"`
	}
	photos, blunders := []pick{}, []recapChoice{}
	if !o.off("album") { // the ones that people liked most first
		photos, err = query(a.store, func(r *sql.Rows, x *pick) error { return r.Scan(&x.ID, &x.On) },
			`SELECT i.id, EXISTS (SELECT 1 FROM recap_photos p WHERE p.item_id = i.id) AS chosen FROM album_items i WHERE i.edition_id = ? AND`+recapPhotoOK+
				`ORDER BY (SELECT COUNT(*) FROM album_reactions x WHERE x.item_id = i.id) DESC, i.id DESC LIMIT ?`, e.ID, maxRecapPick)
		if err != nil {
			return err
		}
	}
	if !o.off("shame") {
		if blunders, err = a.store.recapBlunders(e.ID, names); err != nil {
			return err
		}
	}
	made, err := a.buildRecap(o, *e)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"edition": e.ID, "state": state, "names": names, "photos": photos, "blunders": blunders,
		"shame": !o.off("shame"), "maxPhotos": maxRecapPhotos, "recap": made})
}

// changeRecap flips one switch of the recap of an edition.
func (a *App) changeRecap(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Edition int64  `json:"edition"`
		What    string `json:"what"`
		ID      int64  `json:"id"` // of a name, photo or blunder
		On      bool   `json:"on"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	o, err := a.store.org()
	if err != nil {
		return err
	}
	if (in.What == "photo" && o.off("album")) || ((in.What == "blunder" || in.What == "stats") && o.off("shame")) {
		return fail(http.StatusForbidden, "part_off")
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var one int
		err := tx.QueryRow("SELECT 1 FROM editions WHERE id = ?", in.Edition).Scan(&one)
		if err == sql.ErrNoRows {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if column := map[string]string{"open": "open", "screen": "on_screen", "stats": "stats"}[in.What]; column != "" {
			if in.What == "screen" { // one at a time
				if _, err := tx.Exec("UPDATE recaps SET on_screen = 0"); err != nil {
					return err
				}
			}
			_, err := tx.Exec("INSERT INTO recaps (edition_id, "+column+") VALUES (?1, ?2) ON CONFLICT (edition_id) DO UPDATE SET "+column+" = excluded."+column, in.Edition, in.On)
			return err
		}
		if in.What == "everyone" {
			if _, err := tx.Exec("DELETE FROM recap_players WHERE edition_id = ?", in.Edition); err != nil || !in.On {
				return err
			}
			_, err := tx.Exec(`INSERT INTO recap_players SELECT ep.edition_id, p.id FROM edition_players ep JOIN players p ON p.id = ep.player_id
				WHERE ep.edition_id = ? AND p.deleted = 0 AND p.id NOT IN (SELECT player_id FROM recap_off)`, in.Edition)
			return err
		}
		q, ok := map[string][2]string{
			"name": {`INSERT INTO recap_players SELECT ep.edition_id, p.id FROM edition_players ep JOIN players p ON p.id = ep.player_id
				WHERE ep.edition_id = ?1 AND p.id = ?2 AND p.deleted = 0 AND p.id NOT IN (SELECT player_id FROM recap_off) ON CONFLICT DO NOTHING RETURNING 1`,
				"DELETE FROM recap_players WHERE edition_id = ?1 AND player_id = ?2"},
			"photo": {`INSERT INTO recap_photos SELECT i.id FROM album_items i WHERE i.edition_id = ?1 AND i.id = ?2 AND` + recapPhotoOK + `ON CONFLICT DO NOTHING RETURNING 1`,
				"DELETE FROM recap_photos WHERE item_id = (SELECT id FROM album_items WHERE edition_id = ?1 AND id = ?2)"},
			"blunder": {`INSERT INTO recap_blunders SELECT s.id FROM shame_posts s WHERE s.edition_id = ?1 AND s.id = ?2
				AND s.about_id NOT IN (SELECT player_id FROM shame_off UNION SELECT player_id FROM recap_off) ON CONFLICT DO NOTHING RETURNING 1`,
				"DELETE FROM recap_blunders WHERE post_id = (SELECT id FROM shame_posts WHERE edition_id = ?1 AND id = ?2)"},
		}[in.What]
		if !ok {
			return bad("bad_request")
		}
		if !in.On {
			_, err := tx.Exec(q[1], in.Edition, in.ID)
			return err
		}
		if in.What == "photo" {
			var n int
			if err := tx.QueryRow("SELECT COUNT(*) FROM recap_photos p JOIN album_items i ON i.id = p.item_id WHERE i.edition_id = ? AND i.id <> ? AND"+recapPhotoOK, in.Edition, in.ID).Scan(&n); err != nil {
				return err
			}
			if n >= maxRecapPhotos {
				return fail(http.StatusConflict, "recap_photos")
			}
		}
		// Nothing comes back when it is not there, may not go along, or was picked before.
		if err := tx.QueryRow(q[0], in.Edition, in.ID).Scan(&one); err != sql.ErrNoRows {
			return err
		}
		table := map[string]string{"name": "recap_players WHERE edition_id = ?1 AND player_id = ?2",
			"photo": "recap_photos WHERE ?1 > 0 AND item_id = ?2", "blunder": "recap_blunders WHERE ?1 > 0 AND post_id = ?2"}[in.What]
		if err := tx.QueryRow("SELECT 1 FROM "+table, in.Edition, in.ID).Scan(&one); err == sql.ErrNoRows {
			return errChanged
		} else if err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

// ---------- big screen ----------

// screenRecap gives the recap that is on the big screen, or nil.
func (a *App) screenRecap(o org) (*recap, error) {
	list, err := query(a.store, scanEdition, editionColumns+" WHERE id IN (SELECT edition_id FROM recaps WHERE on_screen = 1)")
	if err != nil || len(list) == 0 {
		return nil, err
	}
	out, err := a.buildRecap(o, list[0])
	if err != nil {
		return nil, err
	}
	var token string
	if err := a.store.db.QueryRow("SELECT screen_token FROM org").Scan(&token); err != nil {
		return nil, err
	}
	for i := range out.Pictures {
		p := &out.Pictures[i]
		p.Src = fmt.Sprintf("/api/screen/recap/%d?key=%s", p.ID, recapKey(token, p.ID))
	}
	return out, nil
}

func recapKey(token string, id int64) string {
	m := hmac.New(sha256.New, []byte(token))
	fmt.Fprintf(m, "recap %d", id)
	return hex.EncodeToString(m.Sum(nil))
}

// screenRecapPhoto works like screenAlbumFile, but only for the photos of the
// recap that is on the screen now.
func (a *App) screenRecapPhoto(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var token string
	if err := a.store.db.QueryRow("SELECT screen_token FROM org").Scan(&token); err != nil {
		return err
	}
	if token == "" || subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("key")), []byte(recapKey(token, id))) != 1 {
		return fail(http.StatusUnauthorized, "bad_link")
	}
	o, err := a.store.org()
	if err != nil {
		return err
	}
	if o.off("album") {
		return errNotFound
	}
	items, err := a.store.albumItems("i.id = ? AND i.id IN (SELECT item_id FROM recap_photos) AND i.edition_id IN (SELECT edition_id FROM recaps WHERE on_screen = 1) AND"+recapPhotoOK, 1, id)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return errNotFound
	}
	return a.sendAlbumFile(w, r, &items[0])
}
