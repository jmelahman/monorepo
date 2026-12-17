package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/deploy"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/session"
)

const kanbanModuleDecl = "module github.com/jmelahman/kanban"

// DeployConfig customizes the /api/server/* endpoints. Nil fields fall back to
// runtime defaults (KANBAN_SERVER_BIN or <data-dir>/bin/kanban-server, and
// source repo discovered from KANBAN_SOURCE_DIR or registered boards).
type DeployConfig struct {
	SourceDir      string
	BinPath        string
	BuildFunc      func(ctx context.Context, workDir, outBin, commit, short string) error
	SmokeFunc      func(ctx context.Context, binPath string, timeout time.Duration) error
	RequestRestart func()
	// RestartDelay is the brief pause before invoking RequestRestart so the
	// HTTP response finishes flushing. Defaults to 150ms when <= 0.
	RestartDelay time.Duration
}

// HarnessVersion reports the resolved binary and version for one harness CLI.
type HarnessVersion struct {
	ID      string `json:"id"`
	Binary  string `json:"binary,omitempty"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

// ServerVersion is returned by GET /api/server/version.
type ServerVersion struct {
	Version        string `json:"version"`
	Commit         string `json:"commit,omitempty"`
	Short          string `json:"short,omitempty"`
	PreviousCommit string `json:"previous_commit,omitempty"`
	PreviousShort  string `json:"previous_short,omitempty"`
	DeployedAt     string `json:"deployed_at,omitempty"`
	DeployedBy     string `json:"deployed_by,omitempty"`
	BinPath        string `json:"bin_path,omitempty"`
	HasPrev        bool   `json:"has_prev"`
	Action         string `json:"action,omitempty"`
	// APIVersion is the HTTP API version the running server speaks.
	APIVersion int `json:"api_version"`
	// AgentsBinDir is the configured pinned-agents directory (KANBAN_AGENTS_BIN
	// or [agents].bin_dir), or empty when falling back to PATH.
	AgentsBinDir string `json:"agents_bin_dir,omitempty"`
	// Harnesses lists each registered harness's resolved binary and version.
	Harnesses []HarnessVersion `json:"harnesses,omitempty"`
}

type serverDeployReq struct {
	DryRun bool   `json:"dry_run,omitempty"`
	Ref    string `json:"ref,omitempty"`
}

// serverVersion reports the running binary's build metadata alongside the last
// recorded deploy state (GET /api/server/version).
func (h *handlers) serverVersion(w http.ResponseWriter, r *http.Request) {
	binPath := h.deployBinPath()
	probed := harness.ProbeAll(r.Context())
	harnesses := make([]HarnessVersion, len(harness.Registry))
	for i, hr := range harness.Registry {
		info := probed[hr.ID]
		harnesses[i] = HarnessVersion{
			ID:      hr.ID,
			Binary:  info.Binary,
			Version: info.Version,
			Error:   info.Error,
		}
	}
	resp := ServerVersion{
		Version: h.build.Version,
		Commit:  h.build.Commit,
		Short:   deploy.ShortSHA(h.build.Commit),
		BinPath: binPath,
		HasPrev: deploy.HasPrev(binPath),
		// The API version is the server's, whatever deploy state says.
		APIVersion:   APIVersion,
		AgentsBinDir: harness.AgentsBinDir(),
		Harnesses:    harnesses,
	}
	if st, err := deploy.ReadState(binPath); err == nil && st != nil {
		if resp.Commit == "" {
			resp.Commit = st.Commit
			resp.Short = st.Short
			if resp.Short == "" {
				resp.Short = deploy.ShortSHA(st.Commit)
			}
		}
		resp.PreviousCommit = st.PreviousCommit
		resp.PreviousShort = st.PreviousShort
		resp.DeployedAt = st.DeployedAt
		resp.DeployedBy = st.DeployedBy
		resp.Action = st.Action
	}
	writeJSON(w, http.StatusOK, resp)
}

// serverDeploy builds the server from master (or a requested ref), smoke-tests
// it on a spare loopback port, swaps it atomically into place, responds with
// the old and new commits, and triggers a restart: POST /api/server/deploy.
//
// Authorization matches landTicket (authorizeLand): only the director or user
// may deploy; worker sessions receive 403.
func (h *handlers) serverDeploy(w http.ResponseWriter, r *http.Request) {
	actor, err := authorizeLand(r)
	if err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}

	var req serverDeployReq
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			h.httpError(w, err, http.StatusBadRequest)
			return
		}
	}
	if r.URL.Query().Get("dry_run") == "true" {
		req.DryRun = true
	}

	if !h.deployMu.TryLock() {
		h.httpError(w, errors.New("a server deploy or rollback is already in progress"), http.StatusConflict)
		return
	}
	defer h.deployMu.Unlock()

	binPath := h.deployBinPath()
	if binPath == "" {
		h.httpError(w, errors.New("cannot determine server binary path (set KANBAN_SERVER_BIN or data-dir)"), http.StatusInternalServerError)
		return
	}
	sourceDir, err := h.resolveDeploySourceDir(r.Context())
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}

	opts := deploy.Options{
		SourceDir: sourceDir,
		Ref:       strings.TrimSpace(req.Ref),
		BinPath:   binPath,
		Actor:     actor,
		OldCommit: h.build.Commit,
		DryRun:    req.DryRun,
	}
	if h.config != nil {
		opts.DataDir = h.config.DataDir
	}
	if h.deployCfg != nil {
		opts.BuildFunc = h.deployCfg.BuildFunc
		opts.SmokeFunc = h.deployCfg.SmokeFunc
	}

	res, err := deploy.Deploy(r.Context(), opts)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}

	if !req.DryRun && h.deployCfg != nil && h.deployCfg.RequestRestart != nil {
		res.Restarting = true
	}
	writeJSON(w, http.StatusOK, res)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	if res.Restarting {
		h.scheduleRestart()
	}
}

// serverRollback swaps <bin>.prev back into place and triggers a restart:
// POST /api/server/rollback.
//
// Authorization matches landTicket (authorizeLand): only the director or user
// may roll back; worker sessions receive 403.
func (h *handlers) serverRollback(w http.ResponseWriter, r *http.Request) {
	actor, err := authorizeLand(r)
	if err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}

	if !h.deployMu.TryLock() {
		h.httpError(w, errors.New("a server deploy or rollback is already in progress"), http.StatusConflict)
		return
	}
	defer h.deployMu.Unlock()

	binPath := h.deployBinPath()
	if binPath == "" {
		h.httpError(w, errors.New("cannot determine server binary path (set KANBAN_SERVER_BIN or data-dir)"), http.StatusInternalServerError)
		return
	}
	if !deploy.HasPrev(binPath) {
		h.httpError(w, errors.New("no previous binary available for rollback"), http.StatusConflict)
		return
	}

	res, err := deploy.Rollback(binPath, actor, h.build.Commit)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	if h.deployCfg != nil && h.deployCfg.RequestRestart != nil {
		res.Restarting = true
	}
	writeJSON(w, http.StatusOK, res)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	if res.Restarting {
		h.scheduleRestart()
	}
}

func (h *handlers) deployBinPath() string {
	if h.deployCfg != nil && strings.TrimSpace(h.deployCfg.BinPath) != "" {
		return filepath.Clean(h.deployCfg.BinPath)
	}
	dataDir := ""
	if h.config != nil {
		dataDir = h.config.DataDir
	}
	return deploy.ResolveBinPath(dataDir)
}

func (h *handlers) resolveDeploySourceDir(ctx context.Context) (string, error) {
	if h.deployCfg != nil && strings.TrimSpace(h.deployCfg.SourceDir) != "" {
		return filepath.Clean(h.deployCfg.SourceDir), nil
	}
	if envDir := strings.TrimSpace(os.Getenv("KANBAN_SOURCE_DIR")); envDir != "" {
		return filepath.Clean(envDir), nil
	}
	if h.store != nil {
		boards, err := h.store.ListBoards(ctx)
		if err == nil {
			for _, b := range boards {
				paths := session.ResolvePaths(&b, nil)
				if !paths.HasRepo {
					continue
				}
				candidate := paths.RepoPath
				if b.ProjectDir != "" {
					candidate = filepath.Join(paths.RepoPath, filepath.FromSlash(b.ProjectDir))
				}
				if isKanbanModuleDir(candidate) {
					return candidate, nil
				}
				if candidate != paths.RepoPath && isKanbanModuleDir(paths.RepoPath) {
					return paths.RepoPath, nil
				}
			}
		}
	}
	return "", errors.New("cannot locate kanban source repository (register an agentic-kanban board or set KANBAN_SOURCE_DIR)")
}

func isKanbanModuleDir(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return false
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		if strings.TrimSpace(line) == kanbanModuleDecl {
			return true
		}
	}
	return false
}

func (h *handlers) scheduleRestart() {
	if h.deployCfg == nil || h.deployCfg.RequestRestart == nil {
		return
	}
	delay := h.deployCfg.RestartDelay
	if delay <= 0 {
		delay = 150 * time.Millisecond
	}
	fn := h.deployCfg.RequestRestart
	go func() {
		time.Sleep(delay)
		fn()
	}()
}
