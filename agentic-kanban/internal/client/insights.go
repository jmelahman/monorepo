package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// errPreparing means the server is still building the requested report.
var errPreparing = errors.New("report is being prepared")

// insightsRetry is how often a report being prepared is asked for again.
const insightsRetry = 2 * time.Second

// Insights calls GET /api/insights?hours=N, optionally scoped to a board, and
// returns the raw JSON report. It waits for a report the server is still
// preparing until ctx ends.
func (c *Client) Insights(ctx context.Context, hours int, boardID int64) (json.RawMessage, error) {
	if hours <= 0 {
		hours = 24
	}
	path := fmt.Sprintf("/api/insights?hours=%d", hours)
	if boardID != 0 {
		path += fmt.Sprintf("&board_id=%d", boardID)
	}
	for {
		raw, err := c.do(ctx, http.MethodGet, path, nil, http.StatusOK)
		if !errors.Is(err, errPreparing) {
			return raw, err
		}
		select {
		case <-time.After(insightsRetry):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
