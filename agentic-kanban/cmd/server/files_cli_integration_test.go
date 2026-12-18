package server

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// runFiles runs `kanban files ARGS...` against root and returns its output.
func runFiles(t *testing.T, root string, args ...string) (string, error) {
	t.Helper()
	cmd := filesCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append([]string{"--root", root, "--as", "tester"}, args...))
	err := cmd.Execute()
	return out.String(), err
}

func mustFiles(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, err := runFiles(t, root, args...)
	if err != nil {
		t.Fatalf("files %v: %v\n%s", args, err, out)
	}
	return out
}

// TestFilesCLIRoundTrip drives a ticket through the commands an agent uses
// and checks the JSON they print.
func TestFilesCLIRoundTrip(t *testing.T) {
	root := t.TempDir()
	mustFiles(t, root, "init", "--name", "Demo", "--lanes", "Life")
	mustFiles(t, root, "new", "Guardrail lab", "--lane", "Life")
	mustFiles(t, root, "new", "Gulls", "--lane", "Life")
	mustFiles(t, root, "move", "gulls", "Backlog", "--before", "guardrail-lab")
	mustFiles(t, root, "note", "guardrail-lab", "posts too close", "--on", "a.png", "--at", "0.25,0.75")
	mustFiles(t, root, "ask", "guardrail-lab", "Galvanised or wood?", "--option", "galvanised", "--option", "wood")

	var inbox struct {
		Tickets []ticketJSON `json:"tickets"`
	}
	if err := json.Unmarshal([]byte(mustFiles(t, root, "list", "--inbox", "--json")), &inbox); err != nil {
		t.Fatal(err)
	}
	if len(inbox.Tickets) != 1 || inbox.Tickets[0].Slug != "guardrail-lab" {
		t.Fatalf("inbox = %+v, want guardrail-lab only", inbox.Tickets)
	}

	mustFiles(t, root, "answer", "guardrail-lab", "wood")
	var got ticketJSON
	if err := json.Unmarshal([]byte(mustFiles(t, root, "show", "guardrail-lab", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	if got.NeedsUser == nil || got.NeedsUser.Answer != "wood" {
		t.Fatalf("question = %+v, want answered wood", got.NeedsUser)
	}
	if got.ID != 0 {
		t.Fatalf("offline files show --json id = %d, want omitted (id is response-only)", got.ID)
	}
	if n := got.Notes; len(n) != 1 || n[0].X == nil || *n[0].X != 0.25 || *n[0].Y != 0.75 || n[0].Author != "tester" {
		t.Fatalf("notes = %+v, want one pinned at 0.25,0.75 by tester", n)
	}

	var all struct {
		Tickets  []ticketJSON `json:"tickets"`
		Problems []any        `json:"problems"`
	}
	if err := json.Unmarshal([]byte(mustFiles(t, root, "list", "--json")), &all); err != nil {
		t.Fatal(err)
	}
	if len(all.Tickets) != 2 || all.Tickets[0].Slug != "gulls" || all.Problems == nil {
		t.Fatalf("list = %+v problems=%v, want gulls first and an empty problems list", all.Tickets, all.Problems)
	}
}

// TestFilesCLIRefusesBadInput checks that bad input fails without a usage dump.
func TestFilesCLIRefusesBadInput(t *testing.T) {
	root := t.TempDir()
	mustFiles(t, root, "init", "--name", "Demo")
	mustFiles(t, root, "new", "One")
	for _, args := range [][]string{
		{"note", "missing", "text"},
		{"note", "one", "x", "--on", "a.png", "--at", "2,0.5"},
		{"note", "one", "x", "--at", "half"},
		{"move", "one", "Nowhere"},
		{"answer", "one", "yes"},
		{"attach", "one", filepath.Join(root, "absent.png")},
	} {
		out, err := runFiles(t, root, args...)
		if err == nil {
			t.Errorf("files %v succeeded, want an error", args)
		}
		if strings.Contains(out, "Usage:") {
			t.Errorf("files %v printed usage:\n%s", args, out)
		}
	}
}

func TestFilesDirectorReviewTip(t *testing.T) {
	root := t.TempDir()
	mustGit(t, root, "init", "-q")
	mustGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "initial")
	mustGit(t, root, "branch", "kanban/demo/example")
	mustFiles(t, root, "init", "--name", "Demo")
	mustFiles(t, root, "new", "Example")
	mustFiles(t, root, "note", "example", "Review: works", "--as", "director")
	var got ticketJSON
	if err := json.Unmarshal([]byte(mustFiles(t, root, "show", "example", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	tip, err := gitReviewOutput(root, "rev-parse", "HEAD")
	if err != nil || !got.HasReview(strings.TrimSpace(tip)) {
		t.Fatalf("notes = %+v, err = %v", got.Notes, err)
	}
}
