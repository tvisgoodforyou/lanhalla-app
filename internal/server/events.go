package server

import (
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"
)

const (
	maxListeners      = 300
	maxListenersPerIP = 30
	maxStrangers      = 50 // from the internet, without a login
	// A temporary tunnel passes on at most 200 requests at once, and each page
	// that waits in nextEvent is one. This leaves room for the rest.
	maxWaiting = 120
	waitTime   = 25 * time.Second
)

// hub tells open pages that something changed. It never sends the change
// itself: each page asks for its own data again, with its own rights.
type hub struct {
	mu     sync.Mutex
	subs   map[*listener]bool
	server chan struct{} // for the server itself: see moments.go
	closed chan struct{}
	once   sync.Once
	// How many changes there were, for pages that ask with nextEvent. chats has a
	// count for each player. first makes the counts differ after a restart.
	first, count int64
	chats        map[int64]int64
	waiting      int
}

// listener is one open page. player is 0 for a page without a login.
type listener struct {
	ip            netip.Addr
	player        int64
	stranger      bool
	changed, chat chan struct{}
}

func newHub() *hub {
	first := time.Now().UnixMilli()
	return &hub{subs: map[*listener]bool{}, server: make(chan struct{}, 1), closed: make(chan struct{}), first: first, count: first, chats: map[int64]int64{}}
}

func (h *hub) changed() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.count++
	poke(h.server)
	for l := range h.subs {
		poke(l.changed)
	}
}

// chatChanged tells only the given players that there is something new in a
// chat, so that nobody else can see that they are talking.
func (h *hub) chatChanged(players []int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range players {
		h.chats[id]++
	}
	for l := range h.subs {
		if l.player != 0 && slices.Contains(players, l.player) {
			poke(l.chat)
		}
	}
}

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default: // the page already has a refresh waiting
	}
}

func (h *hub) join(ip netip.Addr, player int64, stranger bool) *listener {
	h.mu.Lock()
	defer h.mu.Unlock()
	n, strangers := 0, 0
	for l := range h.subs {
		if l.ip == ip {
			n++
		}
		if l.stranger {
			strangers++
		}
	}
	if stranger && strangers >= maxStrangers {
		return nil // so that strangers cannot take the place of players
	}
	if len(h.subs) >= maxListeners || n >= maxListenersPerIP {
		return nil
	}
	l := &listener{ip, player, stranger, make(chan struct{}, 1), make(chan struct{}, 1)}
	h.subs[l] = true
	return l
}

func (h *hub) leave(l *listener) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, l)
}

func (h *hub) close() { h.once.Do(func() { close(h.closed) }) }

// listen adds the page behind a request to the hub. The page has to leave again.
func (a *App) listen(r *http.Request) (*listener, error) {
	p, err := a.store.sessionPlayer(r)
	if err != nil {
		return nil, err
	}
	var id int64
	if p != nil {
		id = p.ID
	}
	known := p != nil
	if !known {
		co, err := a.store.coAdmin(r)
		if err != nil {
			return nil, err
		}
		known = co != nil
	}
	l := a.hub.join(clientIP(r), id, isOutside(r) && !known)
	if l == nil {
		return nil, fail(http.StatusServiceUnavailable, "busy")
	}
	return l, nil
}

// seen is what a page knows: the number of changes, and of those in its chats.
type seen struct {
	Changes int64 `json:"changes"`
	Chat    int64 `json:"chat"`
}

func (h *hub) now(player int64) seen {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := seen{Changes: h.count}
	if player != 0 {
		s.Chat = h.first + h.chats[player]
	}
	return s
}

// wait counts the pages in nextEvent, and reports whether there is room.
func (h *hub) wait(n int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if n > 0 && h.waiting >= maxWaiting {
		return false
	}
	h.waiting += n
	return true
}

// nextEvent is for a temporary tunnel, which does not pass on the stream of
// events. The page says what it knows and gets an answer when there is more, or
// after a while. Then it asks again.
func (a *App) nextEvent(w http.ResponseWriter, r *http.Request) error {
	l, err := a.listen(r) // before looking, so that no change is missed
	if err != nil {
		return err
	}
	defer a.hub.leave(l)
	q := r.URL.Query()
	changes, _ := strconv.ParseInt(q.Get("changes"), 10, 64)
	chat, _ := strconv.ParseInt(q.Get("chat"), 10, 64)
	if a.hub.now(l.player) == (seen{changes, chat}) {
		if !a.hub.wait(1) {
			return fail(http.StatusServiceUnavailable, "busy")
		}
		defer a.hub.wait(-1)
		late := time.NewTimer(waitTime)
		defer late.Stop()
		select {
		case <-r.Context().Done():
		case <-a.hub.closed:
		case <-l.changed:
		case <-l.chat:
		case <-late.C:
		}
		http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Second))
	}
	return writeJSON(w, http.StatusOK, a.hub.now(l.player))
}

func (a *App) events(w http.ResponseWriter, r *http.Request) error {
	l, err := a.listen(r)
	if err != nil {
		return err
	}
	defer a.hub.leave(l)
	w.Header().Set("Content-Type", "text/event-stream")
	rc := http.NewResponseController(w)
	send := func(s string) bool {
		rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := w.Write([]byte(s)); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send("retry: 3000\ndata: hello\n\n") {
		return nil
	}
	beat := time.NewTicker(25 * time.Second)
	defer beat.Stop()
	for {
		msg := ":\n\n"
		select {
		case <-r.Context().Done():
			return nil
		case <-a.hub.closed:
			return nil
		case <-l.changed:
			msg = "data: changed\n\n"
		case <-l.chat:
			msg = "event: chat\ndata: changed\n\n"
		case <-beat.C:
		}
		if !send(msg) {
			return nil
		}
	}
}
