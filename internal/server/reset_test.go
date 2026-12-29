package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStartOver(t *testing.T) {
	dir, stick := t.TempDir(), t.TempDir()
	s, err := OpenStore(filepath.Join(dir, "lanhalla.db"))
	if err != nil {
		t.Fatal(err)
	}
	a := New(s, 8420, "test")
	h := a.Handler()
	admin, noor, _, _ := fillParty(t, s, h)
	admin.call(200, "PUT", "/api/admin/backup-folder", m{"dir": stick})
	admin.call(200, "POST", "/api/admin/backups", m{})
	files := func(dir string) (names []string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return
	}
	if len(files(stick)) != 1 {
		t.Fatal("no backup on the stick")
	}
	// The keys of other services, and files that are not ours.
	for _, f := range []string{a.discordFile(), a.ssoFile(), a.lightsFile(), a.castFile(), a.outsideFile(), a.pushFile(), a.mapFile(), a.machineFile(),
		filepath.Join(dir, "mediamtx.yml"), filepath.Join(dir, "tunnel.yml"), filepath.Join(dir, "vakantie.txt"), filepath.Join(stick, "vakantie.zip")} {
		if err := os.WriteFile(f, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	refused := func() {
		t.Helper()
		select {
		case <-a.Quit():
			t.Fatal("a refused request stopped Lanhalla")
		default:
		}
		if _, err := os.Stat(filepath.Join(dir, resetNote)); err == nil {
			t.Fatal("a refused request left a note")
		}
	}
	for _, name := range []string{"Winter", "Clu"} {
		if got := admin.call(400, "DELETE", "/api/admin/everything", m{"name": name})["error"]; got != "wrong_name" {
			t.Errorf("%q: got %v", name, got)
		}
	}
	admin.call(400, "DELETE", "/api/admin/everything", m{"name": ""})
	noor.call(403, "DELETE", "/api/admin/everything", m{"name": "Club"})
	at(t, h, pcAddr, pcHost).call(401, "DELETE", "/api/admin/everything", m{"name": "Club"})
	mate := at(t, h, pcAddr, pcHost)
	mate.call(200, "POST", "/api/admin/code", m{"code": admin.call(200, "POST", "/api/admin/admins", m{"name": "Derde"})["code"]})
	mate.call(403, "DELETE", "/api/admin/everything", m{"name": "Club"})
	away := at(t, h, lanAddr, lanHost) // the cookie of the organiser on another device
	away.cookies = admin.cookies
	away.call(403, "DELETE", "/api/admin/everything", m{"name": "Club"})
	refused()
	if err := FinishReset(dir); err != nil || len(files(dir)) < 10 {
		t.Fatal("erased without a note:", err)
	}

	if got := admin.call(200, "DELETE", "/api/admin/everything", m{"name": " club "}); got["backupsLeft"] != false {
		t.Error("backups left:", got)
	}
	<-a.Quit()
	if !a.Again() {
		t.Error("Lanhalla would not start again")
	}
	a.Shutdown()
	s.Close()
	if err := FinishReset(dir); err != nil {
		t.Fatal(err)
	}
	if got := files(dir); len(got) != 1 || got[0] != "vakantie.txt" {
		t.Error("left in the folder:", got)
	}
	if got := files(stick); len(got) != 1 || got[0] != "vakantie.zip" {
		t.Error("left on the stick:", got)
	}
}
