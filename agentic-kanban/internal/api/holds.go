package api

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
)

// Holds are the user's: otherwise a worker's job could freeze itself, whose
// time would then not count, and keep its resource for good.

type holdRequest struct {
	Resource string `json:"resource"`
	PID      int    `json:"pid"`
	PIDStart uint64 `json:"pid_start,omitempty"`
}

func (h *handlers) holdResource(w http.ResponseWriter, r *http.Request) {
	if err := userOnly(r, "hold or release a resource"); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	req, err := decodeBody[holdRequest](r)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	if err := usersProcess(req.PID); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	hold, err := h.jobs.Hold(req.Resource, req.PID, req.PIDStart)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusCreated, hold)
}

func (h *handlers) releaseHold(w http.ResponseWriter, r *http.Request) {
	if err := userOnly(r, "hold or release a resource"); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	n, err := h.jobs.Release(r.PathValue("resource"))
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"released": n})
}

// usersProcess refuses a holder that a session or a job started. The headers
// alone would let a job through: it carries no session ID.
func usersProcess(pid int) error {
	env, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	if err != nil {
		return fmt.Errorf("process %d is not a running process of yours", pid)
	}
	cgroup, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return fmt.Errorf("process %d: %w", pid, err)
	}
	agents := slices.ContainsFunc(strings.Split(string(env), "\x00"), func(kv string) bool {
		return strings.HasPrefix(kv, "KANBAN_SESSION_ID=") || strings.HasPrefix(kv, "KANBAN_JOB_ID=")
	})
	if agents || strings.Contains(string(cgroup), "/kanban-job-") {
		return fmt.Errorf("process %d belongs to a kanban session or job: only the user may hold a resource", pid)
	}
	return nil
}
