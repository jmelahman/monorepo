package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/session"
)

// Queue states returned by GET /api/boards/{id}/queue.
const (
	QueueStateRunning = "running"
	QueueStateStalled = "stalled"
	QueueStateIdle    = "idle"
)

// WorkerStallThreshold is how long a live worker may sit in waiting-for-input
// or prompt-blocked before the queue is considered stalled.
const WorkerStallThreshold = 2 * time.Minute

// QueueWorker is one worker session contributing to a board's queue state.
type QueueWorker struct {
	SessionID    int64      `json:"session_id"`
	TicketID     int64      `json:"ticket_id"`
	Slug         string     `json:"slug"`
	Title        string     `json:"title"`
	Harness      string     `json:"harness,omitempty"`
	Activity     string     `json:"activity"`
	IdleSeconds  int64      `json:"idle_seconds,omitempty"`
	LastOutputAt *time.Time `json:"last_output_at,omitempty"`
}

// HarnessSlot reports how many active workers are running a harness and its
// configured cap from director.harness_limits (nil when bounded only by
// director.max_sessions).
type HarnessSlot struct {
	Used  int  `json:"used"`
	Limit *int `json:"limit,omitempty"`
}

// QueueSummary summarizes whether a board's work queue is running, stalled, or
// idle, combining live session PTY activity, slot budget, Ready/Doing counts,
// and director liveness.
type QueueSummary struct {
	BoardID          int64                  `json:"board_id"`
	State            string                 `json:"state"`
	Reason           string                 `json:"reason,omitempty"`
	RunningWorkers   int                    `json:"running_workers"`
	WaitingWorkers   int                    `json:"waiting_workers"`
	ReviewingWorkers int                    `json:"reviewing_workers"`
	ActiveWorkers    int                    `json:"active_workers"`
	Slots            int                    `json:"slots"`
	HarnessSlots     map[string]HarnessSlot `json:"harness_slots,omitempty"`
	ReadyCount       int                    `json:"ready_count"`
	DoingCount       int                    `json:"doing_count"`
	DirectorRunning  bool                   `json:"director_running"`
	DirectorPaused   bool                   `json:"director_paused"`
	DirectorWaiting  bool                   `json:"director_waiting"`
	StalledSession   *QueueWorker           `json:"stalled_session,omitempty"`
	Workers          []QueueWorker          `json:"workers"`
}

// queueInput holds the collected inputs for EvaluateQueue so the state machine
// can be unit-tested directly without needing a live PTY.
type queueInput struct {
	BoardID         int64
	Slots           int
	HarnessLimits   map[string]int
	ReadyCount      int
	DoingCount      int
	DirectorRunning bool
	DirectorPaused  bool
	DirectorWaiting bool
	Workers         []QueueWorker
	ExitedDoing     []QueueWorker
}

// EvaluateQueue computes a QueueSummary from the board's current workers,
// column counts, slot budget, and director liveness.
func EvaluateQueue(in queueInput) QueueSummary {
	summary := QueueSummary{
		BoardID:         in.BoardID,
		Slots:           max(in.Slots, 1),
		ReadyCount:      in.ReadyCount,
		DoingCount:      in.DoingCount,
		DirectorRunning: in.DirectorRunning,
		DirectorPaused:  in.DirectorPaused,
		DirectorWaiting: in.DirectorWaiting,
		Workers:         in.Workers,
	}
	if summary.Workers == nil {
		summary.Workers = []QueueWorker{}
	}

	var longestStalled *QueueWorker
	stallSecs := int64(WorkerStallThreshold.Seconds())
	for i := range summary.Workers {
		w := &summary.Workers[i]
		switch w.Activity {
		case session.ActivityWorking:
			summary.RunningWorkers++
		case session.ActivityReviewing:
			summary.ReviewingWorkers++
		case session.ActivityWaitingForInput, session.ActivityPromptBlocked:
			summary.WaitingWorkers++
			if w.IdleSeconds >= stallSecs {
				if longestStalled == nil || w.IdleSeconds > longestStalled.IdleSeconds {
					cp := *w
					longestStalled = &cp
				}
			}
		}
	}
	summary.ActiveWorkers = len(summary.Workers)
	if len(in.HarnessLimits) > 0 || len(summary.Workers) > 0 {
		slots := make(map[string]HarnessSlot, len(in.HarnessLimits))
		for id, lim := range in.HarnessLimits {
			v := max(lim, 0)
			slots[id] = HarnessSlot{Limit: &v}
		}
		for _, w := range summary.Workers {
			if w.Harness == "" {
				continue
			}
			s := slots[w.Harness]
			s.Used++
			slots[w.Harness] = s
		}
		if len(slots) > 0 {
			summary.HarnessSlots = slots
		}
	}

	// 1. A worker sitting at an empty prompt or permission prompt past the
	//    stall threshold stalls the queue and names the offending session.
	if longestStalled != nil {
		summary.State = QueueStateStalled
		summary.StalledSession = longestStalled
		name := workerDisplayName(*longestStalled)
		dur := formatShortDuration(time.Duration(longestStalled.IdleSeconds) * time.Second)
		if longestStalled.Activity == session.ActivityPromptBlocked {
			summary.Reason = fmt.Sprintf("%s blocked on prompt (%s)", name, dur)
		} else {
			summary.Reason = fmt.Sprintf("%s waiting at prompt (%s)", name, dur)
		}
		return summary
	}

	// 2. A Doing ticket whose started worker agent exited unexpectedly.
	if len(in.ExitedDoing) > 0 && summary.RunningWorkers == 0 {
		exited := in.ExitedDoing[0]
		summary.State = QueueStateStalled
		summary.StalledSession = &exited
		summary.Reason = workerDisplayName(exited) + " agent exited"
		return summary
	}

	// 3. Ready tickets exist while slots are free (or nothing is actively running).
	if summary.ReadyCount > 0 && summary.ActiveWorkers < summary.Slots {
		summary.State = QueueStateStalled
		switch {
		case summary.DirectorPaused:
			summary.Reason = "director paused"
		case !summary.DirectorRunning:
			summary.Reason = "director not running"
		case !summary.DirectorWaiting && summary.RunningWorkers == 0:
			summary.Reason = "director not waiting on events"
		case summary.ActiveWorkers == 0:
			summary.Reason = fmt.Sprintf("%d ready, 0/%d slots used", summary.ReadyCount, summary.Slots)
		default:
			summary.Reason = fmt.Sprintf("%d ready, %d/%d slots free", summary.ReadyCount, summary.Slots-summary.ActiveWorkers, summary.Slots)
		}
		return summary
	}

	// 4. Workers are running (or briefly waiting below the stall threshold).
	if summary.ActiveWorkers > 0 {
		summary.State = QueueStateRunning
		return summary
	}

	// 5. Nothing in Ready and no workers: calm idle state.
	summary.State = QueueStateIdle
	return summary
}

func workerDisplayName(w QueueWorker) string {
	if w.Slug != "" {
		return w.Slug
	}
	if w.Title != "" {
		return w.Title
	}
	return fmt.Sprintf("session %d", w.SessionID)
}

func formatShortDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", max(0, int(d.Seconds())))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
}

func (h *handlers) computeQueueSummary(ctx context.Context, boardID int64) (QueueSummary, error) {
	cols, err := h.store.ListColumns(ctx, boardID)
	if err != nil {
		return QueueSummary{}, err
	}
	tickets, err := h.store.ListTickets(ctx, boardID)
	if err != nil {
		return QueueSummary{}, err
	}
	sessions, err := h.store.ListSessionsByBoard(ctx, boardID)
	if err != nil {
		return QueueSummary{}, err
	}

	var readyColID, doingColID int64
	for _, c := range cols {
		switch strings.ToLower(strings.TrimSpace(c.Name)) {
		case "ready":
			readyColID = c.ID
		case "doing", "in progress":
			doingColID = c.ID
		}
	}

	ticketByID := make(map[int64]struct {
		Slug     string
		Title    string
		ColumnID int64
		Archived bool
	}, len(tickets))
	var readyCount, doingCount int
	for _, t := range tickets {
		archived := t.ArchivedAt != nil
		ticketByID[t.ID] = struct {
			Slug     string
			Title    string
			ColumnID int64
			Archived bool
		}{Slug: t.Slug, Title: t.Title, ColumnID: t.ColumnID, Archived: archived}
		if archived {
			continue
		}
		if readyColID != 0 && t.ColumnID == readyColID {
			readyCount++
		}
		if doingColID != 0 && t.ColumnID == doingColID {
			doingCount++
		}
	}

	repoPath := ""
	if b, err := h.store.GetBoard(ctx, boardID); err == nil {
		repoPath = b.RepoPath
	}

	var workers []QueueWorker
	var exitedDoing []QueueWorker
	for _, s := range sessions {
		status := h.sessionViewStatus(&s)
		s.Status = status
		info := h.sessionActivityInfo(&s)
		harnessID, running := h.sessions.AgentHarness(s.ID)
		if !running {
			harnessID = harness.ForSession(s.Harness, repoPath).ID
		}
		tmeta := ticketByID[s.TicketID]
		qw := QueueWorker{
			SessionID:    s.ID,
			TicketID:     s.TicketID,
			Slug:         tmeta.Slug,
			Title:        tmeta.Title,
			Harness:      harnessID,
			Activity:     info.State,
			IdleSeconds:  info.IdleSeconds,
			LastOutputAt: info.LastOutputAt,
		}
		if info.AgentRunning || status == db.SessionStatusReviewing {
			workers = append(workers, qw)
		} else if !tmeta.Archived && doingColID != 0 && tmeta.ColumnID == doingColID &&
			(s.Status == "working" || s.Status == "idle" || s.Status == "awaiting_perm") {
			exitedDoing = append(exitedDoing, qw)
		}
	}

	var dirRunning, dirPaused bool
	if h.director != nil {
		dirRunning, dirPaused = h.director.RunningFor(ctx, boardID)
	}
	dirWaiting := h.feed != nil && h.feed.HasWaiter(boardID, director.Actor)
	limits := h.directorLimits(ctx, boardID)

	return EvaluateQueue(queueInput{
		BoardID:         boardID,
		Slots:           limits.MaxSessions,
		HarnessLimits:   limits.HarnessLimits,
		ReadyCount:      readyCount,
		DoingCount:      doingCount,
		DirectorRunning: dirRunning,
		DirectorPaused:  dirPaused,
		DirectorWaiting: dirWaiting,
		Workers:         workers,
		ExitedDoing:     exitedDoing,
	}), nil
}

// boardQueue handles GET /api/boards/{id}/queue.
func (h *handlers) boardQueue(w http.ResponseWriter, r *http.Request) {
	boardID := pathID(r)
	if _, err := h.store.GetBoard(r.Context(), boardID); err != nil {
		h.httpError(w, err, 404)
		return
	}
	summary, err := h.computeQueueSummary(r.Context(), boardID)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, summary)
}
