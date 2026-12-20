package api

import (
	"testing"

	"github.com/jmelahman/kanban/internal/session"
)

func TestEvaluateQueue(t *testing.T) {
	t.Run("idle when no queued tickets and no workers", func(t *testing.T) {
		got := EvaluateQueue(queueInput{
			BoardID: 1,
			Slots:   2,
		})
		if got.State != QueueStateIdle {
			t.Fatalf("got %q, want %q", got.State, QueueStateIdle)
		}
		if got.Reason != "" {
			t.Fatalf("expected empty reason, got %q", got.Reason)
		}
	})

	t.Run("running when all slots filled with working agents", func(t *testing.T) {
		got := EvaluateQueue(queueInput{
			BoardID:         1,
			Slots:           2,
			QueuedCount:     5,
			DirectorRunning: true,
			DirectorWaiting: true,
			Workers: []QueueWorker{
				{SessionID: 1, TicketID: 10, Slug: "a", Activity: session.ActivityWorking, IdleSeconds: 2},
				{SessionID: 2, TicketID: 11, Slug: "b", Activity: session.ActivityWorking, IdleSeconds: 5},
			},
		})
		if got.State != QueueStateRunning {
			t.Fatalf("got %q, want %q (reason=%q)", got.State, QueueStateRunning, got.Reason)
		}
		if got.RunningWorkers != 2 || got.WaitingWorkers != 0 || got.ActiveWorkers != 2 {
			t.Fatalf("unexpected counts: %+v", got)
		}
	})

	t.Run("stalled when queued tickets exist and director not running", func(t *testing.T) {
		got := EvaluateQueue(queueInput{
			BoardID:         1,
			Slots:           2,
			QueuedCount:     4,
			DirectorRunning: false,
		})
		if got.State != QueueStateStalled {
			t.Fatalf("got %q, want %q", got.State, QueueStateStalled)
		}
		if got.Reason != "director not running" {
			t.Fatalf("got reason %q, want %q", got.Reason, "director not running")
		}
	})

	t.Run("stalled when queued tickets exist and director not waiting on events", func(t *testing.T) {
		got := EvaluateQueue(queueInput{
			BoardID:         1,
			Slots:           2,
			QueuedCount:     3,
			DirectorRunning: true,
			DirectorWaiting: false,
		})
		if got.State != QueueStateStalled {
			t.Fatalf("got %q, want %q", got.State, QueueStateStalled)
		}
		if got.Reason != "director not waiting on events" {
			t.Fatalf("got reason %q, want %q", got.Reason, "director not waiting on events")
		}
	})

	t.Run("stalled when worker waits at prompt for over 2 minutes", func(t *testing.T) {
		got := EvaluateQueue(queueInput{
			BoardID:         1,
			Slots:           2,
			QueuedCount:     0,
			DirectorRunning: true,
			DirectorWaiting: true,
			Workers: []QueueWorker{
				{SessionID: 7, TicketID: 70, Slug: "fix-auth", Activity: session.ActivityWaitingForInput, IdleSeconds: 185},
			},
		})
		if got.State != QueueStateStalled {
			t.Fatalf("got %q, want %q", got.State, QueueStateStalled)
		}
		if got.StalledSession == nil || got.StalledSession.SessionID != 7 {
			t.Fatalf("expected stalled session 7, got %+v", got.StalledSession)
		}
		if got.Reason != "fix-auth waiting at prompt (3m)" {
			t.Fatalf("got reason %q", got.Reason)
		}
	})

	t.Run("stalled when worker blocked on prompt for over 2 minutes", func(t *testing.T) {
		got := EvaluateQueue(queueInput{
			BoardID:         1,
			Slots:           2,
			DirectorRunning: true,
			DirectorWaiting: true,
			Workers: []QueueWorker{
				{SessionID: 9, TicketID: 90, Slug: "add-cache", Activity: session.ActivityPromptBlocked, IdleSeconds: 125},
			},
		})
		if got.State != QueueStateStalled {
			t.Fatalf("got %q, want %q", got.State, QueueStateStalled)
		}
		if got.Reason != "add-cache blocked on prompt (2m)" {
			t.Fatalf("got reason %q", got.Reason)
		}
	})

	t.Run("stalled when doing ticket agent exited", func(t *testing.T) {
		got := EvaluateQueue(queueInput{
			BoardID:         1,
			Slots:           2,
			DoingCount:      1,
			DirectorRunning: true,
			DirectorWaiting: true,
			ExitedDoing: []QueueWorker{
				{SessionID: 12, TicketID: 120, Slug: "broken-worker", Activity: session.ActivityExited},
			},
		})
		if got.State != QueueStateStalled {
			t.Fatalf("got %q, want %q", got.State, QueueStateStalled)
		}
		if got.StalledSession == nil || got.StalledSession.SessionID != 12 {
			t.Fatalf("expected stalled session 12, got %+v", got.StalledSession)
		}
		if got.Reason != "broken-worker agent exited" {
			t.Fatalf("got reason %q", got.Reason)
		}
	})

	t.Run("reports per-harness used and configured limits", func(t *testing.T) {
		got := EvaluateQueue(queueInput{
			BoardID:         1,
			Slots:           6,
			HarnessLimits:   map[string]int{"claude": 0, "agy": 2},
			DirectorRunning: true,
			DirectorWaiting: true,
			Workers: []QueueWorker{
				{SessionID: 1, TicketID: 10, Slug: "a", Harness: "agy", Activity: session.ActivityWorking},
				{SessionID: 2, TicketID: 11, Slug: "b", Harness: "opencode", Activity: session.ActivityWorking},
			},
		})
		if got.State != QueueStateRunning {
			t.Fatalf("got %q, want %q", got.State, QueueStateRunning)
		}
		claude, ok := got.HarnessSlots["claude"]
		if !ok || claude.Used != 0 || claude.Limit == nil || *claude.Limit != 0 {
			t.Fatalf("claude slot = %+v (ok=%v), want used=0 limit=0", claude, ok)
		}
		agy, ok := got.HarnessSlots["agy"]
		if !ok || agy.Used != 1 || agy.Limit == nil || *agy.Limit != 2 {
			t.Fatalf("agy slot = %+v (ok=%v), want used=1 limit=2", agy, ok)
		}
		opencode, ok := got.HarnessSlots["opencode"]
		if !ok || opencode.Used != 1 || opencode.Limit != nil {
			t.Fatalf("opencode slot = %+v (ok=%v), want used=1 limit=nil", opencode, ok)
		}
	})
}

func TestEvaluateQueueQueuedReason(t *testing.T) {
	got := EvaluateQueue(queueInput{
		BoardID:         1,
		Slots:           2,
		QueuedCount:     3,
		QueueColumn:     "Backlog",
		DirectorRunning: true,
		DirectorWaiting: true,
	})
	if got.State != QueueStateStalled || got.Reason != "3 queued, 0/2 slots used" {
		t.Fatalf("got %q / %q", got.State, got.Reason)
	}
	if got.QueuedCount != 3 || got.ReadyCount != 3 || got.QueueColumn != "Backlog" {
		t.Fatalf("counts = %+v", got)
	}
}
