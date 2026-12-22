package testenv

import (
	"os"
	"testing"
)

// ShortSocketDir creates a temporary directory under /tmp (ignoring TMPDIR,
// which can exceed the 108-byte Unix socket sun_path limit inside nix develop)
// and removes it when the test ends.
func ShortSocketDir(tb testing.TB) string {
	tb.Helper()
	dir, err := os.MkdirTemp("/tmp", "ks-*") //nolint:usetesting // t.TempDir follows TMPDIR, which can exceed sun_path.
	if err != nil {
		tb.Fatalf("create short socket dir: %v", err)
	}
	tb.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}
