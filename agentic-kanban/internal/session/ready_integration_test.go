package session_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

// slowTUI stands in for an agent CLI that takes a while to come up: like
// agy behind its splash, it drops whatever is typed before it is ready, then
// draws its footer with cursor moves for spaces, then reads one message and
// writes it to $1.
const slowTUI = `
sleep 1.5
while IFS= read -r -t 0.2 _; do :; done
printf 'Antigravity\r\n\033[2m?\033[1Cfor\033[1Cshortcuts\033[0m\r\n'
IFS= read -r line
printf '%s' "$line" > "$1.tmp" && mv "$1.tmp" "$1"
sleep 30
`

// A message sent to an agent the moment it starts reaches it once it is
// ready, rather than being typed into its splash and lost.
func TestSendAgentWaitsForReadyMarker(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	m := session.NewManager(store, hooks.NewRunner(store))
	m.SetDirect(true)

	const id = -4242
	out := filepath.Join(dir, "received")
	sb := &sandbox.Sandbox{ID: "ready-test", Spec: sandbox.Spec{Dir: dir, Direct: true}}
	started, err := m.StartStandalone(id, sb, "agy", []string{"bash", "-c", slowTUI, "slowtui", out}, dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v; want started", started, err)
	}
	t.Cleanup(func() { m.StopAgent(t.Context(), id) })

	begin := time.Now()
	if err := m.SendAgent(id, "work the ticket"); err != nil {
		t.Fatalf("SendAgent: %v", err)
	}
	if waited := time.Since(begin); waited < time.Second {
		t.Errorf("SendAgent returned after %s; want it to wait for the footer", waited)
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		got, err := os.ReadFile(out)
		if err == nil {
			if !strings.Contains(string(got), "work the ticket") {
				t.Fatalf("agent read %q; want the message", got)
			}
			return
		}
		if time.Now().After(deadline) {
			screen, _ := m.AgentScreen(id)
			t.Fatalf("agent never read the message; screen:\n%q", screen)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
