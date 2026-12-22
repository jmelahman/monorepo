package api

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/activity"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/push"
)

// autoReviewStats describes the reviewer run for the ticket note, so slow or
// timed-out reviews can be traced to prompt size, or "" before a prompt.
func autoReviewStats(run *autoReviewRun) string {
	if run.promptBytes == 0 {
		return ""
	}
	d := run.duration
	if d >= time.Second {
		d = d.Round(time.Second)
	} else {
		d = d.Round(time.Millisecond)
	}
	attempts := ""
	if run.attempts > 1 {
		attempts = fmt.Sprintf(", %d attempts", run.attempts)
	}
	return fmt.Sprintf("[reviewer %s%s, prompt %d bytes, diff %d lines]", d, attempts, run.promptBytes, run.diffLines)
}

const maxAutoReviewNoticeSummaryRunes = 160

func shortCommit(head string) string {
	head = strings.TrimSpace(head)
	if len(head) > 7 {
		return head[:7]
	}
	return head
}

// withReviewedCommit appends the reviewed short commit SHA while keeping the
// full notice summary within the director queue's rune cap so the commit is
// never truncated off.
func withReviewedCommit(summary, head string) string {
	short := shortCommit(head)
	if short == "" {
		return truncateRunes(summary, maxAutoReviewNoticeSummaryRunes)
	}
	suffix := " (reviewed " + short + ")"
	limit := maxAutoReviewNoticeSummaryRunes - len([]rune(suffix))
	if summary == "" {
		return "reviewed " + short
	}
	if limit <= 0 {
		return "reviewed " + short
	}
	return truncateRunes(summary, limit) + suffix
}

func autoReviewLGTMOutcome(run *autoReviewRun, detail string) autoReviewOutcome {
	detail = compactOneLine(detail, 0)
	note := fmt.Sprintf("Auto-review (round %d): LGTM", run.round)
	feed := note
	summary := "LGTM"
	if detail != "" {
		note += " — " + truncateRunes(detail, 400)
		feed += " — " + truncateRunes(detail, 160)
		summary = detail
	}
	return autoReviewOutcome{
		verdict:       db.VerdictApproved,
		noteText:      note,
		feedSummary:   feed,
		noticeState:   "finished (auto-review LGTM)",
		noticeSummary: withReviewedCommit(summary, run.head),
	}
}

func autoReviewChangesOutcome(run *autoReviewRun, detail string) autoReviewOutcome {
	reason := autoReviewReason(detail)
	// The note supplies its own verdict. Keep inline findings and all following lines.
	first, following, _ := strings.Cut(detail, "\n")
	if inline, ok := matchVerdictPrefix(cleanVerdictLine(first), "changes needed"); ok {
		detail = inline + " " + following
	}
	detail = compactOneLine(detail, 0)
	note := fmt.Sprintf("Auto-review (round %d): CHANGES NEEDED", run.round)
	if detail != "" {
		note += " — " + truncateRunes(detail, 1000)
	}
	plain := truncateRunes(detail, 160)
	if plain == "" {
		plain = "changes needed"
	}
	state := fmt.Sprintf("finished (auto-review needs attention after %d rounds)", run.round)
	return autoReviewOutcome{
		verdict:       db.VerdictChanges,
		reason:        reason,
		noteText:      note,
		feedSummary:   fmt.Sprintf("Auto-review needs attention after %d rounds: %s", run.round, plain),
		noticeState:   state,
		noticeSummary: withReviewedCommit(plain, run.head),
	}
}

func autoReviewErrorOutcome(run *autoReviewRun, msg string) autoReviewOutcome {
	msg = compactOneLine(msg, 0)
	note := fmt.Sprintf("Auto-review (round %d): error", run.round)
	if msg != "" {
		note += " — " + truncateRunes(msg, 1000)
	}
	plain := truncateRunes(msg, 160)
	if plain == "" {
		plain = "reviewer error"
	}
	state := fmt.Sprintf("finished (auto-review needs attention after %d rounds)", run.round)
	return autoReviewOutcome{
		verdict:       db.VerdictError,
		noteText:      note,
		feedSummary:   fmt.Sprintf("Auto-review needs attention after %d rounds: %s", run.round, plain),
		noticeState:   state,
		noticeSummary: withReviewedCommit(plain, run.head),
	}
}

// finishAutoReview records the final outcome, emits session.finished and wakes
// the director once. It is a no-op if the run was cancelled meanwhile.
func (h *handlers) finishAutoReview(run *autoReviewRun, out autoReviewOutcome) {
	h.activityMu.Lock()
	pub := h.finishAutoReviewLocked(run, out)
	h.activityMu.Unlock()
	h.publishTicketProgressUpdate(context.Background(), pub)
}

// finishAutoReviewLocked records the outcome and returns the progress
// publication to emit after activityMu is released. Caller holds activityMu.
func (h *handlers) finishAutoReviewLocked(run *autoReviewRun, out autoReviewOutcome) ticketProgressUpdate {
	h.reviewMu.Lock()
	st := h.autoReviews[run.sessionID]
	if st == nil || st.active != run {
		h.reviewMu.Unlock()
		return ticketProgressUpdate{}
	}
	if h.sessions != nil && run.runID != "" {
		if active, running := h.sessions.AgentMarker(run.sessionID); running && active != run.runID {
			st.active = nil
			delete(h.autoReviews, run.sessionID)
			liveRounds := h.liveAutoReviewSnapshotsLocked()
			h.reviewMu.Unlock()
			if run.cancel != nil {
				run.cancel()
			}
			return ticketProgressUpdate{ticketID: run.ticketID, liveReviews: liveRounds, hasSnapshot: true}
		}
	}
	st.active = nil
	st.awaitingFix = false
	st.awaitingHead = ""
	st.settled = true
	st.settledHead = run.head
	liveRounds := h.liveAutoReviewSnapshotsLocked()
	h.reviewMu.Unlock()
	if run.cancel != nil {
		run.cancel()
	}

	h.usageChangedIn(run.sessionID)
	ctx := context.Background()
	if out.noteText != "" {
		h.addAutoReviewNote(ctx, run, out)
	}
	if sess, err := h.store.GetSession(ctx, run.sessionID); err == nil {
		h.autoMoveToReview(ctx, sess)
	}
	h.bus.Publish(run.boardID, activity.KindSessionFinished, sessionActivityEvent{
		SessionID: run.sessionID,
		TicketID:  run.ticketID,
		Slug:      run.slug,
		State:     "finished",
		Summary:   out.feedSummary,
	})
	h.publishSessionUpdated(ctx, run.sessionID)
	boardID := run.boardID
	h.hooks.Fire(&boardID, hooks.EventSessionFinished, map[string]string{
		"session_id": strconv.FormatInt(run.sessionID, 10),
		"ticket_id":  strconv.FormatInt(run.ticketID, 10),
	})
	if h.push != nil {
		h.push.NotifySession(run.sessionID, push.EventFinished)
	}
	h.notifyWorker(ctx, run.boardID, director.WorkerNotice{
		SessionID: run.sessionID,
		RunID:     run.runID,
		Slug:      run.slug,
		State:     out.noticeState,
		Summary:   out.noticeSummary,
	})
	return ticketProgressUpdate{ticketID: run.ticketID, liveReviews: liveRounds, hasSnapshot: true}
}

// addAutoReviewNote records the outcome on the ticket's board file, where
// people and the final director sign-off can see it, and its verdict in the
// database.
func (h *handlers) addAutoReviewNote(ctx context.Context, run *autoReviewRun, out autoReviewOutcome) {
	boardID, slug, text := run.boardID, run.slug, out.noteText
	h.recordVerdict(ctx, run.ticketID, db.Verdict{
		RunID: run.runID, SessionID: run.sessionID, Round: run.round, Commit: run.head,
		Source: db.VerdictFromAutoReview, ReviewerHarness: run.reviewer, ReviewerModel: run.model,
		Verdict: out.verdict, Reason: out.reason, At: time.Now(),
	})
	if stats := autoReviewStats(run); stats != "" && text != "" {
		text += " " + stats
	}
	if run.usedFallback && text != "" {
		text += " [fallback: " + formatReviewerLabel(run.reviewer, run.model) + "]"
	}
	if run.warning != "" && text != "" {
		text += " [warning: " + run.warning + "]"
	}
	if run.head != "" {
		text += " (reviewed " + run.head + ")"
	}
	if strings.TrimSpace(text) == "" {
		return
	}
	b, err := h.store.GetBoard(ctx, boardID)
	if err != nil {
		log.Printf("auto-review: note %s: get board %d: %v", slug, boardID, err)
		return
	}
	root := filesync.Root(b)
	if root == "" {
		return
	}
	fs, err := board.Open(root)
	if err != nil {
		log.Printf("auto-review: note %s: open board files: %v", slug, err)
		return
	}
	if _, err := fs.AddNote(slug, board.Note{Author: "auto-review", Text: text}); err != nil {
		log.Printf("auto-review: note %s: %v", slug, err)
		return
	}
	if h.kick != nil {
		h.kick(boardID)
	}
}
