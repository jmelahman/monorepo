//go:build unix

package jobs

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// restartQueue closes q and opens its directory again, as a restarted server
// does. Detached jobs need systemd's user manager, so these tests are skipped
// without one.
func restartQueue(t *testing.T, q *Queue) *Queue {
	t.Helper()
	q.Close()
	q2, err := Open(q.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(q2.Close)
	return q2
}

func requireDetached(t *testing.T, q *Queue) {
	t.Helper()
	if !q.systemd {
		t.Skip("needs systemd user units")
	}
}

func awaitRunning(t *testing.T, q *Queue, id int64) {
	t.Helper()
	eventually(t, "job running", func() bool {
		j, _ := q.Get(id)
		return j.State == Running
	})
}

func TestRestartKeepsRunningJob(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	j, err := q.Submit(Spec{Sandbox: sb, Command: "sleep 2; echo survived"})
	if err != nil {
		t.Fatal(err)
	}
	awaitRunning(t, q, j.ID)

	q2 := restartQueue(t, q)
	if got, _ := q2.Get(j.ID); got.State != Running {
		t.Fatalf("after restart job = %+v, want running", got)
	}
	done := wait(t, q2, j.ID)
	if done.State != Succeeded || done.ExitCode == nil || *done.ExitCode != 0 {
		t.Fatalf("job = %+v, want succeeded", done)
	}
	log, _ := os.ReadFile(done.LogPath)
	if !strings.Contains(string(log), "survived") {
		t.Fatalf("log = %q", log)
	}
}

func TestRestartKeepsQueuedJobsInOrder(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	first, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal", Command: "sleep 2"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal", Command: "echo second"})
	if err != nil {
		t.Fatal(err)
	}
	awaitRunning(t, q, first.ID)

	q2 := restartQueue(t, q)
	if got, _ := q2.Get(second.ID); got.State != Queued {
		t.Fatalf("queued job after restart = %+v", got)
	}
	a := wait(t, q2, first.ID)
	b := wait(t, q2, second.ID)
	if b.State != Succeeded {
		t.Fatalf("second job = %+v", b)
	}
	if a.FinishedAt == nil || b.StartedAt == nil || b.StartedAt.Before(*a.FinishedAt) {
		t.Fatalf("second started before first finished: first %v, second %v", a.FinishedAt, b.StartedAt)
	}
}

func TestJobEndsWhileServerIsDown(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	j, err := q.Submit(Spec{Sandbox: sb, Command: "sleep 1; exit 3"})
	if err != nil {
		t.Fatal(err)
	}
	awaitRunning(t, q, j.ID)
	q.Close()
	eventually(t, "exit status recorded", func() bool {
		_, ok := readExit(q.file(j.ID, ".exit"))
		return ok
	})

	q2, err := Open(q.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(q2.Close)
	done := wait(t, q2, j.ID)
	if done.State != Failed || done.ExitCode == nil || *done.ExitCode != 3 {
		t.Fatalf("job = %+v, want failed with exit 3", done)
	}
}

func TestCancelAfterReattach(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	j, err := q.Submit(Spec{Sandbox: sb, Command: "sleep 60"})
	if err != nil {
		t.Fatal(err)
	}
	awaitRunning(t, q, j.ID)
	q2 := restartQueue(t, q)

	canceled := make(chan Job, 1)
	go func() {
		got, _ := q2.Cancel(j.ID)
		canceled <- got
	}()
	select {
	case got := <-canceled:
		if got.State != Canceled {
			t.Fatalf("job = %+v, want canceled", got)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("cancel did not stop the reattached job")
	}
}

func TestTimeoutAfterReattach(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	j, err := q.Submit(Spec{Sandbox: sb, Command: "sleep 60", Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	awaitRunning(t, q, j.ID)
	q2 := restartQueue(t, q)

	start := time.Now()
	done := wait(t, q2, j.ID)
	if done.State != TimedOut {
		t.Fatalf("job = %+v, want timed out", done)
	}
	if time.Since(start) > 15*time.Second {
		t.Fatalf("timeout took %s after reattach", time.Since(start))
	}
}

// A process that reuses the job's PID must not be taken for the job.
func TestReattachChecksProcessIdentity(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	j, err := q.Submit(Spec{Sandbox: sb, Command: "sleep 3"})
	if err != nil {
		t.Fatal(err)
	}
	awaitRunning(t, q, j.ID)
	q.Close()

	path := q.file(j.ID, ".json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rec record
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Run.PID == 0 {
		t.Fatal("record has no PID")
	}
	rec.Run.PIDStart++
	data, _ = json.Marshal(rec)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	q2, err := Open(q.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(q2.Close)
	done := wait(t, q2, j.ID)
	if done.State != Failed {
		t.Fatalf("job = %+v, want failed for a mismatched process", done)
	}
}

// A queued job keeps its sandbox across a restart, so it can still start.
func TestQueuedJobKeepsSandboxAcrossRestart(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	sb.Spec.Env = map[string]string{"KANBAN_TEST_MARK": "kept"}
	blocker, err := q.Submit(Spec{Sandbox: sb, Resource: "gpu", Command: "sleep 2"})
	if err != nil {
		t.Fatal(err)
	}
	awaitRunning(t, q, blocker.ID)
	waiting, err := q.Submit(Spec{Sandbox: sb, Resource: "gpu", Command: `printf '%s' "$KANBAN_TEST_MARK"`})
	if err != nil {
		t.Fatal(err)
	}
	q2 := restartQueue(t, q)
	done := wait(t, q2, waiting.ID)
	log, _ := os.ReadFile(done.LogPath)
	if done.State != Succeeded || string(log) != "kept" {
		t.Fatalf("job = %+v log %q, want the sandbox env", done, log)
	}
}
