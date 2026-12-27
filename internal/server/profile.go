package server

import (
	"bytes"
	"database/sql"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
)

// profileColumns is part of the migrations: never change it once released.
//
// photo_version is the moment the photo was chosen, and 0 without a photo.
const profileColumns = `
ALTER TABLE players ADD COLUMN clan TEXT NOT NULL DEFAULT '';
ALTER TABLE players ADD COLUMN photo BLOB;
ALTER TABLE players ADD COLUMN photo_version INTEGER NOT NULL DEFAULT 0;
`

const (
	maxClan   = 6
	photoSize = 320
)

// cleanPhoto cuts the middle square out of an uploaded picture and draws it
// again. What is stored is always our own file, without location or notes.
func cleanPhoto(data []byte) ([]byte, error) {
	fileMu.Lock()
	defer fileMu.Unlock()
	src, err := decodePicture(data)
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	from := image.Rect(0, 0, side, side).Add(b.Min).Add(image.Pt((b.Dx()-side)/2, (b.Dy()-side)/2))
	size := min(side, photoSize)
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, from, draw.Over, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 86}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func (a *App) saveClan(w http.ResponseWriter, r *http.Request, p *player) error {
	var in struct {
		Clan string `json:"clan"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !a.profiles.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	// The pages put the brackets around it.
	clan, err := cleanText(strings.NewReplacer("[", "", "]", "").Replace(in.Clan), maxClan, false)
	if err != nil {
		return err
	}
	if _, err := a.store.db.Exec("UPDATE players SET clan = ? WHERE id = ? AND deleted = 0", clan, p.ID); err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) savePhoto(w http.ResponseWriter, r *http.Request, p *player) error {
	if !a.profiles.take(strconv.FormatInt(p.ID, 10)) {
		return fail(http.StatusTooManyRequests, "chat_slow_down")
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxLogoBytes))
	if err != nil {
		return bad("bad_photo")
	}
	photo, err := cleanPhoto(data)
	if err != nil {
		return bad("bad_photo")
	}
	if _, err := a.store.db.Exec("UPDATE players SET photo = ?, photo_version = ? WHERE id = ? AND deleted = 0",
		photo, time.Now().UnixMilli(), p.ID); err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) deletePhoto(w http.ResponseWriter, r *http.Request, p *player) error {
	if _, err := a.store.db.Exec("UPDATE players SET photo = NULL, photo_version = 0 WHERE id = ?", p.ID); err != nil {
		return err
	}
	return a.done(w)
}

func (a *App) playerPhoto(w http.ResponseWriter, r *http.Request, _ *player) error {
	return a.adminPhoto(w, r)
}

func (a *App) adminPhoto(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	photos, err := query(a.store, func(r *sql.Rows, b *[]byte) error { return r.Scan(b) },
		"SELECT photo FROM players WHERE id = ? AND deleted = 0 AND photo IS NOT NULL", id)
	if err != nil {
		return err
	}
	if len(photos) == 0 {
		return errNotFound
	}
	// The browser may keep it for a while, but only for the same login. A new
	// photo gets a new address.
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Vary", "Cookie")
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(photos[0])))
	w.Write(photos[0]) // a phone that goes away is not a fault of the server
	return nil
}

// clearProfile lets the organiser take away a photo, clan tag and status that do
// not belong at the party.
func (a *App) clearProfile(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	res, err := a.store.db.Exec("UPDATE players SET clan = '', photo = NULL, photo_version = 0, status = '', status_note = '', status_until = '' WHERE id = ? AND deleted = 0", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	return a.done(w)
}
