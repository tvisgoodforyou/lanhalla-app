package server

import (
	"database/sql"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Music is a list of songs that players would like to hear. Everyone votes, and
// the organiser plays them in a player of their own. Lanhalla itself plays
// nothing and never opens a link.

const (
	maxSongs      = 100 // waiting, of everyone together
	maxOwnSongs   = 3   // waiting, of one player
	maxPlayed     = 200 // older songs that were played disappear by themselves
	shownPlayed   = 10
	maxSongLength = 300 // of a link
)

// musicTables is part of the migrations: never change it once released.
const musicTables = `
CREATE TABLE songs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  player_id INTEGER REFERENCES players(id), -- who asked for it; empty for the organiser
  title TEXT NOT NULL,
  artist TEXT NOT NULL,
  link TEXT NOT NULL,
  state TEXT NOT NULL DEFAULT 'wait' CHECK (state IN ('wait','now','done')),
  played_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX songs_edition ON songs(edition_id, state);
CREATE TABLE song_votes (
  song_id INTEGER NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id),
  PRIMARY KEY (song_id, player_id)
);
`

type song struct {
	ID     int64   `json:"id"`
	Title  string  `json:"title"`
	Artist string  `json:"artist"`
	Link   string  `json:"link,omitempty"` // only for the organiser
	State  string  `json:"state"`
	By     *player `json:"by"` // nil for the organiser
	Votes  int     `json:"votes"`
	Voted  bool    `json:"voted"` // by the viewer
	Mine   bool    `json:"mine"`  // the viewer may take it away
}

func (a *App) musicRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/music", a.asPlayer(a.listMusic))
	mux.HandleFunc("POST /api/music", a.asPlayer(a.addSong))
	mux.HandleFunc("PUT /api/music/{id}/vote", a.player(a.voteSong))
	mux.HandleFunc("DELETE /api/music/{id}", a.asPlayer(a.deleteSong))
	mux.HandleFunc("GET /api/admin/music", a.asAdmin(a.listMusic))
	mux.HandleFunc("POST /api/admin/music", a.asAdmin(a.addSong))
	mux.HandleFunc("PUT /api/admin/music/jam", a.admin(a.saveJam))
	mux.HandleFunc("PUT /api/admin/music/{id}/state", a.admin(a.playSong))
	mux.HandleFunc("DELETE /api/admin/music/{id}", a.asAdmin(a.deleteSong))
}

// songs lists what plays now, then what waits with the most votes first, and
// then what was played last. With as many votes, the oldest request comes first.
func (s *Store) songs(edition, viewer int64) ([]song, error) {
	list, err := query(s, func(r *sql.Rows, x *song) error {
		var by sql.NullInt64
		var name, clan sql.NullString
		if err := r.Scan(&x.ID, &x.Title, &x.Artist, &x.Link, &x.State, &by, &name, &clan, &x.Votes, &x.Voted); err != nil {
			return err
		}
		if by.Valid {
			x.By = &player{ID: by.Int64, Name: name.String, Clan: clan.String}
		}
		x.Mine = viewer == 0 || by.Int64 == viewer && x.State == "wait"
		if viewer != 0 {
			x.Link = ""
		}
		return nil
	}, `SELECT s.id, s.title, s.artist, s.link, s.state, p.id, p.name, p.clan,
		(SELECT COUNT(*) FROM song_votes v WHERE v.song_id = s.id) AS votes,
		EXISTS (SELECT 1 FROM song_votes v WHERE v.song_id = s.id AND v.player_id = ?)
		FROM songs s LEFT JOIN players p ON p.id = s.player_id WHERE s.edition_id = ?
		ORDER BY CASE s.state WHEN 'now' THEN 0 WHEN 'wait' THEN 1 ELSE 2 END,
		CASE s.state WHEN 'wait' THEN -votes END, s.played_at DESC, CASE s.state WHEN 'wait' THEN s.id ELSE -s.id END`, viewer, edition)
	if err != nil {
		return nil, err
	}
	played := 0
	for i := range list {
		if list[i].State == "done" {
			if played++; played > shownPlayed {
				return list[:i], nil
			}
		}
	}
	return list, nil
}

// songNow is what the organiser said is playing, for the big screen. Requests
// that still wait are not on it: nobody has looked at those yet.
func (s *Store) songNow(edition int64) (*song, error) {
	var x song
	err := s.db.QueryRow("SELECT id, title, artist, state FROM songs WHERE edition_id = ? AND state = 'now'", edition).Scan(&x.ID, &x.Title, &x.Artist, &x.State)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &x, err
}

func (a *App) listMusic(w http.ResponseWriter, _ *http.Request, who int64) error {
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	list, err := a.store.songs(e.ID, who)
	if err != nil {
		return err
	}
	jam, err := a.store.jam(e.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"songs": list, "max": maxOwnSongs, "jam": jam})
}

// musicSites are the only places a link may go to, because the organiser opens
// it on the PC that everything runs on.
var musicSites = map[string]bool{
	"open.spotify.com": true, "spotify.link": true,
	"youtube.com": true, "www.youtube.com": true, "m.youtube.com": true, "music.youtube.com": true, "youtu.be": true,
	"music.apple.com": true, "deezer.com": true, "www.deezer.com": true, "link.deezer.com": true,
	"soundcloud.com": true, "www.soundcloud.com": true, "m.soundcloud.com": true, "on.soundcloud.com": true,
	"tidal.com": true, "www.tidal.com": true, "listen.tidal.com": true,
}

// cleanSongLink accepts a link to a song and leaves out what is only there to
// follow people around. It is built again from its parts, always with https.
func cleanSongLink(s string) (string, error) {
	s, err := cleanText(s, maxSongLength, false)
	if s == "" || err != nil {
		return "", err
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || !musicSites[strings.ToLower(u.Host)] {
		return "", bad("music_link")
	}
	keep := url.Values{}
	for _, k := range []string{"v", "i"} { // the video on YouTube, the song in an album of Apple Music
		if v := u.Query().Get(k); v != "" {
			keep.Set(k, v)
		}
	}
	out := url.URL{Scheme: "https", Host: strings.ToLower(u.Host), Path: u.Path, RawQuery: keep.Encode()}
	return out.String(), nil
}

func (a *App) addSong(w http.ResponseWriter, r *http.Request, who int64) error {
	var in struct {
		Title  string `json:"title"`
		Artist string `json:"artist"`
		Link   string `json:"link"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	title, err := cleanText(in.Title, 80, true)
	if err != nil {
		return err
	}
	artist, err := cleanText(in.Artist, 60, false)
	if err != nil {
		return err
	}
	link, err := cleanSongLink(in.Link)
	if err != nil {
		return err
	}
	if !a.toolPosts.take(strconv.FormatInt(who, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	already := false
	err = a.store.tx(func(tx *sql.Tx) error {
		type row struct {
			id                         int64
			by                         sql.NullInt64
			title, artist, link, state string
		}
		open, err := list(tx, func(r *sql.Rows, x *row) error {
			return r.Scan(&x.id, &x.by, &x.title, &x.artist, &x.link, &x.state)
		}, "SELECT id, player_id, title, artist, link, state FROM songs WHERE edition_id = ? AND state <> 'done'", e.ID)
		if err != nil {
			return err
		}
		waiting, own := 0, 0
		for _, x := range open {
			if link != "" && x.link == link || strings.EqualFold(x.title, title) && strings.EqualFold(x.artist, artist) {
				already = true // asking for the same song is a vote for it
				return addSongVote(tx, x.id, who)
			}
			if x.state == "wait" {
				waiting++
				if x.by.Int64 == who {
					own++
				}
			}
		}
		if who != 0 && own >= maxOwnSongs {
			return fail(http.StatusConflict, "music_own")
		}
		if waiting >= maxSongs {
			return fail(http.StatusConflict, "too_many_items")
		}
		res, err := tx.Exec("INSERT INTO songs (edition_id, player_id, title, artist, link) VALUES (?,?,?,?,?)", e.ID, orNull(who), title, artist, link)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		return addSongVote(tx, id, who)
	})
	if err != nil {
		return err
	}
	a.hub.changed()
	return writeJSON(w, http.StatusOK, map[string]bool{"already": already})
}

// addSongVote votes for a song. The organiser has no vote: they choose anyway.
func addSongVote(tx *sql.Tx, id, who int64) error {
	if who == 0 {
		return nil
	}
	_, err := tx.Exec("INSERT INTO song_votes (song_id, player_id) VALUES (?,?) ON CONFLICT DO NOTHING", id, who)
	return err
}

// changeSong runs a change on one song of the active edition.
func (a *App) changeSong(w http.ResponseWriter, r *http.Request, change func(tx *sql.Tx, id int64, by int64, state string) error) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		var by sql.NullInt64
		var state string
		err := tx.QueryRow("SELECT s.player_id, s.state FROM songs s JOIN editions e ON e.id = s.edition_id WHERE s.id = ? AND e.active = 1", id).Scan(&by, &state)
		if err == sql.ErrNoRows {
			return errNotFound
		}
		if err != nil {
			return err
		}
		return change(tx, id, by.Int64, state)
	})
	if err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) voteSong(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		On bool `json:"on"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !a.toolPosts.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	return a.changeSong(w, r, func(tx *sql.Tx, id, _ int64, state string) error {
		if state != "wait" {
			return errChanged
		}
		if in.On {
			return addSongVote(tx, id, p.ID)
		}
		_, err := tx.Exec("DELETE FROM song_votes WHERE song_id = ? AND player_id = ?", id, p.ID)
		return err
	})
}

// playSong says what plays now, what was played, or that a song waits again.
func (a *App) playSong(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		State string `json:"state"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.State != "wait" && in.State != "now" && in.State != "done" {
		return bad("bad_request")
	}
	return a.changeSong(w, r, func(tx *sql.Tx, id, _ int64, _ string) error {
		if in.State == "now" { // only one song at a time
			if _, err := tx.Exec("UPDATE songs SET state = 'done' WHERE state = 'now' AND id <> ? AND edition_id = (SELECT edition_id FROM songs WHERE id = ?)", id, id); err != nil {
				return err
			}
		}
		played := ""
		if in.State != "wait" {
			played = now()
		}
		if _, err := tx.Exec("UPDATE songs SET state = ?, played_at = ? WHERE id = ?", in.State, played, id); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM songs WHERE state = 'done' AND edition_id = (SELECT id FROM editions WHERE active = 1) AND id NOT IN
			(SELECT s.id FROM songs s JOIN editions e ON e.id = s.edition_id WHERE e.active = 1 AND s.state = 'done' ORDER BY s.played_at DESC, s.id DESC LIMIT ?)`, maxPlayed)
		return err
	})
}

// deleteSong takes a request away: a player only their own while it waits, the
// organiser every one.
func (a *App) deleteSong(w http.ResponseWriter, r *http.Request, who int64) error {
	return a.changeSong(w, r, func(tx *sql.Tx, id, by int64, state string) error {
		if who != 0 && by != who {
			return fail(http.StatusForbidden, "music_not_yours")
		}
		if who != 0 && state != "wait" {
			return errChanged
		}
		_, err := tx.Exec("DELETE FROM songs WHERE id = ?", id)
		return err
	})
}

// deleteMusicOf erases the votes and the requests of a player who leaves.
func deleteMusicOf(tx *sql.Tx, id int64) error {
	if _, err := tx.Exec("DELETE FROM song_votes WHERE player_id = ?", id); err != nil {
		return err
	}
	_, err := tx.Exec("DELETE FROM songs WHERE player_id = ?", id)
	return err
}
