package api

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/tasks"
)

// Tasks

type taskInfo struct {
	tasks.VSCodeTask
	ContainerPort int  `json:"container_port,omitempty"`
	HasPort       bool `json:"has_port"`
}

type discoverTasksResp struct {
	Tasks    []taskInfo `json:"tasks"`
	Warnings []string   `json:"warnings"`
}

func (h *handlers) discoverTasks(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	projectRoot := h.sessionProjectRoot(r.Context(), sess)
	found, warnings, _ := tasks.Discover(projectRoot)
	out := make([]taskInfo, 0, len(found))
	for _, t := range found {
		info := taskInfo{VSCodeTask: t}
		if port, ok := tasks.PortFor(sess.WorktreePath, projectRoot, t.Label); ok {
			info.ContainerPort = port
			info.HasPort = true
		}
		out = append(out, info)
	}
	if warnings == nil {
		warnings = []string{}
	}
	writeJSON(w, 200, discoverTasksResp{Tasks: out, Warnings: warnings})
}

func (h *handlers) listTaskRuns(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	// Close out runs a previous server process left marked running, so the
	// list doesn't report a task that's long gone.
	if sess, err := h.store.GetSession(r.Context(), id); err != nil {
		if !errors.Is(err, db.ErrNotFound) {
			log.Printf("session %d: load for task-run reconcile: %v", id, err)
		}
	} else if err := h.tasks.Reconcile(r.Context(), sess); err != nil {
		log.Printf("session %d: reconcile task runs: %v", id, err)
	}
	runs, err := h.store.ListTaskRuns(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, runs)
}

type createTaskRunReq struct {
	Label string `json:"label"`
}

func (h *handlers) createTaskRun(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	req, err := decodeBody[createTaskRunReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	projectRoot := h.sessionProjectRoot(r.Context(), sess)
	found, _, err := tasks.Discover(projectRoot)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	var task tasks.VSCodeTask
	for _, t := range found {
		if t.Label == req.Label {
			task = t
			break
		}
	}
	if task.Label == "" {
		h.httpError(w, fmt.Errorf("task %q not found", req.Label), 404)
		return
	}
	tr, err := h.tasks.Start(r.Context(), sess, task)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}

	if port, ok := tasks.PortFor(sess.WorktreePath, projectRoot, task.Label); ok {
		_ = h.ensurePortProxy(r.Context(), sess, task.Label, port)
	}

	writeJSON(w, 201, tr)
}

func (h *handlers) stopTaskRun(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	tr, err := h.store.GetTaskRun(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	sess, err := h.store.GetSession(r.Context(), tr.SessionID)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	if err := h.tasks.Stop(r.Context(), sess, tr); err != nil {
		h.httpError(w, err, 500)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) taskRunOutput(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if _, err := h.store.GetTaskRun(r.Context(), id); err != nil {
		h.httpError(w, err, 404)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		h.httpError(w, errors.New("streaming unsupported"), 500)
		return
	}
	writeSSEHeaders(w)

	ch, cancel := h.tasks.Subscribe(id)
	defer cancel()

	for {
		select {
		case <-r.Context().Done():
			return
		case s, ok := <-ch:
			if !ok {
				fmt.Fprintf(w, "event: end\ndata: {}\n\n")
				flusher.Flush()
				return
			}
			fmt.Fprintf(w, "data: %s\n\n", strings.TrimRight(s, "\n"))
			flusher.Flush()
		}
	}
}
