package server

import (
	"os"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

// startTied starts a helper program that stops when Lanhalla stops.
func startTied(cmd *exec.Cmd) (release func(), err error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return tieToUs(cmd.Process), nil
}

// tieToUs makes Windows stop a helper program when Lanhalla stops, also after a
// crash or when someone ends it in the Task Manager.
func tieToUs(p *os.Process) (release func()) {
	none := func() {}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return none
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.Pid))
	if err == nil {
		defer windows.CloseHandle(h)
		if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err == nil {
			err = windows.AssignProcessToJobObject(job, h)
		}
	}
	if err != nil {
		windows.CloseHandle(job)
		return none
	}
	return func() { windows.CloseHandle(job) }
}
