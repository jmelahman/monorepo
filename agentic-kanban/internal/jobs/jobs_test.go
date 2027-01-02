//go:build unix

package jobs

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/testenv"
)

type recBus struct {
	mu     sync.Mutex
	events []Job
}

func (b *recBus) Publish(_ int64, typ string, data any) {
	if typ != EventType {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if j, ok := data.(Job); ok {
		b.events = append(b.events, j)
	}
}

// tempDir is a directory that a systemd user unit can also see. Units run
// outside the test's private /tmp, so job files must live under $HOME.
func tempDir(t *testing.T) string {
	t.Helper()
	base, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(base, "kanban-jobs-test-") //nolint:usetesting // units cannot see t.TempDir() under the private /tmp
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	return dir
}

// queueDir is a tempDir for a queue that may run detached jobs. Their units
// are removed before the directory is, once the queues have closed.
func queueDir(t *testing.T) string {
	t.Helper()
	dir := tempDir(t)
	t.Cleanup(func() { testenv.RemoveJobUnits(t, dir) })
	return dir
}

// closeAndEndJobs closes q without leaving detached jobs running after a
// failed test. A queue that is already closed left them to another one.
func closeAndEndJobs(q *Queue) {
	// A unit the manager can't be asked about counts as running for hours, and
	// Cancel would wait that long. Closing the queue releases it.
	giveUp := time.AfterFunc(killGrace+10*time.Second, q.Close)
	defer giveUp.Stop()
	q.mu.Lock()
	closed := q.closed
	q.mu.Unlock()
	if !closed {
		for _, j := range q.List(Filter{Active: true}) {
			_, _ = q.Cancel(j.ID)
		}
	}
	q.Close()
}

func open(t *testing.T) (*Queue, *recBus, *sandbox.Sandbox) {
	t.Helper()
	bus := &recBus{}
	q, err := Open(queueDir(t), bus)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeAndEndJobs(q) })
	sb := &sandbox.Sandbox{ID: "sbx-test", Spec: sandbox.Spec{Direct: true, Dir: tempDir(t)}}
	return q, bus, sb
}

func wait(t *testing.T, q *Queue, id int64) Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	j, err := q.Wait(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !j.State.Done() {
		t.Fatalf("job %d still %s", id, j.State)
	}
	return j
}

// eventually polls cond until it holds.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestJobRunsAndCollectsArtifacts(t *testing.T) {
	q, bus, sb := open(t)
	j, err := q.Submit(Spec{
		BoardID: 7, SessionID: 3, Sandbox: sb,
		Command:   `echo "out $KANBAN_JOB_ID"; echo err >&2; mkdir shots && touch shots/a.png shots/b.png shots/c.txt`,
		Artifacts: []string{"shots/*.png"},
	})
	if err != nil {
		t.Fatal(err)
	}
	j = wait(t, q, j.ID)
	if j.State != Succeeded || j.ExitCode == nil || *j.ExitCode != 0 {
		t.Fatalf("job = %+v", j)
	}
	log, _ := os.ReadFile(j.LogPath)
	if got := string(log); !strings.Contains(got, "out 1\n") || !strings.Contains(got, "err\n") {
		t.Fatalf("log = %q", got)
	}
	want := []string{filepath.Join(sb.Spec.Dir, "shots/a.png"), filepath.Join(sb.Spec.Dir, "shots/b.png")}
	if strings.Join(j.Outputs, ",") != strings.Join(want, ",") {
		t.Fatalf("outputs = %v, want %v", j.Outputs, want)
	}
	bus.mu.Lock()
	defer bus.mu.Unlock()
	states := make([]string, 0, len(bus.events))
	for _, e := range bus.events {
		states = append(states, string(e.State))
	}
	if got := strings.Join(states, ","); got != "queued,running,succeeded" {
		t.Fatalf("events = %s", got)
	}
}

func TestJobsOnOneResourceRunInOrder(t *testing.T) {
	q, _, sb := open(t)
	release := filepath.Join(sb.Spec.Dir, "release")
	first, err := q.Submit(Spec{Sandbox: sb, Resource: "unreal",
		Command: testenv.WaitForFileShell(release) + `; echo first >> order`})
	if err != nil {
		t.Fatal(err)
	}
	second, _ := q.Submit(Spec{Sandbox: sb, Resource: "unreal", Command: `echo second >> order`})
	free, _ := q.Submit(Spec{Sandbox: sb, Command: `echo free`})

	// A job on no resource doesn't wait for the busy one.
	if j := wait(t, q, free.ID); j.State != Succeeded {
		t.Fatalf("free job = %+v", j)
	}
	if j, _ := q.Get(second.ID); j.State != Queued || j.Position != 1 {
		t.Fatalf("second = %s at %d, want queued at 1", j.State, j.Position)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wait(t, q, first.ID)
	if j := wait(t, q, second.ID); j.State != Succeeded {
		t.Fatalf("second = %+v", j)
	}
	order, _ := os.ReadFile(filepath.Join(sb.Spec.Dir, "order"))
	if string(order) != "first\nsecond\n" {
		t.Fatalf("order = %q", order)
	}
}

func TestJobFailsWithItsExitCode(t *testing.T) {
	q, _, sb := open(t)
	j, _ := q.Submit(Spec{Sandbox: sb, Command: "exit 3"})
	j = wait(t, q, j.ID)
	if j.State != Failed || j.ExitCode == nil || *j.ExitCode != 3 {
		t.Fatalf("job = %+v", j)
	}
}

func TestJobTimesOut(t *testing.T) {
	q, _, sb := open(t)
	pidFile := filepath.Join(sb.Spec.Dir, "pid")
	j, _ := q.Submit(Spec{Sandbox: sb, Timeout: time.Second, Command: `sleep 60 & echo $! > pid; wait`})
	j = wait(t, q, j.ID)
	if j.State != TimedOut || !strings.Contains(j.Error, "time limit") {
		t.Fatalf("job = %+v", j)
	}
	// The child it started went with it.
	pid, _ := os.ReadFile(pidFile)
	eventually(t, "the job's child to exit", func() bool {
		_, err := os.Stat("/proc/" + strings.TrimSpace(string(pid)))
		return os.IsNotExist(err)
	})
}

func TestCancel(t *testing.T) {
	q, _, sb := open(t)
	running, _ := q.Submit(Spec{Sandbox: sb, Resource: "r", Command: "sleep 60"})
	queued, _ := q.Submit(Spec{Sandbox: sb, Resource: "r", Command: "echo never"})
	eventually(t, "the first job to start", func() bool { j, _ := q.Get(running.ID); return j.State == Running })

	if j, err := q.Cancel(queued.ID); err != nil || j.State != Canceled {
		t.Fatalf("cancel queued = %+v, %v", j, err)
	}
	if j, err := q.Cancel(running.ID); err != nil || j.State != Canceled {
		t.Fatalf("cancel running = %+v, %v", j, err)
	}
	if j, _ := q.Cancel(running.ID); j.State != Canceled {
		t.Fatalf("second cancel changed the job: %+v", j)
	}
}

func TestStallIsFlaggedNotKilled(t *testing.T) {
	q, _, sb := open(t)
	j, _ := q.Submit(Spec{Sandbox: sb, Stall: time.Second, Command: "echo started; sleep 60"})
	eventually(t, "the stall flag", func() bool { j, _ := q.Get(j.ID); return j.Stalled })
	if got, _ := q.Get(j.ID); got.State != Running {
		t.Fatalf("stalled job is %s, want still running", got.State)
	}
	if got, _ := q.Cancel(j.ID); got.Stalled {
		t.Fatal("a finished job still says stalled")
	}
}

func TestReopenFailsUnfinishedJobs(t *testing.T) {
	dir := queueDir(t)
	q, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	sb := &sandbox.Sandbox{Spec: sandbox.Spec{Direct: true, Dir: tempDir(t)}}
	done, _ := q.Submit(Spec{Sandbox: sb, Command: "true"})
	wait(t, q, done.ID)
	// Leave a job file claiming to run, as a crashed server would.
	j, _ := q.Get(done.ID)
	j.ID, j.State, j.ExitCode, j.FinishedAt = 2, Running, nil, nil
	if err := q.save(&entry{job: j}); err != nil {
		t.Fatal(err)
	}

	q2, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := q2.Get(2); got.State != Failed || !strings.Contains(got.Error, "restarted") {
		t.Fatalf("job 2 = %+v", got)
	}
	if got, _ := q2.Get(1); got.State != Succeeded {
		t.Fatalf("job 1 = %+v", got)
	}
	next, _ := q2.Submit(Spec{Sandbox: sb, Command: "true"})
	if next.ID != 3 {
		t.Fatalf("next id = %d, want 3", next.ID)
	}
	wait(t, q2, next.ID)
}

func TestFinishPrunesFinishedJobsAtRuntime(t *testing.T) {
	q, _, _ := open(t)
	q.mu.Lock()
	q.nextID = keep + 2
	for id := int64(1); id <= keep+1; id++ {
		e := &entry{
			job: Job{
				ID: id, State: Queued, Command: "true", Dir: tempDir(t),
				LogPath: filepath.Join(q.dir, strconv.FormatInt(id, 10)+".log"),
			},
			done: make(chan struct{}),
		}
		q.jobs[id] = e
		q.finish(e, Succeeded, nil, "")
	}
	nextID := q.nextID
	q.mu.Unlock()

	if nextID != keep+2 {
		t.Fatalf("nextID = %d, want %d", nextID, keep+2)
	}
	if j, ok := q.Get(1); ok {
		t.Fatalf("oldest finished job still in memory: %+v", j)
	}
	if _, err := os.Stat(filepath.Join(q.dir, "1.json")); !os.IsNotExist(err) {
		t.Fatalf("oldest finished job file still exists (err=%v)", err)
	}
	if j, ok := q.Get(keep + 1); !ok || j.State != Succeeded {
		t.Fatalf("newest finished job = %+v, %v; want succeeded", j, ok)
	}
	q.mu.Lock()
	count := len(q.jobs)
	q.mu.Unlock()
	if count != keep {
		t.Fatalf("retained jobs = %d, want %d", count, keep)
	}
}

func TestRetentionAcrossResources(t *testing.T) {
	q, _, _ := open(t)
	q.mu.Lock()
	slow := &entry{job: Job{ID: 1, Resource: "gpu", State: Running}, done: make(chan struct{})}
	q.jobs[1] = slow
	for id := int64(2); id <= keep+1; id++ {
		finished := time.Unix(id, 0)
		done := make(chan struct{})
		close(done)
		q.jobs[id] = &entry{job: Job{ID: id, Resource: "cpu", State: Succeeded, FinishedAt: &finished}, done: done}
	}
	q.finish(slow, Succeeded, nil, "")
	q.mu.Unlock()
	if j, ok := q.Get(1); !ok || j.State != Succeeded {
		t.Errorf("last completion missing: %+v", j)
	}
	if _, ok := q.Get(2); ok {
		t.Error("oldest completion retained")
	}
	if _, err := os.Stat(filepath.Join(q.dir, "1.json")); err != nil {
		t.Error(err)
	}
}

func TestWaitAndCancelAfterEviction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q, _, _ := open(t)
		e := &entry{job: Job{ID: 1, State: Running}, done: make(chan struct{})}
		requested := make(chan syscall.Signal, 2)
		e.signal = func(sig syscall.Signal) { requested <- sig }
		q.jobs[1] = e
		results := make(chan Job, 2)
		go func() {
			j, err := q.Wait(t.Context(), 1)
			if err != nil {
				t.Error(err)
			}
			results <- j
		}()
		go func() {
			j, err := q.Cancel(1)
			if err != nil {
				t.Error(err)
			}
			results <- j
		}()
		synctest.Wait()
		q.mu.Lock()
		<-requested
		q.finish(e, Canceled, nil, "")
		// Evict before either caller can reacquire the lock.
		delete(q.jobs, 1)
		q.mu.Unlock()
		for range 2 {
			if j := <-results; j.ID != 1 || j.State != Canceled || j.FinishedAt == nil {
				t.Errorf("lost final job: %+v", j)
			}
		}
	})
}

func TestSubmitValidates(t *testing.T) {
	q, _, sb := open(t)
	for name, s := range map[string]Spec{
		"no command":  {Sandbox: sb},
		"no sandbox":  {Command: "true"},
		"long limit":  {Sandbox: sb, Command: "true", Timeout: 48 * time.Hour},
		"bad pattern": {Sandbox: sb, Command: "true", Artifacts: []string{"["}},
	} {
		if _, err := q.Submit(s); err == nil {
			t.Errorf("%s: Submit succeeded", name)
		}
	}
}

func TestJobPathIncludesCLIBinDirAndSurvivesLoginShell(t *testing.T) {
	// Use tempDir so a detached systemd --user unit can see the fake kanban binary too.
	cliDir := tempDir(t)
	cliBin := filepath.Join(cliDir, "kanban")
	if err := os.WriteFile(cliBin, []byte("#!/bin/sh\necho from-test-cli\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	earlyDir := tempDir(t)
	var baseParts []string
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if _, err := os.Stat(filepath.Join(p, "kanban")); err == nil {
			continue
		}
		baseParts = append(baseParts, p)
	}
	basePath := strings.Join(baseParts, string(os.PathListSeparator))
	t.Setenv("PATH", cliDir+string(os.PathListSeparator)+basePath)
	t.Setenv("__NIXOS_SET_ENVIRONMENT_DONE", "")

	q, _, sb := open(t)
	// Submit with a job PATH that omits cliDir and puts earlyDir first, and with
	// a bare Spec.Env so the job path must be populated by the shared helper.
	j, err := q.Submit(Spec{
		BoardID: 1, SessionID: 1, Sandbox: sb,
		Env:     []string{"PATH=" + earlyDir + string(os.PathListSeparator) + basePath},
		Command: `bash -lc 'printf "%s\n%s\n" "$(command -v kanban)" "$PATH"'`,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := wait(t, q, j.ID)
	logBytes, err := os.ReadFile(done.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	if done.State != Succeeded {
		t.Fatalf("job state = %s (err=%q), log:\n%s", done.State, done.Error, logBytes)
	}
	lines := strings.SplitN(strings.TrimSpace(string(logBytes)), "\n", 2)
	if len(lines) != 2 {
		t.Fatalf("unexpected job output: %q", string(logBytes))
	}
	if lines[0] != cliBin {
		t.Fatalf("job bash -lc command -v kanban = %q, want %q (PATH=%q)", lines[0], cliBin, lines[1])
	}
	parts := filepath.SplitList(lines[1])
	cliIdx, earlyIdx, count := -1, -1, 0
	for i, p := range parts {
		cp := filepath.Clean(p)
		if cp == filepath.Clean(cliDir) {
			if cliIdx == -1 {
				cliIdx = i
			}
			count++
		}
		if cp == filepath.Clean(earlyDir) && earlyIdx == -1 {
			earlyIdx = i
		}
	}
	if count != 1 {
		t.Fatalf("job PATH contains %q %d times, want 1: %q", cliDir, count, lines[1])
	}
	if earlyIdx == -1 || cliIdx < earlyIdx {
		t.Fatalf("job PATH cliDir index %d shadowed earlier %q index %d: %q", cliIdx, earlyDir, earlyIdx, lines[1])
	}
}

func TestJobEnvCarriesPrekAllowNoConfig(t *testing.T) {
	// The user's global prek hooksPath must not fail commits in the throwaway
	// repositories a job creates, so every job's environment carries
	// PREK_ALLOW_NO_CONFIG=1. Run it through a real login shell so /etc/profile
	// cannot drop it, and check an explicit job Env still overrides it.
	q, _, sb := open(t)

	j, err := q.Submit(Spec{
		BoardID: 1, SessionID: 1, Sandbox: sb,
		Command: `bash -lc 'printf "%s" "$PREK_ALLOW_NO_CONFIG"'`,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := wait(t, q, j.ID)
	if done.State != Succeeded {
		logBytes, _ := os.ReadFile(done.LogPath)
		t.Fatalf("job state = %s (err=%q), log:\n%s", done.State, done.Error, logBytes)
	}
	logBytes, err := os.ReadFile(done.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(logBytes)); got != "1" {
		t.Fatalf("job PREK_ALLOW_NO_CONFIG = %q, want 1", got)
	}

	custom, err := q.Submit(Spec{
		BoardID: 1, SessionID: 1, Sandbox: sb,
		Env:     []string{"PREK_ALLOW_NO_CONFIG=0"},
		Command: `printf "%s" "$PREK_ALLOW_NO_CONFIG"`,
	})
	if err != nil {
		t.Fatal(err)
	}
	done = wait(t, q, custom.ID)
	if done.State != Succeeded {
		logBytes, _ := os.ReadFile(done.LogPath)
		t.Fatalf("custom job state = %s (err=%q), log:\n%s", done.State, done.Error, logBytes)
	}
	logBytes, err = os.ReadFile(done.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(logBytes)); got != "0" {
		t.Fatalf("job with explicit PREK_ALLOW_NO_CONFIG = %q, want 0", got)
	}
}
