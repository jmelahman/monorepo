//go:build unix

package jobs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/sandbox"
)

func openManualQueue(t *testing.T, dir string, nowFn func() time.Time) (*Queue, *sandbox.Sandbox) {
	t.Helper()
	q, err := Load(dir, &recBus{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if nowFn != nil {
		q.now = nowFn
	}
	q.Resume()
	t.Cleanup(func() { closeAndEndJobs(q) })
	sb := &sandbox.Sandbox{ID: "sbx-expect", Spec: sandbox.Spec{Direct: true, Dir: t.TempDir()}}
	return q, sb
}

func jobIDs(list []Job) []int64 {
	out := make([]int64, len(list))
	for i, j := range list {
		out[i] = j.ID
	}
	return out
}

func TestSubmitRejectsNegativeExpect(t *testing.T) {
	q, sb := openManualQueue(t, t.TempDir(), nil)
	if _, err := q.Submit(Spec{Sandbox: sb, Command: "true", Expect: -time.Minute}); err == nil {
		t.Fatal("expected error for negative Expect")
	}
}

func TestShortJobPassesLongAndUnstatedInOrder(t *testing.T) {
	q, sb := openManualQueue(t, t.TempDir(), nil)
	release := filepath.Join(sb.Spec.Dir, "release")
	hold := `while [ ! -f ` + shQuote(release) + ` ]; do sleep 0.02; done`

	blocker, err := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "blocker", Command: hold})
	if err != nil {
		t.Fatal(err)
	}
	longJob, err := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "long", Expect: 40 * time.Minute, Command: `echo long >> order`})
	if err != nil {
		t.Fatal(err)
	}
	unstated, err := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "unstated", Command: `echo unstated >> order`})
	if err != nil {
		t.Fatal(err)
	}
	short5m, err := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "s5", Expect: 5 * time.Minute, Command: `echo s5 >> order`})
	if err != nil {
		t.Fatal(err)
	}
	short10m, err := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "s10", Expect: 10 * time.Minute, Command: `echo s10 >> order`})
	if err != nil {
		t.Fatal(err)
	}
	over10m, err := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "over", Expect: 10*time.Minute + time.Second, Command: `echo over >> order`})
	if err != nil {
		t.Fatal(err)
	}

	// List must show running blocker first, then queued jobs in real start order.
	got := q.List(Filter{Resource: "unreal", Active: true})
	wantIDs := []int64{blocker.ID, short5m.ID, short10m.ID, longJob.ID, unstated.ID, over10m.ID}
	if !slices.Equal(jobIDs(got), wantIDs) {
		t.Fatalf("List order = %v, want %v", jobIDs(got), wantIDs)
	}
	for i, j := range got {
		if j.Position != i {
			t.Errorf("job %d (%s) Position = %d, want %d", j.ID, j.Name, j.Position, i)
		}
	}
	if got[1].ExpectSec != 300 || got[2].ExpectSec != 600 || got[4].ExpectSec != 0 {
		t.Fatalf("unexpected ExpectSec values: %+v", got)
	}

	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{blocker.ID, short5m.ID, short10m.ID, longJob.ID, unstated.ID, over10m.ID} {
		if j := wait(t, q, id); j.State != Succeeded {
			t.Fatalf("job %d = %+v, want succeeded", id, j)
		}
	}
	order, err := os.ReadFile(filepath.Join(sb.Spec.Dir, "order"))
	if err != nil {
		t.Fatal(err)
	}
	wantOrder := "s5\ns10\nlong\nunstated\nover\n"
	if string(order) != wantOrder {
		t.Fatalf("start order = %q, want %q", string(order), wantOrder)
	}
	l, _ := q.Get(longJob.ID)
	u, _ := q.Get(unstated.ID)
	if l.PassedCount != 2 || u.PassedCount != 2 {
		t.Fatalf("passed counts: long=%d unstated=%d, want 2 and 2", l.PassedCount, u.PassedCount)
	}
}

func TestJobPassLimitPreventsStarvationAndProtectsFIFO(t *testing.T) {
	q, sb := openManualQueue(t, t.TempDir(), nil)
	release := filepath.Join(sb.Spec.Dir, "release")
	hold := `while [ ! -f ` + shQuote(release) + ` ]; do sleep 0.02; done`

	blocker, _ := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Command: hold})
	l1, _ := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "l1", Expect: 30 * time.Minute, Command: `echo l1 >> order`})
	l2, _ := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "l2", Expect: 30 * time.Minute, Command: `echo l2 >> order`})
	s1, _ := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "s1", Expect: 2 * time.Minute, Command: `echo s1 >> order`})
	s2, _ := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "s2", Expect: 2 * time.Minute, Command: `echo s2 >> order`})
	s3, _ := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "s3", Expect: 2 * time.Minute, Command: `echo s3 >> order`})

	// s1 and s2 may pass l1 and l2 (bringing both to 2 passes). s3 must NOT pass l1 or l2.
	got := q.List(Filter{Resource: "unreal", Active: true})
	wantIDs := []int64{blocker.ID, s1.ID, s2.ID, l1.ID, l2.ID, s3.ID}
	if !slices.Equal(jobIDs(got), wantIDs) {
		t.Fatalf("List order = %v, want %v", jobIDs(got), wantIDs)
	}

	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range wantIDs {
		wait(t, q, id)
	}
	order, _ := os.ReadFile(filepath.Join(sb.Spec.Dir, "order"))
	wantOrder := "s1\ns2\nl1\nl2\ns3\n"
	if string(order) != wantOrder {
		t.Fatalf("start order = %q, want %q", string(order), wantOrder)
	}
}

// queueOf returns the start order of queued jobs behind a running one, as
// indexes into queued.
func queueOf(t *testing.T, queued ...Job) []int {
	t.Helper()
	q := &Queue{jobs: map[int64]*entry{}}
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	list := make([]*entry, 0, len(queued))
	for i, j := range queued {
		j.ID, j.Resource, j.State, j.CreatedAt = int64(i+1), "unreal", Queued, now
		e := &entry{job: j}
		q.jobs[j.ID] = e
		list = append(list, e)
	}
	out := make([]int, 0, len(queued))
	for _, e := range q.orderEntriesLocked(list, now) {
		out = append(out, int(e.job.ID)-1)
	}
	return out
}

func TestJobPassesClearlyLongerOnes(t *testing.T) {
	expect := func(d time.Duration) Job { return Job{ExpectSec: int(d / time.Second)} }
	m := func(n int) Job { return expect(time.Duration(n) * time.Minute) }
	passed := m(10)
	passed.PassedCount = MaxJobPasses
	overran := m(2)
	overran.OverranEstimate = true
	for _, tc := range []struct {
		name   string
		queued []Job
		want   []int
	}{
		{"2m passes queued 10m ones", []Job{m(10), m(10), m(2)}, []int{2, 0, 1}},
		{"a 34s check passes 2m ones", []Job{m(2), expect(34 * time.Second)}, []int{1, 0}},
		{"equal jobs keep their order", []Job{m(10), m(10), m(10)}, []int{0, 1, 2}},
		{"equal short jobs keep their order", []Job{m(10), m(2), m(2)}, []int{1, 2, 0}},
		{"exactly three times as long", []Job{m(6), m(2)}, []int{1, 0}},
		{"under three times as long", []Job{expect(6*time.Minute - time.Second), m(2)}, []int{0, 1}},
		{"a job passed twice is not passed again", []Job{passed, m(2)}, []int{0, 1}},
		{"nor passed over to reach a later one", []Job{m(10), passed, m(2)}, []int{0, 1, 2}},
		{"a third short job waits", []Job{m(10), m(2), m(2), m(2)}, []int{1, 2, 0, 3}},
		{"the shortest goes ahead of a short job that also passes", []Job{m(60), m(10), m(2)}, []int{2, 1, 0}},
		{"long jobs pass much longer ones", []Job{m(60), m(20)}, []int{1, 0}},
		{"long jobs don't pass unstated ones", []Job{{}, m(20)}, []int{0, 1}},
		{"an unstated job passes none", []Job{m(60), {}}, []int{0, 1}},
		{"an overrun job passes none", []Job{m(10), overran}, []int{0, 1}},
	} {
		if got := queueOf(t, tc.queued...); !slices.Equal(got, tc.want) {
			t.Errorf("%s: order = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestIntermediateProtectedJobBlocksPassing(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	q, _ := openManualQueue(t, t.TempDir(), func() time.Time { return now })

	blockerDone := make(chan struct{})
	t.Cleanup(func() {
		q.mu.Lock()
		for _, id := range []int64{1, 2, 3, 4} {
			delete(q.jobs, id)
		}
		q.mu.Unlock()
		close(blockerDone)
	})
	q.mu.Lock()
	blocker := &entry{job: Job{ID: 1, Resource: "unreal", State: Running, CreatedAt: now, StartedAt: &now, LogPath: q.file(1, ".log")}, done: blockerDone}
	l1 := &entry{job: Job{ID: 2, Resource: "unreal", State: Queued, ExpectSec: 1800, PassedCount: 0, CreatedAt: now, LogPath: q.file(2, ".log")}, done: make(chan struct{})}
	l2 := &entry{job: Job{ID: 3, Resource: "unreal", State: Queued, ExpectSec: 1800, PassedCount: MaxJobPasses, CreatedAt: now, LogPath: q.file(3, ".log")}, done: make(chan struct{})}
	s1 := &entry{job: Job{ID: 4, Resource: "unreal", State: Queued, ExpectSec: 120, CreatedAt: now, LogPath: q.file(4, ".log")}, done: make(chan struct{})}
	q.jobs[1], q.jobs[2], q.jobs[3], q.jobs[4] = blocker, l1, l2, s1
	q.nextID = 5
	q.mu.Unlock()

	got := q.List(Filter{Resource: "unreal", Active: true})
	want := []int64{1, 2, 3, 4}
	if !slices.Equal(jobIDs(got), want) {
		t.Fatalf("List order = %v, want %v (protected l2 must block s1 from passing)", jobIDs(got), want)
	}
}

func TestJobWaitTimeBoundPreventsPassingAtSixtyMinutes(t *testing.T) {
	var cur atomic.Int64
	base := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	cur.Store(base.UnixNano())
	now := func() time.Time { return time.Unix(0, cur.Load()) }

	q, sb := openManualQueue(t, t.TempDir(), now)
	release := filepath.Join(sb.Spec.Dir, "release")
	hold := `while [ ! -f ` + shQuote(release) + ` ]; do sleep 0.02; done`

	blocker, _ := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Command: hold})
	longJob, _ := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "long", Command: `echo long >> order`})
	shortJob, _ := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "short", Expect: 3 * time.Minute, Command: `echo short >> order`})

	// At 59m59s, short may still pass long.
	cur.Store(base.Add(60*time.Minute - time.Second).UnixNano())
	if got := q.List(Filter{Resource: "unreal", Active: true}); !slices.Equal(jobIDs(got), []int64{blocker.ID, shortJob.ID, longJob.ID}) {
		t.Fatalf("at 59m59s order = %v, want short before long", jobIDs(got))
	}

	// At 60m, long can no longer be passed.
	cur.Store(base.Add(60 * time.Minute).UnixNano())
	if got := q.List(Filter{Resource: "unreal", Active: true}); !slices.Equal(jobIDs(got), []int64{blocker.ID, longJob.ID, shortJob.ID}) {
		t.Fatalf("at 60m order = %v, want long before short", jobIDs(got))
	}

	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{blocker.ID, longJob.ID, shortJob.ID} {
		wait(t, q, id)
	}
	order, _ := os.ReadFile(filepath.Join(sb.Spec.Dir, "order"))
	if string(order) != "long\nshort\n" {
		t.Fatalf("start order = %q, want long then short", string(order))
	}
	l, _ := q.Get(longJob.ID)
	if l.PassedCount != 0 {
		t.Fatalf("long PassedCount = %d, want 0", l.PassedCount)
	}
}

func TestOverrunEstimateFlagsAndCountsAsLongAcrossRestart(t *testing.T) {
	var cur atomic.Int64
	base := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	cur.Store(base.UnixNano())
	now := func() time.Time { return time.Unix(0, cur.Load()) }

	dir := t.TempDir()
	q, sb := openManualQueue(t, dir, now)

	// 1. Stated 3m, took 7m: flagged overran_estimate on itself, still short for later jobs.
	releaseShort := filepath.Join(sb.Spec.Dir, "release-short")
	holdShort := `while [ ! -f ` + shQuote(releaseShort) + ` ]; do sleep 0.02; done`
	shortOver, err := q.Submit(Spec{
		BoardID: 1, SessionID: 7, Resource: "unreal", Sandbox: sb,
		Name: "short-over", Expect: 3 * time.Minute, Command: holdShort,
	})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "short-over running", func() bool {
		j, _ := q.Get(shortOver.ID)
		return j.State == Running
	})
	cur.Store(base.Add(6 * time.Minute).UnixNano())
	if j, _ := q.Get(shortOver.ID); j.OverranEstimate || j.State != Running {
		t.Fatalf("at 6m short-over = %+v, want running and not overrun", j)
	}
	cur.Store(base.Add(7 * time.Minute).UnixNano())
	if err := os.WriteFile(releaseShort, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	doneShort := wait(t, q, shortOver.ID)
	if !doneShort.OverranEstimate {
		t.Fatalf("finished short-over (3m->7m) = %+v, want overran_estimate=true", doneShort)
	}

	release0 := filepath.Join(sb.Spec.Dir, "release0")
	hold0 := `while [ ! -f ` + shQuote(release0) + ` ]; do sleep 0.02; done`
	b0, _ := q.Submit(Spec{BoardID: 1, SessionID: 1, Resource: "unreal", Sandbox: sb, Command: hold0})
	l0, _ := q.Submit(Spec{BoardID: 1, SessionID: 2, Resource: "unreal", Sandbox: sb, Name: "l0", Expect: 30 * time.Minute, Command: "true"})
	afterShortOver, _ := q.Submit(Spec{BoardID: 1, SessionID: 7, Resource: "unreal", Sandbox: sb, Name: "after-short-over", Expect: 3 * time.Minute, Command: holdShort})
	if got := q.List(Filter{Resource: "unreal", Active: true}); !slices.Equal(jobIDs(got), []int64{b0.ID, afterShortOver.ID, l0.ID}) {
		t.Fatalf("after 3m->7m overrun, order = %v, want next job still short ahead of long", jobIDs(got))
	}
	_, _ = q.Cancel(afterShortOver.ID)
	_, _ = q.Cancel(l0.ID)
	if err := os.WriteFile(release0, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wait(t, q, b0.ID)

	// 2. Stated 5m, took 25m (> ShortJobLimit): flagged overran_estimate AND
	// counts as long for matching future jobs, including after restart.
	tStart := base.Add(10 * time.Minute)
	cur.Store(tStart.UnixNano())
	release := filepath.Join(sb.Spec.Dir, "release1")
	hold := `while [ ! -f ` + shQuote(release) + ` ]; do sleep 0.02; done`
	gamer, err := q.Submit(Spec{
		BoardID: 1, SessionID: 9, Resource: "unreal", Sandbox: sb,
		Name: "gamer", Expect: 5 * time.Minute, Command: hold,
	})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "gamer running", func() bool {
		j, _ := q.Get(gamer.ID)
		return j.State == Running
	})
	cur.Store(tStart.Add(25 * time.Minute).UnixNano())
	if j, _ := q.Get(gamer.ID); !j.OverranEstimate || j.State != Running {
		t.Fatalf("at 25m gamer = %+v, want running and overran_estimate=true", j)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	done := wait(t, q, gamer.ID)
	if !done.OverranEstimate {
		t.Fatalf("finished gamer = %+v, want overran_estimate=true", done)
	}

	// Restart server from the same directory; overrun history must survive.
	q.Close()
	q2, err := Load(dir, &recBus{}, true)
	if err != nil {
		t.Fatal(err)
	}
	q2.now = now
	q2.Resume()
	t.Cleanup(func() { closeAndEndJobs(q2) })

	reloaded, ok := q2.Get(gamer.ID)
	if !ok || !reloaded.OverranEstimate {
		t.Fatalf("reloaded gamer = %+v, ok=%v, want overran_estimate=true", reloaded, ok)
	}

	release2 := filepath.Join(sb.Spec.Dir, "release2")
	hold2 := `while [ ! -f ` + shQuote(release2) + ` ]; do sleep 0.02; done`
	blocker, _ := q2.Submit(Spec{BoardID: 1, SessionID: 1, Resource: "unreal", Sandbox: sb, Command: hold2})
	longJob, _ := q2.Submit(Spec{BoardID: 1, SessionID: 2, Resource: "unreal", Sandbox: sb, Name: "long", Expect: 30 * time.Minute, Command: "true"})
	// Same command from another session -> counted as long.
	sameCmd, _ := q2.Submit(Spec{BoardID: 1, SessionID: 3, Resource: "unreal", Sandbox: sb, Name: "same-cmd", Expect: 5 * time.Minute, Command: hold})
	// Different command from same offending session -> counted as long.
	sameSess, _ := q2.Submit(Spec{BoardID: 1, SessionID: 9, Resource: "unreal", Sandbox: sb, Name: "same-sess", Expect: 5 * time.Minute, Command: "echo sneak"})
	// Unrelated session and command -> still short and passes!
	goodShort, _ := q2.Submit(Spec{BoardID: 1, SessionID: 4, Resource: "unreal", Sandbox: sb, Name: "good", Expect: 5 * time.Minute, Command: "echo quick"})

	got := q2.List(Filter{Resource: "unreal", Active: true})
	want := []int64{blocker.ID, goodShort.ID, longJob.ID, sameCmd.ID, sameSess.ID}
	if !slices.Equal(jobIDs(got), want) {
		t.Fatalf("after overrun+restart order = %v, want %v", jobIDs(got), want)
	}

	_, _ = q2.Cancel(sameCmd.ID)
	_, _ = q2.Cancel(sameSess.ID)
	_, _ = q2.Cancel(goodShort.ID)
	_, _ = q2.Cancel(longJob.ID)
	if err := os.WriteFile(release2, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wait(t, q2, blocker.ID)

	// 3. A following accurate run (stated 5m, took 4m) in the same session and
	// with the same command restores trust, both immediately and after restart.
	if err := os.Remove(release); err != nil {
		t.Fatal(err)
	}
	tRestore := tStart.Add(30 * time.Minute)
	cur.Store(tRestore.UnixNano())
	accurate, err := q2.Submit(Spec{
		BoardID: 1, SessionID: 9, Resource: "unreal", Sandbox: sb,
		Name: "accurate", Expect: 5 * time.Minute, Command: hold,
	})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "accurate running", func() bool {
		j, _ := q2.Get(accurate.ID)
		return j.State == Running
	})
	cur.Store(tRestore.Add(4 * time.Minute).UnixNano())
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	doneAccurate := wait(t, q2, accurate.ID)
	if doneAccurate.OverranEstimate {
		t.Fatalf("accurate job = %+v, want overran_estimate=false", doneAccurate)
	}

	// Verify restored priority before and after restart.
	q2.Close()
	q3, err := Load(dir, &recBus{}, true)
	if err != nil {
		t.Fatal(err)
	}
	q3.now = now
	q3.Resume()
	t.Cleanup(func() { closeAndEndJobs(q3) })

	release3 := filepath.Join(sb.Spec.Dir, "release3")
	hold3 := `while [ ! -f ` + shQuote(release3) + ` ]; do sleep 0.02; done`
	b3, _ := q3.Submit(Spec{BoardID: 1, SessionID: 1, Resource: "unreal", Sandbox: sb, Command: hold3})
	l3, _ := q3.Submit(Spec{BoardID: 1, SessionID: 2, Resource: "unreal", Sandbox: sb, Name: "l3", Expect: 30 * time.Minute, Command: "true"})
	restoredCmd, _ := q3.Submit(Spec{BoardID: 1, SessionID: 3, Resource: "unreal", Sandbox: sb, Name: "restored-cmd", Expect: 5 * time.Minute, Command: hold})
	restoredSess, _ := q3.Submit(Spec{BoardID: 1, SessionID: 9, Resource: "unreal", Sandbox: sb, Name: "restored-sess", Expect: 5 * time.Minute, Command: "echo back"})

	got3 := q3.List(Filter{Resource: "unreal", Active: true})
	want3 := []int64{b3.ID, restoredCmd.ID, restoredSess.ID, l3.ID}
	if !slices.Equal(jobIDs(got3), want3) {
		t.Fatalf("after accurate run+restart order = %v, want %v", jobIDs(got3), want3)
	}
	if err := os.WriteFile(release3, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range want3 {
		wait(t, q3, id)
	}
}

func TestPassCounterSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	sbSpec := sandbox.Spec{Direct: true, Dir: t.TempDir()}

	q, err := Load(dir, &recBus{}, true)
	if err != nil {
		t.Fatal(err)
	}
	q.now = func() time.Time { return now }
	// Hold resource with a memory gate while setting up queued jobs so we can
	// restart cleanly without relying on systemd user units.
	var avail atomic.Int64
	avail.Store(20 * gibBytes)
	q.memAvailable = func() (int64, error) { return avail.Load(), nil }
	q.Resume()

	sb := &sandbox.Sandbox{ID: "sbx-r", Spec: sbSpec}
	l1, err := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "l1", Expect: 30 * time.Minute, Command: "true"})
	if err != nil {
		t.Fatal(err)
	}
	wait(t, q, l1.ID)

	// Write a queued long job with PassedCount=1 and a queued short job directly
	// on disk, plus a spec for each, as if the server stopped after one pass.
	q.Close()
	q2, err := Load(dir, &recBus{}, true)
	if err != nil {
		t.Fatal(err)
	}
	q2.now = func() time.Time { return now }
	q2.memAvailable = func() (int64, error) { return 20 * gibBytes, nil }
	q2.mu.Lock()
	eLong := &entry{
		job: Job{
			ID: 10, BoardID: 1, Resource: "unreal", State: Queued, ExpectSec: 1800,
			PassedCount: 1, CreatedAt: now, Command: `echo long >> ` + shQuote(filepath.Join(sbSpec.Dir, "order")),
			Dir: sbSpec.Dir, TimeoutSec: 60, LogPath: q2.file(10, ".log"),
		},
		done: make(chan struct{}),
	}
	eShort := &entry{
		job: Job{
			ID: 11, BoardID: 1, Resource: "unreal", State: Queued, ExpectSec: 120,
			CreatedAt: now, Command: `echo short >> ` + shQuote(filepath.Join(sbSpec.Dir, "order")),
			Dir: sbSpec.Dir, TimeoutSec: 60, LogPath: q2.file(11, ".log"),
		},
		done: make(chan struct{}),
	}
	if err := q2.saveSpec(10, sbSpec); err != nil {
		t.Fatal(err)
	}
	if err := q2.saveSpec(11, sbSpec); err != nil {
		t.Fatal(err)
	}
	if err := q2.save(eLong); err != nil {
		t.Fatal(err)
	}
	if err := q2.save(eShort); err != nil {
		t.Fatal(err)
	}
	q2.mu.Unlock()
	q2.Close()

	// Reopen: PassedCount=1 loads, so eShort passes eLong once more (to 2).
	q3, err := Load(dir, &recBus{}, true)
	if err != nil {
		t.Fatal(err)
	}
	q3.now = func() time.Time { return now }
	q3.Resume()
	defer closeAndEndJobs(q3)
	if j := wait(t, q3, 11); j.State != Succeeded {
		t.Fatalf("short job = %+v", j)
	}
	if j := wait(t, q3, 10); j.State != Succeeded {
		t.Fatalf("long job = %+v", j)
	}
	gotLong, _ := q3.Get(10)
	if gotLong.PassedCount != 2 {
		t.Fatalf("after restart pass, long PassedCount = %d, want 2", gotLong.PassedCount)
	}
	order, _ := os.ReadFile(filepath.Join(sbSpec.Dir, "order"))
	if string(order) != "short\nlong\n" {
		t.Fatalf("order after restart (pass 1 -> 2) = %q, want short then long", string(order))
	}

	// Now verify PassedCount=2 persisted on disk prevents a 3rd pass across restart.
	q3.Close()
	q4, err := Load(dir, &recBus{}, true)
	if err != nil {
		t.Fatal(err)
	}
	q4.now = func() time.Time { return now }
	q4.mu.Lock()
	order2 := filepath.Join(sbSpec.Dir, "order2")
	eLong2 := &entry{
		job: Job{
			ID: 20, BoardID: 1, Resource: "unreal", State: Queued, ExpectSec: 1800,
			PassedCount: 2, CreatedAt: now, Command: `echo long >> ` + shQuote(order2),
			Dir: sbSpec.Dir, TimeoutSec: 60, LogPath: q4.file(20, ".log"),
		},
		done: make(chan struct{}),
	}
	eShort2 := &entry{
		job: Job{
			ID: 21, BoardID: 1, Resource: "unreal", State: Queued, ExpectSec: 120,
			CreatedAt: now, Command: `echo short >> ` + shQuote(order2),
			Dir: sbSpec.Dir, TimeoutSec: 60, LogPath: q4.file(21, ".log"),
		},
		done: make(chan struct{}),
	}
	_ = q4.saveSpec(20, sbSpec)
	_ = q4.saveSpec(21, sbSpec)
	_ = q4.save(eLong2)
	_ = q4.save(eShort2)
	q4.mu.Unlock()
	q4.Close()

	q5, err := Load(dir, &recBus{}, true)
	if err != nil {
		t.Fatal(err)
	}
	q5.now = func() time.Time { return now }
	q5.Resume()
	defer closeAndEndJobs(q5)
	wait(t, q5, 20)
	wait(t, q5, 21)
	gotOrder2, _ := os.ReadFile(order2)
	if string(gotOrder2) != "long\nshort\n" {
		t.Fatalf("order after restart (pass 2 protected) = %q, want long then short", string(gotOrder2))
	}
}

func TestShortJobRespectsMemoryGuard(t *testing.T) {
	q, sb := openManualQueue(t, t.TempDir(), nil)
	var avail atomic.Int64
	avail.Store(9 * gibBytes)
	q.memAvailable = func() (int64, error) { return avail.Load(), nil }
	q.memoryWaitPoll = 25 * time.Millisecond
	q.SetMemoryPolicy(MemoryPolicy{
		MinBytes: func(_ int64, resource string) int64 {
			if resource == "unreal" {
				return 12 * gibBytes
			}
			return 0
		},
	})

	// Case 1: long job already held for memory keeps the head and its timer.
	longHeld, err := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "long", Expect: 30 * time.Minute, Command: `echo long >> order1`})
	if err != nil {
		t.Fatal(err)
	}
	if longHeld.State != Queued || longHeld.Position != 0 || longHeld.MemoryWaitSince == nil {
		t.Fatalf("longHeld = %+v, want held at position 0", longHeld)
	}
	waitSince := *longHeld.MemoryWaitSince
	shortBehind, err := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "short", Expect: 2 * time.Minute, Command: `echo short >> order1`})
	if err != nil {
		t.Fatal(err)
	}
	if shortBehind.State != Queued || shortBehind.Position != 1 {
		t.Fatalf("shortBehind = %+v, want queued at position 1 behind memory-held head", shortBehind)
	}
	lhNow, _ := q.Get(longHeld.ID)
	if lhNow.PassedCount != 0 || lhNow.MemoryWaitSince == nil || !lhNow.MemoryWaitSince.Equal(waitSince) {
		t.Fatalf("memory-held head changed: %+v", lhNow)
	}

	avail.Store(12 * gibBytes)
	wait(t, q, longHeld.ID)
	wait(t, q, shortBehind.ID)
	order1, _ := os.ReadFile(filepath.Join(sb.Spec.Dir, "order1"))
	if string(order1) != "long\nshort\n" {
		t.Fatalf("order1 = %q, want long then short", string(order1))
	}

	// Case 2: short job becomes planned head while memory is low; it is held
	// for memory, does not consume a pass until it starts, and canceling it
	// leaves PassedCount at 0.
	release := filepath.Join(sb.Spec.Dir, "release")
	hold := `while [ ! -f ` + shQuote(release) + ` ]; do sleep 0.02; done`
	blocker, _ := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Command: hold})
	avail.Store(9 * gibBytes)
	l2, _ := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "l2", Expect: 30 * time.Minute, Command: `echo l2 >> order2`})
	s2, _ := q.Submit(Spec{BoardID: 1, Resource: "unreal", Sandbox: sb, Name: "s2", Expect: 2 * time.Minute, Command: `echo s2 >> order2`})
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wait(t, q, blocker.ID)

	eventually(t, "s2 held for memory at head", func() bool {
		j, _ := q.Get(s2.ID)
		return j.State == Queued && j.Position == 0 && strings.Contains(j.WaitReason, "waiting for memory:")
	})
	if l2View, _ := q.Get(l2.ID); l2View.PassedCount != 0 || l2View.Position != 1 {
		t.Fatalf("while s2 is memory-held, l2 = %+v, want PassedCount=0 Position=1", l2View)
	}

	// Cancel s2 before it starts; l2 must still have PassedCount=0.
	if _, err := q.Cancel(s2.ID); err != nil {
		t.Fatal(err)
	}
	if l2View, _ := q.Get(l2.ID); l2View.PassedCount != 0 {
		t.Fatalf("after canceling memory-held s2, l2 PassedCount = %d, want 0", l2View.PassedCount)
	}

	// Submit s3 while l2 is now memory-held; release memory and verify order.
	avail.Store(12 * gibBytes)
	wait(t, q, l2.ID)
	order2, _ := os.ReadFile(filepath.Join(sb.Spec.Dir, "order2"))
	if string(order2) != "l2\n" {
		t.Fatalf("order2 = %q, want l2", string(order2))
	}
}
