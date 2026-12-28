package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/usage"
)

// Queue states returned by GET /api/boards/{id}/queue.
const (
	QueueStateRunning = "running"
	QueueStateStalled = "stalled"
	QueueStateIdle    = "idle"
)

// WorkerStallThreshold is how long a live worker may sit in waiting-for-input
// or prompt-blocked before a stalled queue names it as the reason.
const WorkerStallThreshold = 2 * time.Minute

// QueueWorker is one worker session contributing to a board's queue state.
type QueueWorker struct {
	SessionID int64  `json:"session_id"`
	TicketID  int64  `json:"ticket_id"`
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	Harness   string `json:"harness,omitempty"`
	Activity  string `json:"activity"`
	// Column is the ticket's column, so clients can word the worker the way
	// they word the ticket.
	Column       string     `json:"column,omitempty"`
	IdleSeconds  int64      `json:"idle_seconds,omitempty"`
	LastOutputAt *time.Time `json:"last_output_at,omitempty"`
	// atRest marks a worker whose ticket is in Review or Done: waiting at its
	// prompt there is finished work, not a block.
	atRest bool
	// crashed marks an agent that exited with a non-zero code or by a signal.
	crashed bool
}

// HarnessSlot reports how many active workers are running a harness and its
// effective cap after usage limits (nil when bounded only by
// director.max_sessions).
type HarnessSlot = board.HarnessSlot

// QueueSummary summarizes whether a board's work queue is running, stalled, or
// idle, combining live session PTY activity, slot budget, queued/Doing
// counts, and director liveness. The queue is the board's Ready column when it
// still has one, otherwise Backlog minus tickets waiting on the user's answer
// (see director.QueueColumn).
type QueueSummary struct {
	BoardID          int64  `json:"board_id"`
	State            string `json:"state"`
	Reason           string `json:"reason,omitempty"`
	RunningWorkers   int    `json:"running_workers"`
	WaitingWorkers   int    `json:"waiting_workers"`
	ReviewingWorkers int    `json:"reviewing_workers"`
	ActiveWorkers    int    `json:"active_workers"`
	// Slots is director.max_sessions, or fewer when a global worker cap forbids
	// some of those slots now.
	Slots        int                    `json:"slots"`
	HarnessSlots map[string]HarnessSlot `json:"harness_slots,omitempty"`
	// GlobalUsed and GlobalLimit are the workers running on all boards and the
	// global total cap, set only when there is one.
	GlobalUsed  *int   `json:"global_used,omitempty"`
	GlobalLimit *int   `json:"global_limit,omitempty"`
	QueuedCount int    `json:"queued_count"`
	QueueColumn string `json:"queue_column,omitempty"`
	// ReadyCount is QueuedCount under its old name, kept for older clients.
	//
	// Deprecated: read QueuedCount.
	ReadyCount      int           `json:"ready_count"`
	DoingCount      int           `json:"doing_count"`
	DirectorRunning bool          `json:"director_running"`
	Paused          bool          `json:"paused"`
	DirectorWaiting bool          `json:"director_waiting"`
	StalledSession  *QueueWorker  `json:"stalled_session,omitempty"`
	Workers         []QueueWorker `json:"workers"`
}

// queueInput holds the collected inputs for EvaluateQueue so the state machine
// can be unit-tested directly without needing a live PTY.
type queueInput struct {
	BoardID         int64
	Slots           int
	HarnessLimits   map[string]int
	WorkerHarness   string
	GlobalCaps      board.WorkerCaps
	Elsewhere       []string // harness of each worker on other boards
	QueuedCount     int
	QueueColumn     string
	DoingCount      int
	DirectorRunning bool
	Paused          bool
	DirectorWaiting bool
	Workers         []QueueWorker
	ExitedDoing     []QueueWorker
}

// EvaluateQueue computes a QueueSummary from the board's current workers,
// column counts, slot budget, and director liveness. It is the one place
// "stalled" is decided, so the CLI and both UIs agree: queued work exists, a
// slot is free and no agent is working or reviewing.
func EvaluateQueue(in queueInput) QueueSummary {
	slots := board.NewWorkerSlots(in.Slots, in.HarnessLimits)
	slots.WithGlobal(in.GlobalCaps, in.Elsewhere)
	summary := QueueSummary{
		BoardID:         in.BoardID,
		QueuedCount:     in.QueuedCount,
		QueueColumn:     in.QueueColumn,
		ReadyCount:      in.QueuedCount,
		DoingCount:      in.DoingCount,
		DirectorRunning: in.DirectorRunning,
		Paused:          in.Paused,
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
		slots.Occupy(w.Harness)
		switch w.Activity {
		case session.ActivityWorking:
			summary.RunningWorkers++
		case session.ActivityReviewing:
			summary.ReviewingWorkers++
		case session.ActivityWaitingForInput, session.ActivityPromptBlocked:
			summary.WaitingWorkers++
			finished := w.atRest && w.Activity == session.ActivityWaitingForInput
			if w.IdleSeconds >= stallSecs && !finished {
				if longestStalled == nil || w.IdleSeconds > longestStalled.IdleSeconds {
					cp := *w
					longestStalled = &cp
				}
			}
		}
	}
	summary.ActiveWorkers = slots.Used
	summary.Slots = slots.Reported(in.WorkerHarness)
	summary.HarnessSlots = slots.ByHarness
	summary.GlobalUsed, summary.GlobalLimit = slots.GlobalUsed, slots.GlobalLimit

	// Queued work is only stuck when a slot could take it and nothing is
	// moving. One idle agent beside working ones, or a full house, is not.
	stalled := summary.QueuedCount > 0 && summary.ActiveWorkers < summary.Slots &&
		summary.RunningWorkers == 0 && summary.ReviewingWorkers == 0
	if !stalled {
		summary.State = QueueStateIdle
		if summary.ActiveWorkers > 0 {
			summary.State = QueueStateRunning
		}
		return summary
	}

	summary.State = QueueStateStalled
	switch {
	case longestStalled != nil:
		summary.StalledSession = longestStalled
		what := "waiting for input"
		if longestStalled.Activity == session.ActivityPromptBlocked {
			what = "waiting for permission"
		}
		dur := formatShortDuration(time.Duration(longestStalled.IdleSeconds) * time.Second)
		summary.Reason = fmt.Sprintf("%s %s (%s)", workerDisplayName(*longestStalled), what, dur)
	case len(in.ExitedDoing) > 0:
		exited := in.ExitedDoing[0]
		for _, w := range in.ExitedDoing {
			if w.crashed {
				exited = w
				break
			}
		}
		summary.StalledSession = &exited
		what := "agent exited"
		if exited.crashed {
			what = "agent crashed"
		}
		summary.Reason = workerDisplayName(exited) + " " + what
	case summary.Paused:
		summary.Reason = "paused"
	case !summary.DirectorRunning:
		summary.Reason = "director not running"
	case !summary.DirectorWaiting:
		summary.Reason = "director not waiting on events"
	case summary.ActiveWorkers == 0:
		summary.Reason = fmt.Sprintf("%d queued, 0/%d slots used", summary.QueuedCount, summary.Slots)
	default:
		summary.Reason = fmt.Sprintf("%d queued, %d/%d slots free", summary.QueuedCount, summary.Slots-summary.ActiveWorkers, summary.Slots)
	}
	return summary
}

func workerDisplayName(w QueueWorker) string {
	if w.Title != "" {
		return w.Title
	}
	if w.Slug != "" {
		return w.Slug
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

// globalWorkerCaps returns the caps across all boards and, when any is set, the
// harness of each worker outside the board whose sessions are given.
func (h *handlers) globalWorkerCaps(ctx context.Context, own []db.Session) (board.WorkerCaps, []string, error) {
	caps, err := h.store.WorkerCaps(ctx)
	if err != nil || caps.Empty() {
		return caps, nil, err
	}
	return caps, h.sessions.WorkersElsewhere(own), nil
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

	var doingColID int64
	restColIDs := map[int64]bool{}
	colNames := map[int64]string{}
	for _, c := range cols {
		colNames[c.ID] = c.Name
		switch strings.ToLower(strings.TrimSpace(c.Name)) {
		case "doing", "in progress":
			doingColID = c.ID
		case "review", "done":
			restColIDs[c.ID] = true
		}
	}
	queue := director.QueueColumn(cols)
	var waiting func(string) bool
	if queue.ColumnID != 0 && !queue.Legacy {
		waiting = director.WaitingOnUser(ctx, h.store, boardID)
	}
	queuedCount := director.CountQueuedTickets(queue, tickets, waiting)

	ticketByID := make(map[int64]struct {
		Slug     string
		Title    string
		ColumnID int64
		Archived bool
	}, len(tickets))
	var doingCount int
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
		if doingColID != 0 && t.ColumnID == doingColID {
			doingCount++
		}
	}

	repoPath := ""
	b, err := h.store.GetBoard(ctx, boardID)
	if err == nil {
		repoPath = b.RepoPath
	}

	resolveHarness := sessionHarnessForBoard(repoPath, "", nil)
	var workers []QueueWorker
	var exitedDoing []QueueWorker
	for _, s := range sessions {
		status := h.sessionViewStatus(&s)
		s.Status = status
		info := h.sessionActivityInfo(&s)
		tmeta := ticketByID[s.TicketID]
		active := info.AgentRunning || status == db.SessionStatusReviewing
		exited := !tmeta.Archived && doingColID != 0 && tmeta.ColumnID == doingColID &&
			(status == db.SessionStatusWorking || status == db.SessionStatusIdle || status == db.SessionStatusAwaitingPerm)
		if !active && !exited {
			continue
		}
		harnessID, running := h.sessions.AgentHarness(s.ID)
		if !running {
			harnessID = resolveHarness(s.Harness)
		}
		qw := QueueWorker{
			SessionID:    s.ID,
			TicketID:     s.TicketID,
			Slug:         tmeta.Slug,
			Title:        tmeta.Title,
			Harness:      harnessID,
			Activity:     info.State,
			IdleSeconds:  info.IdleSeconds,
			LastOutputAt: info.LastOutputAt,
			Column:       colNames[tmeta.ColumnID],
			atRest:       restColIDs[tmeta.ColumnID],
			crashed:      s.AgentExitCode != nil && *s.AgentExitCode != 0,
		}
		if active {
			workers = append(workers, qw)
		} else {
			exitedDoing = append(exitedDoing, qw)
		}
	}

	var dirRunning bool
	if h.director != nil {
		dirRunning = h.director.RunningFor(ctx, boardID)
	}
	dirWaiting := h.feed != nil && h.feed.HasWaiter(boardID, director.Actor)
	limits := h.directorLimits(ctx, boardID)

	quotas, err := h.usageLimits(ctx, false)
	if err != nil {
		return QueueSummary{}, err
	}
	quotas = director.BoardUsageLimits(b, quotas)
	limits = director.EffectiveLimits(limits, quotas)
	caps, elsewhere, err := h.globalWorkerCaps(ctx, sessions)
	if err != nil {
		return QueueSummary{}, err
	}
	summary := EvaluateQueue(queueInput{
		BoardID:         boardID,
		Slots:           limits.MaxSessions,
		HarnessLimits:   limits.HarnessLimits,
		WorkerHarness:   limits.WorkerHarness,
		GlobalCaps:      caps,
		Elsewhere:       elsewhere,
		QueuedCount:     queuedCount,
		QueueColumn:     queue.Name,
		DoingCount:      doingCount,
		DirectorRunning: dirRunning,
		Paused:          h.paused(),
		DirectorWaiting: dirWaiting,
		Workers:         workers,
		ExitedDoing:     exitedDoing,
	})
	summary.addUsage(quotas)
	return summary, nil
}

// addUsage notes each harness's usage limits and warnings on its slot.
func (summary *QueueSummary) addUsage(quotas map[string]usage.Limit) {
	for id, l := range quotas {
		slot, exists := summary.HarnessSlots[id]
		if !l.Until.IsZero() {
			slot.LimitedUntil = new(l.Until.UTC())
		} else if !exists && !l.HasWarning() && !l.HasAdvisory() {
			continue
		}
		slot.UsageStatus = l.SlotStatus()
		if summary.HarnessSlots == nil {
			summary.HarnessSlots = make(map[string]HarnessSlot)
		}
		summary.HarnessSlots[id] = slot
	}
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
