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
