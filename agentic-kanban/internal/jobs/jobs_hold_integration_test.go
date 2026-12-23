//go:build unix

package jobs

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/sandbox"
)

// ticker prints 30 lines over about 3s of running time.
const ticker = `i=0; while [ $i -lt 30 ]; do echo tick; i=$((i+1)); sleep 0.1; done`

// holder starts a process to hold a resource with, and returns its PID and a
// func that ends it. The process stays a zombie, which must not hold.
func holder(t *testing.T) (int, func()) {
	t.Helper()
	cmd := exec.Command("sleep", "120")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd.Process.Pid, func() { _ = cmd.Process.Kill() }
}

func logSize(t *testing.T, j Job) int64 {
	t.Helper()
	info, err := os.Stat(j.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

// assertStill fails if j writes to its log, which a frozen job can't.
func assertStill(t *testing.T, j Job) {
	t.Helper()
	before := logSize(t, j)
	time.Sleep(500 * time.Millisecond)
	if after := logSize(t, j); after != before {
		t.Fatalf("job %d wrote %d bytes while frozen", j.ID, after-before)
	}
}

func submit(t *testing.T, q *Queue, s Spec) Job {
	t.Helper()
	j, err := q.Submit(s)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func get(t *testing.T, q *Queue, id int64) Job {
	t.Helper()
	j, ok := q.Get(id)
	if !ok {
		t.Fatalf("job %d not found", id)
	}
	return j
}

func hold(t *testing.T, q *Queue, pid int) {
	t.Helper()
	if _, err := q.Hold("unreal", pid, 0); err != nil {
		t.Fatal(err)
	}
}

// bothRunners runs a test against detached units and against children.
func bothRunners(t *testing.T, test func(t *testing.T, q *Queue, sb *sandbox.Sandbox)) {
	t.Helper()
	t.Run("unit", func(t *testing.T) {
		q, _, sb := open(t)
		requireDetached(t, q)
		test(t, q, sb)
	})
	t.Run("child", func(t *testing.T) {
		q, _, sb := openEphemeral(t)
		test(t, q, sb)
	})
}

func TestHeldResourceStartsNothing(t *testing.T) {
	q, _, sb := openEphemeral(t)
	pid, end := holder(t)
	hold(t, q, pid)

	j := submit(t, q, Spec{Sandbox: sb, Resource: "unreal", Command: "true"})
	if j.State != Queued || j.WaitReason != HoldReason {
		t.Fatalf("job = %s %q, want queued waiting for the hold", j.State, j.WaitReason)
	}
	other := submit(t, q, Spec{Sandbox: sb, Resource: "disk", Command: "true"})
	wait(t, q, other.ID)
	if got := get(t, q, j.ID); got.State != Queued {
		t.Fatalf("held job is %s", got.State)
	}

	end()
	if got := wait(t, q, j.ID); got.State != Succeeded || got.WaitReason != "" {
		t.Fatalf("after the holder ended, job = %s %q %q", got.State, got.Error, got.WaitReason)
	}
}

func TestHoldFreezesAndStopsClocks(t *testing.T) {
	bothRunners(t, func(t *testing.T, q *Queue, sb *sandbox.Sandbox) {
		overruns := make(chan Overrun, 1)
		q.SetOverrunNotice(func(o Overrun) { overruns <- o })
		pid, end := holder(t)

		j := submit(t, q, Spec{Sandbox: sb, Resource: "unreal", Command: ticker, Timeout: 5 * time.Second, Stall: time.Second, Expect: 3 * time.Second})
		next := submit(t, q, Spec{Sandbox: sb, Resource: "unreal", Command: "true"})
		eventually(t, "output", func() bool { return logSize(t, j) > 0 })
		hold(t, q, pid)
		j = get(t, q, j.ID)
		if j.State != Running || j.FrozenAt == nil || j.WaitReason != HoldReason {
			t.Fatalf("job = %s frozen %v %q, want frozen", j.State, j.FrozenAt, j.WaitReason)
		}
		if got := get(t, q, next.ID); got.WaitReason != HoldReason {
			t.Fatalf("queued job waits for %q", got.WaitReason)
		}
		assertStill(t, j)
		// Past the time limit, the stall limit and the overrun notice.
		time.Sleep(5500 * time.Millisecond)
		if got := get(t, q, j.ID); got.State != Running || got.Stalled || got.OverranEstimate {
			t.Fatalf("frozen job = %s stalled=%v overran=%v", got.State, got.Stalled, got.OverranEstimate)
		}
		select {
		case o := <-overruns:
			t.Fatalf("overrun notice for a frozen job: %+v", o)
		default:
		}

		end()
		got := wait(t, q, j.ID)
		if got.State != Succeeded || got.FrozenAt != nil || got.FrozenMS < 5500 || got.OverranEstimate {
			t.Fatalf("job = %s %q frozen %v %dms overran=%v", got.State, got.Error, got.FrozenAt, got.FrozenMS, got.OverranEstimate)
		}
		if n := strings.Count(readLog(t, got), "tick"); n != 30 {
			t.Fatalf("job printed %d of 30 lines", n)
		}
		wait(t, q, next.ID)
	})
}

func TestTimeLimitCountsAfterThaw(t *testing.T) {
	bothRunners(t, func(t *testing.T, q *Queue, sb *sandbox.Sandbox) {
		pid, _ := holder(t)
		j := submit(t, q, Spec{Sandbox: sb, Resource: "unreal", Command: "sleep 60", Timeout: 2 * time.Second})
		hold(t, q, pid)
		time.Sleep(2500 * time.Millisecond)
		if n, err := q.Release("unreal"); err != nil || n != 1 {
			t.Fatalf("release = %d, %v", n, err)
		}
		if got := wait(t, q, j.ID); got.State != TimedOut {
			t.Fatalf("job = %s %q, want timed out", got.State, got.Error)
		}
	})
}

func TestCancelFrozenJobLetsItCleanUp(t *testing.T) {
	bothRunners(t, func(t *testing.T, q *Queue, sb *sandbox.Sandbox) {
		pid, _ := holder(t)
		j := submit(t, q, Spec{Sandbox: sb, Resource: "unreal", Command: `trap 'echo cleaned; exit 1' TERM; echo ready; while :; do sleep 0.1; done`})
		eventually(t, "output", func() bool { return logSize(t, j) > 0 })
		hold(t, q, pid)
		start := time.Now()
		got, err := q.Cancel(j.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != Canceled || !strings.Contains(readLog(t, got), "cleaned") || time.Since(start) >= killGrace {
			t.Fatalf("job = %s after %s, log %q", got.State, time.Since(start), readLog(t, got))
		}
	})
}

func TestHoldSurvivesRestart(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	pid, end := holder(t)
	j := submit(t, q, Spec{Sandbox: sb, Resource: "unreal", Command: ticker, Timeout: 5 * time.Second})
	eventually(t, "output", func() bool { return logSize(t, j) > 0 })
	hold(t, q, pid)
	next := submit(t, q, Spec{Sandbox: sb, Resource: "unreal", Command: "true"})

	q = restartQueue(t, q)
	if got := get(t, q, j.ID); got.State != Running || got.FrozenAt == nil {
		t.Fatalf("after restart, job = %s frozen %v", got.State, got.FrozenAt)
	}
	if got := get(t, q, next.ID); got.State != Queued || got.WaitReason != HoldReason {
		t.Fatalf("after restart, queued job = %s %q", got.State, got.WaitReason)
	}
	assertStill(t, j)

	// The holder ends while no server is there to see it.
	q.Close()
	end()
	time.Sleep(5 * time.Second)
	q = restartQueue(t, q)
	if got := wait(t, q, j.ID); got.State != Succeeded || got.FrozenMS < 5000 {
		t.Fatalf("job = %s %q frozen %dms", got.State, got.Error, got.FrozenMS)
	}
	wait(t, q, next.ID)
}

func TestHoldNeedsARunningProcess(t *testing.T) {
	q, _, _ := openEphemeral(t)
	pid, _ := holder(t)
	for name, try := range map[string]func() (Hold, error){
		"no resource":      func() (Hold, error) { return q.Hold("", pid, 0) },
		"init":             func() (Hold, error) { return q.Hold("unreal", 1, 0) },
		"no such process":  func() (Hold, error) { return q.Hold("unreal", 1<<30, 0) },
		"another's number": func() (Hold, error) { return q.Hold("unreal", pid, 1) },
	} {
		if h, err := try(); err == nil {
			t.Errorf("%s: held %+v", name, h)
		}
	}
}

func readLog(t *testing.T, j Job) string {
	t.Helper()
	data, err := os.ReadFile(j.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
