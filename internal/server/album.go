package server

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// albumRoutes adds the album. Everyone who is logged in sees all of it; players
// can only delete what is theirs.
func (a *App) albumRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/album", a.player(a.albumList))
	mux.HandleFunc("POST /api/album", a.player(a.albumUpload))
	mux.HandleFunc("GET /api/album.zip", a.player(func(w http.ResponseWriter, r *http.Request, _ *player) error { return a.albumZip(w, r) }))
	mux.HandleFunc("GET /api/album/{id}", a.player(func(w http.ResponseWriter, r *http.Request, _ *player) error { return a.albumOne(w, r, false) }))
	mux.HandleFunc("GET /api/album/{id}/thumb", a.player(func(w http.ResponseWriter, r *http.Request, _ *player) error { return a.albumThumb(w, r) }))
	mux.HandleFunc("GET /api/album/{id}/file", a.player(func(w http.ResponseWriter, r *http.Request, _ *player) error { return a.albumFile(w, r) }))
	mux.HandleFunc("PUT /api/album/{id}/poster", a.player(a.albumPoster))
	mux.HandleFunc("PUT /api/album/{id}/reaction", a.player(a.albumReact))
	mux.HandleFunc("POST /api/album/{id}/comments", a.player(a.albumComment))
	mux.HandleFunc("POST /api/album/{id}/report", a.player(a.albumReport))
	mux.HandleFunc("DELETE /api/album/{id}", a.player(func(w http.ResponseWriter, r *http.Request, p *player) error { return a.albumDelete(w, r, p.ID) }))
	mux.HandleFunc("DELETE /api/album-comments/{id}", a.player(func(w http.ResponseWriter, r *http.Request, p *player) error { return a.commentDelete(w, r, p.ID) }))

	// Needs the secret link of the big screen.
	mux.HandleFunc("GET /api/screen/album", a.wrap(a.screenAlbum))
	mux.HandleFunc("GET /api/screen/album/{id}", a.wrap(a.screenAlbumFile))

	mux.HandleFunc("GET /api/admin/album", a.admin(a.adminAlbum))
	mux.HandleFunc("PUT /api/admin/album-rules", a.admin(a.saveAlbumRules))
	mux.HandleFunc("GET /api/admin/album.zip", a.admin(a.albumZip))
	mux.HandleFunc("GET /api/admin/album/{id}", a.admin(func(w http.ResponseWriter, r *http.Request) error { return a.albumOne(w, r, true) }))
	mux.HandleFunc("GET /api/admin/album/{id}/thumb", a.admin(a.albumThumb))
	mux.HandleFunc("GET /api/admin/album/{id}/file", a.admin(a.albumFile))
	mux.HandleFunc("DELETE /api/admin/album/{id}", a.admin(func(w http.ResponseWriter, r *http.Request) error { return a.albumDelete(w, r, 0) }))
	mux.HandleFunc("DELETE /api/admin/album/{id}/reports", a.admin(a.albumReportsClose))
	mux.HandleFunc("DELETE /api/admin/album-comments/{id}", a.admin(func(w http.ResponseWriter, r *http.Request) error { return a.commentDelete(w, r, 0) }))
}

// ---------- looking ----------

func (a *App) albumList(w http.ResponseWriter, r *http.Request, _ *player) error {
	wall := r.URL.Query().Get("wall")
	if wall != "photo" && wall != "meme" {
		return bad("bad_request")
	}
	e, err := a.albumEdition(r)
	if err != nil {
		return err
	}
	return a.albumPages(w, r, false, "i.edition_id = ? AND i.wall = ?", e.ID, wall)
}

// albumEdition is the edition that the page asks for, or else the active one.
func (a *App) albumEdition(r *http.Request) (*edition, error) {
	if !r.URL.Query().Has("edition") {
		return a.needEdition()
	}
	id, err := strconv.ParseInt(r.URL.Query().Get("edition"), 10, 64)
	if err != nil {
		return nil, errNotFound
	}
	return a.store.editionByID(id)
}

// adminAlbum shows both walls, with what players reported first.
func (a *App) adminAlbum(w http.ResponseWriter, r *http.Request) error {
	if r.URL.Query().Has("reported") {
		return a.albumPages(w, r, true, "EXISTS (SELECT 1 FROM album_reports WHERE item_id = i.id)")
	}
	e, err := a.albumEdition(r)
	if err != nil {
		return err
	}
	return a.albumPages(w, r, true, "i.edition_id = ?", e.ID)
}

// albumPages gives one page, older than ?before, or everything since ?from so
// that an open page can refresh what it already shows.
func (a *App) albumPages(w http.ResponseWriter, r *http.Request, admin bool, where string, args ...any) error {
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
	limit := albumPage
	if before > 0 {
		where, args = where+" AND i.id < ?", append(args, before)
	} else if from > 0 {
		where, args, limit = where+" AND i.id >= ?", append(args, from), maxAlbumLoaded
	}
	items, err := a.store.albumItems(where, limit+1, args...)
	if err != nil {
		return err
	}
	more := len(items) > limit
	if more {
		items = items[:limit]
	} else if from > 0 && before == 0 {
		var older int
		if err := a.store.db.QueryRow(`SELECT COUNT(*) FROM album_items i WHERE `+
			strings.Replace(where, "i.id >= ?", "i.id < ?", 1), args...).Scan(&older); err != nil {
			return err
		}
		more = older > 0
	}
	if !admin {
		hideReports(items)
	}
	rules, err := a.store.albumRules()
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"items": items, "more": more, "videoMB": rules.VideoMB})
}

// hideReports keeps it between the reporter and the organiser.
func hideReports(items []albumItem) {
	for i := range items {
		items[i].Reports = 0
	}
}

func (a *App) albumItemOf(r *http.Request) (*albumItem, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return a.store.albumItem(id)
}

func (a *App) albumOne(w http.ResponseWriter, r *http.Request, admin bool) error {
	i, err := a.albumItemOf(r)
	if err != nil {
		return err
	}
	if !admin {
		i.Reports = 0
	}
	cs, err := a.store.albumComments(i.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"item": i, "comments": cs})
}

func (a *App) albumThumb(w http.ResponseWriter, r *http.Request) error {
	i, err := a.albumItemOf(r)
	if err != nil {
		return err
	}
	var data []byte
	if err := a.store.db.QueryRow("SELECT thumb FROM album_items WHERE id = ?", i.ID).Scan(&data); err != nil {
		return err
	}
	if data == nil {
		return errNotFound
	}
	keepForLogin(w)
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Write(data)
	return nil
}

// keepForLogin lets the browser keep a file for a while, for this login only.
func keepForLogin(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Vary", "Cookie")
}

func (a *App) albumFile(w http.ResponseWriter, r *http.Request) error {
	i, err := a.albumItemOf(r)
	if err != nil {
		return err
	}
	return a.sendAlbumFile(w, r, i)
}

func (a *App) sendAlbumFile(w http.ResponseWriter, r *http.Request, i *albumItem) error {
	f, err := os.Open(filepath.Join(a.store.filesDir(), i.file))
	if errors.Is(err, os.ErrNotExist) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	defer f.Close()
	keepForLogin(w)
	w.Header().Set("Content-Type", albumTypes[i.Kind])
	if r.URL.Query().Has("download") {
		w.Header().Set("Content-Disposition", `attachment; filename="lanhalla-`+strconv.FormatInt(i.ID, 10)+albumExt[i.Kind]+`"`)
	}
	t, _ := time.Parse(time.RFC3339, i.Created)
	http.ServeContent(w, r, "", t, slowFile{f, http.NewResponseController(w)})
	return nil
}

// slowFile gives a slow phone more time for as long as it keeps reading.
type slowFile struct {
	io.ReadSeeker
	rc *http.ResponseController
}

func (f slowFile) Read(b []byte) (int, error) {
	f.rc.SetWriteDeadline(time.Now().Add(time.Minute))
	return f.ReadSeeker.Read(b)
}

// albumZip sends everything in one file, while reading it from the disk.
func (a *App) albumZip(w http.ResponseWriter, r *http.Request) error {
	select {
	case a.albumZips <- struct{}{}:
		defer func() { <-a.albumZips }()
	default:
		return fail(http.StatusServiceUnavailable, "busy")
	}
	e, err := a.albumEdition(r)
	if err != nil {
		return err
	}
	items, err := a.store.albumItems("i.edition_id = ?", maxAlbumItems, e.ID)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return errNotFound
	}
	slices.Reverse(items)
	name := "Lanhalla " + zipName(e.Name) + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename=\"lanparty.zip\"; filename*=UTF-8''"+url.PathEscape(name))
	z := zip.NewWriter(w)
	rc := http.NewResponseController(w)
	for _, i := range items {
		if err := a.zipOne(z, rc, i); err != nil {
			// Half a zip must not look like a whole one, so break the connection.
			log.Printf("album: download stopped: %v", err)
			panic(http.ErrAbortHandler)
		}
	}
	if err := z.Close(); err != nil {
		panic(http.ErrAbortHandler)
	}
	return nil
}

func (a *App) zipOne(z *zip.Writer, rc *http.ResponseController, i albumItem) error {
	f, err := os.Open(filepath.Join(a.store.filesDir(), i.file))
	if errors.Is(err, os.ErrNotExist) {
		return nil // deleted in the meantime
	}
	if err != nil {
		return err
	}
	defer f.Close()
	t, _ := time.Parse(time.RFC3339, i.Created)
	t = t.Local()
	dir := map[string]string{"photo": "album", "meme": "memes"}[i.Wall]
	out, err := z.CreateHeader(&zip.FileHeader{
		// The number keeps two files from getting the same name.
		Name:   fmt.Sprintf("%s/%s %s %d%s", dir, t.Format("2006-01-02 15.04"), zipName(i.Name), i.ID, albumExt[i.Kind]),
		Method: zip.Store, Modified: t,
	})
	if err != nil {
		return err
	}
	_, err = io.Copy(out, slowFile{f, rc})
	return err
}

// zipName makes a name that every system accepts.
func zipName(s string) string {
	s = strings.Map(func(c rune) rune {
		if c < ' ' || strings.ContainsRune(`<>:"/\|?*`, c) {
			return '_'
		}
		return c
	}, s)
	return strings.Trim(s, ". ")
}

// ---------- adding ----------

func (a *App) albumUpload(w http.ResponseWriter, r *http.Request, p *player) error {
	if !a.albumPosts.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "album_slow_down")
	}
	q := r.URL.Query()
	item := albumItem{Wall: q.Get("wall")}
	if item.Wall != "photo" && item.Wall != "meme" {
		return bad("bad_request")
	}
	var err error
	if item.Caption, err = cleanText(q.Get("caption"), 140, false); err != nil {
		return err
	}
	if r.ContentLength < 1 {
		return bad("album_bad_file")
	}
	rules, err := a.store.albumRules()
	if err != nil {
		return err
	}
	if free, err := freeBytes(a.store.dir); err != nil {
		log.Printf("album: free space: %v", err)
	} else if free < keepFree+2*uint64(r.ContentLength) {
		return fail(http.StatusConflict, "album_full")
	}
	select {
	case a.albumUploads <- struct{}{}:
		defer func() { <-a.albumUploads }()
	default:
		return fail(http.StatusServiceUnavailable, "busy")
	}
	rc := http.NewResponseController(w)
	body := bufio.NewReader(slowBody{http.MaxBytesReader(w, r.Body, max(maxChatFile, rules.VideoMB<<20)), rc})
	start, _ := body.Peek(12)
	var id int64
	if len(start) == 12 && slices.Contains([]string{"ftyp", "moov", "mdat", "wide", "free", "skip"}, string(start[4:8])) {
		if rules.VideoMB == 0 {
			return bad("album_no_video")
		}
		if r.ContentLength > rules.VideoMB<<20 {
			return fail(http.StatusRequestEntityTooLarge, "album_too_big")
		}
		id, err = a.addVideo(item, p.ID, body)
	} else {
		id, err = a.addPicture(item, p.ID, body)
	}
	rc.SetWriteDeadline(time.Now().Add(time.Minute))
	if err != nil {
		return err
	}
	if err := a.store.tidyAlbum(10 * time.Minute); err != nil {
		log.Printf("album: %v", err)
	}
	a.hub.changed()
	return writeJSON(w, http.StatusOK, map[string]int64{"id": id})
}

// slowBody gives a slow phone more time for as long as it keeps sending.
type slowBody struct {
	io.Reader
	rc *http.ResponseController
}

func (b slowBody) Read(p []byte) (int, error) {
	b.rc.SetReadDeadline(time.Now().Add(time.Minute))
	return b.Reader.Read(p)
}

func (a *App) addPicture(item albumItem, player int64, body io.Reader) (int64, error) {
	data, err := io.ReadAll(io.LimitReader(body, maxChatFile+1))
	if err != nil || len(data) > maxChatFile {
		return 0, bad("album_bad_file")
	}
	f, err := cleanPicture(data, maxAlbumPhoto)
	if err != nil {
		return 0, bad("album_bad_file")
	}
	thumb, err := thumbnail(f.data)
	if err != nil {
		return 0, err
	}
	item.Kind, item.Width, item.Height, item.Size = "photo", f.width, f.height, int64(len(f.data))
	if f.typ == "image/gif" {
		item.Kind = "gif"
	}
	tmp, clean, err := a.store.writeTemp(bytes.NewReader(f.data))
	if err != nil {
		return 0, err
	}
	defer clean()
	return a.store.newAlbumItem(item, player, tmp, thumb)
}

func (a *App) addVideo(item albumItem, player int64, body io.Reader) (int64, error) {
	src, clean, err := a.store.albumTemp()
	if err != nil {
		return 0, err
	}
	defer clean() // the upload itself, which can still hold a location
	size, err := io.Copy(src, body)
	if err != nil {
		if e := new(os.PathError); errors.As(err, &e) {
			return 0, err // the disk of this PC
		}
		return 0, bad("album_bad_file")
	}
	v, err := inspectVideo(src, size)
	if err == errBadVideo {
		return 0, bad("album_bad_video")
	}
	if err != nil {
		return 0, err
	}
	tmp, clean2, err := a.store.writeTemp(v.reader(src))
	if err != nil {
		return 0, err
	}
	defer clean2()
	item.Kind, item.Width, item.Height, item.Size = "video", v.width, v.height, v.size
	return a.store.newAlbumItem(item, player, tmp, nil)
}

// albumPoster adds the still of a video. The phone makes it, because this
// program cannot look inside a video. It can be set once.
func (a *App) albumPoster(w http.ResponseWriter, r *http.Request, p *player) error {
	i, err := a.albumItemOf(r)
	if err != nil {
		return err
	}
	if i.PlayerID != p.ID {
		return fail(http.StatusForbidden, "album_not_yours")
	}
	if i.Kind != "video" || i.Thumb {
		return errChanged
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		return bad("album_bad_file")
	}
	f, err := cleanPicture(data, albumThumbSide)
	if err != nil || f.typ != "image/jpeg" {
		return bad("album_bad_file")
	}
	if _, err := a.store.db.Exec("UPDATE album_items SET thumb = ? WHERE id = ? AND thumb IS NULL", f.data, i.ID); err != nil {
		return err
	}
	return a.done(w)
}

// ---------- reacting ----------

func (a *App) albumReact(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Emoji string `json:"emoji"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Emoji != "" && !isEmoji(in.Emoji) {
		return bad("bad_request")
	}
	i, err := a.albumItemOf(r)
	if err != nil {
		return err
	}
	if !a.chatPosts.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	if in.Emoji == "" {
		_, err = a.store.db.Exec("DELETE FROM album_reactions WHERE item_id = ? AND player_id = ?", i.ID, p.ID)
	} else {
		_, err = a.store.db.Exec(`INSERT INTO album_reactions (item_id, player_id, emoji) SELECT id, ?, ? FROM album_items WHERE id = ?
			ON CONFLICT DO UPDATE SET emoji = excluded.emoji`, p.ID, in.Emoji, i.ID)
	}
	if err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) albumComment(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Text string `json:"text"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	text, err := cleanText(in.Text, 300, true)
	if err != nil {
		return err
	}
	i, err := a.albumItemOf(r)
	if err != nil {
		return err
	}
	if !a.chatPosts.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	res, err := a.store.db.Exec(`INSERT INTO album_comments (item_id, player_id, text, created) SELECT id, ?, ?, ? FROM album_items
		WHERE id = ? AND (SELECT COUNT(*) FROM album_comments WHERE item_id = album_items.id) < ?`, p.ID, text, now(), i.ID, maxAlbumComments)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fail(http.StatusConflict, "too_many_items")
	}
	return a.done(w)
}

func (a *App) albumReport(w http.ResponseWriter, r *http.Request, p *player) error {
	i, err := a.albumItemOf(r)
	if err != nil {
		return err
	}
	if i.PlayerID == p.ID {
		return bad("bad_request")
	}
	if _, err := a.store.db.Exec("INSERT INTO album_reports (item_id, player_id) SELECT id, ? FROM album_items WHERE id = ? ON CONFLICT DO NOTHING", p.ID, i.ID); err != nil {
		return err
	}
	return a.done(w)
}

// ---------- deleting ----------

// albumDelete erases one item. player is 0 for the organiser, who can delete all.
func (a *App) albumDelete(w http.ResponseWriter, r *http.Request, player int64) error {
	i, err := a.albumItemOf(r)
	if err != nil {
		return err
	}
	if player != 0 && i.PlayerID != player {
		return fail(http.StatusForbidden, "album_not_yours")
	}
	var files []string
	err = a.store.tx(func(tx *sql.Tx) (err error) {
		files, err = deleteAlbumItems(tx, "id = ?", i.ID)
		return
	})
	if err != nil {
		return err
	}
	a.store.removeAlbumFiles(files)
	return a.done(w)
}

// commentDelete is for the writer, the owner of the photo and the organiser.
func (a *App) commentDelete(w http.ResponseWriter, r *http.Request, player int64) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	res, err := a.store.db.Exec(`DELETE FROM album_comments WHERE id = ?1 AND (?2 = 0 OR player_id = ?2
		OR EXISTS (SELECT 1 FROM album_items WHERE id = item_id AND player_id = ?2))`, id, player)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	return a.done(w)
}

func (a *App) albumReportsClose(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if _, err := a.store.db.Exec("DELETE FROM album_reports WHERE item_id = ?", id); err != nil {
		return err
	}
	return a.done(w)
}

// ---------- organiser ----------

func (a *App) saveAlbumRules(w http.ResponseWriter, r *http.Request) error {
	var in albumRules
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.VideoMB < 0 || in.VideoMB > 1000 || in.TotalGB < 1 || in.TotalGB > 500 {
		return bad("bad_request")
	}
	if _, err := a.store.db.Exec("UPDATE org SET album_video_mb = ?, album_total_gb = ?, album_screen = ?", in.VideoMB, in.TotalGB, in.Screen); err != nil {
		return err
	}
	return a.done(w)
}

// albumState is what the management page shows about the album.
func (a *App) albumState() (map[string]any, error) {
	rules, err := a.store.albumRules()
	if err != nil {
		return nil, err
	}
	var count, used, reports int64
	err = a.store.db.QueryRow("SELECT COUNT(*), COALESCE(SUM(size), 0), (SELECT COUNT(DISTINCT item_id) FROM album_reports) FROM album_items").Scan(&count, &used, &reports)
	return map[string]any{"rules": rules, "count": count, "used": used, "reports": reports}, err
}

// ---------- big screen ----------

// screenAlbum lists the latest items. A screen cannot send its secret along
// with a picture, so every item gets a key of its own, made from that secret.
func (a *App) screenAlbum(w http.ResponseWriter, r *http.Request) error {
	token, err := a.screenToken(r)
	if err != nil {
		return err
	}
	rules, err := a.store.albumRules()
	if err != nil {
		return err
	}
	type slide struct {
		ID      int64  `json:"id"`
		Kind    string `json:"kind"`
		Name    string `json:"name"`
		Caption string `json:"caption"`
		Src     string `json:"src"`
	}
	out := []slide{}
	if rules.Screen {
		// What someone has reported waits until the organiser has looked.
		items, err := a.store.albumItems("i.edition_id = (SELECT id FROM editions WHERE active = 1) AND NOT EXISTS (SELECT 1 FROM album_reports WHERE item_id = i.id)", 100)
		if err != nil {
			return err
		}
		for _, i := range items {
			out = append(out, slide{i.ID, i.Kind, i.Name, i.Caption, fmt.Sprintf("/api/screen/album/%d?key=%s", i.ID, screenKey(token, i.ID))})
		}
	}
	return writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func screenKey(token string, id int64) string {
	m := hmac.New(sha256.New, []byte(token))
	fmt.Fprintf(m, "album %d", id)
	return hex.EncodeToString(m.Sum(nil))
}

func (a *App) screenAlbumFile(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var token string
	if err := a.store.db.QueryRow("SELECT screen_token FROM org").Scan(&token); err != nil {
		return err
	}
	if token == "" || subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("key")), []byte(screenKey(token, id))) != 1 {
		return fail(http.StatusUnauthorized, "bad_link")
	}
	i, err := a.store.albumItem(id)
	if err != nil {
		return err
	}
	if rules, err := a.store.albumRules(); err != nil {
		return err
	} else if !rules.Screen || i.Reports > 0 {
		return errNotFound
	}
	return a.sendAlbumFile(w, r, i)
}
