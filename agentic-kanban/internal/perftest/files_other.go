//go:build !linux

package perftest

// FileWatch counts file opens; only Linux (inotify) supports it.
type FileWatch struct{}

// FilesSupported reports whether WatchFiles can count opens here.
const FilesSupported = false

// WatchFiles returns a watch that counts nothing.
func WatchFiles(...string) (*FileWatch, error) { return &FileWatch{}, nil }

// Drain returns zero.
func (*FileWatch) Drain() (int64, error) { return 0, nil }

// Close does nothing.
func (*FileWatch) Close() error { return nil }
