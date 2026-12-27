package server

import (
	"database/sql"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const (
	maxStreams  = 10
	maxOnScreen = 4 // more would be too small to follow, and heavy for the line
)

// streamColumns is part of the migrations: never change it once released.
// For Twitch, video_id holds the name of a channel or the number of a video.
const streamColumns = `
ALTER TABLE streams ADD COLUMN platform TEXT NOT NULL DEFAULT 'youtube' CHECK (platform IN ('youtube','twitch','twitch_video'));
ALTER TABLE streams ADD COLUMN on_screen INTEGER NOT NULL DEFAULT 0;
`

type stream struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	Platform   string `json:"platform"`
	VideoID    string `json:"videoId"`
	Visibility string `json:"visibility"` // "link" is for players only
	OnScreen   bool   `json:"onScreen"`   // also on the big screen
}

func (s *Store) streams(edition int64, onlyPublic bool) ([]stream, error) {
	q := "SELECT id, title, platform, video_id, visibility, on_screen FROM streams WHERE edition_id = ?"
	if onlyPublic {
		q += " AND visibility = 'public'"
	}
	return query(s, func(r *sql.Rows, x *stream) error {
		return r.Scan(&x.ID, &x.Title, &x.Platform, &x.VideoID, &x.Visibility, &x.OnScreen)
	}, q+" ORDER BY id", edition)
}

var videoIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// parseLink reads what someone pasted, also without https:// in front.
func parseLink(link string) *url.URL {
	link = strings.TrimSpace(link)
	if !strings.Contains(link, "://") {
		link = "https://" + link
	}
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return nil
	}
	return u
}

// streamLink finds the platform and the ID in a link, or returns "". Only
// those are stored, so a page can never be sent to another website.
func streamLink(link string) (platform, id string) {
	u := parseLink(link)
	if u == nil {
		return "", ""
	}
	if id = youtubeID(u); id != "" {
		return "youtube", id
	}
	return twitchID(u)
}

var (
	twitchNameRE  = regexp.MustCompile(`^[a-z0-9][a-z0-9_]{1,24}$`)
	twitchVideoRE = regexp.MustCompile(`^[0-9]{1,15}$`)
	// Pages of Twitch itself, which look like the name of a channel.
	twitchPages = map[string]bool{"directory": true, "videos": true, "settings": true, "search": true, "login": true, "signup": true,
		"downloads": true, "jobs": true, "turbo": true, "store": true, "subscriptions": true, "inventory": true, "wallet": true,
		"drops": true, "friends": true, "popout": true, "moderator": true, "team": true, "user": true, "prime": true, "broadcast": true, "clips": true}
)

func twitchID(u *url.URL) (platform, id string) {
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	name := ""
	switch strings.ToLower(u.Host) {
	case "twitch.tv", "www.twitch.tv", "m.twitch.tv":
		if parts[0] == "videos" && len(parts) > 1 {
			if twitchVideoRE.MatchString(parts[1]) {
				return "twitch_video", parts[1]
			}
			return "", ""
		}
		name = parts[0]
	case "player.twitch.tv":
		if v := strings.TrimPrefix(u.Query().Get("video"), "v"); twitchVideoRE.MatchString(v) {
			return "twitch_video", v
		}
		name = u.Query().Get("channel")
	case "dashboard.twitch.tv": // the address bar while you are streaming
		if len(parts) > 1 && parts[0] == "u" {
			name = parts[1]
		}
	}
	name = strings.ToLower(name)
	if !twitchNameRE.MatchString(name) || twitchPages[name] {
		return "", ""
	}
	return "twitch", name
}

func youtubeID(u *url.URL) string {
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
	platform, id := streamLink(in.Link)
	if id == "" {
		return bad("bad_stream")
	}
	if in.Visibility != "link" && in.Visibility != "public" {
		return bad("bad_request")
	}
	e, err := a.needEdition()
	if err != nil {
		return err
	}
	res, err := a.store.db.Exec(`INSERT INTO streams (edition_id, title, platform, video_id, visibility)
		SELECT ?, ?, ?, ?, ? WHERE (SELECT COUNT(*) FROM streams WHERE edition_id = ?) < ?`, e.ID, title, platform, id, in.Visibility, e.ID, maxStreams)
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

// streamOnScreen puts a stream on the big screen, next to the others there.
func (a *App) streamOnScreen(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		On bool `json:"on"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	id, err := pathID(r)
	if err != nil {
		return err
	}
	err = a.store.tx(func(tx *sql.Tx) error {
		res, err := tx.Exec("UPDATE streams SET on_screen = ? WHERE edition_id = (SELECT id FROM editions WHERE active = 1) AND id = ?", in.On, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errNotFound
		}
		var n int
		if err := tx.QueryRow("SELECT COUNT(*) FROM streams WHERE on_screen = 1 AND edition_id = (SELECT id FROM editions WHERE active = 1)").Scan(&n); err != nil {
			return err
		}
		if in.On && n > maxOnScreen {
			return fail(http.StatusConflict, "too_many_on_screen")
		}
		return nil
	})
	if err != nil {
		return err
	}
	return a.done(w)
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
