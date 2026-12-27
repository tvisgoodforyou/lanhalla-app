package server

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/image/draw"
)

// albumTables is part of the migrations: never change it once released.
//
// The photos and videos themselves are files next to the database. A file never
// changes once it is there.
const albumTables = `
ALTER TABLE org ADD COLUMN album_video_mb INTEGER NOT NULL DEFAULT 100;
ALTER TABLE org ADD COLUMN album_total_gb INTEGER NOT NULL DEFAULT 10;
ALTER TABLE org ADD COLUMN album_screen INTEGER NOT NULL DEFAULT 1;
CREATE TABLE album_items (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  edition_id INTEGER NOT NULL REFERENCES editions(id),
  player_id INTEGER NOT NULL REFERENCES players(id),
  wall TEXT NOT NULL CHECK (wall IN ('photo','meme')),
  kind TEXT NOT NULL CHECK (kind IN ('photo','gif','video')),
  caption TEXT NOT NULL DEFAULT '',
  file TEXT NOT NULL UNIQUE,
  size INTEGER NOT NULL,
  width INTEGER NOT NULL,
  height INTEGER NOT NULL,
  created TEXT NOT NULL,
  thumb BLOB
);
CREATE INDEX album_items_wall ON album_items(edition_id, wall, id);
CREATE INDEX album_items_player ON album_items(player_id);
CREATE TABLE album_reactions (
  item_id INTEGER NOT NULL REFERENCES album_items(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id),
  emoji TEXT NOT NULL,
  PRIMARY KEY (item_id, player_id)
);
CREATE TABLE album_comments (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  item_id INTEGER NOT NULL REFERENCES album_items(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id),
  text TEXT NOT NULL,
  created TEXT NOT NULL
);
CREATE INDEX album_comments_item ON album_comments(item_id, id);
CREATE TABLE album_reports (
  item_id INTEGER NOT NULL REFERENCES album_items(id) ON DELETE CASCADE,
  player_id INTEGER NOT NULL REFERENCES players(id),
  PRIMARY KEY (item_id, player_id)
);
`

const (
	maxAlbumPhoto    = 2560 // the longest side in pixels
	albumThumbSide   = 480
	albumPage        = 60
	maxAlbumItems    = 5000
	maxAlbumLoaded   = 1000
	maxAlbumComments = 200
	keepFree         = 2 << 30 // never fill the disk of the organiser's PC
)

var albumTypes = map[string]string{"photo": "image/jpeg", "gif": "image/gif", "video": "video/mp4"}
var albumExt = map[string]string{"photo": ".jpg", "gif": ".gif", "video": ".mp4"}

type albumReaction struct {
	PlayerID int64  `json:"playerId"`
	Name     string `json:"name"`
	Emoji    string `json:"emoji"`
}

type albumItem struct {
	ID        int64           `json:"id"`
	Wall      string          `json:"wall"`
	Kind      string          `json:"kind"`
	Caption   string          `json:"caption"`
	Width     int             `json:"width"`
	Height    int             `json:"height"`
	Size      int64           `json:"size"`
	Created   string          `json:"created"`
	PlayerID  int64           `json:"playerId"`
	Name      string          `json:"name"`
	Thumb     bool            `json:"thumb"`
	Comments  int             `json:"comments"`
	Reports   int             `json:"reports,omitempty"` // for the organiser only
	Reactions []albumReaction `json:"reactions"`
	file      string
}

type albumComment struct {
	ID       int64  `json:"id"`
	PlayerID int64  `json:"playerId"`
	Name     string `json:"name"`
	Text     string `json:"text"`
	Created  string `json:"created"`
}

type albumRules struct {
	VideoMB int64 `json:"videoMB"` // 0 means no videos
	TotalGB int64 `json:"totalGB"`
	Screen  bool  `json:"screen"`
}

func (s *Store) albumRules() (r albumRules, err error) {
	err = s.db.QueryRow("SELECT album_video_mb, album_total_gb, album_screen FROM org").Scan(&r.VideoMB, &r.TotalGB, &r.Screen)
	return
}

// albumItems returns items, newest first. Those of old editions stay to be seen,
// and everyone can still react to them.
func (s *Store) albumItems(where string, limit int, args ...any) ([]albumItem, error) {
	items, err := query(s, func(r *sql.Rows, i *albumItem) error {
		i.Reactions = []albumReaction{}
		return r.Scan(&i.ID, &i.Wall, &i.Kind, &i.Caption, &i.Width, &i.Height, &i.Size, &i.Created, &i.PlayerID, &i.Name, &i.Thumb, &i.Comments, &i.Reports, &i.file)
	}, `SELECT i.id, i.wall, i.kind, i.caption, i.width, i.height, i.size, i.created, p.id, p.name, i.thumb IS NOT NULL,
		(SELECT COUNT(*) FROM album_comments WHERE item_id = i.id), (SELECT COUNT(*) FROM album_reports WHERE item_id = i.id), i.file
		FROM album_items i JOIN players p ON p.id = i.player_id
		WHERE `+where+fmt.Sprintf(" ORDER BY i.id DESC LIMIT %d", limit), args...)
	if err != nil || len(items) == 0 {
		return items, err
	}
	idx := map[int64]int{}
	ids := make([]string, len(items))
	for k, i := range items {
		idx[i.ID] = k
		ids[k] = fmt.Sprint(i.ID)
	}
	type row struct {
		item int64
		albumReaction
	}
	rs, err := query(s, func(r *sql.Rows, x *row) error { return r.Scan(&x.item, &x.PlayerID, &x.Name, &x.Emoji) },
		"SELECT r.item_id, p.id, p.name, r.emoji FROM album_reactions r JOIN players p ON p.id = r.player_id WHERE r.item_id IN ("+strings.Join(ids, ",")+") ORDER BY r.rowid")
	for _, x := range rs {
		i := &items[idx[x.item]]
		i.Reactions = append(i.Reactions, x.albumReaction)
	}
	return items, err
}

func (s *Store) albumItem(id int64) (*albumItem, error) {
	items, err := s.albumItems("i.id = ?", 1, id)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, errNotFound
	}
	return &items[0], nil
}

func (s *Store) albumComments(item int64) ([]albumComment, error) {
	return query(s, func(r *sql.Rows, c *albumComment) error {
		return r.Scan(&c.ID, &c.PlayerID, &c.Name, &c.Text, &c.Created)
	},
		"SELECT c.id, p.id, p.name, c.text, c.created FROM album_comments c JOIN players p ON p.id = c.player_id WHERE c.item_id = ? ORDER BY c.id", item)
}

// albumSummary is the small part that the first page shows.
func (s *Store) albumSummary() (map[string]any, error) {
	var n int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM album_items i JOIN editions e ON e.id = i.edition_id WHERE e.active = 1").Scan(&n); err != nil {
		return nil, err
	}
	type small struct {
		ID   int64  `json:"id"`
		Kind string `json:"kind"`
	}
	last, err := query(s, func(r *sql.Rows, x *small) error { return r.Scan(&x.ID, &x.Kind) },
		"SELECT i.id, i.kind FROM album_items i JOIN editions e ON e.id = i.edition_id WHERE e.active = 1 AND i.thumb IS NOT NULL ORDER BY i.id DESC LIMIT 4")
	return map[string]any{"count": n, "last": last}, err
}

// newAlbumItem moves a finished temporary file to its place and writes it down.
func (s *Store) newAlbumItem(i albumItem, player int64, tmp string, thumb []byte) (int64, error) {
	name := "album" + strings.ToLower(rand.Text()) + albumExt[i.Kind]
	path := filepath.Join(s.filesDir(), name)
	if err := os.Rename(tmp, path); err != nil {
		return 0, err
	}
	var id int64
	err := s.tx(func(tx *sql.Tx) error {
		var used, limit, count int64
		if err := tx.QueryRow("SELECT COALESCE(SUM(size), 0), COUNT(*), (SELECT album_total_gb FROM org) FROM album_items").Scan(&used, &count, &limit); err != nil {
			return err
		}
		if used+i.Size > limit<<30 || count >= maxAlbumItems {
			return fail(http.StatusConflict, "album_full")
		}
		// Checked again here: an upload can take minutes.
		res, err := tx.Exec(`INSERT INTO album_items (edition_id, player_id, wall, kind, caption, file, size, width, height, created, thumb)
			SELECT e.id, p.id, ?, ?, ?, ?, ?, ?, ?, ?, ? FROM editions e, players p WHERE e.active = 1 AND p.id = ? AND p.deleted = 0`,
			i.Wall, i.Kind, i.Caption, name, i.Size, i.Width, i.Height, now(), thumb, player)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return fail(http.StatusConflict, "no_edition")
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		removeFile(path)
	}
	return id, err
}

// deleteAlbumItems erases items with everything that belongs to them. The
// files can only go after the transaction, so it returns their names.
func deleteAlbumItems(tx *sql.Tx, where string, args ...any) ([]string, error) {
	rows, err := tx.Query("DELETE FROM album_items WHERE "+where+" RETURNING file", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []string
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, rows.Err()
}

func (s *Store) removeAlbumFiles(files []string) {
	for _, f := range files {
		removeFile(filepath.Join(s.filesDir(), f))
	}
}

func removeFile(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		// Windows keeps a file that someone is watching. tidyAlbum gets it later.
		log.Printf("album: %v", err)
	}
}

var albumFileRE = regexp.MustCompile(`^album[a-z0-9]{26}\.(jpg|gif|mp4)$`)

const uploadPrefix = ".album-"

// tidyAlbum removes files that belong to no item, such as an upload that broke
// off. At the start nothing is being uploaded, so then age does not matter.
func (s *Store) tidyAlbum(age time.Duration) error {
	dir := s.filesDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	// Asked after reading the folder: a file is always there before its row.
	names, err := query(s, func(r *sql.Rows, n *string) error { return r.Scan(n) }, "SELECT file FROM album_items")
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, n := range names {
		known[n] = true
	}
	for _, e := range entries {
		if known[e.Name()] || (!albumFileRE.MatchString(e.Name()) && !strings.HasPrefix(e.Name(), uploadPrefix)) {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) >= age {
			removeFile(filepath.Join(dir, e.Name()))
		}
	}
	return nil
}

// albumTemp makes an empty temporary file and a function that cleans it up.
func (s *Store) albumTemp() (*os.File, func(), error) {
	if err := os.MkdirAll(s.filesDir(), 0o700); err != nil {
		return nil, nil, err
	}
	f, err := os.CreateTemp(s.filesDir(), uploadPrefix+"*")
	if err != nil {
		return nil, nil, err
	}
	return f, func() {
		f.Close()
		os.Remove(f.Name()) // already gone when it was renamed
	}, nil
}

// writeTemp fills a temporary file and closes it, ready to be renamed.
func (s *Store) writeTemp(src io.Reader) (path string, clean func(), err error) {
	f, clean, err := s.albumTemp()
	if err != nil {
		return "", nil, err
	}
	if _, err = io.Copy(f, src); err == nil {
		err = f.Sync()
	}
	if err2 := f.Close(); err == nil {
		err = err2
	}
	if err != nil {
		clean()
		return "", nil, err
	}
	return f.Name(), clean, nil
}

// thumbnail makes a small JPEG of a picture that has already been cleaned.
func thumbnail(data []byte) ([]byte, error) {
	fileMu.Lock()
	defer fileMu.Unlock()
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if m := max(w, h); m > albumThumbSide {
		w, h = max(1, w*albumThumbSide/m), max(1, h*albumThumbSide/m)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	var buf bytes.Buffer
	err = jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 80})
	return buf.Bytes(), err
}
