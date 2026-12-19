package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

// Plans
//
// resolvePlansDir gives a session-scoped absolute path for the configured
// plans directory. An absolute config value (the default `~/.claude/plans`
// post-expansion) is shared globally; a relative one (e.g. `./plans`) is
// joined onto the agent's working directory so each ticket gets its own
// plans — and so a monorepo board finds the plans the agent wrote from
// inside its project_dir rather than looking at the repo root.
func (h *handlers) resolvePlansDir(ctx context.Context, sess *db.Session) string {
	dir := h.config.PlansDir()
	if sess.WorktreePath == "" {
		return dir
	}
	return plansDirUnder(dir, h.sessionProjectRoot(ctx, sess))
}

// plansDirUnder joins a relative plans dir onto root, leaving an absolute one
// (and an empty root) alone.
func plansDirUnder(configured, root string) string {
	if filepath.IsAbs(configured) || root == "" {
		return configured
	}
	return filepath.Join(root, configured)
}

type planMeta struct {
	Name    string    `json:"name"`
	ModTime time.Time `json:"mod_time"`
	Size    int64     `json:"size"`
}

// listSessionPlans returns the markdown files in the session's plans
// directory. A missing directory is treated as "no plans" and returns an
// empty list — the frontend uses an empty response as its "hide the tab"
// signal, so 404-on-missing-dir would be hostile.
func (h *handlers) listSessionPlans(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	dir := h.resolvePlansDir(r.Context(), sess)
	plans := []planMeta{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeJSON(w, 200, plans)
			return
		}
		h.httpError(w, err, 500)
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		plans = append(plans, planMeta{
			Name:    e.Name(),
			ModTime: info.ModTime(),
			Size:    info.Size(),
		})
	}
	writeJSON(w, 200, plans)
}

// getSessionPlan returns one plan file's raw markdown bytes. Rejects
// names containing path separators or `..` so the handler can never
// escape resolvePlansDir.
func (h *handlers) getSessionPlan(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	name := r.PathValue("name")
	if name == "" || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		h.httpError(w, errors.New("invalid plan name"), 400)
		return
	}
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	full := filepath.Join(h.resolvePlansDir(r.Context(), sess), name)
	data, err := os.ReadFile(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			h.httpError(w, errors.New("plan not found"), 404)
			return
		}
		h.httpError(w, err, 500)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
