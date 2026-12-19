package client

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
)

// Session mirrors the subset of fields callers need from session responses.
type Session struct {
	ID                int64   `json:"id"`
	TicketID          int64   `json:"ticket_id"`
	WorktreePath      string  `json:"worktree_path"`
	BranchName        string  `json:"branch_name"`
	ContainerID       *string `json:"container_id,omitempty"`
	ContainerName     *string `json:"container_name,omitempty"`
	Status            string  `json:"status"`
	StartedAt         *int64  `json:"started_at,omitempty"`
	StoppedAt         *int64  `json:"stopped_at,omitempty"`
	PRState           string  `json:"pr_state,omitempty"`
	PRNumber          *int64  `json:"pr_number,omitempty"`
	PRURL             string  `json:"pr_url,omitempty"`
	PRTitle           string  `json:"pr_title,omitempty"`
	ClaudeSessionID   string  `json:"claude_session_id,omitempty"`
	Harness           string  `json:"harness,omitempty"`
	Model             string  `json:"model,omitempty"`
	WorktreeCleanedAt *int64  `json:"worktree_cleaned_at,omitempty"`
}

// Harness mirrors one entry of GET /api/harnesses. Default is set on the
// harness a board's sessions fall back to when the listing is scoped to a
// board.
type Harness struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Default bool   `json:"default,omitempty"`
	Binary  string `json:"binary,omitempty"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Port mirrors one entry of GET /api/sessions/{id}/ports.
type Port struct {
	ID            int64  `json:"id"`
	SessionID     int64  `json:"session_id"`
	Label         string `json:"label"`
	ContainerPort int    `json:"container_port"`
	HostPort      int    `json:"host_port"`
	ProxyActive   bool   `json:"proxy_active"`
}

// EnsureSession calls POST /api/tickets/{id}/session and returns the raw
// session JSON.
func (c *Client) EnsureSession(ctx context.Context, ticketID int64) (json.RawMessage, error) {
	return c.EnsureSessionHarness(ctx, ticketID, "")
}

// EnsureSessionHarness is EnsureSession that also sets the session's harness
// when harnessID is not empty.
func (c *Client) EnsureSessionHarness(ctx context.Context, ticketID int64, harnessID string) (json.RawMessage, error) {
	var body any
	if harnessID != "" {
		body = map[string]string{"harness": harnessID}
	}
	return c.do(ctx, http.MethodPost, "/api/tickets/"+strconv.FormatInt(ticketID, 10)+"/session", body, http.StatusCreated)
}

// EnsureBoardSession calls POST /api/boards/{id}/session: it ensures a
// session for a ticket named by slug or id on that board, setting its
// harness when harnessID is not empty.
func (c *Client) EnsureBoardSession(ctx context.Context, boardID int64, ticket, harnessID string) (json.RawMessage, error) {
	body := map[string]string{"ticket": ticket}
	if harnessID != "" {
		body["harness"] = harnessID
	}
	return c.do(ctx, http.MethodPost, "/api/boards/"+strconv.FormatInt(boardID, 10)+"/session", body, http.StatusCreated)
}

// StartSession calls POST /api/sessions/{id}/start.
func (c *Client) StartSession(ctx context.Context, id int64) (json.RawMessage, error) {
	return c.do(ctx, http.MethodPost, "/api/sessions/"+strconv.FormatInt(id, 10)+"/start", nil, http.StatusOK)
}

// StopSession calls POST /api/sessions/{id}/stop.
func (c *Client) StopSession(ctx context.Context, id int64) error {
	_, err := c.do(ctx, http.MethodPost, "/api/sessions/"+strconv.FormatInt(id, 10)+"/stop", nil, http.StatusNoContent)
	return err
}

// RestartSession calls POST /api/sessions/{id}/restart.
func (c *Client) RestartSession(ctx context.Context, id int64) (json.RawMessage, error) {
	return c.do(ctx, http.MethodPost, "/api/sessions/"+strconv.FormatInt(id, 10)+"/restart", nil, http.StatusOK)
}

// SessionDiff calls GET /api/sessions/{id}/diff.
func (c *Client) SessionDiff(ctx context.Context, sessionID int64) (json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, "/api/sessions/"+strconv.FormatInt(sessionID, 10)+"/diff", nil, http.StatusOK)
}

// ListPorts calls GET /api/sessions/{id}/ports.
func (c *Client) ListPorts(ctx context.Context, sessionID int64) ([]Port, error) {
	raw, err := c.do(ctx, http.MethodGet, "/api/sessions/"+strconv.FormatInt(sessionID, 10)+"/ports", nil, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var ports []Port
	if err := json.Unmarshal(raw, &ports); err != nil {
		return nil, err
	}
	return ports, nil
}

// CreatePort calls POST /api/sessions/{id}/ports, allocating a host port for
// containerPort (or reusing the existing allocation) and opening its proxy.
// It returns the session's ports afterwards.
func (c *Client) CreatePort(ctx context.Context, sessionID int64, label string, containerPort int) ([]Port, error) {
	raw, err := c.do(ctx, http.MethodPost, "/api/sessions/"+strconv.FormatInt(sessionID, 10)+"/ports",
		map[string]any{"label": label, "container_port": containerPort}, http.StatusCreated)
	if err != nil {
		return nil, err
	}
	var ports []Port
	if err := json.Unmarshal(raw, &ports); err != nil {
		return nil, err
	}
	return ports, nil
}

// ListHarnesses calls GET /api/harnesses. A non-zero boardID flags the
// harness that board's sessions default to.
func (c *Client) ListHarnesses(ctx context.Context, boardID int64) ([]Harness, error) {
	path := "/api/harnesses"
	if boardID != 0 {
		path += "?board=" + strconv.FormatInt(boardID, 10)
	}
	raw, err := c.do(ctx, http.MethodGet, path, nil, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var hs []Harness
	if err := json.Unmarshal(raw, &hs); err != nil {
		return nil, err
	}
	return hs, nil
}

// SetSessionHarness calls PUT /api/sessions/{id}/harness. An empty id
// returns the session to the default harness. The server restarts a running
// agent when this changes which harness it launches.
func (c *Client) SetSessionHarness(ctx context.Context, sessionID int64, harnessID string) (json.RawMessage, error) {
	return c.do(ctx, http.MethodPut, "/api/sessions/"+strconv.FormatInt(sessionID, 10)+"/harness", map[string]string{"harness": harnessID}, http.StatusOK)
}
