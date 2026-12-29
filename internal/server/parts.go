package server

import (
	"net/http"
	"slices"
	"strings"
)

// Parts are what an organisation can turn off when it does not use them. A part
// that is off is gone from every menu and refused by the server. Its data stays,
// so that it is all there again when the part is turned on.

// partsOff is part of the migrations: never change it once released.
const partsOff = `ALTER TABLE org ADD COLUMN parts_off TEXT NOT NULL DEFAULT '';`

// parts names each part and the addresses that belong to it, with everything
// below them. The page has the same names in parts.js.
var parts = map[string][]string{
	"tournaments": {"/api/admin/tournaments"},
	"chat":        {"/api/chats", "/api/messages", "/api/files", "/api/gifs"},
	"buddies":     {"/api/buddies"},
	"album": {"/api/album", "/api/album.zip", "/api/album-comments", "/api/screen/album",
		"/api/admin/album", "/api/admin/album.zip", "/api/admin/album-rules", "/api/admin/album-comments"},
	"wheel":   {"/api/draws", "/api/admin/draws"},
	"food":    {"/api/food", "/api/admin/food"},
	"costs":   {"/api/costs", "/api/admin/costs"},
	"fame":    {"/api/hall", "/api/editions"},
	"bingo":   {"/api/bingo", "/api/admin/bingo"},
	"eggs":    {"/api/eggs"},
	"awards":  {"/api/awards", "/api/admin/awards"},
	"shame":   {"/api/shame", "/api/admin/shame"},
	"push":    {"/api/push"},
	"servers": {"/api/admin/servers"},

	"nextgame": {"/api/nextgame", "/api/admin/nextgame"},
	"guesses":  {"/api/guesses", "/api/admin/guesses"},
	"music":    {"/api/music", "/api/admin/music"},
	"trials":   {"/api/trials", "/api/admin/trials", "/api/admin/trial-times"},
	"quiz":     {"/api/quiz", "/api/admin/quiz"},
	"recap":    {"/api/recap", "/api/admin/recap", "/api/screen/recap"},
}

func partOf(path string) string {
	for name, list := range parts {
		for _, p := range list {
			if path == p || strings.HasPrefix(path, p+"/") {
				return name
			}
		}
	}
	return ""
}

// off tells whether the organisation turned this part off.
func (o org) off(part string) bool { return slices.Contains(o.Off, part) }

// partGate refuses the addresses of a part that is off.
func (a *App) partGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		part := partOf(r.URL.Path)
		if part == "" {
			next.ServeHTTP(w, r)
			return
		}
		a.wrap(func(w http.ResponseWriter, r *http.Request) error {
			o, err := a.store.org()
			if err != nil {
				return err
			}
			if o.off(part) {
				return fail(http.StatusForbidden, "part_off")
			}
			next.ServeHTTP(w, r)
			return nil
		})(w, r)
	})
}

func (a *App) saveParts(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Off []string `json:"off"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	slices.Sort(in.Off)
	in.Off = slices.Compact(in.Off)
	for _, name := range in.Off {
		if parts[name] == nil {
			return bad("bad_request")
		}
	}
	if err := a.store.setPartsOff(in.Off); err != nil {
		return err
	}
	return a.done(w)
}

func (s *Store) setPartsOff(names []string) error {
	_, err := s.db.Exec("UPDATE org SET parts_off = ?", strings.Join(names, ","))
	return err
}
