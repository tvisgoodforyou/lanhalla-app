package server

import (
	"cmp"
	"slices"
)

const pointsPerWin = 3

// ladder ranks players by points. A gameID of 0 counts every game. Players with
// the same points share a place. A win because the other side stopped does not
// count: nobody played. The extras are points that do not come from matches.
func ladder(players []player, matches []match, gameID int64, extras ...ladderExtra) []ladderRow {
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
	for _, x := range extras {
		if r := byID[x.player]; r != nil && (gameID == 0 || x.game == gameID) {
			r.Points += x.points
		}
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
