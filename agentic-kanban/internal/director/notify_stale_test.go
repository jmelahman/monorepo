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
