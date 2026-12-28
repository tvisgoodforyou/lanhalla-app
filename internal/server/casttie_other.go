//go:build !windows && !linux

package server

import "os/exec"

// startTied is only complete on Windows and Linux, where Lanhalla runs for real.
func startTied(cmd *exec.Cmd) (release func(), err error) { return func() {}, cmd.Start() }
