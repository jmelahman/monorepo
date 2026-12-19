package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
)

func TestRunTicketSnapshotsTaskCategoryAtDispatch(t *testing.T) {
	e := newEnv(t)
	bin := t.TempDir()
	script := "#!/bin/sh\nexec sleep 60\n"
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	b := e.seedBoard("Categories")
	cols, err := e.store.ListColumns(t.Context(), b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("columns: %v %v", cols, err)
	}
	tk := &db.Ticket{
		BoardID: b.ID, ColumnID: cols[0].ID, Title: "Categorize", Slug: "categorize",
		Labels: []string{"custom", "bug", "feature"},
	}
	if err := e.store.CreateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	runPath := fmt.Sprintf("/api/boards/%d/run", b.ID)
	t.Cleanup(func() {
		if sess, err := e.store.GetSessionByTicket(t.Context(), tk.ID); err == nil {
			_ = e.sessions.Stop(t.Context(), sess.ID)
		}
	})
	type runResp struct {
		Session db.Session `json:"session"`
	}
	run := func() db.Session {
		t.Helper()
		resp := e.post(runPath, map[string]any{"ticket": tk.Slug, "prompt": "go", "harness": "codex"})
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			body, _ := json.Marshal(readBody(t, resp))
			t.Fatalf("run status=%d body=%s", resp.StatusCode, body)
		}
		var out runResp
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out.Session
	}

	sess := run()
	if sess.TaskCategory != "bug" {
		t.Fatalf("first dispatch task_category = %q, want bug (first default-taxonomy label)", sess.TaskCategory)
	}
	stored, err := e.store.GetSession(t.Context(), sess.ID)
	if err != nil || stored.TaskCategory != "bug" {
		t.Fatalf("stored session task_category = %q, %v; want bug", stored.TaskCategory, err)
	}

	// Relabeling changes the next dispatch snapshot; the persisted category
	// is not inferred later from the current labels.
	tk.Labels = []string{"docs"}
	if err := e.store.UpdateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	if sess = run(); sess.TaskCategory != "docs" {
		t.Fatalf("second dispatch task_category = %q, want docs fallback", sess.TaskCategory)
	}
}

func TestEnsureAndSessionStartSnapshotTaskCategory(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("StartCategories")
	cols, err := e.store.ListColumns(t.Context(), b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("columns: %v %v", cols, err)
	}
	tk := &db.Ticket{
		BoardID: b.ID, ColumnID: cols[0].ID, Title: "Ensure start", Slug: "ensure-start",
		Labels: []string{"feature"},
	}
	if err := e.store.CreateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	resp := e.post(fmt.Sprintf("/api/tickets/%d/session", tk.ID), nil)
	if resp.StatusCode != http.StatusCreated {
		body, _ := json.Marshal(readBody(t, resp))
		t.Fatalf("ensure status=%d body=%s", resp.StatusCode, body)
	}
	ensured := decodeJSON[db.Session](t, resp)
	if ensured.TaskCategory != "feature" {
		t.Fatalf("ensure task_category = %q, want feature", ensured.TaskCategory)
	}
	t.Cleanup(func() { _ = e.sessions.Stop(t.Context(), ensured.ID) })

	// Changing labels is reflected by the next start snapshot.
	tk.Labels = []string{"docs", "bug"}
	if err := e.store.UpdateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	resp = e.post(fmt.Sprintf("/api/sessions/%d/start", ensured.ID), nil)
	if resp.StatusCode != http.StatusOK {
		body, _ := json.Marshal(readBody(t, resp))
		t.Fatalf("start status=%d body=%s", resp.StatusCode, body)
	}
	started := decodeJSON[db.Session](t, resp)
	if started.TaskCategory != "bug" {
		t.Fatalf("start task_category = %q, want bug", started.TaskCategory)
	}
	stored, err := e.store.GetSession(t.Context(), ensured.ID)
	if err != nil || stored.TaskCategory != "bug" {
		t.Fatalf("stored session task_category = %q, %v; want bug", stored.TaskCategory, err)
	}
}
