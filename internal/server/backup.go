package server

import (
	"archive/zip"
	"compress/flate"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// A backup is one zip with a copy of the database and of the files next to it.
//
// The app makes one by itself every half hour when something changed, keeps the
// last ones in its own folder, and also puts them in a second folder that the
// organiser can choose, such as a USB stick. That choice belongs to this PC, so
// it is not in the database.
const (
	backupEvery   = 30 * time.Minute
	keepBackups   = 5
	backupDB      = "lanhalla.db"
	maxBackupSize = 100 << 30
	spareRoom     = 500 << 20 // always leave this much room on the disk
	slowTransfer  = 2 * time.Hour
)

var (
	backupName = regexp.MustCompile(`^lanhalla-\d{4}-\d{2}-\d{2}-\d{6}-([a-z0-9]{8})\.zip$`)
	fileName   = regexp.MustCompile(`^[a-z0-9]{1,64}(\.[a-z0-9]{1,5})?$`)
)

type backups struct {
	mu       sync.Mutex // one backup, restore or wipe at a time
	store    *Store
	dir      string // the folder with everything of this PC
	stateMu  sync.Mutex
	settings backupSettings
	problem  string // what went wrong the last time, as an error code
	upload   string // a checked backup that waits for a yes
	changes  int64
}

// backupSettings is kept in backup.json. ID marks the backups of this PC, so
// that the app never deletes those of another one on the same USB stick.
type backupSettings struct {
	ID  string `json:"id"`
	Dir string `json:"dir"`
}

func newBackups(s *Store) (*backups, error) {
	b := &backups{store: s, dir: s.dir}
	os.RemoveAll(b.tmp()) // left behind when the app was closed halfway
	data, err := os.ReadFile(b.settingsFile())
	if err == nil {
		err = json.Unmarshal(data, &b.settings)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("backup.json: %v", err)
	}
	if !regexp.MustCompile(`^[a-z0-9]{8}$`).MatchString(b.settings.ID) {
		b.settings.ID = strings.ToLower(rand.Text()[:8])
		return b, b.saveSettings()
	}
	return b, nil
}

func (b *backups) settingsFile() string { return filepath.Join(b.dir, "backup.json") }
func (b *backups) own() string          { return filepath.Join(b.dir, "backups") }
func (b *backups) tmp() string          { return filepath.Join(b.dir, "tmp") }

func (b *backups) saveSettings() error {
	data, err := json.Marshal(b.settings)
	if err != nil {
		return err
	}
	return os.WriteFile(b.settingsFile(), data, 0o600)
}

func (b *backups) secondDir() string {
	b.stateMu.Lock()
	defer b.stateMu.Unlock()
	return b.settings.Dir
}

func (b *backups) setProblem(code string) {
	b.stateMu.Lock()
	defer b.stateMu.Unlock()
	b.problem = code
}

type backupItem struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Created string `json:"created"`
}

// list returns the backups of this PC in a folder, the newest first.
func (b *backups) list(dir string) ([]backupItem, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return []backupItem{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []backupItem{}
	for _, e := range entries {
		m := backupName.FindStringSubmatch(e.Name())
		if m == nil || m[1] != b.settings.ID || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue // just deleted
		}
		out = append(out, backupItem{e.Name(), info.Size(), e.Name()[9:19] + "T" + e.Name()[20:22] + ":" + e.Name()[22:24]})
	}
	slices.SortFunc(out, func(x, y backupItem) int { return strings.Compare(y.Name, x.Name) })
	return out, nil
}

// run makes the automatic backups until the app stops.
func (b *backups) run(ctx context.Context) {
	tick := time.NewTicker(backupEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		var n int64
		b.mu.Lock()
		err := b.store.db.QueryRow("SELECT total_changes()").Scan(&n)
		same := n == b.changes
		b.mu.Unlock()
		if err != nil || same {
			continue
		}
		if e, err := b.store.edition(); err != nil || e == nil {
			continue // nothing worth keeping yet
		}
		if _, err := b.make(); err != nil {
			log.Printf("automatic backup: %v", err)
		}
	}
}

// make writes a new backup and returns its name.
func (b *backups) make() (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.makeLocked()
}

func (b *backups) makeLocked() (name string, err error) {
	defer func() {
		if err != nil {
			b.setProblem(backupProblem(err))
		}
	}()
	var changes int64
	if err := b.store.db.QueryRow("SELECT total_changes()").Scan(&changes); err != nil {
		return "", err
	}
	size, err := b.dataSize()
	if err != nil {
		return "", err
	}
	for _, d := range []string{b.tmp(), b.own()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return "", err
		}
	}
	// Room for the copy of the database and for the zip.
	if err := needRoom(b.dir, 2*size); err != nil {
		return "", err
	}
	copyPath := filepath.Join(b.tmp(), "copy.db")
	defer os.Remove(copyPath)
	os.Remove(copyPath)
	if err := b.store.copyTo(copyPath); err != nil {
		return "", err
	}
	name = fmt.Sprintf("lanhalla-%s-%s.zip", time.Now().Format("2006-01-02-150405"), b.settings.ID)
	target := filepath.Join(b.own(), name)
	if err := writeWhole(target, func(w io.Writer) error { return b.writeZip(w, copyPath) }); err != nil {
		return "", err
	}
	b.changes = changes
	b.prune(b.own())
	b.setProblem("")
	if dir := b.secondDir(); dir != "" {
		// The backup itself worked, so this only leaves a warning.
		if err := b.copyBackup(target, dir); err != nil {
			log.Printf("backup in the second folder: %v", err)
			b.setProblem("backup_dir")
		} else {
			b.prune(dir)
		}
	}
	return name, nil
}

func backupProblem(err error) string {
	var e apiError
	if errors.As(err, &e) {
		return e.code
	}
	return "backup_failed"
}

func (b *backups) dataSize() (uint64, error) {
	var total uint64
	for _, p := range []string{b.store.path, b.store.path + "-wal", b.store.filesDir()} {
		err := filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil || d.IsDir() {
				return err
			}
			if info, err := d.Info(); err == nil {
				total += uint64(info.Size())
			}
			return nil
		})
		if err != nil {
			return 0, err
		}
	}
	return total, nil
}

func needRoom(dir string, size uint64) error {
	free, err := freeBytes(dir)
	if err != nil {
		return err
	}
	if free < size+spareRoom {
		return fail(http.StatusInsufficientStorage, "disk_full")
	}
	return nil
}

// writeWhole writes a file under another name first, so that a file with the
// real name is always complete.
func writeWhole(path string, write func(io.Writer) error) error {
	part := path + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = write(f)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(part, path)
	}
	if err != nil {
		os.Remove(part)
	}
	return err
}

func (b *backups) writeZip(w io.Writer, db string) error {
	z := zip.NewWriter(w)
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
	add := func(name, path string, method uint16) error {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		to, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: method, Modified: time.Now()})
		if err != nil {
			return err
		}
		_, err = io.Copy(to, f)
		return err
	}
	if err := add(backupDB, db, zip.Deflate); err != nil {
		return err
	}
	// These never change once they are there. One that is deleted while we are
	// busy is not needed any more.
	entries, err := os.ReadDir(b.store.filesDir())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range entries {
		if !fileName.MatchString(e.Name()) || !e.Type().IsRegular() {
			continue
		}
		if err := add("files/"+e.Name(), filepath.Join(b.store.filesDir(), e.Name()), zip.Store); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return z.Close()
}

func (b *backups) copyBackup(from, dir string) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if err := needRoom(dir, uint64(info.Size())); err != nil {
		return err
	}
	return writeWhole(filepath.Join(dir, filepath.Base(from)), func(w io.Writer) error {
		_, err := io.Copy(w, src)
		return err
	})
}

// prune keeps the newest backups in a folder.
func (b *backups) prune(dir string) {
	items, err := b.list(dir)
	if err != nil {
		log.Printf("old backups: %v", err)
		return
	}
	for i, x := range items {
		if i >= keepBackups {
			if err := os.Remove(filepath.Join(dir, x.Name)); err != nil {
				log.Printf("old backup: %v", err)
			}
		}
	}
}

// forget deletes all backups that the app made on this PC.
func (b *backups) forget() error {
	b.upload = ""
	var problem error
	for _, dir := range []string{b.own(), b.secondDir()} {
		if dir == "" {
			continue
		}
		items, err := b.list(dir)
		if err != nil {
			problem = err
			continue
		}
		if _, err := os.Stat(dir); err != nil && dir != b.own() {
			problem = err // the USB stick is not there
		}
		for _, x := range items {
			if err := os.Remove(filepath.Join(dir, x.Name)); err != nil {
				problem = err
			}
		}
	}
	if err := os.RemoveAll(b.tmp()); err != nil {
		problem = err
	}
	return problem
}

// ---------- putting a backup back ----------

// backupInfo tells what is in a backup before it replaces everything.
type backupInfo struct {
	Party   string `json:"party"`
	Players int    `json:"players"`
	Created string `json:"created"`
}

var errBadBackup = bad("bad_backup")

// unpack checks a backup and puts it in a folder. A backup can come from
// anywhere, so nothing in it is trusted: only the names we know are read, and
// the database must have exactly the tables that Lanhalla makes itself.
func (b *backups) unpack(path, dir string) (*backupInfo, error) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return nil, errBadBackup
	}
	defer z.Close()
	var total uint64
	seen := map[string]bool{}
	info := backupInfo{}
	for _, f := range z.File {
		name, isFile := strings.CutPrefix(f.Name, "files/")
		if seen[f.Name] || !f.Mode().IsRegular() || (isFile && !fileName.MatchString(name)) || (!isFile && f.Name != backupDB) {
			return nil, errBadBackup
		}
		if !isFile {
			info.Created = f.Modified.Local().Format("2006-01-02T15:04")
		}
		seen[f.Name] = true
		if f.UncompressedSize64 > maxBackupSize-total {
			return nil, errBadBackup
		}
		total += f.UncompressedSize64
	}
	if !seen[backupDB] {
		return nil, errBadBackup
	}
	if err := needRoom(b.dir, 2*total); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		return nil, err
	}
	for _, f := range z.File {
		if err := unpackOne(f, filepath.Join(dir, filepath.FromSlash(f.Name))); err != nil {
			return nil, err
		}
	}
	s, err := openForeign(filepath.Join(dir, backupDB))
	if err != nil {
		return nil, err
	}
	defer s.Close()
	err = s.db.QueryRow("SELECT COALESCE((SELECT name FROM editions WHERE active = 1), ''), (SELECT COUNT(*) FROM players WHERE deleted = 0)").
		Scan(&info.Party, &info.Players)
	return &info, err
}

func unpackOne(f *zip.File, path string) error {
	from, err := f.Open()
	if err != nil {
		return errBadBackup
	}
	defer from.Close()
	to, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer to.Close()
	// The reader checks the size and the checksum that the zip promises.
	if _, err := io.Copy(to, from); err != nil {
		if errors.Is(err, zip.ErrFormat) || errors.Is(err, zip.ErrChecksum) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, new(flate.CorruptInputError)) {
			return errBadBackup
		}
		return err
	}
	return to.Close()
}

// restore replaces everything with a backup. The current state is saved first,
// so that a restore can be undone.
func (b *backups) restore(path string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	dir := filepath.Join(b.tmp(), "restore")
	defer os.RemoveAll(dir)
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if _, err := b.unpack(path, dir); err != nil {
		return err
	}
	if e, err := b.store.edition(); err != nil {
		return err
	} else if e != nil {
		// This may push out the oldest backup, also the one that we just unpacked.
		if _, err := b.makeLocked(); err != nil {
			return err
		}
	}
	// First add the files, then switch the database in one step, and only then
	// remove what is no longer used. Stopping halfway never loses anything.
	keep := map[string]bool{}
	if err := os.MkdirAll(b.store.filesDir(), 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(filepath.Join(dir, "files"))
	if err != nil {
		return err
	}
	for _, e := range entries {
		keep[e.Name()] = true
		if err := os.Rename(filepath.Join(dir, "files", e.Name()), filepath.Join(b.store.filesDir(), e.Name())); err != nil {
			return err
		}
	}
	if err := b.store.replaceWith(filepath.Join(dir, backupDB)); err != nil {
		return err
	}
	b.store.clearFiles(keep)
	b.upload = ""
	return nil
}

// ---------- the pages ----------

func (a *App) backupList(w http.ResponseWriter, r *http.Request) error {
	items, err := a.backups.list(a.backups.own())
	if err != nil {
		return err
	}
	a.backups.stateMu.Lock()
	defer a.backups.stateMu.Unlock()
	return writeJSON(w, http.StatusOK, map[string]any{"items": items, "dir": a.backups.settings.Dir, "problem": a.backups.problem})
}

func (a *App) backupMake(w http.ResponseWriter, r *http.Request) error {
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(slowTransfer))
	if _, err := a.needEdition(); err != nil {
		return err
	}
	name, err := a.backups.make()
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]string{"name": name})
}

func (a *App) backupPath(r *http.Request) (string, error) {
	name := r.PathValue("name")
	items, err := a.backups.list(a.backups.own())
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(items, func(x backupItem) bool { return x.Name == name }) {
		return "", errNotFound
	}
	return filepath.Join(a.backups.own(), name), nil
}

func (a *App) backupDownload(w http.ResponseWriter, r *http.Request) error {
	path, err := a.backupPath(r)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return errNotFound
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(slowTransfer))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+info.Name()+`"`)
	w.Header().Set("Content-Length", fmt.Sprint(info.Size()))
	w.WriteHeader(http.StatusOK)
	io.Copy(w, f)
	return nil
}

func (a *App) backupRestore(w http.ResponseWriter, r *http.Request) error {
	path, err := a.backupPath(r)
	if err != nil {
		return err
	}
	return a.putBack(w, path)
}

func (a *App) putBack(w http.ResponseWriter, path string) error {
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(slowTransfer))
	resume := a.moments.pause()
	err := a.backups.restore(path)
	resume()
	if err != nil {
		return err
	}
	return a.done(w)
}

// backupUpload checks a backup from somewhere else and tells what is in it.
// Nothing is replaced yet.
func (a *App) backupUpload(w http.ResponseWriter, r *http.Request) error {
	b := a.backups
	b.mu.Lock()
	defer b.mu.Unlock()
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Now().Add(slowTransfer))
	rc.SetWriteDeadline(time.Now().Add(slowTransfer))
	if r.ContentLength < 1 || r.ContentLength > maxBackupSize {
		return errBadBackup
	}
	if err := needRoom(b.dir, uint64(r.ContentLength)); err != nil {
		return err
	}
	if err := os.MkdirAll(b.tmp(), 0o700); err != nil {
		return err
	}
	b.upload = ""
	path := filepath.Join(b.tmp(), "upload.zip")
	err := writeWhole(path, func(f io.Writer) error {
		_, err := io.Copy(f, http.MaxBytesReader(w, r.Body, maxBackupSize))
		return err
	})
	if err != nil {
		return err
	}
	dir := filepath.Join(b.tmp(), "check")
	defer os.RemoveAll(dir)
	os.RemoveAll(dir)
	info, err := b.unpack(path, dir)
	if err != nil {
		os.Remove(path)
		return err
	}
	b.upload = path
	return writeJSON(w, http.StatusOK, info)
}

func (a *App) backupRestoreUpload(w http.ResponseWriter, r *http.Request) error {
	a.backups.mu.Lock()
	path := a.backups.upload
	a.backups.mu.Unlock()
	if path == "" {
		return errNotFound
	}
	if err := a.putBack(w, path); err != nil {
		return err
	}
	os.Remove(path)
	return nil
}

func (a *App) backupFolder(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Dir string `json:"dir"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	b := a.backups
	dir := strings.TrimSpace(in.Dir)
	if dir != "" {
		// No network paths: opening one can send the Windows login elsewhere.
		if !filepath.IsAbs(dir) || strings.HasPrefix(filepath.ToSlash(dir), "//") {
			return bad("backup_dir")
		}
		dir = filepath.Clean(dir)
		if err := tryFolder(dir); err != nil {
			return bad("backup_dir")
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stateMu.Lock()
	b.settings.Dir, b.problem = dir, ""
	err := b.saveSettings()
	b.stateMu.Unlock()
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func tryFolder(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	f, err := os.CreateTemp(dir, "lanhalla-*.part")
	if err != nil {
		return err
	}
	f.Close()
	return os.Remove(f.Name())
}

// ---------- the database ----------

// endAdminLogins keeps logins of organisers out of a backup, and ends them when
// a backup is put back: from then on its own passwords count.
const endAdminLogins = "DELETE FROM sessions WHERE kind = 'admin'; DELETE FROM admin_sessions"

// filesDir holds the files that are too big for the database. Each has a random
// name that fits fileName and never changes once it is there.
func (s *Store) filesDir() string { return filepath.Join(s.dir, "files") }

// clearFiles deletes everything in the files folder that is not in keep.
func (s *Store) clearFiles(keep map[string]bool) error {
	entries, err := os.ReadDir(s.filesDir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !keep[e.Name()] {
			if e := os.RemoveAll(filepath.Join(s.filesDir(), e.Name())); e != nil {
				log.Printf("deleting a file: %v", e)
				err = e
			}
		}
	}
	return err
}

func dbURL(path, params string) string {
	p := filepath.ToSlash(path)
	if p[0] != '/' {
		p = "/" + p // file:///C:/...
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: params}
	return u.String()
}

// copyTo writes a copy of the database. It uses its own connection, so that the
// app goes on in the meantime. Logins of organisers are left out.
func (s *Store) copyTo(path string) error {
	db, err := sql.Open("sqlite", dbURL(s.path, url.Values{"_pragma": {"busy_timeout(5000)"}}.Encode()))
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec("VACUUM INTO ?", path); err != nil {
		return err
	}
	c, err := sql.Open("sqlite", dbURL(path, url.Values{"_pragma": {"secure_delete(1)"}}.Encode()))
	if err != nil {
		return err
	}
	defer c.Close()
	_, err = c.Exec(endAdminLogins)
	return err
}

// openForeign checks a database from a backup and brings it up to date.
func openForeign(path string) (*Store, error) {
	db, err := sql.Open("sqlite", dbURL(path, url.Values{"_pragma": {"trusted_schema(0)", "cell_size_check(1)"}}.Encode()))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	err = checkForeign(db)
	db.Close()
	if err != nil {
		return nil, err
	}
	return OpenStore(path)
}

func checkForeign(db *sql.DB) error {
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v < 1 {
		return errBadBackup
	}
	if v > len(migrations) {
		return bad("backup_newer")
	}
	// Compare with a fresh database of the same version. Anything extra, such as
	// a trigger that would run later, makes it a file that we did not make.
	fresh, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return err
	}
	defer fresh.Close()
	fresh.SetMaxOpenConns(1)
	for _, m := range migrations[:v] {
		if _, err := fresh.Exec(m); err != nil {
			return err
		}
	}
	want, err := schema(fresh)
	if err != nil {
		return err
	}
	if got, err := schema(db); err != nil || !slices.Equal(got, want) {
		return errBadBackup
	}
	var ok string
	if err := db.QueryRow("PRAGMA integrity_check(1)").Scan(&ok); err != nil || ok != "ok" {
		return errBadBackup
	}
	rows, err := db.Query("PRAGMA foreign_key_check")
	if err != nil {
		return errBadBackup
	}
	defer rows.Close()
	if rows.Next() || rows.Err() != nil {
		return errBadBackup
	}
	return nil
}

func schema(db *sql.DB) ([]string, error) {
	return query(&Store{db: db}, func(r *sql.Rows, s *string) error { return r.Scan(s) },
		"SELECT type || '|' || name || '|' || tbl_name || '|' || COALESCE(sql, '') FROM sqlite_master ORDER BY 1")
}

// replaceWith swaps the contents of every table for those of another, checked
// database, in one step.
func (s *Store) replaceWith(path string) error {
	ctx := context.Background()
	c, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := c.ExecContext(ctx, "ATTACH DATABASE ? AS backup", path); err != nil {
		return err
	}
	defer c.ExecContext(ctx, "DETACH DATABASE backup")
	tx, err := c.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	tables, err := tableNames(tx)
	if err != nil {
		return err
	}
	if _, err := tx.Exec("PRAGMA defer_foreign_keys = ON"); err != nil {
		return err
	}
	for _, t := range append(tables, "sqlite_sequence") {
		if _, err := tx.Exec(`DELETE FROM main."` + t + `"`); err != nil {
			return err
		}
	}
	for _, t := range append(tables, "sqlite_sequence") {
		if _, err := tx.Exec(`INSERT INTO main."` + t + `" SELECT * FROM backup."` + t + `"`); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(endAdminLogins); err != nil {
		return err
	}
	return tx.Commit()
}
