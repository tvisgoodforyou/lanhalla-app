package main

import (
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// openPage prefers Edge and then Chrome, in a small window of its own: they
// can share one window with the video card doing the work.
func openPage(address string) error {
	for _, dir := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		for _, exe := range []string{`Microsoft\Edge\Application\msedge.exe`, `Google\Chrome\Application\chrome.exe`} {
			if root := os.Getenv(dir); root != "" {
				file := filepath.Join(root, exe)
				if _, err := os.Stat(file); err == nil && start(file, "--app="+address, "--window-size=520,760") == nil {
					return nil
				}
			}
		}
	}
	return start(filepath.Join(os.Getenv("SystemRoot"), "System32", "rundll32.exe"), "url.dll,FileProtocolHandler", address)
}

func start(file string, args ...string) error {
	cmd := exec.Command(file, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// tell shows a message, because this program has no window of its own.
func tell(text string) {
	t, err1 := windows.UTF16PtrFromString(text)
	c, err2 := windows.UTF16PtrFromString("Lanhalla")
	if err1 == nil && err2 == nil {
		windows.MessageBox(0, t, c, windows.MB_OK|windows.MB_ICONWARNING)
	}
}
