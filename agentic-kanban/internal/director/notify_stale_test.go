package director

import (
	"bytes"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/session"
)

// A typing count the broker failed to reset must not hold a notice forever:
// once input has been quiet past typingStaleAfter, the notice goes out.
// See REGRESSIONS.md: "A stuck typing count holds director notices".
func TestNoticeQueueDeliversPastStaleTypingFlag(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 10 * time.Millisecond
	q.inputQuietWindow = 10 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond
	q.typingStaleAfter = 150 * time.Millisecond

	lastInput := time.Now()
	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: lastInput.Add(-time.Second),
		LastInput:  lastInput,
		UserTyping: true, // stuck: never cleared
	})
	q.Enqueue(1, WorkerNotice{SessionID: 165, Slug: "stuck", State: "finished"})

	select {
	case got := <-pty.ch:
		t.Fatalf("delivered %q while typing was fresh", got)
	case <-time.After(60 * time.Millisecond):
	}
	if n, oldest := q.PendingStats(1); n != 1 || oldest.IsZero() {
		t.Fatalf("PendingStats = %d, %v; want 1 with a queued time", n, oldest)
	}

	select {
	case got := <-pty.ch:
		if want := "[kanban] session 165 (stuck) finished"; got != want {
			t.Fatalf("delivered %q, want %q", got, want)
		}
		if waited := time.Since(lastInput); waited < q.typingStaleAfter {
			t.Fatalf("delivered after %v, before the %v bound", waited, q.typingStaleAfter)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("notice still held behind a stale typing flag")
	}
	if n, oldest := q.PendingStats(1); n != 0 || !oldest.IsZero() {
		t.Fatalf("PendingStats after delivery = %d, %v; want 0, zero", n, oldest)
	}
}

// syncBuffer is a log destination safe to read while the flush loop writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestNoticeQueueLogsLongHoldWithReason(t *testing.T) {
	var buf syncBuffer
	prev, flags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev); log.SetFlags(flags) })

	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 10 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond
	q.holdLogAfter = 30 * time.Millisecond

	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
		LastInput:  time.Now(),
		UserTyping: true,
	})
	q.Enqueue(1, WorkerNotice{SessionID: 1, Slug: "held", State: "finished"})

	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(buf.String(), "held for pty") {
		if time.Now().After(deadline) {
			t.Fatalf("no hold log; got %q", buf.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := buf.String(); !strings.Contains(got, "user typing") {
		t.Fatalf("hold log lacks its reason: %q", got)
	}
	q.Clear(1)
}

func TestNoticeQueueDropsSessionOnStop(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 10 * time.Millisecond
	q.inputQuietWindow = 10 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond

	now := time.Now()
	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: now.Add(-time.Second),
		LastInput:  now,
		UserTyping: true,
	})
	q.Enqueue(1, WorkerNotice{SessionID: 368, RunID: "agent-old", Slug: "opencode-task", State: "finished", Summary: "done"})
	q.Enqueue(1, WorkerNotice{SessionID: 368, RunID: "agent-old", Slug: "opencode-task", State: "waiting", Summary: "prompt"})
	q.Enqueue(1, WorkerNotice{SessionID: 369, RunID: "agent-keep", Slug: "other-task", State: "finished", Summary: "keep"})

	q.DropSession(368)
	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: now.Add(-time.Second),
	})

	select {
	case got := <-pty.ch:
		if want := "[kanban] session 369 (other-task) finished: keep"; got != want {
			t.Fatalf("delivered %q, want %q", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("other session's notice was never delivered")
	}
	select {
	case got := <-pty.ch:
		t.Fatalf("stopped session's queued notice leaked: %q", got)
	case <-time.After(80 * time.Millisecond):
	}
}

func TestNoticeQueueDropsReplacedRunAndKeepsUnrequestedExit(t *testing.T) {
	t.Run("replaced run is dropped", func(t *testing.T) {
		pty := newFakePTY()
		q := newNoticeQueue(pty)
		q.quietWindow = 10 * time.Millisecond
		q.inputQuietWindow = 10 * time.Millisecond
		q.pollInterval = 5 * time.Millisecond
		q.runID = func(sessionID int64) (string, bool) {
			if sessionID == 364 {
				return "agent-new", true
			}
			return "", false
		}
		pty.set(1, session.AgentActivity{Running: true, HasOutput: true, LastOutput: time.Now().Add(-time.Second)})
		q.Enqueue(1, WorkerNotice{SessionID: 364, RunID: "agent-old", Slug: "switched", State: "finished", Summary: "old"})
		select {
		case got := <-pty.ch:
			t.Fatalf("replaced run's notice leaked: %q", got)
		case <-time.After(80 * time.Millisecond):
		}
		if got := q.Pending(1); got != 0 {
			t.Fatalf("Pending = %d, want 0", got)
		}
	})

	t.Run("real finish before unrequested exit is still delivered", func(t *testing.T) {
		pty := newFakePTY()
		q := newNoticeQueue(pty)
		q.quietWindow = 10 * time.Millisecond
		q.inputQuietWindow = 10 * time.Millisecond
		q.pollInterval = 5 * time.Millisecond
		q.runID = func(int64) (string, bool) { return "", false }
		pty.set(1, session.AgentActivity{Running: true, HasOutput: true, LastOutput: time.Now().Add(-time.Second)})
		q.Enqueue(1, WorkerNotice{SessionID: 363, RunID: "agent-exited", Slug: "real", State: "finished", Summary: "all tests pass"})
		select {
		case got := <-pty.ch:
			if want := "[kanban] session 363 (real) finished: all tests pass"; got != want {
				t.Fatalf("delivered %q, want %q", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("real finish before unrequested exit was dropped")
		}
	})
}

func TestNoticeQueueDropAutoReviewLeavesPlainNotice(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 10 * time.Millisecond
	q.inputQuietWindow = 10 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond
	now := time.Now()
	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: now.Add(-time.Second),
		LastInput:  now,
		UserTyping: true,
	})
	q.Enqueue(1, WorkerNotice{SessionID: 369, RunID: "agent-1", Slug: "review", State: "finished (auto-review LGTM)", Summary: "ok (reviewed abc1234)"})
	q.Enqueue(1, WorkerNotice{SessionID: 369, RunID: "agent-1", Slug: "review", State: "finished", Summary: "plain"})
	q.DropAutoReview(369)
	pty.set(1, session.AgentActivity{Running: true, HasOutput: true, LastOutput: now.Add(-time.Second)})

	select {
	case got := <-pty.ch:
		if want := "[kanban] session 369 (review) finished: plain"; got != want {
			t.Fatalf("delivered %q, want %q", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("plain notice was dropped")
	}
	select {
	case got := <-pty.ch:
		t.Fatalf("stale auto-review notice leaked: %q", got)
	case <-time.After(80 * time.Millisecond):
	}
}
