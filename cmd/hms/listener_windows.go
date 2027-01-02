package main

import (
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// listener names the programs that have a TCP port open on this computer.
// Windows lets two programs share a port when each asks for a different
// address, so trying to open it is not enough to know that it is free.
func listener(port int) []string {
	table := syscall.NewLazyDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")
	var out []string
	for _, v := range []struct{ family, size, portAt, pidAt uintptr }{
		{syscall.AF_INET, 24, 8, 20},   // MIB_TCPROW_OWNER_PID
		{syscall.AF_INET6, 56, 20, 52}, // MIB_TCP6ROW_OWNER_PID
	} {
		const listeners = 3 // TCP_TABLE_OWNER_PID_LISTENER
		size := uint32(64 << 10)
		var buf []byte
		for range 4 {
			buf = make([]byte, size)
			r, _, _ := table.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, v.family, listeners, 0)
			if r == 0 {
				break
			}
			buf = nil
		}
		if len(buf) < 4 {
			continue
		}
		n := uintptr(le(buf))
		for i := range n {
			row := 4 + i*v.size
			if row+v.size > uintptr(len(buf)) {
				break
			}
			at := buf[row+v.portAt:]
			if int(at[0])<<8|int(at[1]) == port {
				out = append(out, programName(le(buf[row+v.pidAt:])))
			}
		}
	}
	return out
}

func le(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

func programName(pid uint32) string {
	if pid <= 4 {
		return "Windows itself (a web service such as IIS)"
	}
	const limited = 0x1000 // PROCESS_QUERY_LIMITED_INFORMATION
	h, err := syscall.OpenProcess(limited, false, pid)
	if err != nil {
		return "another program"
	}
	defer syscall.CloseHandle(h)
	name := make([]uint16, 1024)
	size := uint32(len(name))
	ok, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("QueryFullProcessImageNameW").Call(
		uintptr(h), 0, uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return "another program"
	}
	return strings.TrimSuffix(filepath.Base(syscall.UTF16ToString(name[:size])), ".exe")
}

// memoryMB is the memory of this computer that Windows can use.
func memoryMB() uint64 {
	var m struct {
		size, load                                             uint32
		all, free, page, pageFree, virtual, virtualFree, extra uint64
	}
	m.size = uint32(unsafe.Sizeof(m))
	if r, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return 0
	}
	return m.all >> 20
}
