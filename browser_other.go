//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
)

func startBrowser(url string) error {
	open := "xdg-open"
	if runtime.GOOS == "darwin" {
		open = "open"
	} else if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("no desktop") // xdg-open would look for a browser in the terminal
	}
	cmd := exec.Command(open, url)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
