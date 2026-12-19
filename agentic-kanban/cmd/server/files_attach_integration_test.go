package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/kanbantest"
)

// TestFilesCLIAttachKeepsACopyAndDetachRecordsIt attaches a still from a
// throwaway directory with no server: the board points at a copy in the data
// dir's attachment store (the server knows no such board), which outlives the original. Detach then drops one
// entry and leaves the history saying so.
func TestFilesCLIAttachKeepsACopyAndDetachRecordsIt(t *testing.T) {
	data := t.TempDir()
	for k, v := range map[string]string{
		"KANBAN_DATA_DIR": data, "KANBAN_URL": "", "KANBAN_API_URL": kanbantest.New(t).Server.URL,
		"KANBAN_BOARD_ID": "", "KANBAN_SESSION_ID": "", "KANBAN_PROJECT_BOARDS": "", "KANBAN_ACTOR": "",
	} {
		t.Setenv(k, v)
	}
	root := t.TempDir()
	mustFiles(t, root, "init", "--name", "Stills", "--lanes", "Life")
	mustFiles(t, root, "new", "Coast", "--lane", "Life")

	shots := t.TempDir()
	shot := filepath.Join(shots, "coast.png")
	if err := os.WriteFile(shot, []byte("\x89PNG\r\n\x1a\nnot really"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustFiles(t, root, "attach", "coast", shot, "--caption", "coast")
	if err := os.RemoveAll(shots); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(root, "run.log")
	if err := os.WriteFile(logPath, []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustFiles(t, root, "attach", "coast", logPath, "--kind", "log")

	var got ticketJSON
	if err := json.Unmarshal([]byte(mustFiles(t, root, "show", "coast", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Attachments) != 2 {
		t.Fatalf("attachments = %+v, want two", got.Attachments)
	}
	still := got.Attachments[0]
	if !strings.HasPrefix(still.Path, filepath.Join(data, "attachments")+string(filepath.Separator)) || still.Source != shot {
		t.Fatalf("still = %+v, want a copy under %s/attachments with source %s", still, data, shot)
	}
	if _, err := os.Stat(still.Path); err != nil {
		t.Fatalf("kept copy: %v", err)
	}
	if got.Attachments[1].Path != logPath {
		t.Fatalf("log = %+v, want it left at %s", got.Attachments[1], logPath)
	}

	if _, err := runFiles(t, root, "detach", "coast", "2"); err == nil {
		t.Fatal("detach of an index past the end should fail")
	}
	if _, err := runFiles(t, root, "detach", "coast", "x"); err == nil {
		t.Fatal("detach of a non-number should fail")
	}
	mustFiles(t, root, "detach", "coast", "0")
	if err := json.Unmarshal([]byte(mustFiles(t, root, "show", "coast", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Path != logPath {
		t.Fatalf("attachments after detach = %+v, want only the log", got.Attachments)
	}
	last := got.History[len(got.History)-1]
	if last.Kind != "detached" || last.From != still.Path || last.Actor != "tester" {
		t.Fatalf("last history = %+v, want tester detaching %s", last, still.Path)
	}
}
