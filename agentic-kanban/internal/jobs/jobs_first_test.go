//go:build unix

package jobs

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestMoveFirstOrdersQueueAndIsNotPassed(t *testing.T) {
	q, sb := openManualQueue(t, t.TempDir(), nil)
	release := filepath.Join(sb.Spec.Dir, "release")
	submit := func(name string, expect time.Duration, command string) Job {
		t.Helper()
		j, err := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: name, Expect: expect, Command: command})
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	blocker := submit("blocker", 0, `while [ ! -f `+shQuote(release)+` ]; do sleep 0.02; done`)
	a := submit("a", 40*time.Minute, `echo a >> order`)
	b := submit("b", 40*time.Minute, `echo b >> order`)
	c := submit("c", 40*time.Minute, `echo c >> order`)
	short := submit("short", time.Minute, `echo short >> order`)

	if _, err := q.MoveFirst(b.ID, "director"); err != nil {
		t.Fatal(err)
	}
	moved, err := q.MoveFirst(c.ID, "user")
	if err != nil {
		t.Fatal(err)
	}
	if moved.MovedBy != "user" || moved.MovedAt == nil || moved.Position != 1 {
		t.Fatalf("moved job = %+v", moved)
	}

	// The later move leads. The short job passes a but neither moved job.
	want := []int64{blocker.ID, c.ID, b.ID, short.ID, a.ID}
	if got := jobIDs(q.List(Filter{Resource: "unreal", Active: true})); !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	if j, _ := q.Get(blocker.ID); j.State != Running {
		t.Fatalf("running job = %+v, want it left running", j)
	}
	if _, err := q.MoveFirst(blocker.ID, "user"); !errors.Is(err, ErrNotQueued) {
		t.Fatalf("moving a running job: %v", err)
	}
	if _, err := q.MoveFirst(999, "user"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("moving an unknown job: %v", err)
	}

	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wait(t, q, a.ID)
	got, err := os.ReadFile(filepath.Join(sb.Spec.Dir, "order"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "c\nb\nshort\na\n" {
		t.Fatalf("ran in order %q", got)
	}
	for _, id := range []int64{b.ID, c.ID} {
		if j, _ := q.Get(id); j.PassedCount != 0 {
			t.Fatalf("moved job %d was passed: %+v", id, j)
		}
	}
	if _, err := q.MoveFirst(c.ID, "user"); !errors.Is(err, ErrNotQueued) {
		t.Fatalf("moving a finished job: %v", err)
	}
}

// A restart must keep the moves and their order, and a move made after it
// must still go ahead of those made before.
func TestMoveFirstSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	q, sb := openManualQueue(t, dir, nil)
	// A memory gate keeps every job queued without needing a running one,
	// which an ephemeral queue would cancel on Close.
	q.memAvailable = func() (int64, error) { return 0, nil }
	q.SetMemoryPolicy(MemoryPolicy{MinBytes: func(int64, string) int64 { return gibBytes }})
	ids := make([]int64, 0, 4)
	for range 4 {
		j, err := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Command: "true"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, j.ID)
	}
	for _, id := range []int64{ids[2], ids[1]} {
		if _, err := q.MoveFirst(id, "director"); err != nil {
			t.Fatal(err)
		}
	}
	q.Close()

	q2, err := Load(dir, &recBus{}, true)
	if err != nil {
		t.Fatal(err)
	}
	q2.memAvailable = func() (int64, error) { return 0, nil }
	q2.SetMemoryPolicy(MemoryPolicy{MinBytes: func(int64, string) int64 { return gibBytes }})
	q2.Resume()
	defer closeAndEndJobs(q2)

	order := func() []int64 { return jobIDs(q2.List(Filter{Resource: "unreal"})) }
	if got, want := order(), []int64{ids[1], ids[2], ids[0], ids[3]}; !slices.Equal(got, want) {
		t.Fatalf("order after restart = %v, want %v", got, want)
	}
	if j, _ := q2.Get(ids[1]); j.MovedBy != "director" || j.MovedAt == nil {
		t.Fatalf("job after restart = %+v", j)
	}
	if _, err := q2.MoveFirst(ids[3], "user"); err != nil {
		t.Fatal(err)
	}
	if got, want := order(), []int64{ids[3], ids[1], ids[2], ids[0]}; !slices.Equal(got, want) {
		t.Fatalf("order after a later move = %v, want %v", got, want)
	}
}
