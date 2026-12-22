package api

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

// Statuses of the worker_turns rows written from Claude's and agy's reports.
const (
	turnWorking = "working" // open: ended_at is the last time it was known to be working
	turnEnded   = "ended"
	turnWaiting = "waiting" // at a question or permission prompt, not working
)

// turnMaxSilence is the longest gap between two reports that still belongs to
// one turn. Past it the worker may have stopped and resumed unannounced.
const turnMaxSilence = 30 * time.Minute

// openTurn is a turn still waiting for its next report. It is held only in
// memory, so a server restart leaves its row where it was last known.
type openTurn struct {
	row        db.WorkerTurn
	lastReport time.Time
	harness    string
}

// turnBroken reports whether a working report at now, after input entered or
// cancelled at submitted, can't belong to the turn last heard from.
func turnBroken(lastReport, submitted, now time.Time) bool {
	return now.Sub(lastReport) > turnMaxSilence || submitted.After(lastReport)
}

// recordWorkerTurnLocked turns a Claude or agy activity report into
// worker_turns rows. Codex and OpenCode record their own. Caller holds
// activityMu.
//
// A working turn's end only moves on a report the worker's own hooks sent
// (they carry pty_id) at the moment it describes. What the server reads off a
// screen, and Claude's Notification (sent seconds or a minute after the fact),
// leave the end where it was: a short turn is better than a guessed one.
func (h *handlers) recordWorkerTurnLocked(ctx context.Context, sess *db.Session, runID string, req sessionActivityReq) {
	now := time.Now()
	reported := req.PTYID != ""
	turn := h.openTurns[sess.ID]
	if turn != nil && turn.row.RolloutSessionID != runID {
		turn = nil
		delete(h.openTurns, sess.ID)
	}
	waiting := turn != nil && turn.row.Status == turnWaiting

	switch req.State {
	case "working":
		// A turn that was interrupted sends no finish report. Input entered
		// since, or a long silence, means this report is not the same turn's.
		if turn != nil && !waiting && turnBroken(turn.lastReport, h.sessions.AgentSubmittedAt(sess.ID), now) {
			turn = nil
			delete(h.openTurns, sess.ID)
		}
		switch {
		case waiting:
			h.endTurnLocked(ctx, turn, now)
			h.openTurnLocked(ctx, sess, runID, turnWorking, now)
		case turn == nil && reported:
			h.openTurnLocked(ctx, sess, runID, turnWorking, now)
		case turn != nil && reported:
			end := now.Unix()
			turn.row.EndedAt, turn.lastReport = &end, now
			h.saveTurn(ctx, turn)
		}
	case "finished":
		if turn != nil && reported && (waiting || now.Sub(turn.lastReport) <= turnMaxSilence) {
			h.endTurnLocked(ctx, turn, now)
		}
		delete(h.openTurns, sess.ID)
	case "waiting":
		if turn == nil || waiting {
			return
		}
		// agy reports a question as it asks it, and its permission prompts
		// are read off the screen they are on; Claude says so only when its
		// PreToolUse hook marks a question.
		atPrompt := req.Question || turn.harness == "agy"
		if atPrompt && reported {
			h.endTurnLocked(ctx, turn, now)
		}
		delete(h.openTurns, sess.ID)
		if atPrompt {
			h.openTurnLocked(ctx, sess, runID, turnWaiting, now)
		}
	}
}

// openTurnLocked starts a row for the run, if it is a Claude or agy worker's.
// Its end stays unknown until a later report.
func (h *handlers) openTurnLocked(ctx context.Context, sess *db.Session, runID, status string, now time.Time) {
	delete(h.openTurns, sess.ID)
	if runID == "" {
		return
	}
	attempt, err := h.store.AttemptByRun(ctx, runID)
	if err != nil || (attempt.Harness != "claude" && attempt.Harness != "agy") {
		return
	}
	ticket, err := h.store.GetTicket(ctx, sess.TicketID)
	if err != nil {
		log.Printf("session %d: record turn: %v", sess.ID, err)
		return
	}
	start := now.Unix()
	turn := &openTurn{lastReport: now, harness: attempt.Harness, row: db.WorkerTurn{
		SessionID: sess.ID, BoardID: ticket.BoardID, TicketID: &ticket.ID, TicketSlug: ticket.Slug,
		RolloutSessionID: runID, TurnID: fmt.Sprintf("%s:%d", runID, now.UnixNano()),
		RequestedModel: attempt.RequestedModel, TaskCategory: sess.TaskCategory,
		Status: status, StartedAt: &start,
	}}
	if h.openTurns == nil {
		h.openTurns = map[int64]*openTurn{}
	}
	h.openTurns[sess.ID] = turn
	h.saveTurn(ctx, turn)
}

// endTurnLocked stores a turn's now-known end. A waiting row keeps its status,
// which is what tells it from work.
func (h *handlers) endTurnLocked(ctx context.Context, turn *openTurn, now time.Time) {
	end := now.Unix()
	turn.row.EndedAt = &end
	if turn.row.Status == turnWorking {
		turn.row.Status = turnEnded
	}
	h.saveTurn(ctx, turn)
	delete(h.openTurns, turn.row.SessionID)
	h.usageChangedIn(turn.row.SessionID)
	// Only a finished row: rebuilding on every report would never settle.
	h.invalidateInsights()
}

func (h *handlers) saveTurn(ctx context.Context, turn *openTurn) {
	if err := h.store.UpsertWorkerTurns(ctx, []db.WorkerTurn{turn.row}); err != nil {
		log.Printf("session %d: record turn: %v", turn.row.SessionID, err)
	}
}
