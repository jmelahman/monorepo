package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/jobs"
	"github.com/jmelahman/kanban/internal/session"
)

// observeJobCompletion runs on the event bus in the job queue's critical
// section. Don't wait for the DB or PTY here. The director's notice queue is
// for director/staff PTYs; busy worker prompts are skipped, not retried, but
// one held back by a dialog waits for it to close.
func (h *handlers) observeJobCompletion(_ int64, typ string, data any) {
	if typ != jobs.EventType {
		return
	}
	j, ok := data.(jobs.Job)
	if !ok || j.SessionID <= 0 || !j.State.Done() {
		return
	}
	go h.notifyJobCompletion(j)
}

func (h *handlers) notifyJobCompletion(j jobs.Job) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sess, err := h.store.GetSession(ctx, j.SessionID)
	if err != nil || sess.TicketID != j.TicketID {
		return
	}
	err = h.sessions.SendAgentIfIdle(sess.ID, h.sessionViewStatus(sess), jobCompletionText(j))
	if errors.Is(err, session.ErrPermissionPrompt) {
		// The worker may end up idle, so type it once the dialog closes.
		err = h.sessions.SendAgentWhenClear(sess.ID, jobCompletionText(j))
	}
	if err != nil {
		log.Printf("jobs: notify session %d of job %d: %v", sess.ID, j.ID, err)
	}
}

func jobCompletionText(j jobs.Job) string {
	return fmt.Sprintf("[kanban] job %d (%s) finished: %s; continue your task", j.ID, noticeText(j.Name), j.State)
}

// noticeText makes a user-provided job or resource name safe to paste into a
// PTY: no control sequences or line breaks. An empty one reads "unnamed"; the
// command text is never a fallback.
func noticeText(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s))
	if s == "" {
		return "unnamed"
	}
	return s
}

func jobOverrunText(o jobs.Overrun) string {
	waiting := "1 job waits"
	if o.Waiting != 1 {
		waiting = fmt.Sprintf("%d jobs wait", o.Waiting)
	}
	return fmt.Sprintf("[kanban] job %d (%s) on %s has run %s, expected %s; %s for it. It was not stopped.",
		o.Job.ID, noticeText(o.Job.Name), noticeText(o.Job.Resource),
		o.Ran.Round(time.Second), time.Duration(o.Job.ExpectSec)*time.Second, waiting)
}

// notifyJobOverrun tells the job's worker and the director. The worker is
// usually busy in `kanban job wait`, so unlike a completion notice this one is
// typed without waiting for an idle prompt; the harness queues it.
func (h *handlers) notifyJobOverrun(o jobs.Overrun) {
	base := h.insightsCache.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(base, 5*time.Second)
	defer cancel()
	line := jobOverrunText(o)
	if h.director != nil {
		h.director.NotifyJobOverrun(ctx, o.Job.BoardID, o.Job.ID, line)
	}
	// A director's job has no worker session.
	if o.Job.SessionID <= 0 || h.sessions == nil {
		return
	}
	sess, err := h.store.GetSession(ctx, o.Job.SessionID)
	if err != nil || sess.TicketID != o.Job.TicketID {
		return
	}
	if err := h.sessions.SendAgentWhenClear(sess.ID, line); err != nil {
		log.Printf("jobs: notify session %d of job %d overrun: %v", sess.ID, o.Job.ID, err)
	}
}

func (h *handlers) jobMinMemory(boardID int64, resource string) int64 {
	if h.store == nil || resource == "" {
		return 0
	}
	base := h.insightsCache.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(base, 2*time.Second)
	defer cancel()
	b, err := h.store.GetBoard(ctx, boardID)
	if err != nil {
		return 0
	}
	root := filesync.Root(b)
	if root == "" {
		return 0
	}
	fs, err := board.Open(root)
	if err != nil {
		return 0
	}
	fb, err := fs.Board()
	if err != nil {
		return 0
	}
	return fb.ResourceMinMemoryBytes(resource)
}

func (h *handlers) notifyJobMemoryWait(j jobs.Job) {
	if h.director == nil {
		return
	}
	base := h.insightsCache.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(base, 5*time.Second)
	defer cancel()
	waited := 10 * time.Minute
	if j.MemoryWaitSince != nil {
		waited = max(time.Since(*j.MemoryWaitSince), 0)
	}
	h.director.NotifyJobMemoryWait(ctx, j.BoardID, j.ID, j.Name, j.Resource, j.WaitReason, waited)
}
