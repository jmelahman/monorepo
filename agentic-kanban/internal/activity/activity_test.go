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
	f.Commit(1, "director", out[len(out)-1].Seq)

	// Entries that arrive between waits are kept for the next one.
	f.Add(1, activity.Entry{Kind: "moved", Text: "a"})
	f.Add(1, activity.Entry{Kind: "moved", Text: "b"})
	out, err := f.Wait(context.Background(), 1, "director", activity.Filter{})
	if err != nil || len(out) != 2 {
		t.Fatalf("second wait = %+v, %v; want both entries", out, err)
	}
}

func TestWaitRedeliversUntilCommitted(t *testing.T) {
	f := activity.New()
	f.Mark(1, "director")
	f.Add(1, activity.Entry{Kind: activity.KindJobDone, Text: "build"}) // before its first wait
	out, _ := f.Wait(context.Background(), 1, "director", activity.Filter{})
	if len(out) != 1 {
		t.Fatalf("first wait after Mark = %+v, want the entry added since", out)
	}
	// The reply never reached the waiter, so nothing was committed.
	out, _ = f.Wait(context.Background(), 1, "director", activity.Filter{})
	if len(out) != 1 {
		t.Fatalf("uncommitted wait = %+v, want the entry again", out)
	}
	f.Commit(1, "director", out[0].Seq)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if out, err := f.Wait(ctx, 1, "director", activity.Filter{}); err == nil {
		t.Fatalf("committed wait = %+v, want nothing new", out)
	}
}

func TestAttributeStop(t *testing.T) {
	f := activity.New()
	status := func(s string) {
		f.Observe(1, "session_updated", map[string]any{"id": 7, "status": s})
	}
	status("working")
	f.Attribute(7, "director")
	status("stopped")
	out := f.Since(1, 0, activity.Filter{SkipActor: "director"})
	if len(out) != 0 {
		t.Fatalf("entries = %+v, want the director's own stop skipped", out)
	}
	status("working")
	status("stopped") // nobody named: the user's stop, say
	if out := f.Since(1, 0, activity.Filter{SkipActor: "director"}); len(out) != 1 {
		t.Fatalf("entries = %+v, want the second stop", out)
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

func TestWaitBoardsWakesOnAnyBoardAndCommitsEach(t *testing.T) {
	f := activity.New()
	f.Mark(1, "d")
	f.Mark(2, "d")
	f.Add(2, activity.Entry{Kind: activity.KindNoted, Text: "two"})
	f.Add(3, activity.Entry{Kind: activity.KindNoted, Text: "other"})
	f.Add(1, activity.Entry{Kind: activity.KindNoted, Text: "one"})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := f.WaitBoards(ctx, []int64{1, 2}, "d", activity.Filter{})
	if err != nil || len(got) != 2 || got[0].BoardID != 2 || got[1].BoardID != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	f.Commit(2, "d", got[0].Seq)
	f.Commit(1, "d", got[1].Seq)
	short, cancel2 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel2()
	if got, _ := f.WaitBoards(short, []int64{1, 2}, "d", activity.Filter{}); len(got) != 0 {
		t.Fatalf("committed entries came back: %+v", got)
	}
}

func TestTakeClaimsAndUndoes(t *testing.T) {
	f := activity.New()
	f.Mark(1, "d")
	f.Mark(2, "d")
	f.Add(1, activity.Entry{Kind: activity.KindNoted, Text: "one"})
	got, undo, err := f.Take(context.Background(), []int64{1, 2}, "d", activity.Filter{})
	if err != nil || len(got) != 1 {
		t.Fatalf("take = %+v, %v", got, err)
	}
	short := func() []activity.Entry {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		out, _, _ := f.Take(ctx, []int64{1, 2}, "d", activity.Filter{})
		return out
	}
	if out := short(); len(out) != 0 {
		t.Fatalf("taken entry came back: %+v", out)
	}
	undo() // never delivered
	if out := short(); len(out) != 1 || out[0].Text != "one" {
		t.Fatalf("after undo = %+v, want the entry again", out)
	}
}

func TestFeedWaiters(t *testing.T) {
	f := activity.New()
	if f.HasWaiter(1, "director") {
		t.Fatal("expected no waiter initially")
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = f.WaitBoards(ctx, []int64{1, 2}, "director", activity.Filter{})
	}()

	deadline := time.Now().Add(2 * time.Second)
	for !f.HasWaiter(1, "director") {
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("timed out waiting for active waiter")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !f.HasWaiter(2, "director") || !f.HasWaiter(1, "") {
		t.Fatal("expected waiter recorded on both boards")
	}
	if got := f.Waiters(1); len(got) != 1 || got[0] != "director" {
		t.Fatalf("Waiters(1) = %v, want [director]", got)
	}

	cancel()
	<-done
	if f.HasWaiter(1, "director") || f.HasWaiter(2, "director") {
		t.Fatal("expected waiter cleared after cancel")
	}
}
