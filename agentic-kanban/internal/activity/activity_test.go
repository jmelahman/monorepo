package activity_test

import (
	"context"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/activity"
)

func TestWaitStartsFromNowAndBatches(t *testing.T) {
	f := activity.New()
	f.Add(1, activity.Entry{Kind: activity.KindNoted, Text: "before"})

	got := make(chan []activity.Entry)
	go func() {
		out, _ := f.Wait(context.Background(), 1, "director", activity.Filter{})
		got <- out
	}()
	time.Sleep(20 * time.Millisecond)
	f.Add(2, activity.Entry{Kind: activity.KindNoted, Text: "other board"})
	f.Add(1, activity.Entry{Kind: activity.KindNoted, Text: "after"})
	out := <-got
	if len(out) != 1 || out[0].Text != "after" {
		t.Fatalf("first wait = %+v, want only the entry added after it started", out)
	}

	// Entries that arrive between waits are kept for the next one.
	f.Add(1, activity.Entry{Kind: "moved", Text: "a"})
	f.Add(1, activity.Entry{Kind: "moved", Text: "b"})
	out, err := f.Wait(context.Background(), 1, "director", activity.Filter{})
	if err != nil || len(out) != 2 {
		t.Fatalf("second wait = %+v, %v; want both entries", out, err)
	}
}

func TestWaitFilters(t *testing.T) {
	f := activity.New()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	filter := activity.Filter{Kinds: []string{"answered"}, SkipActor: "director"}
	if _, err := f.Wait(ctx, 1, "d", filter); err == nil {
		t.Fatal("empty wait returned no error")
	}
	f.Add(1, activity.Entry{Kind: "answered", Actor: "director"})
	f.Add(1, activity.Entry{Kind: "moved", Actor: "jamison"})
	f.Add(1, activity.Entry{Kind: "answered", Actor: "jamison", Text: "yes"})
	out, err := f.Wait(context.Background(), 1, "d", filter)
	if err != nil || len(out) != 1 || out[0].Text != "yes" {
		t.Fatalf("wait = %+v, %v; want only the user's answer", out, err)
	}
}

func TestObserveSessions(t *testing.T) {
	f := activity.New()
	f.Slug = func(int64) string { return "the-ticket" }
	status := func(s string) {
		f.Observe(1, "session_updated", map[string]any{"id": 7, "ticket_id": 3, "status": s})
	}
	status("idle") // a fresh start
	status("working")
	status("working")
	status("idle")
	status("awaiting_perm")
	f.Observe(1, "job_updated", map[string]any{"id": 9, "state": "running"})
	f.Observe(1, "job_updated", map[string]any{"id": 9, "state": "succeeded", "name": "build"})

	out := f.Since(1, 0, activity.Filter{})
	want := []string{activity.KindSessionIdle, activity.KindSessionWaiting, activity.KindJobDone}
	if len(out) != len(want) {
		t.Fatalf("entries = %+v, want kinds %v", out, want)
	}
	for i, e := range out {
		if e.Kind != want[i] {
			t.Errorf("entry %d kind = %q, want %q", i, e.Kind, want[i])
		}
	}
	if out[0].Slug != "the-ticket" || out[0].SessionID != 7 {
		t.Errorf("idle entry = %+v, want slug and session", out[0])
	}
}
