package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jmelahman/kanban/internal/kanbantest"
)

// TestFilesCLIDismissAndWithdraw closes questions on a board with no server,
// starting from a ticket file that predates both commands.
func TestFilesCLIDismissAndWithdraw(t *testing.T) {
	for k, v := range map[string]string{
		"KANBAN_DATA_DIR": t.TempDir(), "KANBAN_URL": "", "KANBAN_API_URL": kanbantest.New(t).Server.URL,
		"KANBAN_BOARD_ID": "", "KANBAN_SESSION_ID": "", "KANBAN_PROJECT_BOARDS": "", "KANBAN_ACTOR": "",
	} {
		t.Setenv(k, v)
	}
	root := t.TempDir()
	mustFiles(t, root, "init", "--name", "Demo", "--lanes", "Life")
	mustFiles(t, root, "new", "Gulls", "--lane", "Life")
	path := filepath.Join(root, ".board", "tickets", "gulls.json")

	// A question as an older kanban wrote it.
	old := `{"title":"Gulls","lane":"Life","column":"Backlog","rank":1,` +
		`"needs_user":{"question":"Gulls or terns?","options":["gulls","terns"],"asked":"2026-01-02T03:04:05Z"},` +
		`"history":[{"at":"2026-01-02T03:04:05Z","actor":"director","kind":"asked","to":"Gulls or terns?"}],` +
		`"created":"2026-01-02T03:04:05Z","updated":"2026-01-02T03:04:05Z"}`
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}

	show := func() ticketJSON {
		t.Helper()
		var tk ticketJSON
		if err := json.Unmarshal([]byte(mustFiles(t, root, "show", "gulls", "--json")), &tk); err != nil {
			t.Fatal(err)
		}
		return tk
	}
	closed := func(kind, reason string) {
		t.Helper()
		tk := show()
		last := tk.History[len(tk.History)-1]
		if tk.NeedsUser != nil || last.Kind != kind || last.Actor != "tester" || last.From != "Gulls or terns?" || last.To != reason {
			t.Fatalf("needs_user = %+v, last history = %+v, want %s", tk.NeedsUser, last, kind)
		}
	}

	mustFiles(t, root, "dismiss", "gulls")
	closed("dismissed", "")
	// An older server rejects a key it doesn't know, so closing adds none.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		History []map[string]any `json:"history"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	for k := range file.History[len(file.History)-1] {
		if !slices.Contains([]string{"at", "actor", "kind", "from", "to"}, k) {
			t.Fatalf("new history key %q", k)
		}
	}

	for _, args := range [][]string{
		{"dismiss", "gulls"},
		{"ask", "gulls", "--withdraw"},
		{"ask", "gulls"},
		{"ask", "gulls", "--withdraw", "--option", "x"},
	} {
		if out, err := runFiles(t, root, args...); err == nil {
			t.Fatalf("files %v succeeded: %s", args, out)
		}
	}

	mustFiles(t, root, "ask", "gulls", "Gulls or terns?")
	mustFiles(t, root, "ask", "gulls", "--withdraw", "settled in the session")
	closed("withdrawn", "settled in the session")

	// An agent can't pass its doing off as the user's.
	mustFiles(t, root, "ask", "gulls", "Gulls or terns?")
	t.Setenv("KANBAN_ACTOR", "director")
	if out, err := runFiles(t, root, "dismiss", "gulls"); err == nil {
		t.Fatalf("director dismissed: %s", out)
	}
	if tk := show(); tk.NeedsUser == nil {
		t.Fatal("the refused dismiss closed the question")
	}
}
