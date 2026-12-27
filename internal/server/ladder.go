package server

import (
	"cmp"
	"slices"
)

const pointsPerWin = 3

// ladder ranks players by points. A gameID of 0 counts every game. Players with
// the same points share a place. A win because the other side stopped does not
// count: nobody played.
func ladder(players []player, matches []match, gameID int64) []ladderRow {
	byID := map[int64]*ladderRow{}
	rows := make([]*ladderRow, 0, len(players))
	for _, p := range players {
		r := &ladderRow{ID: p.ID, Name: p.Name, Clan: p.Clan, Photo: p.Photo, Deleted: p.Deleted}
		byID[p.ID] = r
		rows = append(rows, r)
	}
	for _, m := range matches {
		if m.Status != "done" || m.Walkover || (gameID != 0 && m.GameID != gameID) {
			continue
		}
		count := func(side []player, won bool) {
			for _, p := range side {
				if r := byID[p.ID]; r != nil {
					r.Played++
					if won {
						r.Won++
						r.Points += pointsPerWin
					}
				}
			}
		}
		count(m.A, m.Winner == "a")
		count(m.B, m.Winner == "b")
	}
	// The input is sorted by name, and a stable sort keeps that for ties.
	slices.SortStableFunc(rows, func(x, y *ladderRow) int { return cmp.Compare(y.Points, x.Points) })
	out := make([]ladderRow, len(rows))
	for i, r := range rows {
		r.Pos = i + 1
		if i > 0 && out[i-1].Points == r.Points {
			r.Pos = out[i-1].Pos
		}
		out[i] = *r
	}
	return out
}
