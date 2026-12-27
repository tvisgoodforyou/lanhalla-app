package server

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"slices"
	"strings"
	"sync"
	"time"
)

// This is the one place that tells other parts of the server, such as the
// lights, what just happened at the LAN party. It compares the party before and
// after every change, so it also notices what follows from something else, like
// a match that ends because a team stops.

const (
	momentStarted      = "started"      // a match begins
	momentResult       = "result"       // the result of a match is final
	momentChampion     = "champion"     // a tournament has a winner
	momentAnnouncement = "announcement" // the organiser wrote something new
)

type moment struct {
	Kind string

	Match *match // for started and result
	Final bool   // the match is the final of a tournament
	Again bool   // there was a result before: this is a correction

	Tournament string // for champion: its name
	Winners    []player

	Text string // for announcement
}

type moments struct {
	store *Store

	telling   sync.Mutex // keeps the moments in order
	mu        sync.Mutex
	listeners []func(moment)
	last      *partySnapshot // nil: start again without telling anything
}

type partySnapshot struct {
	edition      int64
	status       map[int64]string // of each match
	winner       map[int64]string // of each match that ever ended
	champion     map[int64]int64  // of each tournament that is decided
	decided      map[int64]bool   // tournaments that ever were
	announcement string
}

// on adds a listener. A listener gets one moment at a time,
// in order, and must return at once: slow work belongs in its own goroutine.
func (m *moments) on(f func(moment)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.listeners = append(m.listeners, f)
}

// run looks after every change, until the server stops.
func (m *moments) run(ctx context.Context, changed <-chan struct{}) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
		if err := m.check(); err != nil && ctx.Err() == nil {
			log.Printf("moments: %v", err)
		}
		select { // changes often come in groups
		case <-ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// pause is for replacing the whole party, such as putting back a backup. What
// is in there is old news. Call the result when it is done.
func (m *moments) pause() (resume func()) {
	m.mu.Lock()
	return func() {
		m.last = nil
		if err := m.look(nil); err != nil {
			log.Printf("moments: %v", err)
		}
		m.mu.Unlock()
	}
}

func (m *moments) check() error {
	m.telling.Lock()
	defer m.telling.Unlock()
	var news []moment
	m.mu.Lock()
	err := m.look(&news)
	listeners := slices.Clone(m.listeners)
	m.mu.Unlock()
	for _, n := range news {
		for _, f := range listeners {
			f(n)
		}
	}
	return err
}

// look reads the party and adds what is new to news.
func (m *moments) look(news *[]moment) error {
	var e edition
	var matches []match
	var tours []tournamentView
	err := m.store.tx(func(tx *sql.Tx) error { // all at one moment, so that it fits together
		err := tx.QueryRow("SELECT id, announcement FROM editions WHERE active = 1").Scan(&e.ID, &e.Announcement)
		if err != nil {
			return err
		}
		if matches, err = loadMatches(tx, e.ID); err != nil {
			return err
		}
		tours, err = loadTournamentViews(tx, e.ID)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) { // no LAN party
		m.last = &partySnapshot{}
		return nil
	}
	if err != nil {
		return err
	}
	old := m.last
	quiet := news == nil || old == nil || old.edition != e.ID
	if quiet {
		old = &partySnapshot{}
	}
	now := &partySnapshot{edition: e.ID, status: map[int64]string{}, winner: map[int64]string{},
		champion: map[int64]int64{}, decided: map[int64]bool{}, announcement: e.Announcement}
	var started, results, champions []moment
	for i := range matches {
		x := &matches[i]
		now.status[x.ID] = x.Status
		before, ended := old.winner[x.ID]
		if ended {
			now.winner[x.ID] = before
		}
		final := x.Stage == stageKO && x.Round == 2
		if was := old.status[x.ID]; (was == "planned" || was == "") && (x.Status == "live" || x.Status == "reported") {
			started = append(started, moment{Kind: momentStarted, Match: x, Final: final})
		}
		if x.Status == "done" {
			now.winner[x.ID] = x.Winner
			if old.status[x.ID] != "done" || before != x.Winner {
				results = append(results, moment{Kind: momentResult, Match: x, Final: final, Again: ended})
			}
		}
	}
	slices.SortStableFunc(results, func(a, b moment) int { return strings.Compare(a.Match.FinishedAt, b.Match.FinishedAt) })
	for i := range tours {
		t := &tours[i]
		if old.decided[t.ID] {
			now.decided[t.ID] = true
		}
		if t.Champion == 0 {
			continue
		}
		now.champion[t.ID], now.decided[t.ID] = t.Champion, true
		if old.champion[t.ID] != t.Champion {
			champions = append(champions, moment{Kind: momentChampion, Tournament: t.Name, Winners: t.team(t.Champion).Players, Again: old.decided[t.ID]})
		}
	}
	m.last = now
	if quiet {
		return nil
	}
	*news = slices.Concat(started, results, champions)
	if e.Announcement != "" && e.Announcement != old.announcement {
		*news = append(*news, moment{Kind: momentAnnouncement, Text: e.Announcement})
	}
	return nil
}
