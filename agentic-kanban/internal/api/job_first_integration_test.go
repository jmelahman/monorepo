package api_test

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/jobs"
)

func TestMoveJobFirstRoute(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("First")
	e.initBoardFiles("First", nil)
	startIdleDirector(t, e, b)

	release := filepath.Join(t.TempDir(), "release")
	submit := func(command string) jobs.Job {
		t.Helper()
		resp := e.post("/api/jobs", map[string]any{"board_id": b.ID, "resource": "unreal", "command": command})
		assertStatus(t, resp, http.StatusCreated)
		return decodeJSON[jobs.Job](t, resp)
	}
	blocker := submit(fmt.Sprintf("while [ ! -f '%s' ]; do sleep 0.02; done", release))
	t.Cleanup(func() { e.post(fmt.Sprintf("/api/jobs/%d/cancel", blocker.ID), nil).Body.Close() })
	submit("true")
	last := submit("true")

	move := func(id int64, headers map[string]string, status int, mention string) {
		t.Helper()
		resp := e.sendAs("POST", fmt.Sprintf("/api/jobs/%d/first", id), nil, headers)
		defer resp.Body.Close()
		assertStatus(t, resp, status)
		body, _ := io.ReadAll(resp.Body)
		if !strings.Contains(string(body), mention) {
			t.Fatalf("body = %s, want mention of %q", body, mention)
		}
	}
	asDirector := map[string]string{api.ActorHeader: director.Actor}

	move(last.ID, map[string]string{api.SessionIDHeader: "1"}, http.StatusForbidden, "director or the user")
	move(last.ID, map[string]string{api.SessionIDHeader: "1", api.ActorHeader: director.Actor}, http.StatusForbidden, "director or the user")
	move(last.ID, map[string]string{api.ActorHeader: "triage"}, http.StatusForbidden, "director or the user")
	move(last.ID, asDirector, http.StatusOK, `"moved_by":"director"`)
	move(last.ID, nil, http.StatusOK, `"moved_by":"user"`)
	move(blocker.ID, asDirector, http.StatusConflict, "already running")
	move(999, asDirector, http.StatusNotFound, "not found")

	resp := e.post(fmt.Sprintf("/api/jobs/%d/cancel", last.ID), nil)
	assertStatus(t, resp, http.StatusOK)
	resp.Body.Close()
	move(last.ID, asDirector, http.StatusConflict, "already finished")

	got := decodeJSON[jobs.Job](t, e.get(fmt.Sprintf("/api/jobs/%d", blocker.ID)))
	if got.State != jobs.Running {
		t.Fatalf("running job = %+v, want it left running", got)
	}
}
