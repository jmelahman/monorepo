package api_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
)

func TestFileTicketsUntriagedReporterLabels(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Triage API")
	if err := os.MkdirAll(filepath.Join(e.repoPath, board.Dir, "tickets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.repoPath, board.Dir, "scout.md"), []byte("# Scout\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	staff := []board.StaffAgent{{Name: "scout", Harness: "opencode", BriefFile: ".board/scout.md"}}
	// Write board.json directly so this board has an Untriaged column and staff.
	if _, err := board.Init(e.repoPath, board.Board{
		Name: "Triage API", Columns: []string{"Untriaged", "Backlog", "Ready", "Doing", "Review", "Done"},
		Director: &board.Director{Staff: staff},
	}); err != nil {
		// board.Init refuses when .board already exists; write board.json instead.
		if b, err2 := board.Open(e.repoPath); err2 == nil {
			if _, err2 := b.UpdateBoard(func(bb *board.Board) error {
				bb.Columns = []string{"Untriaged", "Backlog", "Ready", "Doing", "Review", "Done"}
				bb.Director = &board.Director{Staff: staff}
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

	// Configured staff agents are agents too: they file into Untriaged and
	// cannot move their tickets out.
	scout := create(map[string]any{"title": "Scout idea", "as": "scout"})
	if scout["column"] != "Untriaged" || scout["reporter"] != "scout" {
		t.Fatalf("scout ticket = %v, want Untriaged reporter scout", scout)
	}
	scoutSlug, _ := scout["slug"].(string)
	resp = e.post(fmt.Sprintf("/api/boards/%d/files/%s/move", b.ID, scoutSlug), map[string]any{"column": "Backlog", "as": "scout"})
	assertStatus(t, resp, http.StatusForbidden)

	// A non-user answer does not unlock the director's move, even when the
	// actor comes from a header rather than the body; a user answer does.
	assertStatus(t, e.post(base+"/ask", map[string]any{"text": "Proceed?", "as": "director"}), http.StatusOK)
	assertStatus(t, e.post(base+"/answer", map[string]any{"text": "yes", "as": "director"}), http.StatusOK)
	assertStatus(t, e.post(base+"/move", map[string]any{"column": "Backlog", "as": "director"}), http.StatusForbidden)
	assertStatus(t, e.post(base+"/ask", map[string]any{"text": "Really proceed?", "as": "director"}), http.StatusOK)
	assertStatus(t, e.sendAs("POST", base+"/answer", map[string]any{"text": "yes"},
		map[string]string{api.ActorHeader: director.Actor}), http.StatusOK)
	assertStatus(t, e.post(base+"/move", map[string]any{"column": "Backlog", "as": "director"}), http.StatusForbidden)
	assertStatus(t, e.post(base+"/ask", map[string]any{"text": "Still proceed?", "as": "director"}), http.StatusOK)
	assertStatus(t, e.sendAs("POST", base+"/answer", map[string]any{"text": "yes"},
		map[string]string{api.SessionIDHeader: "7"}), http.StatusOK)
	assertStatus(t, e.post(base+"/move", map[string]any{"column": "Backlog", "as": "director"}), http.StatusForbidden)
	assertStatus(t, e.post(base+"/ask", map[string]any{"text": "Answer me", "as": "director"}), http.StatusOK)
	assertStatus(t, e.post(base+"/answer", map[string]any{"text": "yes", "as": "user"}), http.StatusOK)
	assertStatus(t, e.post(base+"/move", map[string]any{"column": "Backlog", "as": "director"}), http.StatusOK)
}

func TestCreateTicketUsesStaffActorForDefaultColumn(t *testing.T) {
	e := newEnv(t)
	root := t.TempDir()
	b := seedStaffBoard(t, e, "Staff Triage", root, []board.StaffAgent{
		{Name: "scout", Harness: "opencode", BriefFile: ".board/scout.md"},
	})
	cols, err := e.store.ListColumns(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.CreateColumn(t.Context(), &db.Column{BoardID: b.ID, Name: "Untriaged", Position: len(cols)}); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, 1+len(cols))
	names = append(names, "Untriaged")
	for _, c := range cols {
		names = append(names, c.Name)
	}
	if err := e.store.ReorderColumns(t.Context(), b.ID, names); err != nil {
		t.Fatal(err)
	}
	cols, err = e.store.ListColumns(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	colID := map[string]int64{}
	for _, c := range cols {
		colID[c.Name] = c.ID
	}
	if !slices.Contains(names, "Backlog") {
		t.Fatalf("columns = %v", names)
	}

	create := func(title, as string) *db.Ticket {
		t.Helper()
		resp := e.post(fmt.Sprintf("/api/boards/%d/tickets", b.ID), map[string]any{"title": title, "as": as})
		assertStatus(t, resp, http.StatusCreated)
		tk := decodeJSON[db.Ticket](t, resp)
		return &tk
	}
	scout := create("Scout files", "scout")
	if scout.ColumnID != colID["Untriaged"] || scout.Reporter != "scout" {
		t.Fatalf("scout ticket column=%d reporter=%q, want Untriaged (%d) reporter scout", scout.ColumnID, scout.Reporter, colID["Untriaged"])
	}
	director := create("Director files", "director")
	if director.ColumnID != colID["Untriaged"] || director.Reporter != "director" {
		t.Fatalf("director ticket column=%d reporter=%q, want Untriaged (%d)", director.ColumnID, director.Reporter, colID["Untriaged"])
	}
	user := create("User files", "user")
	if user.ColumnID != colID["Backlog"] || user.Reporter != "user" {
		t.Fatalf("user ticket column=%d reporter=%q, want Backlog (%d) reporter user", user.ColumnID, user.Reporter, colID["Backlog"])
	}

	// Configured staff cannot start a worker on an Untriaged ticket, including
	// by attaching a session's PTY without ?attach=existing.
	assertStatus(t, e.sendAs("POST", fmt.Sprintf("/api/boards/%d/run", b.ID),
		map[string]string{"ticket": scout.Slug, "prompt": "go"}, map[string]string{"X-Kanban-Actor": "scout"}), http.StatusForbidden)
	sess := e.seedSession(scout)
	assertStatus(t, e.sendAs("GET", fmt.Sprintf("/ws/sessions/%d/pty", sess.ID), nil,
		map[string]string{api.SessionIDHeader: "7"}), http.StatusForbidden)
	// Nor can an agent move an Untriaged ticket straight to Done.
	assertStatus(t, e.sendAs("POST", fmt.Sprintf("/api/tickets/%d/done", scout.ID), nil,
		map[string]string{"X-Kanban-Actor": "scout"}), http.StatusForbidden)
	assertStatus(t, e.sendAs("POST", fmt.Sprintf("/api/tickets/%d/done", director.ID), nil,
		map[string]string{"X-Kanban-Actor": "director"}), http.StatusForbidden)
	// The user can still finish their own ticket.
	assertStatus(t, e.post(fmt.Sprintf("/api/tickets/%d/done", director.ID), nil), http.StatusNoContent)
}

func TestLandUntriagedRefusedForAgent(t *testing.T) {
	f := newLandFixture(t, "Untriaged Land")
	cols, err := f.e.store.ListColumns(t.Context(), f.board.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.e.store.CreateColumn(t.Context(), &db.Column{BoardID: f.board.ID, Name: "Untriaged", Position: len(cols)}); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, 1+len(cols))
	names = append(names, "Untriaged")
	for _, c := range cols {
		names = append(names, c.Name)
	}
	if err := f.e.store.ReorderColumns(t.Context(), f.board.ID, names); err != nil {
		t.Fatal(err)
	}
	cols, err = f.e.store.ListColumns(t.Context(), f.board.ID)
	if err != nil {
		t.Fatal(err)
	}
	untriagedID := int64(0)
	for _, c := range cols {
		if c.Name == "Untriaged" {
			untriagedID = c.ID
		}
	}
	if err := f.e.store.MoveTicket(t.Context(), f.tk.ID, untriagedID, 1); err != nil {
		t.Fatal(err)
	}
	beforeMaster := gitOut(t, f.repo(), "rev-parse", "refs/heads/master")
	resp := f.postLand(t, map[string]any{"move_to_done": true}, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusForbidden)
	assertGitOut(t, f.repo(), beforeMaster, "rev-parse", "refs/heads/master")
	got, err := f.e.store.GetTicket(t.Context(), f.tk.ID)
	if err != nil || got.ColumnID != untriagedID {
		t.Fatalf("ticket column = %d, %v; want Untriaged (%d)", got.ColumnID, err, untriagedID)
	}
}
