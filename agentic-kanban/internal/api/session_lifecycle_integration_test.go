package api_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
)

func TestLateActivityCannotResurrectStoppedSession(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Late")
	tk := e.seedTicket(b, "Late status")

	resp := e.post(fmt.Sprintf("/api/tickets/%d/session", tk.ID), nil)
	assertStatus(t, resp, http.StatusCreated)
	sess := decodeJSON[db.Session](t, resp)

	resp = e.post(fmt.Sprintf("/api/sessions/%d/start", sess.ID), nil)
	assertStatus(t, resp, http.StatusOK)
	resp = e.post(fmt.Sprintf("/api/sessions/%d/stop", sess.ID), nil)
	assertStatus(t, resp, http.StatusNoContent)

	for _, late := range []struct {
		method, path string
		body         any
	}{
		{"POST", fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{"state": "finished", "summary": "late"}},
		{"POST", fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{"state": "waiting"}},
		{"POST", fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{"state": "working"}},
		{"PATCH", fmt.Sprintf("/api/sessions/%d/status", sess.ID), map[string]string{"status": "working"}},
		{"PATCH", fmt.Sprintf("/api/sessions/%d/status", sess.ID), map[string]string{"status": "idle"}},
	} {
		var r *http.Response
		if late.method == "POST" {
			r = e.post(late.path, late.body)
		} else {
			r = e.patch(late.path, late.body)
		}
		assertStatus(t, r, http.StatusNoContent)
	}

	got, err := e.store.GetSession(t.Context(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != db.SessionStatusStopped || (got.ContainerID != nil && *got.ContainerID != "") {
		t.Fatalf("session after late reports = %+v, want stopped with no sandbox", got)
	}

	resp = e.post(fmt.Sprintf("/api/sessions/%d/start", sess.ID), nil)
	assertStatus(t, resp, http.StatusOK)
	restarted := decodeJSON[db.Session](t, resp)
	if restarted.Status != db.SessionStatusIdle || restarted.ContainerID == nil || *restarted.ContainerID == "" {
		t.Fatalf("restarted session = %+v, want idle with a new sandbox", restarted)
	}
}
