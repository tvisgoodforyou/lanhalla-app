package server

import (
	"cmp"
	"net/http"
	"slices"
	"time"
)

func (a *App) hallRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/hall", a.player(func(w http.ResponseWriter, r *http.Request, _ *player) error { return a.hall(w, r) }))
	mux.HandleFunc("GET /api/editions/{id}", a.player(func(w http.ResponseWriter, r *http.Request, _ *player) error { return a.oneEdition(w, r) }))
	mux.HandleFunc("GET /api/admin/editions/{id}", a.admin(a.oneEdition))
}

type cup struct {
	Name    string   `json:"name"`
	Game    string   `json:"game"`
	Winners []player `json:"winners"`
}

// hallEdition is what the Hall of Fame keeps of one edition.
type hallEdition struct {
	edition
	Over      bool        `json:"over"`      // the last day has passed, or the next edition has started
	Champions []player    `json:"champions"` // more than one when they have the same points
	Ladder    []ladderRow `json:"ladder"`
	Cups      []cup       `json:"cups"`
	Honours   []honour    `json:"honours"`
	Matches   int         `json:"matches"`
	Photos    int         `json:"photos"`
}

// hallRow is a player over all editions together.
type hallRow struct {
	ladderRow
	Editions int `json:"editions"`
	Titles   int `json:"titles"` // won the ladder of an edition
	Cups     int `json:"cups"`   // won a tournament
}

// everyoneIn gives the players of an edition, and also the deleted ones who
// played a match or got points in another way. So a place in an old ladder never
// moves to someone else.
func everyoneIn(players, all []player, matches []match, extras []ladderExtra) []player {
	in := map[int64]bool{}
	for _, p := range players {
		in[p.ID] = true
	}
	for _, m := range matches {
		if m.Status == "done" {
			for _, p := range slices.Concat(m.A, m.B) {
				in[p.ID] = true
			}
		}
	}
	for _, x := range extras {
		in[x.player] = true
	}
	return slices.DeleteFunc(slices.Clone(all), func(p player) bool { return !in[p.ID] })
}

func (a *App) hallEdition(o org, e edition, all []player, today string) (*hallEdition, error) {
	h := &hallEdition{edition: e, Over: !e.Active || today > e.To, Champions: []player{}, Cups: []cup{}, Honours: []honour{}}
	h.Announcement = ""
	players, err := a.store.participants(e.ID)
	if err != nil {
		return nil, err
	}
	matches, err := a.store.matches(e.ID)
	if err != nil {
		return nil, err
	}
	trials, err := a.store.trials(e.ID)
	if err != nil {
		return nil, err
	}
	extras := trialPoints(trials)
	everyone := everyoneIn(players, all, matches, extras)
	h.Ladder = ladder(everyone, matches, 0, extras...)
	for _, m := range matches {
		if m.Status == "done" && !m.Walkover {
			h.Matches++
		}
	}
	if h.Over {
		for _, r := range h.Ladder {
			if r.Pos == 1 && r.Points > 0 {
				i := slices.IndexFunc(everyone, func(p player) bool { return p.ID == r.ID })
				h.Champions = append(h.Champions, everyone[i])
			}
		}
	}
	tours := []tournamentView{}
	if !o.off("tournaments") {
		if tours, err = a.store.tournaments(e.ID); err != nil {
			return nil, err
		}
	}
	for _, t := range tours {
		if team := t.team(t.Champion); team != nil {
			h.Cups = append(h.Cups, cup{t.Name, t.Game, team.Players})
		}
	}
	for _, source := range honourSources {
		list, err := source(a.store, e.ID)
		if err != nil {
			return nil, err
		}
		h.Honours = append(h.Honours, list...)
	}
	if !o.off("album") {
		h.Photos, err = a.store.photosIn(e.ID)
	}
	return h, err
}

// allTime adds up all editions. Deleted players are left out.
func allTime(all []player, editions []*hallEdition, today string) []hallRow {
	byID := map[int64]*hallRow{}
	rows := []*hallRow{}
	for _, p := range all {
		if !p.Deleted {
			r := &hallRow{ladderRow: ladderRow{ID: p.ID, Name: p.Name, Clan: p.Clan, Photo: p.Photo}}
			byID[p.ID] = r
			rows = append(rows, r)
		}
	}
	for _, e := range editions {
		for _, l := range e.Ladder {
			if r := byID[l.ID]; r != nil && (e.Over || today >= e.From || l.Played > 0 || l.Points > 0) {
				r.Editions++
				r.Played += l.Played
				r.Won += l.Won
				r.Points += l.Points
			}
		}
		for _, p := range e.Champions {
			if r := byID[p.ID]; r != nil {
				r.Titles++
			}
		}
		for _, c := range e.Cups {
			for _, p := range c.Winners {
				if r := byID[p.ID]; r != nil {
					r.Cups++
				}
			}
		}
	}
	rows = slices.DeleteFunc(rows, func(r *hallRow) bool { return r.Editions == 0 })
	slices.SortStableFunc(rows, func(x, y *hallRow) int { return cmp.Compare(y.Points, x.Points) })
	out := make([]hallRow, len(rows))
	for i, r := range rows {
		r.Pos = i + 1
		if i > 0 && out[i-1].Points == r.Points {
			r.Pos = out[i-1].Pos
		}
		out[i] = *r
	}
	return out
}

func (a *App) hall(w http.ResponseWriter, _ *http.Request) error {
	o, err := a.store.org()
	if err != nil {
		return err
	}
	editions, err := a.store.editions()
	if err != nil {
		return err
	}
	all, err := a.store.players(true)
	if err != nil {
		return err
	}
	today := time.Now().Format(time.DateOnly)
	list := make([]*hallEdition, len(editions))
	for i, e := range editions {
		if list[i], err = a.hallEdition(o, e, all, today); err != nil {
			return err
		}
	}
	return writeJSON(w, http.StatusOK, map[string]any{"editions": list, "players": allTime(all, list, today)})
}

// oneEdition gives the results of one edition, also of an old one.
func (a *App) oneEdition(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	e, err := a.store.editionByID(id)
	if err != nil {
		return err
	}
	e.Announcement = ""
	o, err := a.store.org()
	if err != nil {
		return err
	}
	out, err := a.results(o, e, true)
	if err != nil {
		return err
	}
	photos := 0
	if !o.off("album") {
		if photos, err = a.store.photosIn(e.ID); err != nil {
			return err
		}
	}
	out["photos"] = photos
	return writeJSON(w, http.StatusOK, out)
}

func (s *Store) photosIn(edition int64) (n int, err error) {
	err = s.db.QueryRow("SELECT COUNT(*) FROM album_items WHERE edition_id = ?", edition).Scan(&n)
	return
}

// results are the matches of an edition and what follows from them.
func (a *App) results(o org, e *edition, withDeleted bool) (map[string]any, error) {
	players, games, matches, tournaments, trials := []player{}, []game{}, []match{}, []tournamentView{}, []trial{}
	var err error
	if e != nil {
		if players, err = a.store.participants(e.ID); err != nil {
			return nil, err
		}
		if games, err = a.store.games(e.ID); err != nil {
			return nil, err
		}
		if matches, err = a.store.matches(e.ID); err != nil {
			return nil, err
		}
		if !o.off("tournaments") {
			if tournaments, err = a.store.tournaments(e.ID); err != nil {
				return nil, err
			}
		}
		if trials, err = a.store.trials(e.ID); err != nil {
			return nil, err
		}
	}
	extras := trialPoints(trials)
	if o.off("trials") {
		trials = []trial{}
	}
	if withDeleted {
		all, err := a.store.players(true)
		if err != nil {
			return nil, err
		}
		players = everyoneIn(players, all, matches, extras)
	}
	ladders := map[int64][]ladderRow{0: ladder(players, matches, 0, extras...)}
	for _, g := range games {
		ladders[g.ID] = ladder(players, matches, g.ID, extras...)
	}
	return map[string]any{"edition": e, "games": games, "matches": matches, "ladders": ladders, "tournaments": tournaments,
		"trials": trials, "trialPoints": len(extras) > 0}, nil
}
