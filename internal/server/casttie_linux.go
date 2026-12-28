package server

import (
	"os/exec"
	"runtime"
	"syscall"
)

// startTied starts a helper program that Linux stops when Lanhalla stops, also
// after a crash. It gets a process group of its own: Ctrl+C in the terminal is
// for Lanhalla, which then stops the helper itself.
//
// Linux looks at the thread that started the helper, so the caller keeps that
// thread until it calls release, after the helper has stopped.
func startTied(cmd *exec.Cmd) (release func(), err error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	runtime.LockOSThread()
	if err := cmd.Start(); err != nil {
		runtime.UnlockOSThread()
		return nil, err
	}
	return runtime.UnlockOSThread, nil
}
