package server

import (
	"net/http"
	"net/url"
	"strings"

	"rsc.io/qr"
)

// A Jam is the shared queue of Spotify itself. The organiser starts one there
// and gives Lanhalla the invitation, once. Players then open it in their own
// Spotify and pick songs. Lanhalla only passes the invitation on: it never
// connects to Spotify.

// jamColumn is part of the migrations: never change it once released.
const jamColumn = `ALTER TABLE editions ADD COLUMN jam TEXT NOT NULL DEFAULT '';`

// jam gives the invitation, or nothing when there is none.
func (s *Store) jam(edition int64) (link string, err error) {
	err = s.db.QueryRow("SELECT jam FROM editions WHERE id = ?", edition).Scan(&link)
	return
}

// cleanJamLink finds the invitation in what was pasted, because a phone puts
// some words around it. What follows the question mark stays: the invitation
// may need it.
func cleanJamLink(s string) (string, error) {
	for _, word := range strings.Fields(s) {
		if !strings.Contains(word, "://") {
			word = "https://" + word
		}
		u, err := url.Parse(word)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || len(u.Path) < 2 {
			continue
		}
		host := strings.ToLower(u.Host)
		if host != "spotify.link" && host != "open.spotify.com" {
			continue
		}
		for _, x := range strings.Split(u.Path, "/") { // a song or a list is not a Jam
			switch x {
			case "track", "album", "playlist", "artist", "episode", "show", "user", "search":
				return "", bad("jam_link")
			}
		}
		out := url.URL{Scheme: "https", Host: host, Path: u.Path, RawQuery: u.Query().Encode()}
		return cleanText(out.String(), maxSongLength, true)
	}
	return "", bad("jam_link")
}

func (a *App) saveJam(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Link string `json:"link"` // empty when the Jam is over
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	link := ""
	if strings.TrimSpace(in.Link) != "" {
		var err error
		if link, err = cleanJamLink(in.Link); err != nil {
			return err
		}
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	if _, err := a.store.db.Exec("UPDATE editions SET jam = ? WHERE id = ?", link, e.ID); err != nil {
		return err
	}
	return a.done(w)
}

// jamQR is the invitation as a QR code for the big screen.
func (s *Store) jamQR(edition int64) (any, error) {
	link, err := s.jam(edition)
	if link == "" || err != nil {
		return nil, err
	}
	c, err := qr.Encode(link, qr.M)
	if err != nil {
		return nil, err
	}
	return qrPath(c), nil
}
