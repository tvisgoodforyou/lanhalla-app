package winstore

import (
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

var familyName = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCurrentPackageFamilyName")

// Dir is the folder for data that Windows gives to the Store version, or "" for
// the version from the zip.
func Dir() string {
	var name [256]uint16
	size := uint32(len(name))
	if r, _, _ := familyName.Call(uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&name[0]))); r != 0 {
		return "" // APPMODEL_ERROR_NO_PACKAGE
	}
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		return ""
	}
	return filepath.Join(local, "Packages", windows.UTF16ToString(name[:]), "LocalState")
}
