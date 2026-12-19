//go:build linux

package perftest

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"syscall"
	"unsafe"
)

// FileWatch counts the files and directories opened under some directory
// trees, through inotify's IN_OPEN. It sees every open, whichever package
// makes it, without the code under test routing its file access through a
// seam. Directories created after WatchFiles are not watched.
type FileWatch struct {
	fd  int
	buf []byte
}

// FilesSupported reports whether WatchFiles can count opens here.
const FilesSupported = true

// WatchFiles watches file roots and every directory under directory roots. Close it when done.
func WatchFiles(roots ...string) (*FileWatch, error) {
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("inotify_init1: %w", err)
	}
	w := &FileWatch{fd: fd, buf: make([]byte, 64<<10)}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || (path != root && !d.IsDir()) {
				return err
			}
			if _, err := syscall.InotifyAddWatch(fd, path, syscall.IN_OPEN); err != nil {
				return fmt.Errorf("inotify watch %s: %w", path, err)
			}
			return nil
		})
		if err != nil {
			_ = w.Close()
			return nil, err
		}
	}
	return w, nil
}

// Drain returns the opens seen since the last Drain. Events are queued by
// the kernel as each open happens, so everything opened before the call is
// counted.
func (w *FileWatch) Drain() (int64, error) {
	if w == nil {
		return 0, nil
	}
	var n int64
	for {
		r, err := syscall.Read(w.fd, w.buf)
		if errors.Is(err, syscall.EAGAIN) {
			return n, nil
		}
		if err != nil {
			return n, fmt.Errorf("read inotify: %w", err)
		}
		if r <= 0 {
			return n, nil
		}
		for off := 0; off+syscall.SizeofInotifyEvent <= r; {
			ev := (*syscall.InotifyEvent)(unsafe.Pointer(&w.buf[off]))
			if ev.Mask&syscall.IN_Q_OVERFLOW != 0 {
				return n, errors.New("inotify queue overflowed: drain more often")
			}
			// Opening a watched subdirectory is reported twice: on its own
			// watch (no name) and on its parent's (with its name). Count
			// the first only.
			if ev.Mask&syscall.IN_OPEN != 0 && (ev.Mask&syscall.IN_ISDIR == 0 || ev.Len == 0) {
				n++
			}
			off += syscall.SizeofInotifyEvent + int(ev.Len)
		}
	}
}

// Close stops watching.
func (w *FileWatch) Close() error {
	if w == nil {
		return nil
	}
	return syscall.Close(w.fd)
}
