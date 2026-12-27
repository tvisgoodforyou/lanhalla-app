package server

import (
	"net/http"
	"net/netip"
	"sync"
	"time"
)

const (
	maxListeners      = 300
	maxListenersPerIP = 30
)

// hub tells open pages that something changed. It never sends the change
// itself: each page asks for its own data again, with its own rights.
type hub struct {
	mu     sync.Mutex
	subs   map[chan struct{}]netip.Addr
	closed chan struct{}
	once   sync.Once
}

func newHub() *hub {
	return &hub{subs: map[chan struct{}]netip.Addr{}, closed: make(chan struct{})}
}

func (h *hub) changed() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.subs {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

func (h *hub) join(ip netip.Addr) chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, a := range h.subs {
		if a == ip {
			n++
		}
	}
	if len(h.subs) >= maxListeners || n >= maxListenersPerIP {
		return nil
	}
	c := make(chan struct{}, 1)
	h.subs[c] = ip
	return c
}

func (h *hub) leave(c chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, c)
}

func (h *hub) close() { h.once.Do(func() { close(h.closed) }) }

func (a *App) events(w http.ResponseWriter, r *http.Request) error {
	c := a.hub.join(remoteIP(r))
	if c == nil {
		return fail(http.StatusServiceUnavailable, "busy")
	}
	defer a.hub.leave(c)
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
		case <-c:
			msg = "data: changed\n\n"
		case <-beat.C:
		}
		if !send(msg) {
			return nil
		}
	}
}
