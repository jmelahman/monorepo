package api

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode"

	"github.com/jmelahman/kanban/internal/jobs"
)

// observeJobCompletion runs on the event bus in the job queue's critical
// section. Don't wait for the DB or PTY here. The director's notice queue is
// for director/staff PTYs; busy worker prompts are skipped, not retried.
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
	if err := h.sessions.SendAgentIfIdle(sess.ID, h.sessionViewStatus(sess), jobCompletionText(j)); err != nil {
		log.Printf("jobs: notify session %d of job %d: %v", sess.ID, j.ID, err)
	}
}

func jobCompletionText(j jobs.Job) string {
	// Job names are user-provided. Keep PTY control sequences and line
	// breaks out of the paste, and never fall back to the command text.
	name := strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, j.Name))
	if name == "" {
		name = "unnamed"
	}
	return fmt.Sprintf("[kanban] job %d (%s) finished: %s; continue your task", j.ID, name, j.State)
}
