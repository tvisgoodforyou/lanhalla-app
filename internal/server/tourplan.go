package server

import (
	"cmp"
	"slices"
	"time"
)

// This file holds the rules of a tournament: who plays whom, and when. It only
// calculates. Reading and saving is in tournament.go.

const (
	stageGroup = "group"
	stageKO    = "ko"
	stageThird = "third"

	timeLayout = "2006-01-02T15:04"
)

// A team that stops during the groups drops to the last place of its group. A
// team that stops later keeps its place, so that the knock-out stays as it is.
const (
	outNo = iota
	outInGroup
	outLater
)

type tourTeam struct {
	ID      int64    `json:"id"`
	Group   int      `json:"group"` // 1 is group A, 0 means there are no groups
	Seed    int      `json:"-"`     // the place in the draw, from 1
	Out     int      `json:"out"`
	Players []player `json:"players"`
}

// tourMatch is what the tournament needs to know about a match.
type tourMatch struct {
	ID             int64
	Stage          string
	Group          int
	Round          int // in the knock-out: how many teams are left in this round
	Slot           int
	A, B           int64 // teams
	Status, Winner string
	ScoreA, ScoreB int
	StartsAt       string
	Walkover       bool
}

func (m *tourMatch) winner() int64 {
	switch {
	case m == nil || m.Status != "done":
		return 0
	case m.Winner == "a":
		return m.A
	}
	return m.B
}

func (m *tourMatch) loser() int64 {
	switch m.winner() {
	case 0:
		return 0
	case m.A:
		return m.B
	}
	return m.A
}

type tournament struct {
	ID          int64      `json:"id"`
	GameID      int64      `json:"gameId"`
	Game        string     `json:"game"`
	Name        string     `json:"name"`
	Groups      int        `json:"groupCount"`
	Advance     int        `json:"advance"` // teams per group that go on
	BestOfGroup int        `json:"bestOfGroup"`
	BestOf      int        `json:"bestOf"`
	Third       bool       `json:"-"`
	StartsAt    string     `json:"startsAt"`
	Minutes     int        `json:"minutes"`
	Teams       []tourTeam `json:"teams"`
}

func (t *tournament) team(id int64) *tourTeam {
	for i := range t.Teams {
		if t.Teams[i].ID == id {
			return &t.Teams[i]
		}
	}
	return nil
}

// place is one side of a knock-out match: a team, or where it will come from.
type place struct {
	Team  int64 `json:"team"`  // 0 while nobody knows yet
	Group int   `json:"group"` // with Pos: "second of group B"
	Pos   int   `json:"pos"`
	Bye   bool  `json:"bye"` // nobody: the other side goes on without playing
}

type node struct {
	A        place  `json:"a"`
	B        place  `json:"b"`
	MatchID  int64  `json:"matchId"`
	Status   string `json:"status"`
	Winner   string `json:"winner"`
	ScoreA   int    `json:"scoreA"`
	ScoreB   int    `json:"scoreB"`
	StartsAt string `json:"startsAt"`
	Walkover bool   `json:"walkover"`

	stage       string
	round, slot int
	match       *tourMatch
}

type groupRow struct {
	Team    int64 `json:"team"`
	Pos     int   `json:"pos"`
	Played  int   `json:"played"`
	Won     int   `json:"won"`
	Diff    int   `json:"diff"` // games won minus games lost
	Through bool  `json:"through"`

	mutual, scored, seed int
	out                  bool
}

type groupView struct {
	Nr   int        `json:"nr"`
	Done bool       `json:"done"`
	Rows []groupRow `json:"rows"`
}

type roundView struct {
	Teams int    `json:"teams"` // 2 is the final, 4 the semi-finals
	Nodes []node `json:"nodes"`
}

// tourPlan is a tournament as it stands.
type tourPlan struct {
	Groups   []groupView `json:"groups"`
	Rounds   []roundView `json:"rounds"`
	Third    *node       `json:"third"`
	Champion int64       `json:"champion"`
	Started  bool        `json:"started"`
	Finished bool        `json:"finished"`
}

// roundRobin returns the rounds in which n teams all meet once. Nobody plays
// twice in a round. The numbers count from 0.
func roundRobin(n int) [][][2]int {
	ring := make([]int, n, n+1)
	for i := range ring {
		ring[i] = i
	}
	if n%2 == 1 {
		ring = append(ring, -1) // whoever meets -1 has a break
	}
	n = len(ring)
	var rounds [][][2]int
	for r := range n - 1 {
		var pairs [][2]int
		for i := range n / 2 {
			a, b := ring[i], ring[n-1-i]
			if a < 0 || b < 0 {
				continue
			}
			if (r+i)%2 == 1 {
				a, b = b, a // take turns at being named first
			}
			pairs = append(pairs, [2]int{a, b})
		}
		rounds = append(rounds, pairs)
		last := ring[n-1]
		copy(ring[2:], ring[1:n-1])
		ring[1] = last
	}
	return rounds
}

// bracketOrder puts the seeds 1 to size on the lines of a knock-out, so that
// the best ones meet as late as possible.
func bracketOrder(size int) []int {
	order := []int{1}
	for len(order) < size {
		next := make([]int, 0, 2*len(order))
		for _, s := range order {
			next = append(next, s, 2*len(order)+1-s)
		}
		order = next
	}
	return order
}

func (t *tournament) qualifiers() int {
	if t.Groups == 0 {
		return len(t.Teams)
	}
	return t.Groups * t.Advance
}

// firstPlaces fills the first round of the knock-out. It does not depend on
// results: with groups it says "first of group A" and so on.
func (t *tournament) firstPlaces() []place {
	n := t.qualifiers()
	size := 1
	for size < n {
		size *= 2
	}
	seeds := make([]place, size)
	for i := range seeds {
		switch {
		case i >= n:
			seeds[i] = place{Bye: true}
		case t.Groups > 0:
			seeds[i] = place{Group: i%t.Groups + 1, Pos: i/t.Groups + 1}
		}
	}
	if t.Groups == 0 {
		for _, team := range t.Teams {
			seeds[team.Seed-1].Team = team.ID
		}
	}
	lines := make([]place, size)
	for i, s := range bracketOrder(size) {
		lines[i] = seeds[s-1]
	}
	if t.Groups > 1 {
		spreadGroups(lines)
	}
	return lines
}

// spreadGroups swaps teams that ended on the same place in their groups, so
// that teams from one group meet again as late as possible.
func spreadGroups(lines []place) {
	cost := func() (sum int) {
		for i := range lines {
			for j := range i {
				if lines[i].Bye || lines[j].Bye || lines[i].Group != lines[j].Group {
					continue
				}
				// Count the rounds between their meeting and the final.
				c := 1
				for half := len(lines) / 2; half > 0 && i/half == j/half; half /= 2 {
					c *= 8
				}
				sum += c
			}
		}
		return
	}
	best := cost()
	for better := true; better; {
		better = false
		for i := range lines {
			for j := range i {
				if lines[i].Bye || lines[i].Pos < 2 || lines[i].Pos != lines[j].Pos {
					continue
				}
				lines[i], lines[j] = lines[j], lines[i]
				if c := cost(); c < best {
					best, better = c, true
				} else {
					lines[i], lines[j] = lines[j], lines[i]
				}
			}
		}
	}
}

// startOf is the planned time of a round. When the tournament runs late, a
// match that is still to be made never gets a time in the past.
func (t *tournament) startOf(round int, now time.Time) string {
	at, err := time.Parse(timeLayout, t.StartsAt)
	if err != nil {
		return t.StartsAt
	}
	at = at.Add(time.Duration(round*t.Minutes) * time.Minute)
	if round > 0 {
		// Times are typed for the place of the party, which is where this PC is.
		if local, err := time.Parse(timeLayout, now.Format(timeLayout)); err == nil && local.After(at) {
			at = local.Add(4 * time.Minute).Truncate(5 * time.Minute)
		}
	}
	return at.Format(timeLayout)
}

// groupRounds is how many rounds the biggest group needs.
func (t *tournament) groupRounds() int {
	if t.Groups == 0 {
		return 0
	}
	biggest := (len(t.Teams) + t.Groups - 1) / t.Groups
	return biggest - 1 + biggest%2
}

func (t *tournament) group(nr int, matches []tourMatch) groupView {
	g := groupView{Nr: nr, Done: true, Rows: []groupRow{}}
	idx := map[int64]int{}
	for _, team := range t.Teams {
		if team.Group == nr {
			idx[team.ID] = len(g.Rows)
			g.Rows = append(g.Rows, groupRow{Team: team.ID, seed: team.Seed, out: team.Out == outInGroup})
		}
	}
	var played []tourMatch
	for _, m := range matches {
		if m.Stage != stageGroup || m.Group != nr {
			continue
		}
		if m.Status != "done" {
			g.Done = false
			continue
		}
		played = append(played, m)
		a, b := &g.Rows[idx[m.A]], &g.Rows[idx[m.B]]
		a.Played++
		b.Played++
		a.Diff += m.ScoreA - m.ScoreB
		b.Diff += m.ScoreB - m.ScoreA
		a.scored += m.ScoreA
		b.scored += m.ScoreB
		g.Rows[idx[m.winner()]].Won++
	}
	for _, m := range played {
		if w := &g.Rows[idx[m.winner()]]; w.Won == g.Rows[idx[m.loser()]].Won {
			w.mutual++
		}
	}
	// Wins, then the matches between the teams that are level, then the games
	// won and lost, and then the draw.
	slices.SortFunc(g.Rows, func(x, y groupRow) int {
		if x.out != y.out {
			if x.out {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(y.Won, x.Won), cmp.Compare(y.mutual, x.mutual), cmp.Compare(y.Diff, x.Diff),
			cmp.Compare(y.scored, x.scored), cmp.Compare(x.seed, y.seed))
	})
	for i := range g.Rows {
		g.Rows[i].Pos = i + 1
		g.Rows[i].Through = i < t.Advance
	}
	return g
}

// plan works out the whole tournament from the results so far.
func (t *tournament) plan(matches []tourMatch, now time.Time) tourPlan {
	p := tourPlan{Groups: []groupView{}, Rounds: []roundView{}}
	type key struct {
		stage       string
		round, slot int
	}
	made := map[key]*tourMatch{}
	for i := range matches {
		m := &matches[i]
		if m.Status != "planned" && !m.Walkover {
			p.Started = true
		}
		if m.Stage != stageGroup {
			made[key{m.Stage, m.Round, m.Slot}] = m
		}
	}
	for nr := 1; nr <= t.Groups; nr++ {
		p.Groups = append(p.Groups, t.group(nr, matches))
	}

	newNode := func(stage string, round, slot, when int, a, b place) node {
		n := node{A: a, B: b, stage: stage, round: round, slot: slot, match: made[key{stage, round, slot}]}
		if m := n.match; m != nil && m.A == a.Team && m.B == b.Team {
			n.MatchID, n.Status, n.Winner, n.ScoreA, n.ScoreB = m.ID, m.Status, m.Winner, m.ScoreA, m.ScoreB
			n.StartsAt, n.Walkover = m.StartsAt, m.Walkover
		} else if !a.Bye && !b.Bye {
			n.StartsAt = t.startOf(when, now)
		}
		return n
	}

	lines := t.firstPlaces()
	for i := range lines {
		if l := &lines[i]; l.Group > 0 && p.Groups[l.Group-1].Done {
			l.Team = p.Groups[l.Group-1].Rows[l.Pos-1].Team
		}
	}
	for when := t.groupRounds(); len(lines) > 1; when++ {
		r := roundView{Teams: len(lines)}
		next := make([]place, len(lines)/2)
		losers := make([]place, len(lines)/2)
		for i := range next {
			n := newNode(stageKO, len(lines), i, when, lines[2*i], lines[2*i+1])
			switch {
			case n.B.Bye:
				next[i] = n.A
			case n.A.Bye:
				next[i] = n.B
			case n.MatchID != 0:
				next[i].Team, losers[i].Team = n.match.winner(), n.match.loser()
			}
			r.Nodes = append(r.Nodes, n)
		}
		p.Rounds = append(p.Rounds, r)
		if len(lines) == 4 && t.Third && t.qualifiers() >= 4 {
			n := newNode(stageThird, 2, 0, when+1, losers[0], losers[1])
			p.Third = &n
		}
		lines = next
	}
	p.Champion = lines[0].Team
	p.Finished = p.Champion != 0 && (p.Third == nil || p.Third.Status == "done")
	return p
}
