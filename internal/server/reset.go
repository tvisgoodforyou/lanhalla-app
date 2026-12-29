package server

import (
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Starting all over erases everything, also the organisation, the password, the
// other admins and the keys of other services. Much of that is in use while
// Lanhalla runs, so the button only leaves a note. Lanhalla then stops, erases
// its data and starts again. When that is interrupted, the next start goes on.

const resetNote = "erase-everything"

// ours is everything that Lanhalla makes in its folder. Nothing else is touched:
// with -data the folder can also hold files of someone else.
var ours = []string{
	"lanhalla.db", "lanhalla.db-wal", "lanhalla.db-shm", "lanhalla.db-journal", "files", "backups", "tmp",
	"backup.json", "cast.json", "discord.json", "lights.json", "machine.json", "map.json", "outside.json", "push.json", "sso.json",
	"mediamtx.yml", "tunnel.yml",
}

// startOver is for the main organiser, who types the name of the organisation to
// confirm, so that one wrong click can never do this.
func (a *App) startOver(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	name, err := cleanText(in.Name, 40, true)
	if err != nil {
		return err
	}
	a.backups.mu.Lock() // first wait for a backup or a restore that is busy
	defer a.backups.mu.Unlock()
	o, err := a.store.org()
	if err != nil {
		return err
	}
	if !strings.EqualFold(name, o.Name) {
		return bad("wrong_name")
	}
	if err := os.WriteFile(filepath.Join(a.store.dir, resetNote), nil, 0o600); err != nil {
		return err
	}
	// The second folder, such as a USB stick, is only known now.
	left := false
	if err := a.backups.forget(); err != nil {
		log.Printf("deleting old backups: %v", err)
		left = true
	}
	a.again.Store(true)
	a.quitOnce.Do(func() { close(a.quit) })
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "backupsLeft": left})
}

// Again tells, after Quit, that Lanhalla has to start again.
func (a *App) Again() bool { return a.again.Load() }

// FinishReset erases what Lanhalla keeps in dir when the organiser asked for
// that. Nothing may have the data open. The folder itself stays, so that the
// Store version does not take over the data of an earlier version again.
func FinishReset(dir string) error {
	note := filepath.Join(dir, resetNote)
	if _, err := os.Stat(note); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	for _, name := range ours {
		if err := eraseSoon(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return eraseSoon(note) // last, so that half a job is never taken for a whole one
}

// eraseSoon tries for a while: on Windows a virus scanner can hold a file.
func eraseSoon(path string) error {
	var err error
	for range 20 {
		if err = os.RemoveAll(path); err == nil {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return err
}
