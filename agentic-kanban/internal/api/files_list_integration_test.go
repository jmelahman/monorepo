package api_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
)

// TestListFileTicketsSeesOutsideEditImmediately checks the parsed-ticket
// cache never hides an edit made directly to a ticket file, even one with the
// same size and inode.
func TestListFileTicketsSeesOutsideEditImmediately(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Cache")
	fs, err := board.Init(e.repoPath, board.Board{Name: "Cache", Columns: []string{"Backlog", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := fs.Create(board.Ticket{Title: "Alpha", Column: "Backlog", Body: "old body"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.AddNote(tk.Slug, board.Note{Author: "director", Text: "first note"}); err != nil {
		t.Fatal(err)
	}

	path := fmt.Sprintf("/api/boards/%d/files", b.ID)
	first := decodeJSON[struct {
		Tickets []map[string]any `json:"tickets"`
	}](t, e.get(path))
	if len(first.Tickets) != 1 || first.Tickets[0]["title"] != "Alpha" || first.Tickets[0]["body"] != "old body" {
		t.Fatalf("first list = %+v", first.Tickets)
	}
	// Warm the cache again, then edit the file in place with the same byte
	// length: size and inode stay the same, only mtime and content change.
	e.get(path)
	ticketPath := filepath.Join(e.repoPath, board.Dir, "tickets", tk.Slug+".json")
	raw, err := os.ReadFile(ticketPath)
	if err != nil {
		t.Fatal(err)
	}
	edited := bytes.ReplaceAll(raw, []byte(`"Alpha"`), []byte(`"Bravo"`))
	edited = bytes.ReplaceAll(edited, []byte(`"old body"`), []byte(`"new body"`))
	if len(edited) != len(raw) || bytes.Equal(edited, raw) {
		t.Fatalf("edited size = %d (original %d), want same size with changed content", len(edited), len(raw))
	}
	if err := os.WriteFile(ticketPath, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	got := decodeJSON[struct {
		Tickets []map[string]any `json:"tickets"`
	}](t, e.get(path))
	if len(got.Tickets) != 1 || got.Tickets[0]["title"] != "Bravo" || got.Tickets[0]["body"] != "new body" {
		t.Fatalf("list after outside edit = %+v, want Bravo", got.Tickets)
	}

	// A new file added outside the server appears at once too.
	fresh, err := fs.Create(board.Ticket{Title: "Charlie", Column: "Done"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	all := decodeJSON[struct {
		Tickets []map[string]any `json:"tickets"`
	}](t, e.get(path))
	if len(all.Tickets) != 2 {
		t.Fatalf("list after new ticket = %+v, want 2", all.Tickets)
	}
	if all.Tickets[1]["slug"] != fresh.Slug || all.Tickets[1]["title"] != "Charlie" {
		t.Fatalf("new ticket = %+v, want %s", all.Tickets[1], fresh.Slug)
	}
}

// TestListFileTicketsSummarySkipsLongFields checks summary=1 omits body,
// notes and history from each listed ticket while filtering by column, and
// the default response still carries them.
func TestListFileTicketsSummarySkipsLongFields(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Summary")
	fs, err := board.Init(e.repoPath, board.Board{Name: "Summary", Columns: []string{"Backlog", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	backlog, err := fs.Create(board.Ticket{Title: "Backlog ticket", Column: "Backlog", Body: "backlog body"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	done, err := fs.Create(board.Ticket{Title: "Done ticket", Column: "Done", Body: "done body"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.AddNote(done.Slug, board.Note{Author: "director", Text: "done note"}); err != nil {
		t.Fatal(err)
	}

	base := fmt.Sprintf("/api/boards/%d/files", b.ID)
	lean := decodeJSON[struct {
		Tickets []map[string]any `json:"tickets"`
	}](t, e.get(base+"?column=Done&summary=1"))
	if len(lean.Tickets) != 1 || lean.Tickets[0]["slug"] != done.Slug {
		t.Fatalf("summary list = %+v, want only %s", lean.Tickets, done.Slug)
	}
	for _, field := range []string{"body", "notes", "history"} {
		if _, ok := lean.Tickets[0][field]; ok {
			t.Errorf("summary ticket has %q: %+v", field, lean.Tickets[0])
		}
	}
	if lean.Tickets[0]["title"] != "Done ticket" || lean.Tickets[0]["column"] != "Done" {
		t.Fatalf("summary ticket metadata = %+v", lean.Tickets[0])
	}

	full := decodeJSON[struct {
		Tickets []map[string]any `json:"tickets"`
	}](t, e.get(base+"?column=Backlog"))
	if len(full.Tickets) != 1 || full.Tickets[0]["slug"] != backlog.Slug {
		t.Fatalf("default list = %+v, want only %s", full.Tickets, backlog.Slug)
	}
	if full.Tickets[0]["body"] != "backlog body" {
		t.Fatalf("default list body = %v, want backlog body", full.Tickets[0]["body"])
	}
	if hist, _ := full.Tickets[0]["history"].([]any); len(hist) == 0 {
		t.Fatalf("default list history = %v, want non-empty", full.Tickets[0]["history"])
	}
}
