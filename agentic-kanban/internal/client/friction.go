package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// FrictionReport is the body of POST /api/friction. Inside a worker session
// the server fills board, ticket, harness and model from the session.
type FrictionReport struct {
	Category  string `json:"category"`
	Minutes   int    `json:"minutes,omitempty"`
	Text      string `json:"text"`
	SessionID int64  `json:"session_id,omitempty"`
	BoardID   int64  `json:"board_id,omitempty"`
	Ticket    string `json:"ticket,omitempty"`
}

// ReportFriction records a friction report and returns the stored row.
func (c *Client) ReportFriction(ctx context.Context, r FrictionReport) (json.RawMessage, error) {
	return c.do(ctx, http.MethodPost, "/api/friction", r, http.StatusCreated)
}

// ListFriction returns friction reports made since since, newest first.
// boardID 0 means every board.
func (c *Client) ListFriction(ctx context.Context, boardID int64, since time.Time) (json.RawMessage, error) {
	q := url.Values{"since": {since.UTC().Format(time.RFC3339)}}
	if boardID != 0 {
		q.Set("board_id", strconv.FormatInt(boardID, 10))
	}
	return c.do(ctx, http.MethodGet, "/api/friction?"+q.Encode(), nil, http.StatusOK)
}

// LinkFriction links friction reports to the ticket meant to fix them, or
// clears the link when unlink is true.
func (c *Client) LinkFriction(ctx context.Context, ids []int64, boardID int64, ticket string, unlink bool) (json.RawMessage, error) {
	body := map[string]any{"ids": ids}
	if boardID != 0 {
		body["board_id"] = boardID
	}
	if unlink {
		body["unlink"] = true
	} else {
		body["ticket"] = ticket
	}
	return c.do(ctx, http.MethodPost, "/api/friction/link", body, http.StatusOK)
}

// AnalyzeFriction runs the trace analyzer over one session, or with
// sessionID 0 over every session stopped since since, and returns
// {"sessions": [...], "errors": [...]}.
func (c *Client) AnalyzeFriction(ctx context.Context, sessionID int64, since time.Time) (json.RawMessage, error) {
	body := map[string]any{}
	if sessionID != 0 {
		body["session_id"] = sessionID
	} else {
		body["since"] = since.UTC().Format(time.RFC3339)
	}
	return c.do(ctx, http.MethodPost, "/api/friction/analyze", body, http.StatusOK)
}

// MetaReviewFriction runs or dry-runs the opt-in decision-model review of one
// session's condensed trace.
func (c *Client) MetaReviewFriction(ctx context.Context, sessionID int64, dryRun bool) (json.RawMessage, error) {
	body := map[string]any{"session_id": sessionID}
	if dryRun {
		body["dry_run"] = true
	}
	return c.do(ctx, http.MethodPost, "/api/friction/meta-review", body, http.StatusOK)
}

// ListSessionFriction returns stored session analyses, highest score first.
// boardID 0 means every board; a zero since means any time.
func (c *Client) ListSessionFriction(ctx context.Context, boardID int64, flagged bool, since time.Time) (json.RawMessage, error) {
	q := url.Values{}
	if boardID != 0 {
		q.Set("board_id", strconv.FormatInt(boardID, 10))
	}
	if flagged {
		q.Set("flagged", "true")
	}
	if !since.IsZero() {
		q.Set("since", since.UTC().Format(time.RFC3339))
	}
	return c.do(ctx, http.MethodGet, "/api/friction/sessions?"+q.Encode(), nil, http.StatusOK)
}
