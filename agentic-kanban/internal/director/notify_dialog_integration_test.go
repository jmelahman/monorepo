package director

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

// A notice waits out a permission prompt in the director's terminal and is
// typed once the prompt is answered.
func TestNoticeWaitsForDialogToClose(t *testing.T) {
	manager := session.NewManager(nil, nil)
	dir := t.TempDir()
	log := filepath.Join(dir, "typed")
	script := `stty raw -echo; : >"$1"; printf '\033[2J\033[HDo you want to proceed?\r\n  1. Yes\r\nEsc to cancel'; ` +
		`dd bs=1 count=1 2>/dev/null >>"$1"; printf '\033[2J\033[H> \r\n'; exec cat >>"$1"`
	pty := ptyID(1)
	if _, err := manager.StartStandalone(pty, &sandbox.Sandbox{ID: "notice-dialog", Spec: sandbox.Spec{Dir: dir, Direct: true}}, "claude", []string{"sh", "-c", script, "tui", log}, dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.StopAgent(t.Context(), pty) })
	typed := func() string {
		b, _ := os.ReadFile(log)
		return string(b)
	}

	q := newNoticeQueue(manager)
	q.quietWindow, q.inputQuietWindow = 100*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { q.Clear(1) })
	q.Enqueue(1, WorkerNotice{SessionID: 7, Slug: "fix-bug", State: "finished"})

	// Long enough for a refused try and a retry.
	time.Sleep(2 * time.Second)
	if got := typed(); got != "" {
		t.Fatalf("typed %q into the dialog", got)
	}
	if n := q.Pending(1); n != 1 {
		t.Fatalf("pending = %d, want the notice held", n)
	}

	if _, err := manager.SendAgentReport(pty, "", "1", true); err != nil {
		t.Fatal(err)
	}
	const want = "[kanban] session 7 (fix-bug) finished"
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(typed(), want); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("typed %q, want the notice", typed())
		}
	}
	if n := strings.Count(typed(), want); n != 1 || q.Pending(1) != 0 {
		t.Fatalf("notice typed %d times, %d pending", n, q.Pending(1))
	}
}
