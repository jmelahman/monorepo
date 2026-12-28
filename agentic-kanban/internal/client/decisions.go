package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// DecisionListOptions filters GET /api/decisions.
type DecisionListOptions struct {
	Site       string
	Model      string
	Unreviewed bool
	Since      string
	Limit      int
}

// DecisionReviewRequest is POST /api/decisions/{id}/review.
type DecisionReviewRequest struct {
	Question string `json:"question,omitempty"`
	Verdict  string `json:"verdict"`
	Expected string `json:"expected,omitempty"`
	Note     string `json:"note,omitempty"`
}

// ListDecisions calls GET /api/decisions.
func (c *Client) ListDecisions(ctx context.Context, opts DecisionListOptions) (json.RawMessage, error) {
	q := url.Values{}
	if opts.Site != "" {
		q.Set("site", opts.Site)
	}
	if opts.Model != "" {
		q.Set("model", opts.Model)
	}
	if opts.Unreviewed {
		q.Set("unreviewed", "1")
	}
	if opts.Since != "" {
		q.Set("since", opts.Since)
	}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	path := "/api/decisions"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return c.do(ctx, http.MethodGet, path, nil, http.StatusOK)
}

// GetDecision calls GET /api/decisions/{id}.
func (c *Client) GetDecision(ctx context.Context, id int64) (json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/api/decisions/%d", id), nil, http.StatusOK)
}

// ReviewDecision calls POST /api/decisions/{id}/review.
func (c *Client) ReviewDecision(ctx context.Context, id int64, req DecisionReviewRequest) (json.RawMessage, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/api/decisions/%d/review", id), req, http.StatusOK)
}
