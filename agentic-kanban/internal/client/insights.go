package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// Insights calls GET /api/insights?hours=N, optionally scoped to a board, and
// returns the raw JSON report.
func (c *Client) Insights(ctx context.Context, hours int, boardID int64) (json.RawMessage, error) {
	if hours <= 0 {
		hours = 24
	}
	path := fmt.Sprintf("/api/insights?hours=%d", hours)
	if boardID != 0 {
		path += fmt.Sprintf("&board_id=%d", boardID)
	}
	return c.do(ctx, http.MethodGet, path, nil, http.StatusOK)
}
