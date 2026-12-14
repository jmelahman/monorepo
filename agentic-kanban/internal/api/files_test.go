package api_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
)

func TestInboxAnswerAndNote(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Files")
	fs, err := board.Init(e.repoPath, board.Board{Name: "Files", Columns: []string{"Doing"}})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := fs.Create(board.Ticket{Title: "Pick a greeting", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Ask(tk.Slug, "What should it print?", []string{"Hello, world!", "Hi"}, "director"); err != nil {
		t.Fatal(err)
	}

	inbox := decodeJSON[[]map[string]any](t, e.get(fmt.Sprintf("/api/boards/%d/inbox", b.ID)))
	if opts, _ := inbox[0]["options"].([]any); len(inbox) != 1 || inbox[0]["slug"] != tk.Slug || len(opts) != 2 {
		t.Fatalf("inbox = %v, want the one question with its two options", inbox)
	}

	path := fmt.Sprintf("/api/boards/%d/files/%s/", b.ID, tk.Slug)
	assertStatus(t, e.post(path+"answer", map[string]string{"text": " "}), http.StatusBadRequest)
	assertStatus(t, e.post(fmt.Sprintf("/api/boards/%d/files/nope/answer", b.ID), map[string]string{"text": "x"}), http.StatusNotFound)
	assertStatus(t, e.post(path+"answer", map[string]string{"text": "Hello, world!"}), http.StatusOK)
	assertStatus(t, e.post(path+"note", map[string]string{"text": "scaffolded", "as": "worker"}), http.StatusOK)

	if inbox := decodeJSON[[]map[string]any](t, e.get(fmt.Sprintf("/api/boards/%d/inbox", b.ID))); len(inbox) != 0 {
		t.Fatalf("inbox after answering = %v, want empty", inbox)
	}
	got, err := fs.Get(tk.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if got.NeedsUser.Answer != "Hello, world!" {
		t.Errorf("answer = %q", got.NeedsUser.Answer)
	}
	if len(got.Notes) != 1 || got.Notes[0].Author != "worker" || got.Notes[0].Text != "scaffolded" {
		t.Errorf("notes = %+v, want one from worker", got.Notes)
	}
}

func TestInboxBoardWithoutFiles(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("NoFiles")
	assertStatus(t, e.get(fmt.Sprintf("/api/boards/%d/inbox", b.ID)), http.StatusNotFound)
}
