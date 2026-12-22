package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/testenv"
)

func fakeRetryClock(start time.Time) (retryPolicy, *[]time.Duration) {
	now := start
	var sleeps []time.Duration
	p := retryPolicy{
		now: func() time.Time { return now },
		sleep: func(ctx context.Context, d time.Duration) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			sleeps = append(sleeps, d)
			now = now.Add(d)
			return nil
		},
	}
	return p, &sleeps
}

func dropConn(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	hj, ok := w.(http.Hijacker)
	if !ok {
		t.Error("response writer cannot hijack")
		return
	}
	conn, _, err := hj.Hijack()
	if err != nil {
		t.Error(err)
		return
	}
	conn.Close()
}

// A wait keeps going while the server is down, backing off instead of spinning
// on refused or dropped connections.
func TestWaitJobRidesOutRestart(t *testing.T) {
	var calls atomic.Int32
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 2 {
			dropConn(t, w)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "state": "succeeded"})
	}))
	defer srv.Close()

	c := New(srv.URL, nil)
	var sleeps *[]time.Duration
	c.retry, sleeps = fakeRetryClock(time.Unix(0, 0))
	j, err := c.WaitJob(t.Context(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if !j.Done() || calls.Load() != 3 {
		t.Fatalf("job = %+v after %d calls", j, calls.Load())
	}
	wantSleeps := []time.Duration{250 * time.Millisecond, 500 * time.Millisecond}
	if !reflect.DeepEqual(*sleeps, wantSleeps) {
		t.Fatalf("sleeps = %v, want %v", *sleeps, wantSleeps)
	}
}

// A reply that breaks off mid-body counts as a dropped connection and is
// retried with backoff until the job finishes.
func TestWaitJobRetriesBrokenBody(t *testing.T) {
	var calls atomic.Int32
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Error("response writer cannot hijack")
				return
			}
			conn, rw, err := hj.Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = rw.WriteString("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 40\r\n\r\n{\"id\":7,\"st")
			_ = rw.Flush()
			conn.Close()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "state": "succeeded"})
	}))
	defer srv.Close()

	c := New(srv.URL, nil)
	var sleeps *[]time.Duration
	c.retry, sleeps = fakeRetryClock(time.Unix(0, 0))
	j, err := c.WaitJob(t.Context(), 7)
	if err != nil {
		t.Fatalf("WaitJob = %v, want retry after broken body", err)
	}
	if !j.Done() || calls.Load() != 2 || len(*sleeps) != 1 {
		t.Fatalf("job = %+v, calls = %d, sleeps = %v", j, calls.Load(), *sleeps)
	}
}

// A wait ends with its context, even while the server stays down.
func TestWaitJobStopsWithContext(t *testing.T) {
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dropConn(t, w)
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := New(srv.URL, nil)
	c.retry = retryPolicy{
		sleep: func(ctx context.Context, _ time.Duration) error {
			cancel()
			return ctx.Err()
		},
	}
	if _, err := c.WaitJob(ctx, 7); !errors.Is(err, context.Canceled) {
		t.Fatalf("WaitJob = %v, want context.Canceled", err)
	}
}

// A wait gives up once the server stays unreachable past maxOutage, capping
// backoff along the way.
func TestWaitJobStopsAfterMaxOutage(t *testing.T) {
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dropConn(t, w)
	}))
	defer srv.Close()

	c := New(srv.URL, nil)
	var sleeps *[]time.Duration
	c.retry, sleeps = fakeRetryClock(time.Unix(0, 0))
	c.retry.maxOutage = 2 * time.Second
	_, err := c.WaitJob(t.Context(), 7)
	if err == nil || !strings.Contains(err.Error(), "server unreachable for 2s") {
		t.Fatalf("WaitJob = %v, want server unreachable error", err)
	}
	if len(*sleeps) == 0 {
		t.Fatal("expected backoff sleeps before giving up")
	}
	for _, d := range *sleeps {
		if d > defaultMaxBackoff {
			t.Fatalf("sleep %v exceeded max backoff %v", d, defaultMaxBackoff)
		}
	}
}

// A real HTTP error such as an unknown job fails immediately without retrying
// or sleeping.
func TestWaitJobFailsFastOnUnknownJob(t *testing.T) {
	var calls atomic.Int32
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, `{"error":"job 99 not found"}`, http.StatusNotFound)
	}))
	defer srv.Close()

	c := New(srv.URL, nil)
	var sleeps *[]time.Duration
	c.retry, sleeps = fakeRetryClock(time.Unix(0, 0))
	_, err := c.WaitJob(t.Context(), 99)
	if err == nil || !strings.Contains(err.Error(), "404 Not Found") {
		t.Fatalf("WaitJob = %v, want 404 Not Found", err)
	}
	if calls.Load() != 1 || len(*sleeps) != 0 {
		t.Fatalf("calls = %d, sleeps = %v; want 1 call and no retries", calls.Load(), *sleeps)
	}
}

// A slow reply longer than the caller's http.Client timeout must not abort or
// retry a wait as an outage while ctx is still open.
func TestWaitJobSurvivesSlowReply(t *testing.T) {
	var calls atomic.Int32
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		time.Sleep(30 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "state": "queued", "position": 1})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "state": "succeeded"})
	}))
	defer srv.Close()

	c := New(srv.URL, &http.Client{Timeout: 10 * time.Millisecond})
	var sleeps *[]time.Duration
	c.retry, sleeps = fakeRetryClock(time.Unix(0, 0))
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	j, err := c.WaitJob(ctx, 7)
	if err != nil {
		t.Fatalf("WaitJob = %v, want success despite slow reply", err)
	}
	if !j.Done() || j.State != "succeeded" || calls.Load() != 2 || len(*sleeps) != 0 {
		t.Fatalf("job = %+v after %d calls (sleeps %v), want succeeded after 2 calls", j, calls.Load(), *sleeps)
	}
}

// A wait keeps polling past a single server poll, ending only when the job
// finishes or ctx expires.
func TestWaitJobPollsPastSinglePoll(t *testing.T) {
	var calls atomic.Int32
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n <= 2 {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "state": "queued", "position": 2})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "state": "succeeded"})
	}))
	defer srv.Close()

	j, err := New(srv.URL, nil).WaitJob(t.Context(), 7)
	if err != nil {
		t.Fatalf("WaitJob = %v, want success after polling", err)
	}
	if !j.Done() || j.State != "succeeded" || calls.Load() != 3 {
		t.Fatalf("job = %+v after %d calls, want succeeded after 3 calls", j, calls.Load())
	}
}

// A queued job whose wait hits a server restart between polls keeps polling
// until it finishes. Connection: close keeps Go's Transport from silently
// retrying the dropped keep-alive GET before rideOutRestart sees it.
func TestWaitJobRidesOutRestartWhileQueued(t *testing.T) {
	var calls atomic.Int32
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1, 3:
			w.Header().Set("Connection", "close")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "state": "queued", "position": 1})
		case 2:
			dropConn(t, w)
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "state": "succeeded"})
		}
	}))
	defer srv.Close()

	c := New(srv.URL, nil)
	var sleeps *[]time.Duration
	c.retry, sleeps = fakeRetryClock(time.Unix(0, 0))
	j, err := c.WaitJob(t.Context(), 7)
	if err != nil {
		t.Fatalf("WaitJob = %v, want success across restart", err)
	}
	if !j.Done() || j.State != "succeeded" || calls.Load() != 4 || len(*sleeps) != 1 {
		t.Fatalf("job = %+v after %d calls (sleeps %v), want succeeded after 4 calls", j, calls.Load(), *sleeps)
	}
}

// Board event waits poll past empty server replies, survive slow replies past
// hc.Timeout, and ride out a server restart. Connection: close keeps Go's
// Transport from silently retrying the dropped keep-alive GET before
// rideOutRestart sees it.
func TestWaitRidesOutRestart(t *testing.T) {
	var calls atomic.Int32
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			time.Sleep(30 * time.Millisecond)
			w.Header().Set("Connection", "close")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("[]"))
		case 2:
			dropConn(t, w)
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{{"seq": 1, "kind": "job.done", "job_id": 7}})
		}
	}))
	defer srv.Close()

	c := New(srv.URL, &http.Client{Timeout: 10 * time.Millisecond})
	var sleeps *[]time.Duration
	c.retry, sleeps = fakeRetryClock(time.Unix(0, 0))
	got, err := c.Wait(t.Context(), WaitArgs{BoardID: 1, Consumer: "test"})
	if err != nil {
		t.Fatalf("Wait = %v, want activity after poll and restart", err)
	}
	if len(got) != 1 || got[0].JobID != 7 || calls.Load() != 3 || len(*sleeps) != 1 {
		t.Fatalf("Wait = %+v after %d calls (sleeps %v), want 1 event after 3 calls", got, calls.Load(), *sleeps)
	}
}

// Board event waits still return (nil, nil) when ctx ends while polling or
// while the server is down.
func TestWaitStopsWithContext(t *testing.T) {
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dropConn(t, w)
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := New(srv.URL, nil)
	c.retry = retryPolicy{
		sleep: func(ctx context.Context, _ time.Duration) error {
			cancel()
			return ctx.Err()
		},
	}
	got, err := c.Wait(ctx, WaitArgs{BoardID: 1, Consumer: "test"})
	if err != nil || len(got) != 0 {
		t.Fatalf("Wait = %+v, %v; want nil, nil on context expiry", got, err)
	}
}
