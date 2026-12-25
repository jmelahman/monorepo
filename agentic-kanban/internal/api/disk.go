package api

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/disk"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/jobs"
)

type clearDiskRequest struct {
	Items   []string `json:"items,omitempty"`
	UntilGB float64  `json:"until_gb,omitempty"`
	DryRun  bool     `json:"dry_run,omitempty"`
}

// diskEnv gathers what the server protects and the places the boards declare.
// What is closed or live is decided here, never by the request.
func (h *handlers) diskEnv(ctx context.Context) (*disk.Env, []disk.Project, []string, error) {
	if h.config == nil || h.config.DataDir == "" {
		return nil, nil, nil, errors.New("disk clearing needs a data directory")
	}
	dataDir := h.config.DataDir
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil, nil, err
	}
	approvals, err := disk.ApprovalsPath()
	if err != nil {
		return nil, nil, nil, err
	}
	env := &disk.Env{
		Home:      home,
		Approvals: approvals,
		Log:       filepath.Join(dataDir, "disk-clear.log"),
		ProcRoot:  h.procRoot,
		Dir:       dataDir,
		Free: func() (int64, error) {
			var st syscall.Statfs_t
			if err := syscall.Statfs(dataDir, &st); err != nil {
				return 0, err
			}
			return int64(st.Bavail) * st.Bsize, nil
		},
		Closed: []disk.Guard{
			{Path: dataDir, Why: "the server's data"},
			{Path: filepath.Dir(approvals), Why: "the server's settings"},
		},
		Roots: []disk.Guard{{Path: home, Why: "the home folder"}},
	}
	for _, p := range []string{".local/share/kanban", ".local/bin"} {
		env.Closed = append(env.Closed, disk.Guard{Path: filepath.Join(home, p), Why: "the live server"})
	}
	for _, p := range []string{".config", ".ssh", ".gnupg", ".claude", ".codex", ".gemini", ".local/share/opencode"} {
		env.Closed = append(env.Closed, disk.Guard{Path: filepath.Join(home, p), Why: "settings, keys and agent history"})
	}
	env.Live = func() ([]disk.Guard, []string, error) {
		sessions, err := h.store.ListActiveSessions(ctx)
		if err != nil {
			return nil, nil, err
		}
		var guards []disk.Guard
		var commands []string
		for _, s := range sessions {
			if s.WorktreePath != "" {
				guards = append(guards, disk.Guard{Path: s.WorktreePath, Why: "a running worker's worktree"})
			}
		}
		if h.jobs != nil {
			for _, j := range h.jobs.List(jobs.Filter{Active: true}) {
				guards = append(guards, disk.Guard{Path: j.Dir, Why: fmt.Sprintf("the folder of job %d", j.ID)})
				commands = append(commands, j.Command)
			}
		}
		return guards, commands, nil
	}

	boards, err := h.store.ListBoards(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	var projects []disk.Project
	var warnings, worktreeRoots []string
	for i := range boards {
		b := &boards[i]
		for _, p := range []string{b.RepoPath, b.MountPath} {
			if p != "" {
				env.Roots = append(env.Roots, disk.Guard{Path: p, Why: "a board's repository"})
			}
		}
		if b.WorktreeRoot != "" {
			env.Roots = append(env.Roots, disk.Guard{Path: b.WorktreeRoot, Why: "a worktree folder"})
			worktreeRoots = append(worktreeRoots, b.WorktreeRoot)
		}
		root := filesync.Root(b)
		if root == "" || slices.ContainsFunc(projects, func(p disk.Project) bool { return p.Root == root }) {
			continue
		}
		env.Roots = append(env.Roots, disk.Guard{Path: root, Why: "a board's project folder"})
		places, err := declaredPlaces(root)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("board %s: its places are not read, so nothing of it is cleared: %v", b.Slug, err))
			continue
		}
		projects = append(projects, disk.Project{Root: root, Places: places})
	}
	env.Kept = serverHoldings(dataDir, append(worktreeRoots, h.config.WorktreesDir()))
	return env, projects, warnings, nil
}

func declaredPlaces(root string) ([]board.Clearable, error) {
	files, err := board.Open(root)
	if err != nil {
		return nil, err
	}
	b, err := files.Board()
	if err != nil {
		return nil, err
	}
	return b.Clearable, nil
}

// serverHoldings lists what the server and its workers keep that only the
// server's own cleanup may remove, so the report accounts for it.
func serverHoldings(dataDir string, worktreeRoots []string) []disk.Kept {
	var out []disk.Kept
	seen := map[string]bool{}
	worktrees := func(root string) {
		if root == "" || seen[root] {
			return
		}
		seen[root] = true
		entries, _ := os.ReadDir(root)
		for _, e := range entries {
			out = append(out, disk.Kept{
				Path: filepath.Join(root, e.Name()), Made: "worktrees",
				Reason: "worktrees are cleared by kanban worktree prune, which keeps unlanded work",
			})
		}
	}
	for _, root := range worktreeRoots {
		worktrees(root)
	}
	entries, _ := os.ReadDir(dataDir)
	for _, e := range entries {
		p := filepath.Join(dataDir, e.Name())
		if !seen[p] {
			out = append(out, disk.Kept{Path: p, Made: "kanban server", Reason: "the server's data"})
		}
	}
	return out
}

func (h *handlers) diskReport(w http.ResponseWriter, r *http.Request) {
	env, projects, warnings, err := h.diskEnv(r.Context())
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	items, err := disk.Report(env, projects)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	// Without a process list every item is already refused.
	blocked, err := env.Blocked()
	if err != nil {
		blocked = err.Error()
	}
	free, err := env.Free()
	if err != nil {
		warnings = append(warnings, "free space is unknown: "+err.Error())
	}
	notice, err := disk.Notice(env, projects)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, disk.Result{DryRun: true, Items: append([]disk.Item{}, items...), FreeBytes: free, Warnings: warnings, Blocked: blocked, Notice: notice})
}

func (h *handlers) diskClear(w http.ResponseWriter, r *http.Request) {
	who, err := authorizeLand(r)
	if err != nil {
		h.httpError(w, errors.New("only the board director or the user may clear disk space"), http.StatusForbidden)
		return
	}
	req, err := decodeOptionalBody[clearDiskRequest](r)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	// Refused before anything is measured; disk.Clear holds the same rule.
	if (len(req.Items) == 0) == (req.UntilGB <= 0) || req.UntilGB > 1<<30 {
		h.httpError(w, errors.New("name items, or give until_gb, not both"), http.StatusBadRequest)
		return
	}
	h.diskMu.Lock()
	defer h.diskMu.Unlock()
	// A dropped connection must not cut a removal off halfway.
	env, projects, warnings, err := h.diskEnv(context.WithoutCancel(r.Context()))
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	res, err := disk.Clear(env, projects, disk.Request{
		Items: req.Items, UntilFree: int64(req.UntilGB * float64(disk.GB)), DryRun: req.DryRun, Who: who,
	})
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	res.Warnings = append(warnings, res.Warnings...)
	writeJSON(w, http.StatusOK, res)
}
