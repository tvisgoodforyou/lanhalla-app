//go:build !windows

package winstore

// Dir is only for Windows.
func Dir() string { return "" }
