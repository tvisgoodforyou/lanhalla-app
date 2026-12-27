package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"lanhalla/internal/helper"
)

func newProgram(t *testing.T) (p *program, asked *[]*http.Request) {
	asked = &[]*http.Request{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r)
		w.Header().Set("Location", "/api/cast/whip/0f6cbb1e")
		w.Header().Set("Set-Cookie", "a=b")
		w.WriteHeader(201)
		io.WriteString(w, "v=0 answer")
	}))
	t.Cleanup(server.Close)
	return &program{ticket: helper.Ticket{Server: server.URL, Key: "1.secret", Name: "Noor", Lang: "nl"}, host: "127.0.0.1:50123", pages: make(chan int, 16), http: server.Client()}, asked
}

func ask(p *program, method, path string, change func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader("v=0 offer"))
	r.Host = p.host
	r.Header.Set("Origin", "http://"+p.host)
	r.Header.Set("Content-Type", "application/sdp")
	if change != nil {
		change(r)
	}
	w := httptest.NewRecorder()
	p.handler().ServeHTTP(w, r)
	return w
}

func TestSending(t *testing.T) {
	p, asked := newProgram(t)
	w := ask(p, "POST", "/api/cast/whip", nil)
	if w.Code != 201 || w.Body.String() != "v=0 answer" || w.Header().Get("Location") != "/api/cast/whip/0f6cbb1e" || w.Header().Get("Set-Cookie") != "" {
		t.Fatal(w.Code, w.Body, w.Header())
	}
	if r := (*asked)[0]; r.Header.Get("Authorization") != "Bearer 1.secret" || r.URL.Path != "/api/cast/whip" {
		t.Fatal(r.URL, r.Header)
	}
	if ask(p, "DELETE", "/api/cast/whip/0f6cbb1e", nil); len(*asked) != 2 {
		t.Fatal("stopping does not reach the server")
	}
	if w := ask(p, "DELETE", "/api/cast/whip/..%2f..%2fx", nil); w.Code != 404 || len(*asked) != 2 {
		t.Fatal(w.Code)
	}
}

// Another website that is open on this PC cannot use the program.
func TestOtherWebsites(t *testing.T) {
	p, asked := newProgram(t)
	for name, change := range map[string]func(*http.Request){
		"origin":     func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
		"no origin":  func(r *http.Request) { r.Header.Del("Origin") },
		"other name": func(r *http.Request) { r.Host = "evil.example:50123" },
	} {
		if w := ask(p, "POST", "/api/cast/whip", change); w.Code != 403 {
			t.Error(name, w.Code)
		}
	}
	if w := ask(p, "GET", "/ticket", func(r *http.Request) { r.Host = "evil.example:50123" }); w.Code != 403 {
		t.Error(w.Code)
	}
	if len(*asked) > 0 {
		t.Fatal("a refused request reached the server")
	}
}

func TestPage(t *testing.T) {
	p, _ := newProgram(t)
	for path, want := range map[string]int{"/": 200, "/static/js/delen.js": 200, "/static/i18n.json": 200, "/static/index.html": 404, "/static/../main.go": 404, "/static/js/": 404, "/api/me": 404} {
		w := ask(p, "GET", path, nil)
		if ok := w.Code == want || want == 404 && w.Code/100 == 3; !ok {
			t.Error(path, w.Code)
		}
	}
	if w := ask(p, "GET", "/ticket", nil); w.Code != 200 || strings.Contains(w.Body.String(), "secret") {
		t.Fatal("the page gets the key:", w.Body)
	}
}

func TestStopsWithThePage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &program{pages: make(chan int, 16)}
		done := make(chan bool)
		go func() { p.waitUntilClosed(context.Background()); close(done) }()
		p.pages <- 1
		p.pages <- -1 // a reload
		p.pages <- 1
		select {
		case <-done:
			t.Fatal("stopped while the page is open")
		case <-time.After(time.Hour):
		}
		p.pages <- -1
		<-done
	})
}
