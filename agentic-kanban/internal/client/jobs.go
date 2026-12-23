package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Job mirrors a job from /api/jobs.
type Job struct {
	ID              int64      `json:"id"`
	Name            string     `json:"name,omitempty"`
	BoardID         int64      `json:"board_id"`
	TicketID        int64      `json:"ticket_id,omitempty"`
	SessionID       int64      `json:"session_id"`
	Resource        string     `json:"resource,omitempty"`
	Command         string     `json:"command"`
	Dir             string     `json:"dir"`
	TimeoutSec      int        `json:"timeout_sec"`
	StallSec        int        `json:"stall_sec,omitempty"`
	ExpectSec       int        `json:"expect_sec,omitempty"`
	Artifacts       []string   `json:"artifacts,omitempty"`
	Outputs         []string   `json:"outputs,omitempty"`
	State           string     `json:"state"`
	ExitCode        *int       `json:"exit_code,omitempty"`
	Error           string     `json:"error,omitempty"`
	OOMKilled       bool       `json:"oom_killed,omitempty"`
	Stalled         bool       `json:"stalled,omitempty"`
	OverranEstimate bool       `json:"overran_estimate,omitempty"`
	PassedCount     int        `json:"passed_count,omitempty"`
	MovedBy         string     `json:"moved_by,omitempty"`
	MovedAt         *time.Time `json:"moved_at,omitempty"`
	Position        int        `json:"position,omitempty"`
	WaitReason      string     `json:"wait_reason,omitempty"`
	MemoryWaitSince *time.Time `json:"memory_wait_since,omitempty"`
	FrozenAt        *time.Time `json:"frozen_at,omitempty"`
	FrozenMS        int64      `json:"frozen_ms,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	FinishedAt      *time.Time `json:"finished_at,omitempty"`
	LogPath         string     `json:"log_path"`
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
	ExpectSec  int      `json:"expect_sec,omitempty"`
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

// MoveJobFirst calls POST /api/jobs/{id}/first.
func (c *Client) MoveJobFirst(ctx context.Context, id int64) (Job, error) {
	return c.job(ctx, http.MethodPost, jobPath(id, "/first"), nil, http.StatusOK)
}

// HoldResource calls POST /api/holds, holding resource while process pid runs.
// pidStart, when not 0, is the start time of pid as the caller sees it.
func (c *Client) HoldResource(ctx context.Context, resource string, pid int, pidStart uint64) error {
	body := map[string]any{"resource": resource, "pid": pid, "pid_start": pidStart}
	_, err := c.do(ctx, http.MethodPost, "/api/holds", body, http.StatusCreated)
	return err
}

// ReleaseHold calls DELETE /api/holds/{resource} and returns how many holds
// ended.
func (c *Client) ReleaseHold(ctx context.Context, resource string) (int, error) {
	raw, err := c.do(ctx, http.MethodDelete, "/api/holds/"+url.PathEscape(resource), nil, http.StatusOK)
	if err != nil {
		return 0, err
	}
	var out struct {
		Released int `json:"released"`
	}
	err = json.Unmarshal(raw, &out)
	return out.Released, err
}

// WaitJob blocks until the job ends or ctx is done. It long-polls, so it
// survives waits longer than the server holds one request.
func (c *Client) WaitJob(ctx context.Context, id int64) (Job, error) {
	poll := c.withoutTimeout()
	for {
		var j Job
		err := c.rideOutRestart(ctx, func() (err error) {
			j, err = poll.job(ctx, http.MethodGet, jobPath(id, "/wait?timeout=240"), nil, http.StatusOK)
			return err
		})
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
	return c.jobLog(ctx, id, offset, w)
}

// FollowJobLog is JobLog for a caller that keeps reading: it rides out a
// server restart and never repeats bytes already written to w.
func (c *Client) FollowJobLog(ctx context.Context, id, offset int64, w io.Writer) (next int64, state string, err error) {
	next = offset
	err = c.rideOutRestart(ctx, func() (err error) {
		next, state, err = c.jobLog(ctx, id, next, w)
		return err
	})
	return next, state, err
}

// jobLog fetches the log from offset. When the copy breaks off it returns the
// offset reached.
func (c *Client) jobLog(ctx context.Context, id, offset int64, w io.Writer) (int64, string, error) {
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
	next, err := strconv.ParseInt(resp.Header.Get("X-Log-Offset"), 10, 64)
	if err != nil {
		return offset, "", fmt.Errorf("bad X-Log-Offset: %w", err)
	}
	n, err := io.Copy(w, resp.Body)
	if err != nil {
		return offset + n, "", brokenBodyError{err}
	}
	return next, resp.Header.Get("X-Job-State"), nil
}

const (
	defaultBackoff    = 250 * time.Millisecond
	defaultMaxBackoff = 5 * time.Second
	// maxOutage is how long the server may stay unreachable before a wait gives
	// up: far longer than a restart, but not forever.
	maxOutage = 5 * time.Minute
)

// retryPolicy configures rideOutRestart. Zero fields use the production
// defaults; tests inject short intervals and clocks to avoid real sleeps.
type retryPolicy struct {
	backoff    time.Duration
	maxBackoff time.Duration
	maxOutage  time.Duration
	now        func() time.Time
	sleep      func(context.Context, time.Duration) error
}

func (p retryPolicy) effective() retryPolicy {
	if p.backoff <= 0 {
		p.backoff = defaultBackoff
	}
	if p.maxBackoff <= 0 {
		p.maxBackoff = defaultMaxBackoff
	}
	if p.maxOutage <= 0 {
		p.maxOutage = maxOutage
	}
	if p.now == nil {
		p.now = time.Now
	}
	if p.sleep == nil {
		p.sleep = sleepContext
	}
	return p
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// brokenBodyError is a reply that broke off partway, as when the server exits.
type brokenBodyError struct{ error }

func (e brokenBodyError) Unwrap() error { return e.error }

// rideOutRestart retries fn while the server can't be reached, until ctx ends
// or it has been away for maxOutage. An HTTP error reply is final.
func (c *Client) rideOutRestart(ctx context.Context, fn func() error) error {
	p := c.retry.effective()
	backoff := p.backoff
	var downSince time.Time
	for {
		err := fn()
		var ue *url.Error
		var bb brokenBodyError
		if err == nil || ctx.Err() != nil || (!errors.As(err, &ue) && !errors.As(err, &bb)) {
			return err
		}
		now := p.now()
		if downSince.IsZero() {
			downSince = now
		}
		if now.Sub(downSince) > p.maxOutage {
			return fmt.Errorf("server unreachable for %s: %w", p.maxOutage, err)
		}
		if err := p.sleep(ctx, backoff); err != nil {
			return err
		}
		backoff = min(backoff*2, p.maxBackoff)
	}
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
