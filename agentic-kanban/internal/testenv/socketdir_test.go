package testenv

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShortSocketDirIgnoresLongTMPDIR(t *testing.T) {
	long := filepath.Join(t.TempDir(), strings.Repeat("a", 90))
	if err := os.MkdirAll(long, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", long)
	// Calling t.TempDir() before ShortSocketDir also ensures ShortSocketDir
	// does not rely on changing TMPDIR before the first t.TempDir() call.
	_ = t.TempDir()

	var dir string
	t.Run("sub", func(t *testing.T) {
		dir = ShortSocketDir(t)
		sock := filepath.Join(dir, "agent.sock")
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatalf("listen unix %q (len %d): %v", sock, len(sock), err)
		}
		_ = ln.Close()
	})
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("ShortSocketDir %q was not removed after cleanup: err=%v", dir, err)
	}
}
