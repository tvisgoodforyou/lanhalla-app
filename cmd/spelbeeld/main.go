// Spelbeeld is the small program that players download from Lanhalla to show
// their game. It opens a page on this PC, because browsers only share a window
// from a page on the PC itself or over https. In the version of the Microsoft
// Store it is part of Lanhalla, and a link on the page of Lanhalla opens it. The browser makes the picture
// with the capture function of Windows; nothing gets into the game.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path"
	"strings"
	"syscall"
	"time"

	"lanhalla/internal/helper"
	"lanhalla/web"
)

const (
	maxSDP    = 64 << 10
	firstWait = 2 * time.Minute // for the page to open
	lastWait  = 6 * time.Second // after the page was closed: it can be a reload
)

func main() {
	if err := run(); err != nil {
		tell(err.Error())
		os.Exit(1)
	}
}

func readTicket() (helper.Ticket, error) {
	if len(os.Args) > 1 {
		return helper.FromLink(os.Args[1])
	}
	exe, err := os.Executable()
	if err != nil {
		return helper.Ticket{}, err
	}
	return helper.Open(exe)
}

func run() error {
	ticket, err := readTicket()
	if err != nil {
		return fmt.Errorf("Open of download dit programma opnieuw via de pagina van Lanhalla. / Open or download this program again from the page of Lanhalla.\n\n%w", err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	p := &program{ticket: ticket, host: ln.Addr().String(), pages: make(chan int, 16), http: &http.Client{
		Timeout: 15 * time.Second, Transport: &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	srv := &http.Server{Handler: p.handler(), ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	defer srv.Close()
	address := "http://" + p.host + "/"
	fmt.Println("Lanhalla spelbeeld: " + address)
	if os.Getenv("LANHALLA_NO_BROWSER") == "" {
		if err := openPage(address); err != nil {
			return err
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	p.waitUntilClosed(ctx)
	return nil
}

type program struct {
	ticket helper.Ticket
	host   string // this program, such as 127.0.0.1:50123
	pages  chan int
	http   *http.Client
}

// waitUntilClosed returns when the page is gone, so nothing keeps running.
func (p *program) waitUntilClosed(ctx context.Context) {
	open := 0
	end := time.After(firstWait)
	for {
		select {
		case <-ctx.Done():
			return
		case <-end:
			return
		case n := <-p.pages:
			if open += n; open > 0 {
				end = nil
			} else {
				end = time.After(lastWait)
			}
		}
	}
}

func (p *program) handler() http.Handler {
	static, err := fs.Sub(web.Files, "static")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, static, "delen.html") })
	mux.HandleFunc("GET /static/{file...}", func(w http.ResponseWriter, r *http.Request) {
		switch path.Ext(r.PathValue("file")) {
		case ".js", ".css", ".json", ".svg", ".woff2":
			http.ServeFileFS(w, r, static, r.PathValue("file"))
		default:
			http.NotFound(w, r)
		}
	})
	// The page never gets the key: this program adds it.
	mux.HandleFunc("GET /ticket", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"name": p.ticket.Name, "lang": p.ticket.Lang, "server": p.ticket.Server})
	})
	mux.HandleFunc("GET /open", func(w http.ResponseWriter, r *http.Request) {
		p.pages <- 1
		defer func() { p.pages <- -1 }()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	mux.HandleFunc("POST /api/cast/whip", p.pass)
	mux.HandleFunc("DELETE /api/cast/whip/{session}", p.pass)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Another website that is open on this PC must not get in: refuse other
		// host names (DNS rebinding) and changes that come from elsewhere.
		if r.Host != p.host || (r.Method != http.MethodGet && r.Header.Get("Origin") != "http://"+p.host) {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

// pass sends the question of the page on to the server of the ticket, and to
// no other place.
func (p *program) pass(w http.ResponseWriter, r *http.Request) {
	target := p.ticket.Server + "/api/cast/whip"
	if s := r.PathValue("session"); s != "" {
		if strings.Trim(s, "0123456789abcdef-") != "" {
			http.NotFound(w, r)
			return
		}
		target += "/" + s
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target, http.MaxBytesReader(w, r.Body, maxSDP))
	if err != nil {
		http.Error(w, "no", http.StatusBadRequest)
		return
	}
	req.Header.Set("Content-Type", r.Header.Get("Content-Type"))
	req.Header.Set("Authorization", "Bearer "+p.ticket.Key)
	res, err := p.http.Do(req)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		io.WriteString(w, `{"error":"network"}`)
		return
	}
	defer res.Body.Close()
	for _, k := range []string{"Content-Type", "Location"} {
		if v := res.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	w.WriteHeader(res.StatusCode)
	io.Copy(w, io.LimitReader(res.Body, maxSDP))
}
