package session_test

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

// promptTUI stands in for agy stopping to ask before it runs a command: it
// replays a real agy screen ending on "Run this command?" ($1), sits there,
// then draws its ready footer as if the prompt had been answered.
const promptTUI = `
cat "$1"
sleep 12
printf '\r\n\033[94m>\033[m \r\n\033[2m?\033[1Cfor\033[1Cshortcuts\033[m\r\n'
sleep 30
`

// An agy worker showing a permission prompt is reported as waiting once the
// prompt has sat on screen, and as working again once it is gone: agy fires
// no hook for it, so this is what wakes the director.
func TestAgyPermissionPromptIsReported(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	m := session.NewManager(store, hooks.NewRunner(store))
	m.SetDirect(true)

	var (
		mu    sync.Mutex
		calls []bool
	)
	m.SetPermissionNotifier(func(id int64, waiting bool) {
		if id != -4343 {
			t.Errorf("notified for session %d; want -4343", id)
		}
		mu.Lock()
		calls = append(calls, waiting)
		mu.Unlock()
	})
	got := func() []bool {
		mu.Lock()
		defer mu.Unlock()
		return append([]bool(nil), calls...)
	}

	screen, err := filepath.Abs("testdata/agy-run-command-prompt.raw")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(screen); err != nil {
		t.Fatal(err)
	}
	const id = -4343
	sb := &sandbox.Sandbox{ID: "perm-test", Spec: sandbox.Spec{Dir: dir, Direct: true}}
	started, err := m.StartStandalone(id, sb, "agy", []string{"bash", "-c", promptTUI, "prompttui", screen}, dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v; want started", started, err)
	}
	t.Cleanup(func() { m.StopAgent(t.Context(), id) })

	waitFor := func(want []bool, within time.Duration) {
		t.Helper()
		deadline := time.Now().Add(within)
		for {
			c := got()
			if len(c) == len(want) {
				for i := range want {
					if c[i] != want[i] {
						t.Fatalf("notifications = %v; want %v", c, want)
					}
				}
				return
			}
			if len(c) > len(want) || time.Now().After(deadline) {
				out, _ := m.AgentScreen(id)
				t.Fatalf("notifications = %v; want %v; screen tail:\n%q", c, want, tail(out))
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	waitFor([]bool{true}, 11*time.Second)
	waitFor([]bool{true, false}, 10*time.Second)
}

func tail(b []byte) []byte {
	if len(b) > 512 {
		return b[len(b)-512:]
	}
	return b
}
