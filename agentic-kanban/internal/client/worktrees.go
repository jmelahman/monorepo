package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
)

// PruneWorktreesArgs is the request body for POST /api/worktrees/prune.
type PruneWorktreesArgs struct {
	Board    int64 `json:"board,omitempty"`
	DryRun   bool  `json:"dry_run,omitempty"`
	IdleDays int   `json:"idle_days,omitempty"`
}

// WorktreePruneEntry is one path considered by PruneWorktrees.
type WorktreePruneEntry struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	Action    string `json:"action"`
	Reason    string `json:"reason"`
	Kind      string `json:"kind,omitempty"`
	BoardID   int64  `json:"board_id,omitempty"`
	SessionID int64  `json:"session_id,omitempty"`
	Branch    string `json:"branch,omitempty"`
	Removed   bool   `json:"removed,omitempty"`
	// KeepBranch marks a removal of the folder that leaves its branch.
	KeepBranch bool `json:"keep_branch,omitempty"`
}

// WorktreePruneResult is the response from POST /api/worktrees/prune.
type WorktreePruneResult struct {
	DryRun      bool                 `json:"dry_run,omitempty"`
	Entries     []WorktreePruneEntry `json:"entries"`
	PrunedRepos []string             `json:"pruned_repos,omitempty"`
	Warnings    []string             `json:"warnings,omitempty"`
	// FreedBytes totals the sizes of the removed, or to be removed, entries.
	FreedBytes int64 `json:"freed_bytes"`
}

// PruneWorktrees calls POST /api/worktrees/prune to remove merged worktrees
// and branches for Done tickets plus orphan worktree directories.
func (c *Client) PruneWorktrees(ctx context.Context, args PruneWorktreesArgs) (*WorktreePruneResult, error) {
	raw, err := c.do(ctx, http.MethodPost, "/api/worktrees/prune", args, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var res WorktreePruneResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// ReportWorktrees calls GET /api/worktrees/report, which runs the same
// selection and safety checks as prune without removing anything.
func (c *Client) ReportWorktrees(ctx context.Context, args PruneWorktreesArgs) (*WorktreePruneResult, error) {
	q := url.Values{}
	if args.Board > 0 {
		q.Set("board", strconv.FormatInt(args.Board, 10))
	}
	if args.IdleDays > 0 {
		q.Set("idle_days", strconv.Itoa(args.IdleDays))
	}
	path := "/api/worktrees/report"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	raw, err := c.do(ctx, http.MethodGet, path, nil, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var res WorktreePruneResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return &res, nil
}
