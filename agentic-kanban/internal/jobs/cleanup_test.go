package jobs

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/sandbox"
)

func TestQueueCleanupRunsOnFinishAndRestart(t *testing.T) {
	dir := t.TempDir()
	q, err := Load(dir, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	var (
		mu      sync.Mutex
		cleaned []WorktreeCleanup
	)
	q.SetCleanup(func(c WorktreeCleanup) {
		mu.Lock()
		cleaned = append(cleaned, c)
		mu.Unlock()
	})
	q.Resume()
	defer q.Close()

	// Succeeding job runs cleanup before Done.
	target := WorktreeCleanup{RepoPath: "/repo", Worktree: "/tmp/wt1", ParentDir: "/tmp/p1"}
	j, err := q.Submit(Spec{
		Name:    "ok",
		Command: "true",
		Sandbox: &sandbox.Sandbox{ID: "s1", Spec: sandbox.Spec{Dir: t.TempDir(), Direct: true}},
		Cleanup: &target,
	})
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, q, j.ID)
	mu.Lock()
	if len(cleaned) != 1 || cleaned[0] != target {
		t.Fatalf("cleaned after pass = %+v, want [%+v]", cleaned, target)
	}
	mu.Unlock()

	// Failing job runs cleanup before Done.
	target2 := WorktreeCleanup{RepoPath: "/repo", Worktree: "/tmp/wt2", ParentDir: "/tmp/p2"}
	j2, err := q.Submit(Spec{
		Name:    "fail",
		Command: "exit 3",
		Sandbox: &sandbox.Sandbox{ID: "s2", Spec: sandbox.Spec{Dir: t.TempDir(), Direct: true}},
		Cleanup: &target2,
	})
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, q, j2.ID)
	mu.Lock()
	if len(cleaned) != 2 || cleaned[1] != target2 {
		t.Fatalf("cleaned after fail = %+v, want %+v", cleaned, target2)
	}
	mu.Unlock()

	// Simulate a non-systemd job left running across a server restart.
	restartDir := t.TempDir()
	rec := `{"id":99,"command":"sleep 10","dir":"/tmp","timeout_sec":60,"state":"running","created_at":"2026-01-01T00:00:00Z","log_path":"` + filepath.Join(restartDir, "99.log") + `","run":{"cleanup":{"repo_path":"/repo","worktree":"/tmp/wt99","parent_dir":"/tmp/p99"}}}`
	if err := os.WriteFile(filepath.Join(restartDir, "99.json"), []byte(rec), 0o600); err != nil {
		t.Fatal(err)
	}
	q2, err := Load(restartDir, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	var restartCleaned []WorktreeCleanup
	q2.SetCleanup(func(c WorktreeCleanup) {
		restartCleaned = append(restartCleaned, c)
	})
	q2.Resume()
	defer q2.Close()
	if len(restartCleaned) != 1 || restartCleaned[0].Worktree != "/tmp/wt99" {
		t.Fatalf("cleaned on restart = %+v, want /tmp/wt99", restartCleaned)
	}
	got, ok := q2.Get(99)
	if !ok || got.State != Failed {
		t.Fatalf("job 99 after restart = %+v, ok=%v", got, ok)
	}
}

func waitDone(t *testing.T, q *Queue, id int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		j, ok := q.Get(id)
		if ok && j.State.Done() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("job %d did not finish in time", id)
}
