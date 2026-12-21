//go:build linux

package api

import (
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// atFDCWD is Linux's AT_FDCWD (-100) as the uintptr syscall arguments take.
const atFDCWD = ^uintptr(99)

// statTicketFile stamps a ticket file without allocating: the cache keeps
// pathC as a NUL-terminated copy of path so polling /state does not allocate
// a FileInfo and path copy for every ticket on every request.
func statTicketFile(path, pathC string) (fileStamp, bool) {
	if pathC == "" {
		pathC = path + "\x00"
	}
	var st syscall.Stat_t
	_, _, errno := syscall.Syscall6(
		syscall.SYS_NEWFSTATAT,
		atFDCWD,
		uintptr(unsafe.Pointer(unsafe.StringData(pathC))),
		uintptr(unsafe.Pointer(&st)),
		0,
		0,
		0,
	)
	runtime.KeepAlive(pathC)
	if errno != 0 {
		return fileStamp{}, false
	}
	return fileStamp{
		modTime: time.Unix(st.Mtim.Sec, st.Mtim.Nsec),
		size:    st.Size,
	}, true
}
