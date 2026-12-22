package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// Ticket mirrors the subset of fields callers need from ticket responses.
type Ticket struct {
	ID         int64  `json:"id"`
	BoardID    int64  `json:"board_id"`
	ColumnID   int64  `json:"column_id"`
	Title      string `json:"title"`
	Slug       string `json:"slug"`
	Body       string `json:"body"`
	Position   int    `json:"position"`
	CreatedAt  int64  `json:"created_at"`
	ArchivedAt *int64 `json:"archived_at,omitempty"`
}

// CreateTicketArgs is the input shape for CreateTicket. Only Board and Title
// are required; the server defaults Column to the leftmost column.
type CreateTicketArgs struct {
	Board  string `json:"-"`
	Title  string `json:"title"`
	Body   string `json:"body,omitempty"`
	Column string `json:"column,omitempty"`
}

// UpdateTicketArgs is the request body for PATCH /api/tickets/{id}.
type UpdateTicketArgs struct {
	Title *string `json:"title,omitempty"`
	Body  *string `json:"body,omitempty"`
}

// MoveTicketArgs is the request body for PATCH /api/tickets/{id}/move.
type MoveTicketArgs struct {
	ColumnID int64 `json:"column_id"`
	Position int   `json:"position"`
}

// CreateTicket calls POST /api/boards/{board}/tickets and returns the raw
// JSON the server responded with. Callers that want a typed value can
// re-decode; the CLI re-prints it as is.
func (c *Client) CreateTicket(ctx context.Context, a CreateTicketArgs) (json.RawMessage, error) {
	if a.Board == "" {
		return nil, errors.New("board required")
	}
	if a.Title == "" {
		return nil, errors.New("title required")
	}
	body := map[string]any{"title": a.Title}
	if a.Body != "" {
		body["body"] = a.Body
	}
	if a.Column != "" {
		body["column"] = a.Column
	}
	return c.do(ctx, http.MethodPost, "/api/boards/"+url.PathEscape(a.Board)+"/tickets", body, http.StatusCreated)
}

// GetTicket calls GET /api/tickets/{id}. It's the only ticket lookup that
// needs no board context, so callers holding a bare ticket id can find the
// board it belongs to.
func (c *Client) GetTicket(ctx context.Context, id int64) (json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, "/api/tickets/"+strconv.FormatInt(id, 10), nil, http.StatusOK)
}

// UpdateTicket calls PATCH /api/tickets/{id}.
func (c *Client) UpdateTicket(ctx context.Context, id int64, a UpdateTicketArgs) (json.RawMessage, error) {
	return c.do(ctx, http.MethodPatch, "/api/tickets/"+strconv.FormatInt(id, 10), a, http.StatusOK)
}

// MoveTicket calls PATCH /api/tickets/{id}/move.
func (c *Client) MoveTicket(ctx context.Context, id int64, a MoveTicketArgs) error {
	_, err := c.do(ctx, http.MethodPatch, "/api/tickets/"+strconv.FormatInt(id, 10)+"/move", a, http.StatusNoContent)
	return err
}

// ArchiveTicket calls POST /api/tickets/{id}/archive.
func (c *Client) ArchiveTicket(ctx context.Context, id int64) error {
	_, err := c.do(ctx, http.MethodPost, "/api/tickets/"+strconv.FormatInt(id, 10)+"/archive", nil, http.StatusNoContent)
	return err
}

// UnarchiveTicket calls POST /api/tickets/{id}/unarchive.
func (c *Client) UnarchiveTicket(ctx context.Context, id int64) error {
	_, err := c.do(ctx, http.MethodPost, "/api/tickets/"+strconv.FormatInt(id, 10)+"/unarchive", nil, http.StatusNoContent)
	return err
}

// DeleteTicket calls DELETE /api/tickets/{id}. The server requires the
// ticket to be archived first; callers should propagate the resulting error.
func (c *Client) DeleteTicket(ctx context.Context, id int64) error {
	_, err := c.do(ctx, http.MethodDelete, "/api/tickets/"+strconv.FormatInt(id, 10), nil, http.StatusNoContent)
	return err
}

// DoneTicket calls POST /api/tickets/{id}/done.
func (c *Client) DoneTicket(ctx context.Context, id int64) error {
	_, err := c.do(ctx, http.MethodPost, "/api/tickets/"+strconv.FormatInt(id, 10)+"/done", nil, http.StatusNoContent)
	return err
}

// SyncTicket calls POST /api/tickets/{id}/sync. Strategy is "rebase" or "merge".
func (c *Client) SyncTicket(ctx context.Context, id int64, strategy string) error {
	_, err := c.do(ctx, http.MethodPost, "/api/tickets/"+strconv.FormatInt(id, 10)+"/sync",
		map[string]string{"strategy": strategy}, http.StatusNoContent)
	return err
}

// MergeTicket calls POST /api/tickets/{id}/merge. Strategy is one of
// "merge-commit", "squash", or "rebase"; empty lets the server resolve the
// board's configured default.
func (c *Client) MergeTicket(ctx context.Context, id int64, strategy string) error {
	_, err := c.do(ctx, http.MethodPost, "/api/tickets/"+strconv.FormatInt(id, 10)+"/merge",
		map[string]string{"strategy": strategy}, http.StatusNoContent)
	return err
}

// ArchiveColumnTickets calls POST /api/columns/{id}/archive-all.
func (c *Client) ArchiveColumnTickets(ctx context.Context, columnID int64) error {
	_, err := c.do(ctx, http.MethodPost, "/api/columns/"+strconv.FormatInt(columnID, 10)+"/archive-all", nil, http.StatusNoContent)
	return err
}

// LandArgs is the request body for POST /api/boards/{id}/tickets/{slug}/land.
type LandArgs struct {
	DryRun     bool   `json:"dry_run,omitempty"`
	MoveToDone bool   `json:"move_to_done,omitempty"`
	Branch     string `json:"branch,omitempty"`
}

// LandedCommit is one commit replayed onto the base branch during LandTicket.
type LandedCommit struct {
	SHA     string `json:"sha"`
	Short   string `json:"short"`
	Subject string `json:"subject"`
}

// LandResult is the response from POST /api/boards/{id}/tickets/{slug}/land.
type LandResult struct {
	Branch          string         `json:"branch"`
	BaseBranch      string         `json:"base_branch"`
	PreviousSHA     string         `json:"previous_sha"`
	SourceSHA       string         `json:"source_sha"`
	MasterSHA       string         `json:"master_sha"`
	Commits         []LandedCommit `json:"commits"`
	DryRun          bool           `json:"dry_run,omitempty"`
	MovedToDone     bool           `json:"moved_to_done,omitempty"`
	RemovedWorktree string         `json:"removed_worktree,omitempty"`
	Warnings        []string       `json:"warnings,omitempty"`
}

// CheckTicketArgs is the request body for POST /api/boards/{id}/tickets/{slug}/check.
type CheckTicketArgs struct {
	With       []string `json:"with,omitempty"`
	Branch     string   `json:"branch,omitempty"`
	TimeoutSec int      `json:"timeout_sec,omitempty"`
}

// CheckTicketResult is the response from POST /api/boards/{id}/tickets/{slug}/check.
type CheckTicketResult struct {
	Job          Job            `json:"job"`
	Branch       string         `json:"branch"`
	BaseBranch   string         `json:"base_branch"`
	BaseSHA      string         `json:"base_sha"`
	SourceSHA    string         `json:"source_sha"`
	CommitSHA    string         `json:"commit_sha"`
	With         []string       `json:"with,omitempty"`
	WithBranches []string       `json:"with_branches,omitempty"`
	Commits      []LandedCommit `json:"commits"`
	Commands     []string       `json:"commands"`
}

// CheckTicket calls POST /api/boards/{id}/tickets/{slug}/check to rebase the
// ticket's branch (and any With branches) onto base in a temporary worktree
// and enqueue the board's director.check command(s) as a job.
func (c *Client) CheckTicket(ctx context.Context, boardID int64, slug string, args CheckTicketArgs) (*CheckTicketResult, error) {
	path := fmt.Sprintf("/api/boards/%d/tickets/%s/check", boardID, url.PathEscape(slug))
	raw, err := c.do(ctx, http.MethodPost, path, args, http.StatusCreated)
	if err != nil {
		return nil, err
	}
	var res CheckTicketResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// LandTicket calls POST /api/boards/{id}/tickets/{slug}/land to linearly
// rebase a ticket branch onto the base branch and fast-forward it.
func (c *Client) LandTicket(ctx context.Context, boardID int64, slug string, args LandArgs) (*LandResult, error) {
	path := fmt.Sprintf("/api/boards/%d/tickets/%s/land", boardID, url.PathEscape(slug))
	raw, err := c.do(ctx, http.MethodPost, path, args, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var res LandResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return &res, nil
}
