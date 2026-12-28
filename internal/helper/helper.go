// Package helper is what Lanhalla and the small program for players agree on.
// Lanhalla adds a ticket behind the program when a player downloads it, so the
// player has nothing to fill in, and the program can only send to that server.
package helper

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"net/url"
	"os"
	"strings"
)

// Ticket says where a program sends to, and for whom.
type Ticket struct {
	Server string `json:"server"` // http, and an address on the local network
	Key    string `json:"key"`
	Name   string `json:"name"`
	Lang   string `json:"lang"`
}

var mark = []byte("LANHALLA-SPELBEELD-1")

const maxTicket = 4 << 10

// Seal makes what goes behind the program.
func Seal(t Ticket) ([]byte, error) {
	b, err := json.Marshal(t)
	if err != nil {
		return nil, err
	}
	if !t.valid() || len(b) > maxTicket {
		return nil, ErrNoTicket
	}
	b = binary.BigEndian.AppendUint32(b, uint32(len(b)))
	return append(b, mark...), nil
}

var ErrNoTicket = errors.New("no valid ticket")

// Open reads the ticket at the end of a program.
func Open(file string) (t Ticket, err error) {
	f, err := os.Open(file)
	if err != nil {
		return t, err
	}
	defer f.Close()
	tail := make([]byte, 4+len(mark))
	end, err := f.Seek(-int64(len(tail)), io.SeekEnd)
	if err != nil {
		return t, ErrNoTicket
	}
	if _, err := io.ReadFull(f, tail); err != nil {
		return t, err
	}
	size := int64(binary.BigEndian.Uint32(tail))
	if !bytes.Equal(tail[4:], mark) || size > maxTicket || size > end {
		return t, ErrNoTicket
	}
	b := make([]byte, size)
	if _, err := f.ReadAt(b, end-size); err != nil {
		return t, err
	}
	if json.Unmarshal(b, &t) != nil || !t.valid() {
		return t, ErrNoTicket
	}
	return t, nil
}

// Scheme is the kind of link that opens the program of the Microsoft Store.
const Scheme = "lanhalla-game:"

// Link holds the ticket for someone who has Lanhalla from the Microsoft Store:
// that program cannot change, so the ticket does not fit behind it.
func Link(t Ticket) (string, error) {
	b, err := json.Marshal(t)
	if err != nil {
		return "", err
	}
	if !t.valid() || len(b) > maxTicket {
		return "", ErrNoTicket
	}
	return Scheme + base64.RawURLEncoding.EncodeToString(b), nil
}

// FromLink reads the ticket of a link. Any website can make such a link, so it
// has the same limits as a ticket behind the program: only a server on the
// local network, and nothing is shared before the player picks a window.
func FromLink(link string) (t Ticket, err error) {
	code, ok := strings.CutPrefix(link, Scheme)
	if !ok || len(code) > base64.RawURLEncoding.EncodedLen(maxTicket) {
		return t, ErrNoTicket
	}
	b, err := base64.RawURLEncoding.DecodeString(code)
	if err != nil || json.Unmarshal(b, &t) != nil || !t.valid() {
		return Ticket{}, ErrNoTicket
	}
	return t, nil
}

func (t Ticket) valid() bool {
	u, err := url.Parse(t.Server)
	if err != nil || u.Scheme != "http" || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.User != nil {
		return false
	}
	if u.Hostname() == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return err == nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast())
}
