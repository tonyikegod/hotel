package update

import (
	"syscall"
	"unsafe"
)

// dieTogether ties this process and the hotel server it starts: when this
// one is killed, Windows ends the other too. Left alone, the server would
// keep the port, and the copy the service starts next could never open it.
func dieTogether() {
	k := syscall.NewLazyDLL("kernel32.dll")
	job, _, _ := k.NewProc("CreateJobObjectW").Call(0, 0)
	if job == 0 {
		return
	}
	// JOBOBJECT_EXTENDED_LIMIT_INFORMATION on 64-bit Windows: 144 bytes, with
	// LimitFlags at 16.
	var info [144]byte
	*(*uint32)(unsafe.Pointer(&info[16])) = 0x2000 // KILL_ON_JOB_CLOSE
	const extendedLimits = 9
	if ok, _, _ := k.NewProc("SetInformationJobObject").Call(job, extendedLimits, uintptr(unsafe.Pointer(&info[0])), uintptr(len(info))); ok == 0 {
		syscall.CloseHandle(syscall.Handle(job))
		return
	}
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return
	}
	// The handle stays open for as long as this process lives, on purpose.
	k.NewProc("AssignProcessToJobObject").Call(job, uintptr(self))
}
