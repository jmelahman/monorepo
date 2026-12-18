package session_test

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

// TestCodexRolloutWatcherReportsTurnLifecycle runs a stand-in Codex process
// that writes a rollout JSONL under $HOME/.codex/sessions, and verifies the
// watcher reports working then finished (with the last agent message) through
// the activity notifier, like hooks do for Claude/agy.
func TestCodexRolloutWatcherReportsTurnLifecycle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	dir := t.TempDir()

	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	m := session.NewManager(store, hooks.NewRunner(store))
	m.SetDirect(true)

	type report struct {
		id      int64
		state   string
		summary string
	}
	var (
		mu      sync.Mutex
		reports []report
	)
	m.SetActivityNotifier(func(id int64, state, summary string) {
		mu.Lock()
		reports = append(reports, report{id, state, summary})
		mu.Unlock()
	})
	got := func() []report {
		mu.Lock()
		defer mu.Unlock()
		return append([]report(nil), reports...)
	}

	script := `
d="$HOME/.codex/sessions/$(date -u +%Y/%m/%d)"
mkdir -p "$d"
f="$d/rollout-2026-12-18T00-00-00-0190a1b2.jsonl"
printf '{"type":"session_meta","payload":{"id":"0190a1b2","cwd":"%s"}}\n' "$PWD" > "$f"
printf '{"type":"event_msg","payload":{"type":"task_started"}}\n' >> "$f"
sleep 0.4
printf '{"type":"event_msg","payload":{"type":"agent_message","message":"finished the task"}}\n' >> "$f"
printf '{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"finished the task"}}\n' >> "$f"
sleep 30
`
	const id = -4344
	sb := &sandbox.Sandbox{ID: "codex-watch-test", Spec: sandbox.Spec{Dir: dir, Direct: true}}
	started, err := m.StartStandalone(id, sb, "codex", []string{"bash", "-c", script}, dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v; want started", started, err)
	}
	t.Cleanup(func() { m.StopAgent(t.Context(), id) })

	deadline := time.Now().Add(10 * time.Second)
	for {
		rs := got()
		if len(rs) >= 2 {
			if rs[0].id != id || rs[0].state != "working" {
				t.Fatalf("first report = %+v, want working for %d", rs[0], id)
			}
			if rs[1].id != id || rs[1].state != "finished" || rs[1].summary != "finished the task" {
				t.Fatalf("second report = %+v, want finished with summary", rs[1])
			}
			if len(rs) > 2 {
				t.Fatalf("unexpected extra reports: %+v", rs)
			}
			return
		}
		if time.Now().After(deadline) {
			out, _ := m.AgentScreen(id)
			t.Fatalf("reports = %+v after 10s; want working then finished; screen tail: %q", rs, tail(out))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A Codex worker with no rollout file (or a rollout release/schema the watcher
// doesn't see) must not break activity: the watcher stays quiet and terminal
// output recency still classifies the running worker as working.
func TestCodexWatcherWithoutRolloutKeepsTerminalActivityFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	dir := t.TempDir()

	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	m := session.NewManager(store, hooks.NewRunner(store))
	m.SetDirect(true)

	var (
		mu      sync.Mutex
		reports int
	)
	m.SetActivityNotifier(func(int64, string, string) {
		mu.Lock()
		reports++
		mu.Unlock()
	})

	const id = -4345
	sb := &sandbox.Sandbox{ID: "codex-no-rollout-test", Spec: sandbox.Spec{Dir: dir, Direct: true}}
	started, err := m.StartStandalone(id, sb, "codex", []string{"bash", "-c", "printf 'working on the ticket\\n'; sleep 30"}, dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v; want started", started, err)
	}
	t.Cleanup(func() { m.StopAgent(t.Context(), id) })

	deadline := time.Now().Add(5 * time.Second)
	for m.SessionActivity(id, db.SessionStatusIdle).LastOutputAt == nil {
		if time.Now().After(deadline) {
			out, _ := m.AgentScreen(id)
			t.Fatalf("agent produced no terminal output; screen: %q", tail(out))
		}
		time.Sleep(25 * time.Millisecond)
	}
	// Wait past several watcher poll ticks to be sure it stays quiet without a
	// rollout file.
	time.Sleep(750 * time.Millisecond)
	mu.Lock()
	gotReports := reports
	mu.Unlock()
	if gotReports != 0 {
		t.Fatalf("activity reports = %d, want none without a rollout", gotReports)
	}
	if act := m.SessionActivity(id, db.SessionStatusIdle); act.State != session.ActivityWorking {
		t.Fatalf("SessionActivity = %+v, want working from recent terminal output", act)
	}
}
