//go:build unix

package jobs

import (
	"sync"
	"testing"
	"time"
)

type overrunRecorder struct {
	mu   sync.Mutex
	seen []Overrun
}

func (r *overrunRecorder) record(o Overrun) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen = append(r.seen, o)
}

func (r *overrunRecorder) all() []Overrun {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Overrun(nil), r.seen...)
}

// settle gives a wrongly sent notice time to arrive.
func settle() { time.Sleep(200 * time.Millisecond) }

func TestOverrunNoticeOncePerJob(t *testing.T) {
	q, _, sb := open(t)
	var rec overrunRecorder
	q.SetOverrunNotice(rec.record)

	running, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal", Name: "cook", Expect: time.Second, Command: "sleep 30"})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal", Command: "true"}); err != nil {
			t.Fatal(err)
		}
	}
	// Another resource's waiters don't count.
	if _, err := q.Submit(Spec{Sandbox: sb, Resource: "gpu", Command: "sleep 30"}); err != nil {
		t.Fatal(err)
	}
	if got := rec.all(); len(got) != 0 {
		t.Fatalf("noticed before the job was overdue: %+v", got)
	}

	eventually(t, "overrun notice", func() bool { return len(rec.all()) == 1 })
	got := rec.all()[0]
	if got.Job.ID != running.ID || got.Waiting != 2 || got.Ran < 1500*time.Millisecond || got.Job.ExpectSec != 1 {
		t.Fatalf("overrun = %+v, want job %d with 2 waiting after 1.5s", got, running.ID)
	}
	if _, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal", Command: "true"}); err != nil {
		t.Fatal(err)
	}
	settle()
	if got := rec.all(); len(got) != 1 {
		t.Fatalf("noticed %d times, want 1", len(got))
	}
	if j, _ := q.Get(running.ID); j.State != Running {
		t.Fatalf("job = %+v, want still running", j)
	}
}

func TestOverrunNoticeWaitsForAWaiter(t *testing.T) {
	q, _, sb := open(t)
	var rec overrunRecorder
	q.SetOverrunNotice(rec.record)

	running, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal", Expect: time.Second, Command: "sleep 30"})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1700 * time.Millisecond)
	if got := rec.all(); len(got) != 0 {
		t.Fatalf("noticed with nothing waiting: %+v", got)
	}
	if _, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal", Command: "true"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "overrun notice", func() bool { return len(rec.all()) == 1 })
	if got := rec.all()[0]; got.Job.ID != running.ID || got.Waiting != 1 {
		t.Fatalf("overrun = %+v, want job %d with 1 waiting", got, running.ID)
	}
}

func TestNoOverrunNoticeWithoutExpectedTime(t *testing.T) {
	q, _, sb := open(t)
	var rec overrunRecorder
	q.SetOverrunNotice(rec.record)

	running, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal", Command: "sleep 30"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal", Command: "true"}); err != nil {
		t.Fatal(err)
	}
	// Reschedule as if it had run for a day.
	q.mu.Lock()
	started := time.Now().Add(-24 * time.Hour)
	q.jobs[running.ID].job.StartedAt = &started
	q.schedule()
	q.mu.Unlock()
	settle()
	if got := rec.all(); len(got) != 0 {
		t.Fatalf("noticed a job with no expected time: %+v", got)
	}
}

func TestRestartSendsNoSecondOverrunNotice(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	var rec overrunRecorder
	q.SetOverrunNotice(rec.record)

	running, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal", Expect: time.Second, Command: "sleep 30"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal", Command: "true"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "overrun notice", func() bool { return len(rec.all()) == 1 })

	q.Close()
	q2, err := Load(q.dir, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeAndEndJobs(q2) })
	q2.SetOverrunNotice(rec.record)
	q2.Resume()
	settle()
	if j, _ := q2.Get(running.ID); j.State != Running {
		t.Fatalf("after restart job = %+v, want running", j)
	}
	if got := rec.all(); len(got) != 1 {
		t.Fatalf("noticed %d times across a restart, want 1", len(got))
	}
}

// A job that became overdue while no server ran is still reported.
func TestRestartSendsAMissedOverrunNotice(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	running, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal", Expect: time.Second, Command: "sleep 30"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal", Command: "true"}); err != nil {
		t.Fatal(err)
	}
	q.Close()
	time.Sleep(1700 * time.Millisecond)

	var rec overrunRecorder
	q2, err := Load(q.dir, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeAndEndJobs(q2) })
	q2.SetOverrunNotice(rec.record)
	q2.Resume()
	eventually(t, "overrun notice", func() bool { return len(rec.all()) == 1 })
	if got := rec.all()[0]; got.Job.ID != running.ID {
		t.Fatalf("overrun = %+v, want job %d", got, running.ID)
	}
}
