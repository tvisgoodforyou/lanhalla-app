//go:build !windows

package server

import "golang.org/x/sys/unix"

// freeBytes tells how much room there is on the disk that holds a folder.
func freeBytes(dir string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}
