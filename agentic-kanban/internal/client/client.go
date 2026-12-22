// Package client is a thin HTTP client for the kanban REST API, used by the
// kanban CLI subcommands (cmd/server).
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

// Client wraps an *http.Client and a base URL.
type Client struct {
	baseURL string
	hc      *http.Client
	retry   retryPolicy
}

// New returns a Client. If hc is nil, http.DefaultClient is used.
func New(baseURL string, hc *http.Client) *Client {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), hc: hc}
}

// withoutTimeout returns a shallow copy of c whose HTTP client has no overall
// request timeout, so long-polls end only on ctx or the server's own poll
// timeout instead of failing (and being retried as an outage) on hc.Timeout.
func (c *Client) withoutTimeout() *Client {
	if c.hc.Timeout == 0 {
		return c
	}
	hc := *c.hc
	hc.Timeout = 0
	return &Client{baseURL: c.baseURL, hc: &hc, retry: c.retry}
}

// do is the shared request helper. body is JSON-encoded if non-nil; the
// response body is returned only when expectStatus matches and the server
// returned a body (HEAD/204 paths return nil, nil).
func (c *Client) do(ctx context.Context, method, path string, body any, expectStatus int) (json.RawMessage, error) {
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if actor := os.Getenv("KANBAN_ACTOR"); actor != "" {
		req.Header.Set("X-Kanban-Actor", actor) // api.ActorHeader
	}
	if sid := os.Getenv("KANBAN_SESSION_ID"); sid != "" {
		req.Header.Set("X-Kanban-Session-ID", sid) // api.SessionIDHeader
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != expectStatus {
		return nil, c.readError(resp)
	}
	if resp.StatusCode == http.StatusNoContent || resp.ContentLength == 0 {
		return nil, nil
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, brokenBodyError{err}
	}
	return raw, nil
}

func (c *Client) readError(resp *http.Response) error {
	b, _ := io.ReadAll(resp.Body)
	var e struct {
		Error  string `json:"error"`
		Status string `json:"status"`
	}
	if json.Unmarshal(b, &e) == nil && e.Error != "" {
		if resp.StatusCode == http.StatusServiceUnavailable && e.Status == "preparing" {
			return errPreparing
		}
		return fmt.Errorf("%s: %s", resp.Status, e.Error)
	}
	return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(b)))
}
