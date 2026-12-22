package api_test

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/jobs"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

func TestJobExpectAPIOrderingAndValidation(t *testing.T) {
	e := newEnvWith(t, kanbantest.Options{})
	b := e.seedBoard("Jobs")
	if _, err := board.Init(e.repoPath, board.Board{
		Name:     "Jobs",
		Columns:  []string{"Backlog", "Doing"},
		Director: &board.Director{Mode: board.ModeOperator},
	}); err != nil {
		t.Fatal(err)
	}
	startIdleDirector(t, e, b)

	// Negative expect_sec is rejected.
	bad := e.post("/api/jobs", map[string]any{
		"board_id": b.ID, "resource": "unreal", "expect_sec": -60, "command": "true",
	})
	assertStatus(t, bad, http.StatusBadRequest)

	// Keep the resource busy while queuing a long job and a short job.
	resp := e.post("/api/jobs", map[string]any{
		"board_id": b.ID, "name": "hold", "resource": "unreal", "command": "sleep 30",
	})
	assertStatus(t, resp, http.StatusCreated)
	blocker := decodeJSON[jobs.Job](t, resp)
	t.Cleanup(func() { e.post(fmt.Sprintf("/api/jobs/%d/cancel", blocker.ID), nil) })

	resp = e.post("/api/jobs", map[string]any{
		"board_id": b.ID, "name": "long", "resource": "unreal", "expect_sec": 2400, "command": "true",
	})
	assertStatus(t, resp, http.StatusCreated)
	longJob := decodeJSON[jobs.Job](t, resp)
	t.Cleanup(func() { e.post(fmt.Sprintf("/api/jobs/%d/cancel", longJob.ID), nil) })

	resp = e.post("/api/jobs", map[string]any{
		"board_id": b.ID, "name": "short", "resource": "unreal", "expect_sec": 300, "command": "true",
	})
	assertStatus(t, resp, http.StatusCreated)
	shortJob := decodeJSON[jobs.Job](t, resp)
	t.Cleanup(func() { e.post(fmt.Sprintf("/api/jobs/%d/cancel", shortJob.ID), nil) })

	if shortJob.ExpectSec != 300 || shortJob.Position != 1 {
		t.Fatalf("shortJob = %+v, want expect_sec=300 position=1", shortJob)
	}
	shownLong := decodeJSON[jobs.Job](t, e.get(fmt.Sprintf("/api/jobs/%d", longJob.ID)))
	if shownLong.ExpectSec != 2400 || shownLong.Position != 2 {
		t.Fatalf("longJob = %+v, want expect_sec=2400 position=2", shownLong)
	}

	listed := decodeJSON[[]jobs.Job](t, e.get(fmt.Sprintf("/api/jobs?board_id=%d&resource=unreal&active=true", b.ID)))
	gotIDs := make([]int64, len(listed))
	for i, j := range listed {
		gotIDs[i] = j.ID
	}
	wantIDs := []int64{blocker.ID, shortJob.ID, longJob.ID}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("GET /api/jobs order = %v, want %v", gotIDs, wantIDs)
	}
}
