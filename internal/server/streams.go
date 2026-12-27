package server

import (
	"database/sql"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const maxStreams = 10

type stream struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	VideoID    string `json:"videoId"`
	Visibility string `json:"visibility"` // "link" is for players only
}

func (s *Store) streams(edition int64, onlyPublic bool) ([]stream, error) {
	q := "SELECT id, title, video_id, visibility FROM streams WHERE edition_id = ?"
	if onlyPublic {
		q += " AND visibility = 'public'"
	}
	return query(s, func(r *sql.Rows, x *stream) error { return r.Scan(&x.ID, &x.Title, &x.VideoID, &x.Visibility) }, q+" ORDER BY id", edition)
}

var videoIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// youtubeID takes the video ID out of a YouTube link, or returns "". Only the
// ID is stored, so a page can never be sent to another website.
func youtubeID(link string) string {
	link = strings.TrimSpace(link)
	if !strings.Contains(link, "://") {
		link = "https://" + link
	}
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	id := ""
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch strings.ToLower(u.Host) {
	case "youtu.be":
		id = parts[0]
	case "youtube.com", "www.youtube.com", "m.youtube.com", "www.youtube-nocookie.com":
		if parts[0] == "watch" {
			id = u.Query().Get("v")
		} else if len(parts) > 1 && (parts[0] == "live" || parts[0] == "embed" || parts[0] == "shorts") {
			id = parts[1]
		}
	case "studio.youtube.com": // the address bar while you are streaming
		if len(parts) > 1 && parts[0] == "video" {
			id = parts[1]
		}
	}
	// "live_stream" also fits the pattern, but stands for a whole channel.
	if !videoIDRE.MatchString(id) || id == "live_stream" {
		return ""
	}
	return id
}

func (a *App) addStream(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Title      string `json:"title"`
		Link       string `json:"link"`
		Visibility string `json:"visibility"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	title, err := cleanText(in.Title, 40, true)
	if err != nil {
		return err
	}
	id := youtubeID(in.Link)
	if id == "" {
		return bad("bad_youtube")
	}
	if in.Visibility != "link" && in.Visibility != "public" {
		return bad("bad_request")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	res, err := a.store.db.Exec(`INSERT INTO streams (edition_id, title, video_id, visibility)
		SELECT ?, ?, ?, ? WHERE (SELECT COUNT(*) FROM streams WHERE edition_id = ?) < ?`, e.ID, title, id, in.Visibility, e.ID, maxStreams)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fail(http.StatusConflict, "too_many_items")
	}
	return a.done(w)
}

func (a *App) changeStream(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Visibility string `json:"visibility"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Visibility != "link" && in.Visibility != "public" {
		return bad("bad_request")
	}
	return a.oneStream(w, r, "UPDATE streams SET visibility = ? WHERE id = ?", in.Visibility)
}

func (a *App) deleteStream(w http.ResponseWriter, r *http.Request) error {
	return a.oneStream(w, r, "DELETE FROM streams WHERE edition_id = (SELECT id FROM editions WHERE active = 1) AND id = ?")
}

func (a *App) oneStream(w http.ResponseWriter, r *http.Request, q string, args ...any) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	res, err := a.store.db.Exec(q, append(args, id)...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	return a.done(w)
}

// adminOnStream picks the match that OBS shows. At most one match is picked.
func (a *App) adminOnStream(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		On bool `json:"on"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	return a.changeMatch(w, r, func(tx *sql.Tx, id int64, _ string, _ int) error {
		if _, err := tx.Exec("UPDATE matches SET on_stream = 0 WHERE on_stream = 1"); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE matches SET on_stream = ? WHERE id = ?", in.On, id)
		return err
	})
}
