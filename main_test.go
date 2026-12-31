package main

import (
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// After starting all over, the same program goes on with nothing in it.
func TestStartOver(t *testing.T) {
	dir := t.TempDir()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	jar, _ := cookiejar.New(nil)
	c := http.Client{Jar: jar}
	call := func(method, path, body string) string {
		t.Helper()
		r, _ := http.NewRequest(method, "http://localhost:"+strconv.Itoa(port)+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		res, err := c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, b)
		}
		return string(b)
	}
	type end struct {
		again bool
		err   error
	}
	ended := make(chan end, 1)
	start := func() {
		go func() {
			again, err := serve(ln, dir, port, false, false)
			ended <- end{again, err}
		}()
	}
	start()
	call("POST", "/api/admin/password", `{"password":"een lang wachtwoord"}`)
	call("PUT", "/api/admin/org", `{"name":"Oude club","lang":"nl","brand":"#112233","accent":"#ffd23f","plate":"none"}`)
	call("DELETE", "/api/admin/everything", `{"name":"Oude club"}`)
	if e := <-ended; !e.again || e.err != nil {
		t.Fatal(e)
	}
	c.CloseIdleConnections()
	if ln, err = net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port)); err != nil {
		t.Fatal(err)
	}
	start()
	if got := call("GET", "/api/admin/status", ""); !strings.Contains(got, `"passwordSet":false`) || !strings.Contains(got, `"loggedIn":false`) {
		t.Error("the password is still there:", got)
	}
	if got := call("GET", "/api/public", ""); strings.Contains(got, "Oude club") {
		t.Error("the organisation is still there:", got)
	}
	call("POST", "/api/admin/password", `{"password":"een ander wachtwoord"}`)
	call("POST", "/api/admin/quit", `{}`)
	if e := <-ended; e.again || e.err != nil {
		t.Fatal("a normal stop:", e)
	}
	if _, err := os.Stat(filepath.Join(dir, "lanhalla.db")); err != nil {
		t.Error(err)
	}
}

func TestSecondOnTheNetwork(t *testing.T) {
	for typed, starts := range map[string]bool{"toch\r\n": true, "ANYWAY\n": true, " Toch ": true, "\n": false, "": false, "ja\n": false} {
		var out strings.Builder
		err := askSecond("192.168.1.20:8420", strings.NewReader(typed), &out)
		if (err == nil) != starts {
			t.Errorf("%q: %v", typed, err)
		}
		if !strings.Contains(out.String(), "http://192.168.1.20:8420") {
			t.Error("it does not say where the other one runs")
		}
	}
}
