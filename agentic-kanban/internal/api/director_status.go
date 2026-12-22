package api

import (
	"context"
	"net/http"

	"github.com/jmelahman/kanban/internal/activity"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/jobs"
)

func (h *handlers) directorView(ctx context.Context, st *director.Status) directorView {
	v := directorView{
		Status:  st,
		Waiting: h.feed != nil && h.feed.HasWaiter(st.BoardID, director.Actor),
		Workers: []workerView{},
		Jobs:    []jobs.Job{},
	}
	if sessions, err := h.store.ListSessionsByBoard(ctx, st.BoardID); err == nil {
		for _, s := range sessions {
			status := h.sessionViewStatus(&s)
			s.Status = status
			info := h.sessionActivityInfo(&s)
			if !info.AgentRunning && status != db.SessionStatusReviewing {
				continue
			}
			wv := workerView{
				SessionID:   s.ID,
				TicketID:    s.TicketID,
				Status:      status,
				Activity:    info.State,
				IdleSeconds: info.IdleSeconds,
			}
			if t, err := h.store.GetTicket(ctx, s.TicketID); err == nil {
				wv.Slug, wv.Title = t.Slug, t.Title
			}
			v.Workers = append(v.Workers, wv)
		}
	}
	for _, j := range h.jobs.List(jobs.Filter{BoardID: st.BoardID}) {
		if j.State == jobs.Queued || j.State == jobs.Running {
			v.Jobs = append(v.Jobs, j)
		}
	}
	if caps, err := h.store.WorkerCaps(ctx); err == nil && !caps.Empty() {
		if q, err := h.computeQueueSummary(ctx, st.BoardID); err == nil {
			v.Slots = &workerSlotsView{
				Used: q.ActiveWorkers, Limit: q.Slots,
				GlobalUsed: q.GlobalUsed, GlobalLimit: q.GlobalLimit,
				HarnessSlots: q.HarnessSlots,
			}
		}
	}
	return v
}

func (h *handlers) directorStatus(w http.ResponseWriter, r *http.Request) {
	st, err := h.director.Status(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, h.directorView(r.Context(), st))
}

func (h *handlers) directorResumedSummary(w http.ResponseWriter, r *http.Request) {
	summary, err := h.director.ResumedSummary(r.Context())
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, summary)
}

func (h *handlers) directorStart(w http.ResponseWriter, r *http.Request) {
	h.feed.Mark(pathID(r), activity.Consumer(director.Actor, pathID(r)))
	st, err := h.director.Start(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	writeJSON(w, 200, h.directorView(r.Context(), st))
}

func (h *handlers) directorStop(w http.ResponseWriter, r *http.Request) {
	st, err := h.director.Stop(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, h.directorView(r.Context(), st))
}

// directorAgent switches the harness a board's director runs on.
func (h *handlers) directorAgent(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[directorAgentReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	h.feed.Mark(pathID(r), activity.Consumer(director.Actor, pathID(r)))
	st, err := h.director.SetAgent(r.Context(), pathID(r), req.Agent)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	writeJSON(w, 200, h.directorView(r.Context(), st))
}
