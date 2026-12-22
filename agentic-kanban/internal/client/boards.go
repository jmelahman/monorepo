package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// Board mirrors the subset of fields callers need from /api/boards.
type Board struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Slug     string `json:"slug"`
	RepoPath string `json:"repo_path"`
	// ProjectDir is the repo-relative subdirectory the board is scoped to, ""
	// for a whole-repo board. Board auto-detection uses it to pick between
	// several boards sharing one monorepo repo_path.
	ProjectDir string `json:"project_dir"`
	// Kind is "" for an ordinary board, otherwise what the server maintains
	// the board for ("errors", "buildcop"). Board auto-detection only picks
	// ordinary boards.
	Kind string `json:"kind,omitempty"`
}

// CreateBoardArgs is the request body for POST /api/boards. Name plus one of
// repo_path or mount_path are required by the server; everything else is
// optional and falls back to server defaults.
type CreateBoardArgs struct {
	Name           string `json:"name"`
	RepoPath       string `json:"repo_path,omitempty"`
	MountPath      string `json:"mount_path,omitempty"`
	ProjectDir     string `json:"project_dir,omitempty"`
	WorktreeRoot   string `json:"worktree_root,omitempty"`
	BaseBranch     string `json:"base_branch,omitempty"`
	BranchPrefix   string `json:"branch_prefix,omitempty"`
	GitAuthorName  string `json:"git_author_name,omitempty"`
	GitAuthorEmail string `json:"git_author_email,omitempty"`
}

// UpdateBoardArgs is the request body for PATCH /api/boards/{id}. Pointer
// fields signal "include in patch"; nil leaves the value untouched.
type UpdateBoardArgs struct {
	Name           *string `json:"name,omitempty"`
	RepoPath       *string `json:"repo_path,omitempty"`
	MountPath      *string `json:"mount_path,omitempty"`
	ProjectDir     *string `json:"project_dir,omitempty"`
	WorktreeRoot   *string `json:"worktree_root,omitempty"`
	BaseBranch     *string `json:"base_branch,omitempty"`
	BranchPrefix   *string `json:"branch_prefix,omitempty"`
	GitAuthorName  *string `json:"git_author_name,omitempty"`
	GitAuthorEmail *string `json:"git_author_email,omitempty"`
	// MaxSessions caps concurrent workers (director.max_sessions).
	MaxSessions *int `json:"max_sessions,omitempty"`
	// HarnessLimits merges per-harness caps (director.harness_limits).
	HarnessLimits *map[string]int `json:"harness_limits,omitempty"`
	// ResourceMinMemoryGB merges into resource_min_memory_gb; 0 removes a
	// resource.
	ResourceMinMemoryGB map[string]float64 `json:"resource_min_memory_gb,omitempty"`
}

// ListBoards calls GET /api/boards.
func (c *Client) ListBoards(ctx context.Context) ([]Board, error) {
	raw, err := c.do(ctx, http.MethodGet, "/api/boards", nil, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var rawBoards []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawBoards); err != nil {
		return nil, err
	}
	out := make([]Board, 0, len(rawBoards))
	for _, b := range rawBoards {
		var s Board
		_ = json.Unmarshal(b["id"], &s.ID)
		_ = json.Unmarshal(b["name"], &s.Name)
		_ = json.Unmarshal(b["slug"], &s.Slug)
		_ = json.Unmarshal(b["repo_path"], &s.RepoPath)
		_ = json.Unmarshal(b["project_dir"], &s.ProjectDir)
		_ = json.Unmarshal(b["kind"], &s.Kind)
		out = append(out, s)
	}
	return out, nil
}

// ListBoardsJSON calls GET /api/boards and returns the raw board list JSON.
func (c *Client) ListBoardsJSON(ctx context.Context) (json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, "/api/boards", nil, http.StatusOK)
}

// CreateBoard calls POST /api/boards and returns the raw board JSON.
func (c *Client) CreateBoard(ctx context.Context, a CreateBoardArgs) (json.RawMessage, error) {
	if strings.TrimSpace(a.Name) == "" {
		return nil, errors.New("name required")
	}
	if a.RepoPath == "" && a.MountPath == "" {
		return nil, errors.New("repo-path or mount-path required")
	}
	return c.do(ctx, http.MethodPost, "/api/boards", a, http.StatusCreated)
}

// GetBoard calls GET /api/boards/{id}.
func (c *Client) GetBoard(ctx context.Context, id int64) (json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, "/api/boards/"+strconv.FormatInt(id, 10), nil, http.StatusOK)
}

// UpdateBoard calls PATCH /api/boards/{id}.
func (c *Client) UpdateBoard(ctx context.Context, id int64, a UpdateBoardArgs) (json.RawMessage, error) {
	return c.do(ctx, http.MethodPatch, "/api/boards/"+strconv.FormatInt(id, 10), a, http.StatusOK)
}

// DeleteBoard calls DELETE /api/boards/{id}.
func (c *Client) DeleteBoard(ctx context.Context, id int64) error {
	_, err := c.do(ctx, http.MethodDelete, "/api/boards/"+strconv.FormatInt(id, 10), nil, http.StatusNoContent)
	return err
}

// PatchBoardEnvArgs is the request body for PATCH /api/boards/{id}/env.
// Values are write-only: responses only ever carry key names.
type PatchBoardEnvArgs struct {
	Set   map[string]string `json:"set,omitempty"`
	Unset []string          `json:"unset,omitempty"`
}

// ListBoardEnv calls GET /api/boards/{id}/env. The response contains env var
// key names only, never values.
func (c *Client) ListBoardEnv(ctx context.Context, id int64) (json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, "/api/boards/"+strconv.FormatInt(id, 10)+"/env", nil, http.StatusOK)
}

// PatchBoardEnv calls PATCH /api/boards/{id}/env to set and/or unset board
// env vars. Returns the updated key list.
func (c *Client) PatchBoardEnv(ctx context.Context, id int64, a PatchBoardEnvArgs) (json.RawMessage, error) {
	if len(a.Set) == 0 && len(a.Unset) == 0 {
		return nil, errors.New("nothing to set or unset")
	}
	return c.do(ctx, http.MethodPatch, "/api/boards/"+strconv.FormatInt(id, 10)+"/env", a, http.StatusOK)
}

// BoardState calls GET /api/boards/{id}/state.
func (c *Client) BoardState(ctx context.Context, id int64) (json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, "/api/boards/"+strconv.FormatInt(id, 10)+"/state", nil, http.StatusOK)
}

// ListArchived calls GET /api/boards/{id}/archived.
func (c *Client) ListArchived(ctx context.Context, id int64) (json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, "/api/boards/"+strconv.FormatInt(id, 10)+"/archived", nil, http.StatusOK)
}

// DeleteArchived calls DELETE /api/boards/{id}/archived.
func (c *Client) DeleteArchived(ctx context.Context, id int64) error {
	_, err := c.do(ctx, http.MethodDelete, "/api/boards/"+strconv.FormatInt(id, 10)+"/archived", nil, http.StatusNoContent)
	return err
}

// ResolveBoardID resolves a board identifier (numeric id or slug) to a
// numeric id by listing boards. The REST endpoints under /api/boards/{id}
// (state, archived, etc.) require numeric ids; this helper lets callers
// accept slugs without each doing their own lookup.
func (c *Client) ResolveBoardID(ctx context.Context, ident string) (int64, error) {
	if ident == "" {
		return 0, errors.New("board identifier required")
	}
	if id, err := strconv.ParseInt(ident, 10, 64); err == nil {
		return id, nil
	}
	boards, err := c.ListBoards(ctx)
	if err != nil {
		return 0, err
	}
	for _, b := range boards {
		if b.Slug == ident || b.Name == ident {
			return b.ID, nil
		}
	}
	return 0, fmt.Errorf("board %q not found", ident)
}
