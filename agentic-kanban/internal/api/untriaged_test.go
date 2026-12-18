package api_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
)

func TestFileTicketsUntriagedReporterLabels(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Triage API")
	if err := os.MkdirAll(filepath.Join(e.repoPath, board.Dir, "tickets"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Write board.json directly so this board has an Untriaged column.
	if _, err := board.Init(e.repoPath, board.Board{
		Name: "Triage API", Columns: []string{"Untriaged", "Backlog", "Ready", "Doing", "Review", "Done"},
	}); err != nil {
		// board.Init refuses when .board already exists; write board.json instead.
		if b, err2 := board.Open(e.repoPath); err2 == nil {
			if _, err2 := b.UpdateBoard(func(bb *board.Board) error {
				bb.Columns = []string{"Untriaged", "Backlog", "Ready", "Doing", "Review", "Done"}
				return nil
			}); err2 != nil {
				t.Fatal(err2)
			}
		} else {
			t.Fatal(err)
		}
	}

	create := func(body map[string]any) map[string]any {
		t.Helper()
		resp := e.post(fmt.Sprintf("/api/boards/%d/files", b.ID), body)
		assertStatus(t, resp, http.StatusCreated)
		return decodeJSON[map[string]any](t, resp)
	}
	agent := create(map[string]any{"title": "Agent idea", "labels": []string{"bug", "bug", " performance "}, "as": "director"})
	if agent["column"] != "Untriaged" || agent["reporter"] != "director" {
		t.Fatalf("agent ticket = %v, want Untriaged reporter director", agent)
	}
	if labels, _ := agent["labels"].([]any); len(labels) != 2 || labels[0] != "bug" || labels[1] != "performance" {
		t.Fatalf("agent labels = %v, want normalized bug, performance", agent["labels"])
	}
	user := create(map[string]any{"title": "User idea", "as": "user"})
	if user["column"] != "Backlog" || user["reporter"] != "user" {
		t.Fatalf("user ticket = %v, want Backlog reporter user", user)
	}

	slug, _ := agent["slug"].(string)
	base := fmt.Sprintf("/api/boards/%d/files/%s", b.ID, slug)
	resp := e.post(base+"/labels", map[string]any{"labels": []string{"feature", "chore"}, "as": "user"})
	assertStatus(t, resp, http.StatusOK)
	updated := decodeJSON[map[string]any](t, resp)
	if labels, _ := updated["labels"].([]any); len(labels) != 2 || labels[0] != "feature" || labels[1] != "chore" {
		t.Fatalf("updated labels = %v", updated["labels"])
	}
	got := decodeJSON[map[string]any](t, e.get(base))
	if got["reporter"] != "director" {
		t.Fatalf("GET file ticket reporter = %v, want director", got["reporter"])
	}

	// File list filters by column, label, and reporter.
	resp = e.get(fmt.Sprintf("/api/boards/%d/files?column=Untriaged&label=chore&reporter=agent", b.ID))
	assertStatus(t, resp, http.StatusOK)
	listed := decodeJSON[struct {
		Tickets []map[string]any `json:"tickets"`
	}](t, resp)
	if len(listed.Tickets) != 1 || listed.Tickets[0]["slug"] != slug {
		t.Fatalf("filtered files list = %+v, want only %s", listed.Tickets, slug)
	}

	// Director cannot move a ticket out of Untriaged.
	resp = e.post(base+"/move", map[string]any{"column": "Backlog", "as": "director"})
	assertStatus(t, resp, http.StatusForbidden)
}
