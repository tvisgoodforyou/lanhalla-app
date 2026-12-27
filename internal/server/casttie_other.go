//go:build !windows

package server

import "os"

// tieToUs is only needed on Windows, where Lanhalla runs for real.
func tieToUs(*os.Process) (release func()) { return func() {} }
