package api

import (
	"context"
	"log"
	"strings"

	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/systemone"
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
// decision-model seam. It prefixes the notice with a compact triage tag and
// reports its urgency as the notice's attention score; the call itself is
// recorded in decision_calls (see systemone.Recorder). Anything missing or
// failing fails open: the notice is returned unchanged and unscored.
func (h *handlers) triageWorkerNotice(ctx context.Context, boardID int64, n director.WorkerNotice) (director.WorkerNotice, float64, bool) {
	if h == nil || h.triage == nil || !strings.HasPrefix(n.State, "finished") {
		return n, 0, false
	}
	trace := &systemone.Trace{BoardID: boardID, Subject: n.Slug}
	score, ok := h.scoreFinishedWork(systemone.WithTrace(ctx, trace), trace, n)
	if !ok || ctx.Err() != nil {
		return n, 0, false
	}
	trace.Applied(score.Depth) // "skim" is systemone.OutcomeSkim
	n.Tag = score.Tag()
	return n, score.Urgency, true
}

func (h *handlers) scoreFinishedWork(ctx context.Context, trace *systemone.Trace, n director.WorkerNotice) (triage.Score, bool) {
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
	trace.BoardID, trace.Subject = ticket.BoardID, ticket.Slug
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
