package session

import (
	"context"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
)

const workerTurnNotifyInterval = 30 * time.Second

type workerTurnAttribution struct {
	boardID          int64
	boardUID         string
	ticketID         int64
	ticketUID        string
	ticketSlug       string
	repoPath         string
	modelProjectPath string
	requestedModel   string
	taskCategory     string
}

// workerTurnRecorderState is owned by one rollout watcher: the board/ticket
// identity snapshot is resolved once for the running session and per-turn
// statuses are remembered so cache invalidation fires when a turn reaches a
// terminal status, not on every later completed-row update. Mutable session
// attribution (requested model, task category) is refreshed on every persist
// so a re-dispatch of an already-running worker does not keep stale values.
// The state dies with the watcher.
type workerTurnRecorderState struct {
	attr       *workerTurnAttribution
	lastStatus map[string]string
	observed   map[string]string // turn id -> model recorded on its attempt
}

// newWorkerTurnRecorder returns the per-watcher turn recorder used in
// production. Tests that replace the notifier via SetTurnNotifier bypass it.
func (m *Manager) newWorkerTurnRecorder(sessionID int64) TurnNotifier {
	state := &workerTurnRecorderState{}
	return func(_ int64, turns []harness.CodexTurn) {
		m.persistWorkerTurnsWithState(sessionID, turns, state)
	}
}

// workerTurnAttributionFor returns the session/ticket/board snapshot used to
// attribute observed turns. The stable board/ticket identity is cached for
// this watcher, while the session's mutable model override and task category
// are read fresh on every persist so re-dispatching an already-running worker
// picks up its new category/model.
func (m *Manager) workerTurnAttributionFor(ctx context.Context, sessionID int64, state *workerTurnRecorderState) (workerTurnAttribution, error) {
	sess, err := m.store.GetSession(ctx, sessionID)
	if err != nil {
		return workerTurnAttribution{}, err
	}
	if state.attr == nil {
		ticket, err := m.store.GetTicket(ctx, sess.TicketID)
		if err != nil {
			return workerTurnAttribution{}, err
		}
		board, err := m.store.GetBoard(ctx, ticket.BoardID)
		if err != nil {
			return workerTurnAttribution{}, err
		}
		boardUID, err := m.store.GetBoardUID(ctx, board.ID)
		if err != nil {
			return workerTurnAttribution{}, err
		}
		ticketUID, err := m.store.GetTicketUID(ctx, ticket.ID)
		if err != nil {
			return workerTurnAttribution{}, err
		}
		projectPath := ""
		if board.RepoPath != "" {
			projectPath = filepath.Join(board.RepoPath, filepath.FromSlash(board.ProjectDir))
		}
		attr := workerTurnAttribution{
			boardID:          board.ID,
			boardUID:         boardUID,
			ticketID:         ticket.ID,
			ticketUID:        ticketUID,
			ticketSlug:       ticket.Slug,
			repoPath:         board.RepoPath,
			modelProjectPath: projectPath,
		}
		state.attr = &attr
	}
	attr := *state.attr
	requested := strings.TrimSpace(sess.Model)
	if requested == "" {
		requested = strings.TrimSpace(harness.ModelForFrom(attr.repoPath, attr.modelProjectPath, "codex"))
	}
	attr.requestedModel = requested
	attr.taskCategory = sess.TaskCategory
	return attr, nil
}

func terminalCodexTurnStatus(status string) bool {
	return status == string(harness.CodexTurnCompleted) || status == string(harness.CodexTurnAborted)
}

// shouldNotifyTurnPersisted reports whether a persisted turn batch should
// invalidate read-side caches. Non-terminal progress updates are coalesced to
// one invalidation per workerTurnNotifyInterval so polling Codex output cannot
// defeat the insights cache; a turn newly reaching a terminal status notifies
// immediately.
func (m *Manager) shouldNotifyTurnPersisted(reachedTerminal bool) bool {
	m.workerTurnMu.Lock()
	defer m.workerTurnMu.Unlock()
	interval := m.turnNotifyInterval
	if interval <= 0 {
		interval = workerTurnNotifyInterval
	}
	now := time.Now()
	if reachedTerminal {
		m.lastTurnNotify = now
		return true
	}
	if !m.lastTurnNotify.IsZero() && now.Sub(m.lastTurnNotify) < interval {
		return false
	}
	m.lastTurnNotify = now
	return true
}

// persistWorkerTurnsWithState attributes observed Codex turns to the session,
// ticket and board they belong to and upserts them into the durable turn
// table. The attribution fields are snapshotted on first insert so the
// evidence remains queryable after the session is deleted or its worktree
// cleaned up.
func (m *Manager) persistWorkerTurnsWithState(sessionID int64, turns []harness.CodexTurn, state *workerTurnRecorderState) {
	if sessionID <= 0 || len(turns) == 0 || m.store == nil {
		return
	}
	if state == nil {
		state = &workerTurnRecorderState{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	attr, err := m.workerTurnAttributionFor(ctx, sessionID, state)
	if err != nil {
		return
	}
	rows := make([]db.WorkerTurn, 0, len(turns))
	for _, t := range turns {
		turnID := strings.TrimSpace(t.TurnID)
		if turnID == "" {
			continue
		}
		if t.TurnIDIsFallback {
			// Fallback IDs are rollout-local ("turn-1", "turn-2", ...).
			// Namespace them by rollout identity so a later rollout for the
			// same kanban session cannot overwrite earlier evidence; explicit
			// turn IDs stay unnamespaced so cross-file replays still dedupe.
			rolloutID := strings.TrimSpace(t.RolloutID)
			if rolloutID == "" {
				rolloutID = strings.TrimSpace(t.SessionID)
			}
			if rolloutID == "" {
				rolloutID = "rollout"
			}
			turnID = rolloutID + ":" + turnID
		}
		row := db.WorkerTurn{
			SessionID:         sessionID,
			BoardID:           attr.boardID,
			BoardUID:          attr.boardUID,
			TicketID:          &attr.ticketID,
			TicketUID:         attr.ticketUID,
			TicketSlug:        attr.ticketSlug,
			RolloutSessionID:  t.SessionID,
			TurnID:            turnID,
			RequestedModel:    attr.requestedModel,
			ObservedModel:     t.Model,
			ObservedModels:    append([]string(nil), t.Models...),
			TaskCategory:      attr.taskCategory,
			Status:            string(t.Status),
			StartedAt:         unixSecondsPtr(t.StartedAt),
			EndedAt:           unixSecondsPtr(t.EndedAt),
			InputTokens:       t.Usage.Input,
			CachedInputTokens: t.Usage.CachedInput,
			CacheWriteTokens:  t.Usage.CacheWriteInput,
			OutputTokens:      t.Usage.Output,
			ReasoningTokens:   t.Usage.Reasoning,
			TotalTokens:       t.Usage.Total,
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return
	}
	reachedTerminal := false
	for _, row := range rows {
		if terminalCodexTurnStatus(row.Status) && !terminalCodexTurnStatus(state.lastStatus[row.TurnID]) {
			reachedTerminal = true
			break
		}
	}
	if err := m.store.UpsertWorkerTurns(ctx, rows); err != nil {
		log.Printf("session %d: persist codex turns: %v", sessionID, err)
		return
	}
	m.observeTurnModels(ctx, rows, state)
	if state.lastStatus == nil {
		state.lastStatus = map[string]string{}
	}
	for _, row := range rows {
		state.lastStatus[row.TurnID] = row.Status
	}
	if m.onTurnPersisted != nil && m.shouldNotifyTurnPersisted(reachedTerminal) {
		m.onTurnPersisted()
	}
	if m.onUsage != nil && reachedTerminal {
		m.onUsage(sessionID)
	}
}

func unixSecondsPtr(t *time.Time) *int64 {
	if t == nil || t.IsZero() {
		return nil
	}
	v := t.Unix()
	return &v
}
