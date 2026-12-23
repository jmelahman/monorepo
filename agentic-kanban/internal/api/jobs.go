package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jmelahman/kanban/internal/jobs"
)

// maxJobWait bounds one GET /api/jobs/{id}/wait; clients loop for longer.
const maxJobWait = 5 * time.Minute

type submitJobReq struct {
	SessionID int64 `json:"session_id"`
	// BoardID without SessionID runs the job in the board's director's
	// sandbox, at the board's checkout.
	BoardID    int64    `json:"board_id"`
	Name       string   `json:"name"`
	Resource   string   `json:"resource"`
	Command    string   `json:"command"`
	Dir        string   `json:"dir"`
	Env        []string `json:"env"`
	TimeoutSec int      `json:"timeout_sec"`
	StallSec   int      `json:"stall_sec"`
	ExpectSec  int      `json:"expect_sec"`
	Artifacts  []string `json:"artifacts"`
}

func (h *handlers) submitJob(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[submitJobReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	spec := jobs.Spec{
		Name:      req.Name,
		Resource:  req.Resource,
		Command:   req.Command,
		Env:       req.Env,
		Timeout:   time.Duration(req.TimeoutSec) * time.Second,
		Stall:     time.Duration(req.StallSec) * time.Second,
		Expect:    time.Duration(req.ExpectSec) * time.Second,
		Artifacts: req.Artifacts,
	}
	var base string
	if req.SessionID == 0 && req.BoardID != 0 {
		h.budget.Lock()
		defer h.budget.Unlock()
		sb, code, err := h.directorJobSandbox(r.Context(), req.BoardID)
		if err != nil {
			h.httpError(w, err, code)
			return
		}
		spec.BoardID, spec.Sandbox, base = req.BoardID, sb, sb.Spec.Dir
	} else {
		sess, err := h.store.GetSession(r.Context(), req.SessionID)
		if err != nil {
			h.httpError(w, fmt.Errorf("session %d: %w", req.SessionID, err), 404)
			return
		}
		ticket, err := h.store.GetTicket(r.Context(), sess.TicketID)
		if err != nil {
			h.httpError(w, err, 404)
			return
		}
		sb := h.sessions.Sandbox(sess.ID)
		if sb == nil {
			h.httpError(w, fmt.Errorf("session %d isn't running: start it before submitting jobs", sess.ID), 409)
			return
		}
		spec.BoardID, spec.TicketID, spec.SessionID, spec.Sandbox = ticket.BoardID, ticket.ID, sess.ID, sb
		base = sess.WorkspaceDir()
	}
	spec.Dir = base
	if req.Dir != "" {
		spec.Dir = req.Dir
		if !filepath.IsAbs(spec.Dir) {
			spec.Dir = filepath.Join(base, spec.Dir)
		}
		spec.Dir = filepath.Clean(spec.Dir)
		if err := checkJobDir(base, spec.Dir); err != nil {
			h.httpError(w, err, 400)
			return
		}
	}
	j, err := h.jobs.Submit(spec)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	writeJSON(w, 201, j)
}

func (h *handlers) listJobs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f jobs.Filter
	var err error
	for key, dst := range map[string]*int64{"board_id": &f.BoardID, "ticket_id": &f.TicketID} {
		if v := q.Get(key); v != "" {
			if *dst, err = strconv.ParseInt(v, 10, 64); err != nil {
				h.httpError(w, fmt.Errorf("%s: %w", key, err), 400)
				return
			}
		}
	}
	if v := q.Get("limit"); v != "" {
		if f.Limit, err = strconv.Atoi(v); err != nil {
			h.httpError(w, fmt.Errorf("limit: %w", err), 400)
			return
		}
	}
	f.Resource = q.Get("resource")
	f.Active = q.Get("active") == "true"
	out := h.jobs.List(f)
	if out == nil {
		out = []jobs.Job{}
	}
	writeJSON(w, 200, out)
}

func (h *handlers) getJob(w http.ResponseWriter, r *http.Request) {
	j, ok := h.jobs.Get(pathID(r))
	if !ok {
		h.httpError(w, errors.New("job not found"), 404)
		return
	}
	writeJSON(w, 200, j)
}

// jobOutput serves image output n produced by a job:
// GET /api/jobs/{id}/outputs/{n}.
func (h *handlers) jobOutput(w http.ResponseWriter, r *http.Request) {
	j, ok := h.jobs.Get(pathID(r))
	if !ok {
		h.httpError(w, errors.New("job not found"), http.StatusNotFound)
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 || n >= len(j.Outputs) {
		h.httpError(w, errors.New("output not found"), http.StatusNotFound)
		return
	}
	p := j.Outputs[n]
	if !filepath.IsAbs(p) {
		p = filepath.Join(j.Dir, p)
	}
	h.serveMediaFile(w, r, p)
}

// jobLog serves the job's log from ?offset= on. X-Log-Offset is where the
// next read should start; X-Job-State says whether more can come.
func (h *handlers) jobLog(w http.ResponseWriter, r *http.Request) {
	j, ok := h.jobs.Get(pathID(r))
	if !ok {
		h.httpError(w, errors.New("job not found"), 404)
		return
	}
	var offset int64
	if v := r.URL.Query().Get("offset"); v != "" {
		var err error
		if offset, err = strconv.ParseInt(v, 10, 64); err != nil || offset < 0 {
			h.httpError(w, errors.New("offset must be a non-negative integer"), 400)
			return
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Job-State", string(j.State))
	f, err := os.Open(j.LogPath)
	if errors.Is(err, os.ErrNotExist) {
		w.Header().Set("X-Log-Offset", strconv.FormatInt(offset, 10))
		w.WriteHeader(http.StatusOK)
		return
	}
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	// Serve up to the size seen now, so the offset matches the bytes sent.
	end := info.Size()
	offset = min(offset, end)
	w.Header().Set("X-Log-Offset", strconv.FormatInt(end, 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.NewSectionReader(f, offset, end-offset))
}

// waitJob holds the request until the job ends or ?timeout= seconds pass
// (at most maxJobWait), then returns the job as it is.
func (h *handlers) waitJob(w http.ResponseWriter, r *http.Request) {
	wait := maxJobWait
	if v := r.URL.Query().Get("timeout"); v != "" {
		sec, err := strconv.Atoi(v)
		if err != nil || sec < 0 {
			h.httpError(w, errors.New("timeout must be a non-negative number of seconds"), 400)
			return
		}
		wait = min(time.Duration(sec)*time.Second, maxJobWait)
	}
	ctx, cancel := context.WithTimeout(r.Context(), wait)
	defer cancel()
	j, err := h.jobs.Wait(ctx, pathID(r))
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	writeJSON(w, 200, j)
}

func (h *handlers) cancelJob(w http.ResponseWriter, r *http.Request) {
	j, err := h.jobs.Cancel(pathID(r))
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	writeJSON(w, 200, j)
}

// moveJobFirst puts a queued job at the front of its resource's queue:
// POST /api/jobs/{id}/first. Like landing, it is for the director or the user.
func (h *handlers) moveJobFirst(w http.ResponseWriter, r *http.Request) {
	actor, err := authorizeLand(r)
	if err != nil {
		h.httpError(w, errors.New("only the board director or the user may move a job to the front of the queue"), http.StatusForbidden)
		return
	}
	j, err := h.jobs.MoveFirst(pathID(r), actor)
	switch {
	case errors.Is(err, jobs.ErrNotFound):
		h.httpError(w, err, http.StatusNotFound)
	case errors.Is(err, jobs.ErrNotQueued):
		h.httpError(w, err, http.StatusConflict)
	case err != nil:
		h.httpError(w, err, http.StatusInternalServerError)
	default:
		writeJSON(w, http.StatusOK, j)
	}
}

// checkJobDir refuses a job directory inside the workspace when it doesn't
// exist or isn't a directory, so typos like --dir <repo-name> fail at submit
// instead of after waiting in the queue. Paths outside the workspace (and
// symlinks escaping it) are left alone so this error can't be used to probe
// the host filesystem; POST /api/jobs has no existing outside-workspace check.
func checkJobDir(base, dir string) error {
	if base == "" || !filepath.IsAbs(base) {
		return nil
	}
	cleanBase := filepath.Clean(base)
	rel, err := filepath.Rel(cleanBase, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil
	}
	rootFS, err := os.OpenRoot(cleanBase)
	if err != nil {
		return nil
	}
	defer func() { _ = rootFS.Close() }()
	info, err := rootFS.Stat(rel)
	if err != nil {
		if strings.Contains(err.Error(), "escapes from parent") {
			return nil
		}
		switch {
		case errors.Is(err, os.ErrNotExist):
			return fmt.Errorf("dir %s does not exist (--dir is relative to the workspace %s)", dir, cleanBase)
		case errors.Is(err, syscall.ENOTDIR):
			return fmt.Errorf("dir %s is not a directory (--dir is relative to the workspace %s)", dir, cleanBase)
		default:
			return fmt.Errorf("dir %s: %w (--dir is relative to the workspace %s)", dir, err, cleanBase)
		}
	}
	if !info.IsDir() {
		return fmt.Errorf("dir %s is not a directory (--dir is relative to the workspace %s)", dir, cleanBase)
	}
	return nil
}
