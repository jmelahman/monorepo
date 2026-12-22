package api_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/jobs"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

func TestBoardResourceMinMemoryHoldsJobAndReleases(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	e := newEnvWith(t, kanbantest.Options{DirectorIO: rec})
	b := e.seedBoard("Unreal")
	// Set an impossibly high threshold so real MemAvailable is always below it
	// without overriding any reader seam.
	fs, err := board.Init(e.repoPath, board.Board{
		Name:                "Unreal",
		Columns:             []string{"Backlog", "Doing"},
		Director:            &board.Director{Mode: board.ModeOperator},
		ResourceMinMemoryGB: map[string]float64{"unreal": 999999},
	})
	if err != nil {
		t.Fatal(err)
	}
	labsDir := filepath.Join(e.repoPath, board.Dir, "labs")
	if err := os.MkdirAll(labsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(labsDir, "cook.json"), []byte(`{
		"title": "Cook",
		"resource": "unreal",
		"command": "echo cooked"
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	runPath := fmt.Sprintf("/api/boards/%d/labs/cook/run", b.ID)

	resp := e.post(runPath, map[string]any{})
	assertStatus(t, resp, http.StatusCreated)
	first := decodeJSON[jobs.Job](t, resp)
	if first.State != jobs.Queued || first.Position != 0 || !strings.HasPrefix(first.WaitReason, "waiting for memory: ") || !strings.Contains(first.WaitReason, "of 999999 GB free") {
		t.Fatalf("first job = %+v, want held at head waiting for memory", first)
	}

	resp2 := e.post(runPath, map[string]any{})
	assertStatus(t, resp2, http.StatusCreated)
	second := decodeJSON[jobs.Job](t, resp2)
	if second.State != jobs.Queued || second.Position != 1 || second.WaitReason != "" {
		t.Fatalf("second job = %+v, want queued at position 1", second)
	}

	// Verify job show and job list expose the wait reason.
	shown := decodeJSON[jobs.Job](t, e.get(fmt.Sprintf("/api/jobs/%d", first.ID)))
	if shown.WaitReason != first.WaitReason {
		t.Fatalf("GET job wait_reason = %q, want %q", shown.WaitReason, first.WaitReason)
	}
	listed := decodeJSON[[]jobs.Job](t, e.get(fmt.Sprintf("/api/jobs?board_id=%d&active=true", b.ID)))
	found := false
	for _, j := range listed {
		if j.ID == first.ID && j.WaitReason == first.WaitReason {
			found = true
		}
	}
	if !found {
		t.Fatalf("listed jobs = %+v, missing held job wait_reason", listed)
	}

	// Director memory-wait notice delivers through the real notice queue.
	if !e.directors.NotifyJobMemoryWait(t.Context(), b.ID, first.ID, first.Name, first.Resource, first.WaitReason, 10*time.Minute) {
		t.Fatal("NotifyJobMemoryWait returned false")
	}
	waitFor(t, 5*time.Second, "memory wait notice", func() bool { return len(rec.Notices()) >= 1 })
	if got := rec.Notices()[0]; !strings.Contains(got, fmt.Sprintf("job %d (lab:cook) [unreal] held for 10m: waiting for memory:", first.ID)) {
		t.Fatalf("notice = %q", got)
	}

	// Removing the board setting releases both jobs on the next poll tick.
	if _, err := fs.UpdateBoard(func(fb *board.Board) error {
		fb.ResourceMinMemoryGB = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "both jobs succeeded after memory limit removed", func() bool {
		j1 := decodeJSON[jobs.Job](t, e.get(fmt.Sprintf("/api/jobs/%d", first.ID)))
		j2 := decodeJSON[jobs.Job](t, e.get(fmt.Sprintf("/api/jobs/%d", second.ID)))
		return j1.State == jobs.Succeeded && j1.WaitReason == "" && j2.State == jobs.Succeeded
	})
}
