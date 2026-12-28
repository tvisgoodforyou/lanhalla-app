package winstore

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(file string) string {
	b, _ := os.ReadFile(file)
	return string(b)
}

func TestImportOld(t *testing.T) {
	root := t.TempDir()
	old, dir := filepath.Join(root, "old"), filepath.Join(root, "state", "Lanhalla")
	if err := os.Mkdir(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if did, err := ImportOld(old, dir); did || err != nil {
		t.Fatal("a new user:", did, err)
	}
	write(t, filepath.Join(old, "lanhalla.db"), "party")
	write(t, filepath.Join(old, "lanhalla.db-wal"), "last results")
	write(t, filepath.Join(old, "files", "a.jpg"), "photo")
	write(t, filepath.Join(old, "tmp", "upload.zip"), "rubbish")
	write(t, filepath.Join(dir+".part", "lanhalla.db"), "half") // stopped halfway before
	if did, err := ImportOld(old, dir); !did || err != nil {
		t.Fatal(did, err)
	}
	for file, want := range map[string]string{"lanhalla.db": "party", "lanhalla.db-wal": "last results", "files/a.jpg": "photo", "tmp/upload.zip": ""} {
		if got := read(filepath.Join(dir, file)); got != want {
			t.Errorf("%s: %q", file, got)
		}
	}
	if read(filepath.Join(old, "lanhalla.db")) != "party" {
		t.Error("the old data changed")
	}
	// Only once: afterwards the new folder counts.
	write(t, filepath.Join(dir, "lanhalla.db"), "newer")
	if did, err := ImportOld(old, dir); did || err != nil || read(filepath.Join(dir, "lanhalla.db")) != "newer" {
		t.Fatal("newer data was overwritten:", did, err)
	}
}

// When copying fails, nothing half stays behind that looks like real data.
func TestImportFails(t *testing.T) {
	root := t.TempDir()
	old, dir := filepath.Join(root, "old"), filepath.Join(root, "missing", "Lanhalla")
	write(t, filepath.Join(old, "lanhalla.db"), "party")
	write(t, filepath.Join(root, "missing"), "a file, so no folder can be made here")
	if did, err := ImportOld(old, dir); did || err == nil {
		t.Fatal(did, err)
	}
	if read(filepath.Join(old, "lanhalla.db")) != "party" {
		t.Error("the old data changed")
	}
}
