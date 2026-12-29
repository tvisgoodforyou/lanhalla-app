package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	createRequest = windows.NewLazySystemDLL("kernel32.dll").NewProc("PowerCreateRequest")
	setRequest    = windows.NewLazySystemDLL("kernel32.dll").NewProc("PowerSetRequest")
)

// reasonContext is REASON_CONTEXT, with room for the larger half of its union.
type reasonContext struct {
	version uint32
	flags   uint32
	reason  *uint16
	_       [2]uintptr
}

// stayAwake asks Windows not to go to sleep by itself. The screen can go off
// and the PC can lock. Windows forgets the request when Lanhalla ends, also
// after a crash, and no power setting changes.
func stayAwake() error {
	reason, err := windows.UTF16PtrFromString("Lanhalla: LAN party")
	if err != nil {
		return err
	}
	// Version 0 and flag 1 (POWER_REQUEST_CONTEXT_SIMPLE_STRING): a reason in one text.
	h, _, err := createRequest.Call(uintptr(unsafe.Pointer(&reasonContext{flags: 1, reason: reason})))
	if windows.Handle(h) == windows.InvalidHandle {
		return err
	}
	// 1 is PowerRequestSystemRequired. 3 is PowerRequestExecutionRequired: a PC
	// with Modern Standby must not pause Lanhalla either.
	for _, kind := range []uintptr{1, 3} {
		if ok, _, err := setRequest.Call(h, kind); ok == 0 {
			windows.CloseHandle(windows.Handle(h))
			return err
		}
	}
	return nil // the handle stays open for as long as Lanhalla runs
}
