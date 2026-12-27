package server

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func fullParty(t *testing.T) (a *App, h http.Handler, admin *client, codes []string) {
	a, h = newApp(t)
	admin, _, codes = setUp(t, h)
	os.MkdirAll(a.store.filesDir(), 0o700)
	for name, text := range map[string]string{"foto1.jpg": "eerste foto", ".half.jpg": "nog bezig"} {
		if err := os.WriteFile(filepath.Join(a.store.filesDir(), name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return
}

func players(c *client) int {
	return len(c.call(200, "GET", "/api/admin/state", nil)["players"].([]any))
}

func TestBackupAndRestore(t *testing.T) {
	a, h, admin, codes := fullParty(t)
	noor := login(t, h, codes[0])
	name := admin.call(200, "POST", "/api/admin/backups", nil)["name"].(string)

	admin.call(200, "DELETE", "/api/admin/players/2", nil)
	admin.call(200, "PUT", "/api/admin/edition", m{"name": "Zomer", "from": "2027-02-19", "to": "2027-02-21", "place": ""})
	photo := filepath.Join(a.store.filesDir(), "foto1.jpg")
	os.Remove(photo)
	os.WriteFile(filepath.Join(a.store.filesDir(), "foto2.jpg"), []byte("later"), 0o600)

	noor.call(403, "POST", "/api/admin/backups/"+name+"/restore", nil)
	admin.call(404, "POST", "/api/admin/backups/..%2Flanhalla.db/restore", nil)
	admin.call(200, "POST", "/api/admin/backups/"+name+"/restore", nil)

	admin.call(401, "GET", "/api/admin/state", nil) // its own passwords count again
	admin.call(200, "POST", "/api/admin/login", m{"password": "een lang wachtwoord"})
	if n := players(admin); n != 4 {
		t.Errorf("%d players after the restore, want 4", n)
	}
	if got := admin.call(200, "GET", "/api/admin/state", nil)["edition"].(m)["name"]; got != "Winter" {
		t.Errorf("the party is called %v", got)
	}
	if data, _ := os.ReadFile(photo); string(data) != "eerste foto" {
		t.Error("the photo is not back")
	}
	if _, err := os.Stat(filepath.Join(a.store.filesDir(), "foto2.jpg")); err == nil {
		t.Error("a later photo is still there")
	}
	noor.call(200, "GET", "/api/me", nil) // players stay logged in
	var n int
	a.store.db.QueryRow("SELECT COUNT(*) FROM pragma_database_list WHERE name = 'backup'").Scan(&n)
	if n != 0 {
		t.Error("the backup is still attached")
	}

	// The state from before the restore was saved, so this can be undone.
	list := admin.call(200, "GET", "/api/admin/backups", nil)["items"].([]any)
	if len(list) == 0 {
		t.Fatal("no backups")
	}
	admin.call(200, "POST", "/api/admin/backups/"+list[0].(m)["name"].(string)+"/restore", nil)
	admin.call(200, "POST", "/api/admin/login", m{"password": "een lang wachtwoord"})
	if n := players(admin); n != 3 {
		t.Errorf("%d players after undoing, want 3", n)
	}
}

func TestBackupOnAnotherPC(t *testing.T) {
	_, _, admin, codes := fullParty(t)
	name := admin.call(200, "POST", "/api/admin/backups", nil)["name"].(string)
	data := admin.raw("GET", "/api/admin/backups/"+name, "", nil).Body.Bytes()

	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range z.File {
		if f.Name != "lanhalla.db" && f.Name != "files/foto1.jpg" {
			t.Errorf("%s does not belong in a backup", f.Name)
		}
	}

	_, h2 := newApp(t)
	other := at(t, h2, pcAddr, pcHost)
	other.call(200, "POST", "/api/admin/password", m{"password": "een ander wachtwoord"})
	other.call(404, "POST", "/api/admin/backup-upload/restore", nil)
	w := other.raw("PUT", "/api/admin/backup-upload", "", data)
	if w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte(`"party":"Winter","players":4`)) {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	other.call(200, "POST", "/api/admin/backup-upload/restore", nil)
	other.call(401, "POST", "/api/admin/login", m{"password": "een ander wachtwoord"})
	other.call(200, "POST", "/api/admin/login", m{"password": "een lang wachtwoord"})
	login(t, h2, codes[0])
}

func TestBadBackupsAreRefused(t *testing.T) {
	a, _, admin, _ := fullParty(t)
	name := admin.call(200, "POST", "/api/admin/backups", nil)["name"].(string)
	good, err := os.ReadFile(filepath.Join(a.backups.own(), name))
	if err != nil {
		t.Fatal(err)
	}
	z, _ := zip.NewReader(bytes.NewReader(good), int64(len(good)))
	r, _ := z.Open("lanhalla.db")
	db, _ := io.ReadAll(r)

	changed := func(sqls ...string) []byte {
		p := filepath.Join(t.TempDir(), "x.db")
		os.WriteFile(p, db, 0o600)
		d, err := sql.Open("sqlite", p)
		if err != nil {
			t.Fatal(err)
		}
		d.SetMaxOpenConns(1)
		for _, q := range sqls {
			if _, err := d.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		d.Close()
		out, _ := os.ReadFile(p)
		return out
	}
	pack := func(files ...any) []byte {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		for i := 0; i < len(files); i += 2 {
			f, _ := w.Create(files[i].(string))
			f.Write(files[i+1].([]byte))
		}
		w.Close()
		return b.Bytes()
	}
	broken := bytes.Clone(good)
	broken[len(broken)/3] ^= 0xff
	x := []byte("x")
	for what, data := range map[string][]byte{
		"no zip":           []byte("hallo"),
		"cut off":          good[:len(good)/2],
		"damaged":          broken,
		"no database":      pack("files/a.jpg", x),
		"not a database":   pack("lanhalla.db", bytes.Repeat(x, 5000)),
		"outside":          pack("lanhalla.db", db, "files/../../evil.jpg", x),
		"windows path":     pack("lanhalla.db", db, `files/..\evil.jpg`, x),
		"absolute":         pack("lanhalla.db", db, "/evil.jpg", x),
		"other file":       pack("lanhalla.db", db, "backup.json", x),
		"twice":            pack("lanhalla.db", db, "lanhalla.db", db),
		"trigger":          pack("lanhalla.db", changed("CREATE TRIGGER t AFTER INSERT ON matches BEGIN DELETE FROM players; END")),
		"extra table":      pack("lanhalla.db", changed("CREATE TABLE evil (x)")),
		"missing table":    pack("lanhalla.db", changed("DROP TABLE streams")),
		"broken reference": pack("lanhalla.db", changed("PRAGMA foreign_keys = OFF", "INSERT INTO games (edition_id, name, mode) VALUES (99, 'x', 'solo')")),
		"version zero":     pack("lanhalla.db", changed("PRAGMA user_version = 0")),
	} {
		w := admin.raw("PUT", "/api/admin/backup-upload", "", data)
		if w.Code != 400 || !bytes.Contains(w.Body.Bytes(), []byte("bad_backup")) {
			t.Errorf("%s: got %d %s", what, w.Code, w.Body)
		}
		admin.call(404, "POST", "/api/admin/backup-upload/restore", nil)
	}
	w := admin.raw("PUT", "/api/admin/backup-upload", "", pack("lanhalla.db", changed("PRAGMA user_version = 999")))
	if !bytes.Contains(w.Body.Bytes(), []byte("backup_newer")) {
		t.Errorf("a newer version gave %d %s", w.Code, w.Body)
	}
	if n := players(admin); n != 4 {
		t.Errorf("%d players left", n)
	}
	if left, _ := filepath.Glob(filepath.Join(a.store.dir, "*evil*")); left != nil {
		t.Error("a file escaped:", left)
	}
}

func TestOldBackupIsUpgraded(t *testing.T) {
	all := migrations
	p := filepath.Join(t.TempDir(), "oud.db")
	migrations = all[:1]
	s, err := OpenStore(p)
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	s.db.Exec("INSERT INTO editions (name, date_from, date_to) VALUES ('Oud', '2026-01-01', '2026-01-02')")
	s.Close()
	db, _ := os.ReadFile(p)
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	f, _ := z.Create("lanhalla.db")
	f.Write(db)
	z.Close()
	_, _, admin, _ := fullParty(t)
	if w := admin.raw("PUT", "/api/admin/backup-upload", "", b.Bytes()); w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	admin.call(200, "POST", "/api/admin/backup-upload/restore", nil)
	admin.call(200, "POST", "/api/admin/password", m{"password": "een nieuw wachtwoord"})
	if got := admin.call(200, "GET", "/api/admin/state", nil)["edition"].(m)["name"]; got != "Oud" {
		t.Errorf("got %v", got)
	}
}

func TestSecondFolder(t *testing.T) {
	a, _, admin, _ := fullParty(t)
	usb := filepath.Join(t.TempDir(), "usb")
	for _, dir := range []string{"usb", `\\server\share`, "//server/share", filepath.Join(usb, "te", "diep")} {
		admin.call(400, "PUT", "/api/admin/backup-folder", m{"dir": dir})
	}
	admin.call(200, "PUT", "/api/admin/backup-folder", m{"dir": usb})
	other := filepath.Join(usb, "lanhalla-2026-01-01-120000-anderepc.zip")
	os.WriteFile(other, []byte("van een andere pc"), 0o600)
	for i := range keepBackups + 2 {
		// The names go by the second, so make older ones by hand.
		old := "lanhalla-2026-01-0" + string(rune('1'+i)) + "-120000-" + a.backups.settings.ID + ".zip"
		os.MkdirAll(a.backups.own(), 0o700)
		os.WriteFile(filepath.Join(a.backups.own(), old), nil, 0o600)
		os.WriteFile(filepath.Join(usb, old), nil, 0o600)
	}
	admin.call(200, "POST", "/api/admin/backups", nil)
	for _, dir := range []string{a.backups.own(), usb} {
		if items, _ := a.backups.list(dir); len(items) != keepBackups || items[0].Size == 0 {
			t.Errorf("%s: %v", dir, items)
		}
	}

	os.Rename(usb, usb+"-weg")
	admin.call(200, "POST", "/api/admin/backups", nil)
	if got := admin.call(200, "GET", "/api/admin/backups", nil)["problem"]; got != "backup_dir" {
		t.Errorf("a missing stick gives %v", got)
	}
	os.Rename(usb+"-weg", usb)

	// Deleting the party also deletes its backups, but not those of another PC.
	admin.call(200, "DELETE", "/api/admin/party", m{"name": "Winter"})
	for _, dir := range []string{a.backups.own(), usb, a.store.filesDir()} {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.Name() != filepath.Base(other) {
				t.Errorf("%s is still in %s", e.Name(), dir)
			}
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("the backup of another PC is gone")
	}
}
