// Package usagetest supplies test fixtures for local harness usage.
package usagetest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jmelahman/kanban/internal/perftest"
)

// CountScreenReads seeds both spend screen caches in an otherwise empty data
// dir. It returns a counter that drains the real file opens since its last
// call, without substituting for the spend readers.
func CountScreenReads(t *testing.T, dir string) func() int64 {
	t.Helper()
	if !perftest.FilesSupported {
		t.Skip("file-open counting requires inotify")
	}
	paths := []string{filepath.Join(dir, "usage-opencode-screen.json"), filepath.Join(dir, "usage-claude-screen.json")}
	for _, path := range paths {
		if err := os.WriteFile(path, []byte(`{"weekly_percent": 20}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	watch, err := perftest.WatchFiles(paths...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = watch.Close() })
	return func() int64 {
		t.Helper()
		n, err := watch.Drain()
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
}
