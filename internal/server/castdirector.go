package server

import (
	"database/sql"
	"slices"
	"time"
)

const (
	castMinTurn = 5
	castMaxTurn = 600
)

// castDirector decides who is shown. Only players who are sending count.
type castDirector struct {
	online []int64 // sorted
	pins   []int64 // chosen by an admin
	shown  []int64 // from left to right
	since  time.Time
}

// castMatch is a match that is being played, as the players of each side.
type castMatch struct{ a, b []int64 }

// step picks who is shown now. Players of a match that is being played go
// first, one of each side when there is room for two. Otherwise everyone who is
// sending takes turns. A player who stops is replaced at once.
func (d *castDirector) step(online []int64, matches []castMatch, two bool, turn time.Duration, now time.Time) (changed bool) {
	slices.Sort(online)
	d.online = online
	live := func(ids []int64) []int64 {
		out := []int64{}
		for _, id := range ids {
			if slices.Contains(online, id) {
				out = append(out, id)
			}
		}
		return out
	}
	left, right := online, online
	for _, m := range matches {
		if a, b := live(m.a), live(m.b); len(a)+len(b) > 0 {
			left = append(a, b...)
			right = left
			if two && len(a) > 0 && len(b) > 0 {
				left, right = a, b
			}
			break
		}
	}
	next := []int64{}
	if pins := live(d.pins); two && len(pins) == 1 {
		// The pinned player stays, and the others take turns at the other side.
		right = without(right, pins[0])
		if len(right) == 0 {
			right = without(online, pins[0])
		}
		next = d.fill(pins, right, turn, now)
	} else if len(pins) > 0 {
		next = pins
		if !two {
			next = pins[:1]
		}
	} else {
		next = d.fill(left, nil, turn, now)
		if two && len(next) > 0 {
			next = d.fill(left, right, turn, now)
		}
	}
	if slices.Equal(next, d.shown) {
		return false
	}
	d.shown, d.since = next, now
	return true
}

func without(ids []int64, id int64) []int64 {
	return slices.DeleteFunc(slices.Clone(ids), func(x int64) bool { return x == id })
}

// fill takes one player from left, and one other from right unless that is nil.
func (d *castDirector) fill(left, right []int64, turn time.Duration, now time.Time) []int64 {
	over := now.Sub(d.since) >= turn
	was := func(i int) int64 {
		if i < len(d.shown) {
			return d.shown[i]
		}
		return 0
	}
	if right == nil {
		return after(left, was(0), over)
	}
	if slices.Equal(left, right) { // one group: the next two, after the last one
		if len(left) <= 2 {
			return slices.Clone(left)
		}
		if !over && len(d.shown) == 2 && slices.Contains(left, was(0)) && slices.Contains(left, was(1)) {
			return d.shown
		}
		if !over { // someone just stopped or joined: keep who is still there
			for _, id := range d.shown {
				if slices.Contains(left, id) {
					return append([]int64{id}, after(without(left, id), id, true)...)
				}
			}
		}
		first := after(left, was(1), true)
		return append(first, after(without(left, first[0]), first[0], true)...)
	}
	first := after(left, was(0), over)
	if len(first) == 0 {
		return after(right, was(1), over)
	}
	return append(first, after(without(right, first[0]), was(1), over)...)
}

// after stays with a player, or takes the next one when the turn is over or
// the player is gone.
func after(ids []int64, id int64, over bool) []int64 {
	if len(ids) == 0 {
		return []int64{}
	}
	i := slices.Index(ids, id)
	if i >= 0 && !over {
		return []int64{id}
	}
	if i < 0 {
		// The first one with a higher number, so that everyone gets a turn.
		i = slices.IndexFunc(ids, func(x int64) bool { return x > id }) - 1
		if i < -1 {
			i = -1
		}
	}
	return []int64{ids[(i+1)%len(ids)]}
}

// castMatches returns the matches that are being played, first the one that
// the organiser picked for OBS.
func (s *Store) castMatches() ([]castMatch, error) {
	type row struct {
		match, player int64
		side          string
	}
	rows, err := query(s, func(r *sql.Rows, x *row) error { return r.Scan(&x.match, &x.side, &x.player) },
		`SELECT m.id, mp.side, mp.player_id FROM matches m JOIN match_players mp ON mp.match_id = m.id JOIN editions e ON e.id = m.edition_id
		WHERE e.active = 1 AND m.status IN ('live','reported') ORDER BY m.on_stream DESC, m.id, mp.player_id`)
	out, last := []castMatch{}, int64(0)
	for _, x := range rows {
		if x.match != last {
			out, last = append(out, castMatch{}), x.match
		}
		if m := &out[len(out)-1]; x.side == "a" {
			m.a = append(m.a, x.player)
		} else {
			m.b = append(m.b, x.player)
		}
	}
	return out, err
}
