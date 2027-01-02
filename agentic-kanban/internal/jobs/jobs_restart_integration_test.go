//go:build unix

package jobs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/sandbox"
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
	t.Cleanup(func() { closeAndEndJobs(q2) })
	return q2
}

func requireDetached(t *testing.T, q *Queue) {
	t.Helper()
	if !q.systemd {
		t.Skip("needs systemd user units, and the user manager doesn't answer here (it can't from a session sandbox); run on the host")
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

// A process that reuses the job's PID must not be taken for the job. The unit
// is gone here, and the PID on record belongs to this test.
func TestReattachRejectsReusedPID(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	j, err := q.Submit(Spec{Sandbox: sb, Command: "sleep 1"})
	if err != nil {
		t.Fatal(err)
	}
	awaitRunning(t, q, j.ID)
	q.Close()
	eventually(t, "exit status recorded", func() bool {
		_, ok := readExit(q.file(j.ID, ".exit"))
		return ok
	})
	if err := os.Remove(q.file(j.ID, ".exit")); err != nil {
		t.Fatal(err)
	}
	editRecord(t, q, j.ID, func(r *record) {
		r.Run.PID, r.Run.PIDStart = os.Getpid(), ProcStartTime(os.Getpid())
	})

	q2 := restartQueue(t, q)
	if done := wait(t, q2, j.ID); done.State != Failed {
		t.Fatalf("job = %+v, want failed for another process's PID", done)
	}
}

// A unit from before a reboot is gone, whatever its PID or name match now.
func TestReattachRejectsEarlierBoot(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	j, err := q.Submit(Spec{Sandbox: sb, Command: "sleep 2"})
	if err != nil {
		t.Fatal(err)
	}
	awaitRunning(t, q, j.ID)
	q.Close()
	editRecord(t, q, j.ID, func(r *record) { r.Run.BootID = "an-earlier-boot" })

	q2 := restartQueue(t, q)
	if done := wait(t, q2, j.ID); done.State != Failed {
		t.Fatalf("job = %+v, want failed after a reboot", done)
	}
}

// An ephemeral queue's directory goes away with the server, so its jobs must
// end with it rather than run on unwatched.
func TestEphemeralQueueCancelsJobsOnClose(t *testing.T) {
	q, err := Load(t.TempDir(), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	q.Resume()
	sb := &sandbox.Sandbox{Spec: sandbox.Spec{Direct: true, Dir: t.TempDir()}}
	j, err := q.Submit(Spec{Sandbox: sb, Command: "sleep 60"})
	if err != nil {
		t.Fatal(err)
	}
	awaitRunning(t, q, j.ID)
	q.Close()
	if got, _ := q.Get(j.ID); got.State != Canceled {
		t.Fatalf("job = %+v, want canceled", got)
	}
}

// The environment can hold board secrets: a running job must not leave it on
// disk.
func TestRunningJobLeavesNoSecretsOnDisk(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	sb.Spec.Env = map[string]string{"TOKEN": "hunter2secret"}
	j, err := q.Submit(Spec{Sandbox: sb, Command: "echo up; sleep 60"})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "job output", func() bool {
		log, _ := os.ReadFile(j.LogPath)
		return string(log) == "up\n"
	})
	files, err := os.ReadDir(q.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(q.dir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "hunter2secret") {
			t.Errorf("%s holds the job's secret", f.Name())
		}
	}
	if _, err := q.Cancel(j.ID); err != nil {
		t.Fatal(err)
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

// Canceling a job that shuts down slowly must not hand its resource to the
// next job until every process of the first is gone.
func TestCancelHoldsResourceUntilProcessesEnd(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	slow, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal",
		Command: `trap 'sleep 2; echo saved > saved; exit 9' TERM; echo ready; while :; do sleep 0.1; done`})
	if err != nil {
		t.Fatal(err)
	}
	next, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal", Command: "cat saved"})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "trap installed", func() bool {
		log, _ := os.ReadFile(slow.LogPath)
		return strings.Contains(string(log), "ready")
	})
	got, err := q.Cancel(slow.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != Canceled || got.ExitCode == nil || *got.ExitCode != 9 {
		t.Errorf("job = %+v, want canceled with its own exit code 9", got)
	}
	if done := wait(t, q, next.ID); done.State != Succeeded {
		t.Errorf("next job = %+v, want it to see the first one's shutdown finished", done)
	}
}

// The server can die between launching a unit and recording its PID. The job
// must be found again, not started twice or given up on while it runs.
func TestReattachWithoutRecordedPID(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	j, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal", Command: "echo ran; sleep 2"})
	if err != nil {
		t.Fatal(err)
	}
	awaitRunning(t, q, j.ID)
	q.Close()
	editRecord(t, q, j.ID, func(r *record) { r.Run.PID, r.Run.PIDStart = 0, 0 })

	q2 := restartQueue(t, q)
	done := wait(t, q2, j.ID)
	log, _ := os.ReadFile(done.LogPath)
	if done.State != Succeeded || string(log) != "ran\n" {
		t.Fatalf("job = %+v log %q, want one successful run", done, log)
	}
}

// editRecord changes a job's file on disk, as if the server had died there.
func editRecord(t *testing.T, q *Queue, id int64, edit func(*record)) {
	t.Helper()
	data, err := os.ReadFile(q.file(id, ".json"))
	if err != nil {
		t.Fatal(err)
	}
	var rec record
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatal(err)
	}
	edit(&rec)
	if data, err = json.Marshal(rec); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(q.file(id, ".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A job that finished in time keeps its result, even when the server comes
// back only after the time limit would have run out.
func TestJobEndedInTimeIsNotTimedOutByLateRestart(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	j, err := q.Submit(Spec{Sandbox: sb, Command: "sleep 0.5", Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	awaitRunning(t, q, j.ID)
	q.Close()
	eventually(t, "exit status recorded", func() bool {
		_, ok := readExit(q.file(j.ID, ".exit"))
		return ok
	})
	editRecord(t, q, j.ID, func(r *record) {
		started := r.StartedAt.Add(-time.Hour)
		r.StartedAt = &started
	})

	q2 := restartQueue(t, q)
	if done := wait(t, q2, j.ID); done.State != Succeeded {
		t.Fatalf("job = %+v, want succeeded", done)
	}
}

// cleanupRecorder collects the worktrees a queue asked to have removed.
type cleanupRecorder struct {
	mu   sync.Mutex
	seen []WorktreeCleanup
}

func (r *cleanupRecorder) record(c WorktreeCleanup) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen = append(r.seen, c)
}

func (r *cleanupRecorder) wantOnce(t *testing.T, want WorktreeCleanup) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.seen) != 1 || r.seen[0] != want {
		t.Fatalf("cleaned = %+v, want [%+v]", r.seen, want)
	}
}

var checkout = WorktreeCleanup{RepoPath: "/repo", Worktree: "/tmp/wt", ParentDir: "/tmp/parent"}

func TestDetachedJobRunsCleanup(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	var rec cleanupRecorder
	q.SetCleanup(rec.record)
	j, err := q.Submit(Spec{Sandbox: sb, Command: "true", Cleanup: &checkout})
	if err != nil {
		t.Fatal(err)
	}
	if done := wait(t, q, j.ID); done.State != Succeeded {
		t.Fatalf("job = %+v, want succeeded", done)
	}
	rec.wantOnce(t, checkout)
}

func TestRestartedDetachedJobRunsCleanup(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	var rec cleanupRecorder
	q.SetCleanup(rec.record)
	j, err := q.Submit(Spec{Sandbox: sb, Command: "sleep 2", Cleanup: &checkout})
	if err != nil {
		t.Fatal(err)
	}
	q.Close()

	q2, err := Load(q.dir, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeAndEndJobs(q2) })
	q2.SetCleanup(rec.record)
	q2.Resume()
	if got, _ := q2.Get(j.ID); got.State != Running {
		t.Fatalf("after restart job = %+v, want running", got)
	}
	if done := wait(t, q2, j.ID); done.State != Succeeded {
		t.Fatalf("job = %+v, want succeeded", done)
	}
	rec.wantOnce(t, checkout)
}

func TestFailedUnitStartRunsCleanup(t *testing.T) {
	q, _, sb := open(t)
	requireDetached(t, q)
	var rec cleanupRecorder
	q.SetCleanup(rec.record)
	// A systemd-run that always fails, so no unit is ever launched.
	q.systemdRun = "false"
	j, err := q.Submit(Spec{Sandbox: sb, Command: "true", Cleanup: &checkout})
	if err != nil {
		t.Fatal(err)
	}
	if j.State != Failed || !strings.Contains(j.Error, "start unit") {
		t.Fatalf("job = %+v, want a failed unit start", j)
	}
	rec.wantOnce(t, checkout)
}
