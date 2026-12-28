package helper

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func open(t *testing.T, b []byte) (Ticket, error) {
	file := filepath.Join(t.TempDir(), "program")
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return Open(file)
}

func TestTicket(t *testing.T) {
	want := Ticket{Server: "http://192.168.1.5:8420", Key: "1.abc", Name: "Noor “x”", Lang: "nl"}
	seal, err := Seal(want)
	if err != nil {
		t.Fatal(err)
	}
	link, err := Link(want)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := FromLink(link); err != nil || got != want {
		t.Fatal(got, err)
	}
	program := bytes.Repeat([]byte("MZ"), 5000)
	if got, err := open(t, append(program, seal...)); err != nil || got != want {
		t.Fatal(got, err)
	}
	for name, b := range map[string][]byte{"nothing": nil, "no ticket": program, "half a ticket": append(program, seal[:len(seal)-1]...), "only the end": seal[len(seal)-24:], "a size that is too big": append(append(program, 0xff, 0xff, 0xff, 0xff), mark...)} {
		if _, err := open(t, b); err == nil {
			t.Error(name, "was accepted")
		}
	}
}

// The picture of a game never goes to a place on the internet.
func TestTicketServer(t *testing.T) {
	for server, want := range map[string]bool{
		"http://192.168.1.5:8420": true, "http://10.0.0.2": true, "http://localhost:8420": true, "http://127.0.0.1:8420": true, "http://[fd00::1]:8420": true,
		"": false, "https://192.168.1.5": false, "http://8.8.8.8": false, "http://example.com": false, "http://192.168.1.5@example.com": false,
		"http://a@192.168.1.5": false, "http://192.168.1.5/x": false, "http://192.168.1.5?x": false, "http://192.168.1.5#x": false, "file:///x": false, "http://192.168.1.5.example.com": false,
	} {
		if _, err := Seal(Ticket{Server: server}); (err == nil) != want {
			t.Errorf("%q: %v", server, err)
		}
	}
	if _, err := Seal(Ticket{Server: "http://10.0.0.2", Name: strings.Repeat("x", maxTicket)}); err == nil {
		t.Error("a ticket that Open refuses was made")
	}
}

// Any website can make a link, so it is not trusted.
func TestStrangeLinks(t *testing.T) {
	link := func(s string) string { return Scheme + base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for _, s := range []string{"", Scheme, "https://example.com", Scheme + "%%", link("x"), link("{}"), link(`{"server":"http://8.8.8.8"}`), link(`{"server":"http://example.com"}`),
		"-x", link(`{"server":"http://10.0.0.2","name":"` + strings.Repeat("x", maxTicket) + `"}`)} {
		if got, err := FromLink(s); err == nil {
			t.Errorf("%.60q was accepted: %v", s, got)
		}
	}
}
