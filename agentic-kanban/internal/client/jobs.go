package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Job mirrors a job from /api/jobs.
type Job struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name,omitempty"`
	BoardID    int64      `json:"board_id"`
	TicketID   int64      `json:"ticket_id,omitempty"`
	SessionID  int64      `json:"session_id"`
	Resource   string     `json:"resource,omitempty"`
	Command    string     `json:"command"`
	Dir        string     `json:"dir"`
	TimeoutSec int        `json:"timeout_sec"`
	StallSec   int        `json:"stall_sec,omitempty"`
	Artifacts  []string   `json:"artifacts,omitempty"`
	Outputs    []string   `json:"outputs,omitempty"`
	State      string     `json:"state"`
	ExitCode   *int       `json:"exit_code,omitempty"`
	Error      string     `json:"error,omitempty"`
	Stalled    bool       `json:"stalled,omitempty"`
	Position   int        `json:"position,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	LogPath    string     `json:"log_path"`
}

// Done reports whether the job has ended.
func (j Job) Done() bool { return j.State != "queued" && j.State != "running" }

// SubmitJobArgs is the request body for POST /api/jobs.
type SubmitJobArgs struct {
	SessionID  int64    `json:"session_id,omitempty"`
	BoardID    int64    `json:"board_id,omitempty"`
	Name       string   `json:"name,omitempty"`
	Resource   string   `json:"resource,omitempty"`
	Command    string   `json:"command"`
	Dir        string   `json:"dir,omitempty"`
	Env        []string `json:"env,omitempty"`
	TimeoutSec int      `json:"timeout_sec,omitempty"`
	StallSec   int      `json:"stall_sec,omitempty"`
	Artifacts  []string `json:"artifacts,omitempty"`
}

// ListJobsArgs filters ListJobs. Zero fields match everything.
type ListJobsArgs struct {
	BoardID  int64
	TicketID int64
	Resource string
	Active   bool
	Limit    int
}

// SubmitJob calls POST /api/jobs.
func (c *Client) SubmitJob(ctx context.Context, args SubmitJobArgs) (Job, error) {
	return c.job(ctx, http.MethodPost, "/api/jobs", args, http.StatusCreated)
}

// GetJob calls GET /api/jobs/{id}.
func (c *Client) GetJob(ctx context.Context, id int64) (Job, error) {
	return c.job(ctx, http.MethodGet, jobPath(id, ""), nil, http.StatusOK)
}

// CancelJob calls POST /api/jobs/{id}/cancel.
func (c *Client) CancelJob(ctx context.Context, id int64) (Job, error) {
	return c.job(ctx, http.MethodPost, jobPath(id, "/cancel"), nil, http.StatusOK)
}

// WaitJob blocks until the job ends or ctx is done. It long-polls, so it
// survives waits longer than the server holds one request.
func (c *Client) WaitJob(ctx context.Context, id int64) (Job, error) {
	for {
		j, err := c.job(ctx, http.MethodGet, jobPath(id, "/wait?timeout=240"), nil, http.StatusOK)
		if err != nil || j.Done() {
			return j, err
		}
		if err := ctx.Err(); err != nil {
			return j, err
		}
	}
}

// ListJobs calls GET /api/jobs.
func (c *Client) ListJobs(ctx context.Context, args ListJobsArgs) ([]Job, error) {
	q := url.Values{}
	if args.BoardID != 0 {
		q.Set("board_id", strconv.FormatInt(args.BoardID, 10))
	}
	if args.TicketID != 0 {
		q.Set("ticket_id", strconv.FormatInt(args.TicketID, 10))
	}
	if args.Resource != "" {
		q.Set("resource", args.Resource)
	}
	if args.Active {
		q.Set("active", "true")
	}
	if args.Limit > 0 {
		q.Set("limit", strconv.Itoa(args.Limit))
	}
	raw, err := c.do(ctx, http.MethodGet, "/api/jobs?"+q.Encode(), nil, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var out []Job
	err = json.Unmarshal(raw, &out)
	return out, err
}

// JobLog writes the job's log from offset on to w and returns the offset
// to read from next and the job's state.
func (c *Client) JobLog(ctx context.Context, id, offset int64, w io.Writer) (next int64, state string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.baseURL+jobPath(id, "/log?offset="+strconv.FormatInt(offset, 10)), nil)
	if err != nil {
		return offset, "", err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return offset, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return offset, "", c.readError(resp)
	}
	next, err = strconv.ParseInt(resp.Header.Get("X-Log-Offset"), 10, 64)
	if err != nil {
		return offset, "", fmt.Errorf("bad X-Log-Offset: %w", err)
	}
	if _, err := io.Copy(w, resp.Body); err != nil {
		return offset, "", err
	}
	return next, resp.Header.Get("X-Job-State"), nil
}

func (c *Client) job(ctx context.Context, method, path string, body any, expect int) (Job, error) {
	var j Job
	raw, err := c.do(ctx, method, path, body, expect)
	if err != nil {
		return j, err
	}
	err = json.Unmarshal(raw, &j)
	return j, err
}

func jobPath(id int64, rest string) string {
	return "/api/jobs/" + strconv.FormatInt(id, 10) + rest
}
