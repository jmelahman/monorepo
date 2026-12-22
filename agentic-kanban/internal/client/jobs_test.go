package client

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/testenv"
)

// A wait keeps going while the server is down, instead of failing on the
// first refused or dropped connection.
func TestWaitJobRidesOutRestart(t *testing.T) {
	var calls atomic.Int32
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 2 {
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
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "state": "succeeded"})
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	j, err := New(srv.URL, nil).WaitJob(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if !j.Done() || calls.Load() != 3 {
		t.Fatalf("job = %+v after %d calls", j, calls.Load())
	}
}

// A wait ends with its context, even while the server stays down.
func TestWaitJobStopsWithContext(t *testing.T) {
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := New(srv.URL, nil).WaitJob(ctx, 7); err == nil {
		t.Fatal("WaitJob returned no error with the server down")
	}
}

// A wait keeps polling past a single server poll and ignores a shorter
// per-request http.Client timeout, ending only when the job finishes or ctx
// expires.
func TestWaitJobPollsPastSinglePollAndClientTimeout(t *testing.T) {
	var calls atomic.Int32
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		time.Sleep(100 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		if n <= 2 {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "state": "queued", "position": 2})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "state": "succeeded"})
	}))
	defer srv.Close()

	hc := &http.Client{Timeout: 40 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	j, err := New(srv.URL, hc).WaitJob(ctx, 7)
	if err != nil {
		t.Fatalf("WaitJob = %v, want success after polling", err)
	}
	if !j.Done() || j.State != "succeeded" || calls.Load() != 3 {
		t.Fatalf("job = %+v after %d calls, want succeeded after 3 calls", j, calls.Load())
	}
}

// A queued job whose wait hits a server restart between polls keeps polling
// until it finishes.
func TestWaitJobRidesOutRestartWhileQueued(t *testing.T) {
	var calls atomic.Int32
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1, 3:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "state": "queued", "position": 1})
		case 2:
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
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "state": "succeeded"})
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	j, err := New(srv.URL, nil).WaitJob(ctx, 7)
	if err != nil {
		t.Fatalf("WaitJob = %v, want success across restart", err)
	}
	if !j.Done() || j.State != "succeeded" || calls.Load() != 4 {
		t.Fatalf("job = %+v after %d calls, want succeeded after 4 calls", j, calls.Load())
	}
}

// Board event waits ignore a shorter http.Client timeout, poll past empty
// server replies, and ride out a server restart.
func TestWaitRidesOutRestartAndClientTimeout(t *testing.T) {
	var calls atomic.Int32
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			time.Sleep(100 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("[]"))
		case 2:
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
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{{"seq": 1, "kind": "job.done", "job_id": 7}})
		}
	}))
	defer srv.Close()

	hc := &http.Client{Timeout: 40 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got, err := New(srv.URL, hc).Wait(ctx, WaitArgs{BoardID: 1, Consumer: "test"})
	if err != nil {
		t.Fatalf("Wait = %v, want activity after poll and restart", err)
	}
	if len(got) != 1 || got[0].JobID != 7 || calls.Load() != 3 {
		t.Fatalf("Wait = %+v after %d calls, want 1 event after 3 calls", got, calls.Load())
	}
}

// Board event waits still return (nil, nil) when ctx ends while polling or
// while the server is down.
func TestWaitStopsWithContext(t *testing.T) {
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	got, err := New(srv.URL, nil).Wait(ctx, WaitArgs{BoardID: 1, Consumer: "test"})
	if err != nil || len(got) != 0 {
		t.Fatalf("Wait = %+v, %v; want nil, nil on context expiry", got, err)
	}
}
