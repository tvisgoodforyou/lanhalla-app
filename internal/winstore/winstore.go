// Package winstore is what is different when Lanhalla comes from the Microsoft
// Store. Windows then keeps the program read-only, and what the program saves in
// a folder of its own that goes away when Lanhalla is removed.
package winstore

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// ImportOld copies the data of the version from the zip to dir, once, so that
// someone who changes to the Store version keeps everything. The old folder is
// only read. It reports whether something was copied.
//
// Lanhalla already holds its port here, so the old version is not running.
func ImportOld(old, dir string) (bool, error) {
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		return false, err // there is data here already
	}
	if _, err := os.Stat(filepath.Join(old, "lanhalla.db")); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = nil // nothing to copy
		}
		return false, err
	}
	// The folder only gets its name when everything is there. After a crash or
	// a full disk it starts again.
	part := dir + ".part"
	if err := os.RemoveAll(part); err != nil {
		return false, err
	}
	err := copyTree(old, part)
	if err == nil {
		err = os.Rename(part, dir)
	}
	if err != nil {
		os.RemoveAll(part)
		return false, err
	}
	return true, nil
}

func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		switch {
		case d.IsDir() && rel == "tmp":
			return fs.SkipDir
		case d.IsDir():
			return os.MkdirAll(target, 0o700)
		case !d.Type().IsRegular():
			return nil
		}
		return copyFile(path, target)
	})
}

func copyFile(from, to string) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if err == nil {
		err = dst.Sync()
	}
	return errors.Join(err, dst.Close())
}
