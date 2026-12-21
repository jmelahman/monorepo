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

	waiting := QueueWorker{SessionID: 7, TicketID: 70, Slug: "fix-auth", Title: "Fix auth", Activity: session.ActivityWaitingForInput, IdleSeconds: 185}
	finished := waiting
	finished.atRest = true
	blocked := QueueWorker{SessionID: 9, TicketID: 90, Slug: "add-cache", Title: "Add a cache", Activity: session.ActivityPromptBlocked, IdleSeconds: 125, atRest: true}
	working := QueueWorker{SessionID: 1, TicketID: 10, Activity: session.ActivityWorking}
	reviewing := QueueWorker{SessionID: 2, TicketID: 11, Activity: session.ActivityReviewing}
	exited := QueueWorker{SessionID: 12, TicketID: 120, Slug: "gone", Title: "Gone quietly", Activity: session.ActivityExited}
	crashed := QueueWorker{SessionID: 13, TicketID: 130, Slug: "broken", Title: "Broken build", Activity: session.ActivityExited, crashed: true}

	for _, tc := range []struct {
		name          string
		slots, queued int
		workers       []QueueWorker
		exitedDoing   []QueueWorker
		state, reason string
		names         int64
	}{
		{"queued work behind a waiting worker names it by title", 2, 4, []QueueWorker{waiting}, nil, QueueStateStalled, "Fix auth waiting for input (3m)", 7},
		{"a permission prompt is named even in review", 2, 4, []QueueWorker{blocked}, nil, QueueStateStalled, "Add a cache waiting for permission (2m)", 9},
		{"a finished worker waiting for review is not the reason", 2, 4, []QueueWorker{finished}, nil, QueueStateStalled, "4 queued, 1/2 slots free", 0},
		{"a waiting worker beside a working one", 6, 4, []QueueWorker{waiting, working}, nil, QueueStateRunning, "", 0},
		{"a waiting worker beside a reviewing one", 6, 4, []QueueWorker{waiting, reviewing}, nil, QueueStateRunning, "", 0},
		{"every slot in use", 1, 4, []QueueWorker{waiting}, nil, QueueStateRunning, "", 0},
		{"a waiting worker with nothing queued", 2, 0, []QueueWorker{waiting}, nil, QueueStateRunning, "", 0},
		{"an exited agent with nothing queued", 2, 0, nil, []QueueWorker{exited}, QueueStateIdle, "", 0},
		{"an exited agent with queued work", 2, 1, nil, []QueueWorker{exited}, QueueStateStalled, "Gone quietly agent exited", 12},
		{"a crash is named before a normal exit", 2, 1, nil, []QueueWorker{exited, crashed}, QueueStateStalled, "Broken build agent crashed", 13},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := EvaluateQueue(queueInput{
				BoardID:         1,
				Slots:           tc.slots,
				QueuedCount:     tc.queued,
				DirectorRunning: true,
				DirectorWaiting: true,
				Workers:         tc.workers,
				ExitedDoing:     tc.exitedDoing,
			})
			if got.State != tc.state || got.Reason != tc.reason {
				t.Fatalf("got %q / %q, want %q / %q", got.State, got.Reason, tc.state, tc.reason)
			}
			var names int64
			if got.StalledSession != nil {
				names = got.StalledSession.SessionID
			}
			if names != tc.names {
				t.Fatalf("stalled session = %d, want %d", names, tc.names)
			}
		})
	}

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
