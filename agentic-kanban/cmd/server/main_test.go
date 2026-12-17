package server

import (
	"os"
	"testing"

	"github.com/jmelahman/kanban/internal/kanbantest"
)

// TestMain isolates git, the kanban user config and docker from the caller's
// machine; see kanbantest.IsolateEnv. Without it, a pre-commit hook's GIT_DIR
// and GIT_INDEX_FILE reach these tests, and their git calls commit to the
// repo being committed to.
func TestMain(m *testing.M) {
	kanbantest.IsolateEnv()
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
