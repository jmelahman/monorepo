package api_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/jobs"
)

// startIdleDirector runs b's director as a sleeping shell script, so tests can
// submit the jobs a director submits: a board and no session.
func startIdleDirector(t *testing.T, e *testEnv, b *db.Board) {
	t.Helper()
	ctx := context.Background()
	bin := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("KANBAN_AGENTS_BIN", bin)
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := e.directors.SetAgent(ctx, b.ID, "claude"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.directors.Start(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.directors.Stop(context.Background(), b.ID) })
}

func TestDirectorJobRunsAndServesOutput(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Jobs")
	e.initBoardFiles("Jobs", nil)
	startIdleDirector(t, e, b)

	resp := e.post("/api/jobs", map[string]any{
		"board_id": b.ID, "name": "shot",
		"command":   `printf '\x89PNG\r\n\x1a\n' > shot.png`,
		"artifacts": []string{"shot.png"},
	})
	assertStatus(t, resp, http.StatusCreated)
	job := decodeJSON[jobs.Job](t, resp)
	waitFor(t, 10*time.Second, "job to succeed", func() bool {
		return decodeJSON[jobs.Job](t, e.get(fmt.Sprintf("/api/jobs/%d", job.ID))).State == jobs.Succeeded
	})
	out := e.get(fmt.Sprintf("/api/jobs/%d/outputs/0", job.ID))
	assertStatus(t, out, http.StatusOK)
	_ = out.Body.Close()
	assertStatus(t, e.get(fmt.Sprintf("/api/jobs/%d/outputs/1", job.ID)), http.StatusNotFound)
}

func TestDirectorJobsRespectHourlyJobLimit(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Limited")
	e.initBoardFiles("Limited", &board.Director{MaxJobsPerHour: 2})
	startIdleDirector(t, e, b)

	req := map[string]any{"board_id": b.ID, "name": "quick", "command": "true"}
	for range 2 {
		assertStatus(t, e.post("/api/jobs", req), http.StatusCreated)
	}
	resp := e.post("/api/jobs", req)
	defer resp.Body.Close()
	assertStatus(t, resp, http.StatusTooManyRequests)
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "max_jobs_per_hour") {
		t.Fatalf("429 body = %q, want mention of max_jobs_per_hour", body)
	}
}
