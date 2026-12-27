package server

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A database of a separate test version, with other steps in the same places,
// is refused as it is. One of an earlier release is brought up to date.
func TestOpenOlderDatabase(t *testing.T) {
	all := migrations
	defer func() { migrations = all }()
	for name, steps := range map[string][]string{
		"admins first": {all[0], all[1], all[2], adminTables},
		"album first":  {all[0], all[1], all[2], albumTables},
		"tools first":  {all[0], all[1], all[2], drawTables + foodTables},
		"profile":      {all[0], all[1], all[2], profileColumns},
		"release 1":    all[:1],
		"release 0.6":  all[:3],
		"tournaments":  all[:4],
	} {
		path := filepath.Join(t.TempDir(), "x.db")
		migrations = steps
		s, err := OpenStore(path)
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
		before, _ := os.ReadFile(path)
		migrations = all
		s, err = OpenStore(path)
		if err == nil {
			s.Close()
		}
		if release := len(steps) != 4 || name == "tournaments"; release != (err == nil) {
			t.Errorf("%s: got %v", name, err)
		} else if !release {
			if after, _ := os.ReadFile(path); !bytes.Equal(before, after) || !strings.Contains(err.Error(), "testversie") {
				t.Errorf("%s: changed, or the wrong message: %v", name, err)
			}
		}
	}
}
