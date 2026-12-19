package client

import (
	"context"
	"encoding/json"
	"net/http"
)

// PruneWorktreesArgs is the request body for POST /api/worktrees/prune.
type PruneWorktreesArgs struct {
	Board  int64 `json:"board,omitempty"`
	DryRun bool  `json:"dry_run,omitempty"`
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
}

// WorktreePruneResult is the response from POST /api/worktrees/prune.
type WorktreePruneResult struct {
	DryRun      bool                 `json:"dry_run,omitempty"`
	Entries     []WorktreePruneEntry `json:"entries"`
	PrunedRepos []string             `json:"pruned_repos,omitempty"`
	Warnings    []string             `json:"warnings,omitempty"`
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
