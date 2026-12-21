package api_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

type pauseView struct {
	Paused bool `json:"paused"`
}

func setPaused(t *testing.T, e *testEnv, paused bool) pauseView {
	t.Helper()
	resp := e.put("/api/pause", map[string]bool{"paused": paused})
	assertStatus(t, resp, 200)
	return decodeJSON[pauseView](t, resp)
}

func TestGlobalPauseBlocksWorkersAndAutoReview(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	marker := filepath.Join(a.e.dir, "reviewer-ran")
	writeReviewerScript(t, `: > `+shellQuote(marker)+`; printf 'LGTM\n'`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	a.commitOn(t, sess.BranchName)

	if got := decodeJSON[pauseView](t, a.e.get("/api/pause")); got.Paused {
		t.Fatalf("initially paused: %+v", got)
	}
	if got := setPaused(t, a.e, true); !got.Paused {
		t.Fatalf("PUT /api/pause true = %+v", got)
	}
	if got := decodeJSON[pauseView](t, a.e.get("/api/pause")); !got.Paused {
		t.Fatalf("GET /api/pause = %+v, want paused", got)
	}

	// New worker starts are refused.
	resp := a.e.post(fmt.Sprintf("/api/boards/%d/run", a.board.ID), map[string]string{"ticket": a.tk.Slug, "prompt": "go"})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("run while paused = %d, want 409", resp.StatusCode)
	}
	resp.Body.Close()
	resp = a.e.post(fmt.Sprintf("/api/sessions/%d/start", sess.ID), nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("start while paused = %d, want 409", resp.StatusCode)
	}
	resp.Body.Close()
	resp = a.e.post(fmt.Sprintf("/api/sessions/%d/restart", sess.ID), nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("restart while paused = %d, want 409", resp.StatusCode)
	}
	resp.Body.Close()

	// A finished worker does not start auto-review while paused.
	a.activity(t, sess, "finished")
	time.Sleep(250 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("auto-review ran while everything was paused")
	}
	if note := findAutoReviewNote(autoReviewNotes(t, a), "Auto-review"); note != "" {
		t.Fatalf("auto-review note written while paused: %q", note)
	}
	if q := autoReviewQueue(t, a); q.ReviewingWorkers != 0 || !q.Paused {
		t.Fatalf("queue while paused = %+v, want paused with no reviewing workers", q)
	}

	// Resume rejects auto-review only until unpaused.
	if got := setPaused(t, a.e, false); got.Paused {
		t.Fatalf("PUT /api/pause false = %+v", got)
	}
	if q := autoReviewQueue(t, a); q.Paused {
		t.Fatalf("queue after resume = %+v, still paused", q)
	}
}

func TestGlobalPauseStopsDirectorsAndBlocksStart(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("KANBAN_AGENTS_BIN", bin)
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cols := []string{"Ready", "Doing", "Done"}
	if _, err := board.Init(e.repoPath, board.Board{Name: "Pause", Columns: cols}); err != nil {
		t.Fatal(err)
	}
	b := e.seedBoard("Pause")
	if _, err := e.directors.SetAgent(ctx, b.ID, "claude"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.directors.Start(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.directors.Stop(context.Background(), b.ID) })

	if got := setPaused(t, e, true); !got.Paused {
		t.Fatalf("pause = %+v", got)
	}
	st := decodeJSON[struct {
		Enabled bool `json:"enabled"`
		Running bool `json:"running"`
		Paused  bool `json:"paused"`
	}](t, e.get(fmt.Sprintf("/api/boards/%d/director", b.ID)))
	if st.Running || !st.Enabled {
		t.Fatalf("director after pause = %+v, want stopped and enabled", st)
	}
	if strings.Contains(readDirectorJSON(t, e, b.ID), `"paused"`) {
		t.Fatalf("director status still has paused field: %s", readDirectorJSON(t, e, b.ID))
	}
	resp := e.post(fmt.Sprintf("/api/boards/%d/director/start", b.ID), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("director start while paused = %d, want 400", resp.StatusCode)
	}
	resp.Body.Close()

	if got := setPaused(t, e, false); got.Paused {
		t.Fatalf("resume = %+v", got)
	}
	st = decodeJSON[struct {
		Enabled bool `json:"enabled"`
		Running bool `json:"running"`
		Paused  bool `json:"paused"`
	}](t, e.get(fmt.Sprintf("/api/boards/%d/director", b.ID)))
	if !st.Running {
		t.Fatalf("director after resume = %+v, want running", st)
	}
	if body := readDirectorJSON(t, e, b.ID); !strings.Contains(body, `"pending_notices":0`) {
		t.Fatalf("director status lacks pending_notices: %s", body)
	}
}

func readDirectorJSON(t *testing.T, e *testEnv, boardID int64) string {
	t.Helper()
	resp := e.get(fmt.Sprintf("/api/boards/%d/director", boardID))
	return string(readBody(t, resp))
}
