// Package helper is what Lanhalla and the small program for players agree on.
// Lanhalla adds a ticket behind the program when a player downloads it, so the
// player has nothing to fill in, and the program can only send to that server.
package helper

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"net/url"
	"os"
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
