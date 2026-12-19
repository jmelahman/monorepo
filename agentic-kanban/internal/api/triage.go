package api

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/triage"
)

// notifyWorker leaves scoring and cancellation to the director queue.
func (h *handlers) notifyWorker(ctx context.Context, boardID int64, n director.WorkerNotice) {
	if h == nil || h.director == nil {
		return
	}
	if h.triage == nil || !strings.HasPrefix(n.State, "finished") {
		h.director.NotifyWorker(ctx, boardID, n)
		return
	}
	h.director.NotifyWorkerWithTriage(ctx, boardID, n, func(ctx context.Context, n director.WorkerNotice) (director.WorkerNotice, float64, bool) {
		return h.triageWorkerNotice(ctx, boardID, n)
	})
}

// triageWorkerNotice scores a finished worker notice through the optional
// decision-model seam. It prefixes the notice with a compact triage tag,
// records one ticket note, and reports its urgency as the notice's attention
// score. Anything missing or failing fails open: the notice is returned
// unchanged, unscored, and no note is written.
func (h *handlers) triageWorkerNotice(ctx context.Context, boardID int64, n director.WorkerNotice) (director.WorkerNotice, float64, bool) {
	if h == nil || h.triage == nil || !strings.HasPrefix(n.State, "finished") {
		return n, 0, false
	}
	score, ok := h.scoreFinishedWork(ctx, n)
	if !ok || ctx.Err() != nil {
		return n, 0, false
	}
	n.Tag = score.Tag()
	noteCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	h.addTriageNote(noteCtx, boardID, n.Slug, score.Note())
	return n, score.Urgency, true
}

func (h *handlers) scoreFinishedWork(ctx context.Context, n director.WorkerNotice) (triage.Score, bool) {
	if h.store == nil || n.SessionID == 0 {
		return triage.Score{}, false
	}
	sess, err := h.store.GetSession(ctx, n.SessionID)
	if err != nil || sess == nil {
		log.Printf("triage: session %d: %v", n.SessionID, err)
		return triage.Score{}, false
	}
	ticket, err := h.store.GetTicket(ctx, sess.TicketID)
	if err != nil || ticket == nil {
		log.Printf("triage: ticket for session %d: %v", n.SessionID, err)
		return triage.Score{}, false
	}
	b, err := h.store.GetBoard(ctx, ticket.BoardID)
	if err != nil || b == nil {
		log.Printf("triage: board for ticket %s: %v", ticket.Slug, err)
		return triage.Score{}, false
	}
	source := ""
	if s, ok := h.triage.(interface{ Source() string }); ok {
		source = strings.TrimSpace(s.Source())
	}
	if source != "kev" && source != "clef" {
		log.Printf("triage: decision backend source %q is not kev or clef, leaving notice unchanged", source)
		return triage.Score{}, false
	}
	state := triage.RenderState(ctx, triage.StateInput{
		Board: b, Session: sess, Ticket: ticket, Sessions: h.sessions,
		State: n.State, Summary: n.Summary,
	})
	res, err := h.triage.Ask(ctx, state, triage.Questions())
	if err != nil {
		log.Printf("triage: decision model failed for %s, leaving notice unchanged: %v", ticket.Slug, err)
		return triage.Score{}, false
	}
	depth, depthProb, ok := triage.ExtractReviewDepth(res)
	if !ok {
		log.Printf("triage: response for %s missing a valid review_depth answer, leaving notice unchanged", ticket.Slug)
		return triage.Score{}, false
	}
	urgency, ok := triage.ExtractAttentionUrgency(res)
	if !ok {
		log.Printf("triage: response for %s missing a valid attention_urgency answer, leaving notice unchanged", ticket.Slug)
		return triage.Score{}, false
	}
	return triage.Score{Depth: depth, DepthProb: depthProb, Urgency: urgency, Source: source}, true
}

// addTriageNote records the advisory score on the ticket's board file. It is
// best-effort: a missing board file or write failure only logs, never blocks
// the director notice.
func (h *handlers) addTriageNote(ctx context.Context, boardID int64, slug, text string) {
	if strings.TrimSpace(text) == "" || strings.TrimSpace(slug) == "" {
		return
	}
	b, err := h.store.GetBoard(ctx, boardID)
	if err != nil {
		log.Printf("triage: note %s: get board %d: %v", slug, boardID, err)
		return
	}
	root := filesync.Root(b)
	if root == "" {
		return
	}
	fs, err := board.Open(root)
	if err != nil {
		log.Printf("triage: note %s: open board files: %v", slug, err)
		return
	}
	if _, err := fs.AddNote(slug, board.Note{Author: "triage", Text: text}); err != nil {
		if !errors.Is(err, board.ErrNotFound) {
			log.Printf("triage: note %s: %v", slug, err)
		}
		return
	}
	if h.kick != nil {
		h.kick(boardID)
	}
}
