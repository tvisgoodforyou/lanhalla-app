package main

import "golang.org/x/sys/windows"

func startBrowser(url string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	address, err := windows.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, address, nil, nil, windows.SW_SHOWNORMAL)
}
