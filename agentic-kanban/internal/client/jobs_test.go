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
