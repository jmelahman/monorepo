package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
)

func TestCodexRolloutWatcherExitsAfterTimeout(t *testing.T) {
	home := t.TempDir()
	b := &sessionPTY{key: brokerKey{sessionID: -1, kind: "agent"}}
	timing := codexWatchTiming{min: 5 * time.Millisecond, max: 20 * time.Millisecond, timeout: 80 * time.Millisecond}
	started := time.Now()
	done := make(chan struct{})
	go func() {
		b.watchCodexRolloutWithTiming(func(int64, string, string) {}, nil, "", 0, home, nil, time.Now(), "", timing)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("codex rollout watcher did not exit after its timeout")
	}
	if elapsed := time.Since(started); elapsed < timing.timeout {
		t.Fatalf("watcher exited after %v, before timeout %v", elapsed, timing.timeout)
	}
}

func TestCodexWatchBackoff(t *testing.T) {
	if defaultCodexWatchTiming.min != 250*time.Millisecond ||
		defaultCodexWatchTiming.max != 2*time.Second ||
		defaultCodexWatchTiming.timeout != 10*time.Minute {
		t.Fatalf("default codex watch timing = %+v", defaultCodexWatchTiming)
	}
	delay := defaultCodexWatchTiming.min
	for want := 500 * time.Millisecond; want <= defaultCodexWatchTiming.max; want *= 2 {
		delay = nextCodexDelay(delay, defaultCodexWatchTiming.max)
		if delay != want {
			t.Fatalf("nextCodexDelay = %v, want %v", delay, want)
		}
	}
	if got := nextCodexDelay(delay, defaultCodexWatchTiming.max); got != defaultCodexWatchTiming.max {
		t.Fatalf("nextCodexDelay cap = %v, want %v", got, defaultCodexWatchTiming.max)
	}
}

func TestCodexWatcherSkipsUnchangedTurnPersistence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	dir := t.TempDir()

	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	ctx := context.Background()
	b := &db.Board{Name: "Watch", Slug: "watch", RepoPath: dir, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("columns: %v %v", cols, err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Watch turns", Slug: "watch-turns"}
	if err := store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	sess := &db.Session{TicketID: tk.ID, WorktreePath: dir, BranchName: "kanban/watch-turns", Status: db.SessionStatusStopped}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSessionModel(ctx, sess.ID, "requested-model"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSessionTaskCategory(ctx, sess.ID, "bug"); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE turn_write_log (n INTEGER)`,
		`CREATE TRIGGER count_turn_insert AFTER INSERT ON worker_turns BEGIN INSERT INTO turn_write_log(n) VALUES (1); END`,
		`CREATE TRIGGER count_turn_update AFTER UPDATE ON worker_turns BEGIN INSERT INTO turn_write_log(n) VALUES (1); END`,
	} {
		if _, err := store.DB().ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}

	m := NewManager(store, hooks.NewRunner(store))
	var invalidations atomic.Int64
	m.SetTurnPersistedNotifier(func() { invalidations.Add(1) })

	rolloutPath := filepath.Join(dir, "rollout-2026-12-18T00-00-00-watch.jsonl")
	initial := strings.Join([]string{
		fmt.Sprintf(`{"type":"session_meta","payload":{"id":"rollout-watch","cwd":%q}}`, dir),
		`{"timestamp":"2026-12-18T10:00:01Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-watch","started_at":1797588001}}`,
		`{"timestamp":"2026-12-18T10:00:01Z","type":"turn_context","payload":{"turn_id":"turn-watch","model":"model-watch"}}`,
		`{"timestamp":"2026-12-18T10:00:02Z","type":"token_usage_record","payload":{"turn_id":"turn-watch","response_id":"resp-1","model":"model-watch","usage":{"input_tokens":10,"output_tokens":1,"total_tokens":11}}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(rolloutPath, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	pty := &sessionPTY{key: brokerKey{sessionID: sess.ID, kind: "agent"}}
	timing := codexWatchTiming{min: 5 * time.Millisecond, max: 10 * time.Millisecond, timeout: 5 * time.Second}
	done := make(chan struct{})
	go func() {
		pty.watchCodexRolloutWithTiming(nil, m.newWorkerTurnRecorder(sess.ID), rolloutPath, 0, home, nil, time.Time{}, dir, timing)
		close(done)
	}()
	t.Cleanup(func() {
		pty.mu.Lock()
		pty.closed = true
		pty.mu.Unlock()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	})

	counts := func() (writes, invalidated int64) {
		t.Helper()
		if err := store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM turn_write_log`).Scan(&writes); err != nil {
			t.Fatal(err)
		}
		return writes, invalidations.Load()
	}
	waitFor := func(cond func(writes, invalidated int64) bool, want string) (int64, int64) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			writes, invalidated := counts()
			if cond(writes, invalidated) {
				return writes, invalidated
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s; writes=%d invalidations=%d", want, writes, invalidated)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	appendLine := func(line string) {
		t.Helper()
		f, err := os.OpenFile(rolloutPath, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(line + "\n"); err != nil {
			f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}

	waitFor(func(w, i int64) bool { return w == 1 && i == 1 }, "initial turn write and invalidation")

	// Append ignored transcript records one at a time. Each poll sees a new
	// rollout offset but the same turn metadata, so nothing may be rewritten
	// or invalidated.
	for i := range 6 {
		appendLine(fmt.Sprintf(`{"timestamp":"2026-12-18T10:00:03Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"noop %d"}]}}`, i))
		time.Sleep(25 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if writes, invalidated := counts(); writes != 1 || invalidated != 1 {
		t.Fatalf("after unchanged polls: writes=%d invalidations=%d, want 1/1", writes, invalidated)
	}

	// A real non-terminal token update persists once but coalesces its cache
	// invalidation within the 30s window.
	appendLine(`{"timestamp":"2026-12-18T10:00:04Z","type":"token_usage_record","payload":{"turn_id":"turn-watch","response_id":"resp-2","model":"model-watch","usage":{"input_tokens":5,"output_tokens":0,"total_tokens":5}}}`)
	waitFor(func(w, _ int64) bool { return w == 2 }, "token update write")
	if writes, invalidated := counts(); writes != 2 || invalidated != 1 {
		t.Fatalf("after coalesced update: writes=%d invalidations=%d, want 2/1", writes, invalidated)
	}

	// Reaching a terminal status invalidates immediately despite the window.
	appendLine(`{"timestamp":"2026-12-18T10:00:05Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-watch","started_at":1797588001,"completed_at":1797588005}}`)
	waitFor(func(w, i int64) bool { return w == 3 && i == 2 }, "terminal status write and invalidation")

	// A later completed-row update persists but does not re-trigger the
	// terminal bypass within the coalescing window.
	appendLine(`{"timestamp":"2026-12-18T10:00:06Z","type":"token_usage_record","payload":{"turn_id":"turn-watch","response_id":"resp-3","model":"model-watch","usage":{"input_tokens":7,"output_tokens":0,"total_tokens":7}}}`)
	waitFor(func(w, _ int64) bool { return w == 4 }, "post-completion usage write")
	if writes, invalidated := counts(); writes != 4 || invalidated != 2 {
		t.Fatalf("after post-completion update: writes=%d invalidations=%d, want 4/2", writes, invalidated)
	}
}
