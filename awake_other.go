//go:build !windows && !linux

package main

// stayAwake is only complete on Windows and Linux, where Lanhalla runs for real.
func stayAwake() error { return nil }
