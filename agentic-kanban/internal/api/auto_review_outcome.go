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

func autoReviewLGTMOutcome(run *autoReviewRun, detail string) autoReviewOutcome {
	detail = compactOneLine(detail, 0)
	note := fmt.Sprintf("Auto-review (round %d): LGTM", run.round)
	feed := note
	summary := "LGTM"
	if detail != "" {
		note += " — " + truncateRunes(detail, 400)
		feed += " — " + truncateRunes(detail, 160)
		summary = truncateRunes(detail, 160)
	}
	return autoReviewOutcome{
		noteText:      note,
		feedSummary:   feed,
		noticeState:   "finished (auto-review LGTM)",
		noticeSummary: summary,
	}
}

func autoReviewChangesOutcome(run *autoReviewRun, detail string) autoReviewOutcome {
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
		noteText:      note,
		feedSummary:   fmt.Sprintf("Auto-review needs attention after %d rounds: %s", run.round, plain),
		noticeState:   state,
		noticeSummary: plain,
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
		noteText:      note,
		feedSummary:   fmt.Sprintf("Auto-review needs attention after %d rounds: %s", run.round, plain),
		noticeState:   state,
		noticeSummary: plain,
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

	ctx := context.Background()
	if out.noteText != "" {
		h.addAutoReviewNote(ctx, run, out.noteText)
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
		Slug:      run.slug,
		State:     out.noticeState,
		Summary:   out.noticeSummary,
	})
	return ticketProgressUpdate{ticketID: run.ticketID, liveReviews: liveRounds, hasSnapshot: true}
}

// addAutoReviewNote records the outcome on the ticket's board file, where
// people and the final director sign-off can see it.
func (h *handlers) addAutoReviewNote(ctx context.Context, run *autoReviewRun, text string) {
	boardID, slug := run.boardID, run.slug
	if stats := autoReviewStats(run); stats != "" && text != "" {
		text += " " + stats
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
