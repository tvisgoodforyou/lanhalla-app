//go:build !windows

package main

import (
	"os/exec"
	"runtime"
)

func startBrowser(url string) error {
	open := "xdg-open"
	if runtime.GOOS == "darwin" {
		open = "open"
	}
	cmd := exec.Command(open, url)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
