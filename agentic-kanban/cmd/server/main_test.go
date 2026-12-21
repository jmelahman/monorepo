package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jmelahman/kanban/internal/kanbantest"
)

// TestMain isolates git, the kanban user config and docker from the caller's
// machine; see kanbantest.IsolateEnv. Without it, a pre-commit hook's GIT_DIR
// and GIT_INDEX_FILE reach these tests, and their git calls commit to the
// repo being committed to.
func TestMain(m *testing.M) {
	kanbantest.IsolateEnv()
	// Jobs run as systemd units when a user manager is reachable, but these
	// tests keep job files under the private /tmp, which a unit can't see.
	// Run jobs as the fallback child processes here; detached runs are tested
	// in internal/jobs. See REGRESSIONS.md: "Detached jobs run as units, so
	// their files must be visible to systemd".
	os.Unsetenv("XDG_RUNTIME_DIR")
	os.Exit(m.Run())
}

func TestDefaultListenAddrIsLoopback(t *testing.T) {
	serve, _, err := Root().Find([]string{"serve"})
	if err != nil {
		t.Fatal(err)
	}
	f := serve.Flags().Lookup("addr")
	if f == nil || f.DefValue != "127.0.0.1:7474" {
		t.Fatalf("serve --addr default = %+v, want 127.0.0.1:7474", f)
	}
	web := newWebCmd()
	wf := web.Flags().Lookup("addr")
	if wf == nil || wf.DefValue != "127.0.0.1:7474" {
		t.Fatalf("web --addr default = %+v, want 127.0.0.1:7474", wf)
	}
}

func TestIsLoopbackListenAddr(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1:7474", true},
		{"127.0.0.2:7474", true},
		{"[::1]:7474", true},
		{"localhost:7474", true},
		{":7474", false},
		{"0.0.0.0:7474", false},
		{"[::]:7474", false},
		{"192.168.1.10:7474", false},
		{"not-an-address", false},
	}
	for _, tc := range cases {
		if got := isLoopbackListenAddr(tc.addr); got != tc.want {
			t.Errorf("isLoopbackListenAddr(%q) = %v, want %v", tc.addr, got, tc.want)
		}
	}
}

func TestResolveSandboxStateDir(t *testing.T) {
	dataDir := t.TempDir()
	persistent, cleanup, err := resolveSandboxStateDir(dataDir, false)
	if err != nil {
		t.Fatal(err)
	}
	cleanup()
	if want := filepath.Join(dataDir, "sandbox-state"); persistent != want {
		t.Fatalf("persistent sandbox state dir = %q; want %q", persistent, want)
	}

	ephemeral, cleanup, err := resolveSandboxStateDir(dataDir, true)
	if err != nil {
		t.Fatal(err)
	}
	if ephemeral == persistent || filepath.Dir(ephemeral) == dataDir {
		t.Fatalf("ephemeral sandbox state dir = %q; must not use persistent data dir", ephemeral)
	}
	if info, err := os.Stat(ephemeral); err != nil || !info.IsDir() {
		t.Fatalf("ephemeral dir %q not created: %v", ephemeral, err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "sandbox-state")); !os.IsNotExist(err) {
		t.Fatalf("in-memory mode created persistent sandbox-state in data dir: %v", err)
	}
	cleanup()
	if _, err := os.Stat(ephemeral); !os.IsNotExist(err) {
		t.Fatalf("ephemeral dir %q still exists after cleanup: %v", ephemeral, err)
	}
}
