package board

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func untriagedBoard(t *testing.T) *Store {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, Dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, Dir, "scout.md"), []byte("# Scout\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Init(root, Board{
		Name:    "Triage",
		Columns: []string{"Untriaged", "Backlog", "Ready", "Doing", "Done"},
		Director: &Director{Staff: []StaffAgent{{
			Name: "scout", Harness: "opencode", BriefFile: ".board/scout.md",
		}}},
	})
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	return s
}

func TestDefaultColumnByActor(t *testing.T) {
	s := untriagedBoard(t)
	for _, tc := range []struct {
		actor string
		want  string
	}{
		{"user", "Backlog"},
		{"tester", "Backlog"},
		{"director", "Untriaged"},
		{"worker", "Untriaged"},
		{"auto-review", "Untriaged"},
		{"scout", "Untriaged"},
		{"staff", "Untriaged"},
	} {
		tk, err := s.Create(Ticket{Title: "From " + tc.actor}, tc.actor)
		if err != nil {
			t.Fatalf("Create(%s): %v", tc.actor, err)
		}
		if tk.Column != tc.want {
			t.Errorf("Create by %s column = %q, want %q", tc.actor, tk.Column, tc.want)
		}
		if tk.Reporter != tc.actor {
			t.Errorf("Create by %s reporter = %q, want %q", tc.actor, tk.Reporter, tc.actor)
		}
		if hist := tk.History; len(hist) == 0 || hist[0].Actor != tc.actor || hist[0].Kind != EventCreated {
			t.Errorf("Create by %s history = %+v", tc.actor, hist)
		}
	}

	// A board without Untriaged keeps the first column for every actor.
	plain, err := Init(t.TempDir(), Board{Name: "Plain", Columns: []string{"Backlog", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := plain.Create(Ticket{Title: "Agent"}, "director")
	if err != nil || dir.Column != "Backlog" {
		t.Fatalf("plain board director ticket = %+v, %v; want Backlog", dir, err)
	}
}

func TestReporterAndLabelsExposedInJSON(t *testing.T) {
	s := untriagedBoard(t)
	tk, err := s.Create(Ticket{Title: "Slow board", Labels: []string{"bug", " performance ", "bug"}}, "director")
	if err != nil {
		t.Fatal(err)
	}
	if len(tk.Labels) != 2 || tk.Labels[0] != "bug" || tk.Labels[1] != "performance" {
		t.Fatalf("labels = %v, want normalized [bug performance]", tk.Labels)
	}
	raw, err := json.Marshal(tk)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["reporter"] != "director" {
		t.Errorf("ticket JSON reporter = %v, want director", got["reporter"])
	}
	got2, err := s.Get(tk.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if got2.Reporter != "director" {
		t.Errorf("stored reporter = %q, want director", got2.Reporter)
	}

	if !ReporterMatches("user", "user") || ReporterMatches("director", "user") {
		t.Error("user reporter filter mismatch")
	}
	if !ReporterMatches("director", "agent") || !ReporterMatches("scout", "agent", "scout") {
		t.Error("agent reporter filter mismatch")
	}
	if !ReporterMatches("worker", "worker") || ReporterMatches("worker", "director") {
		t.Error("named reporter filter mismatch")
	}
}

func TestUntriagedMovesAndLabels(t *testing.T) {
	s := untriagedBoard(t)
	tk, err := s.Create(Ticket{Title: "Agent idea"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(tk.Slug, "Backlog", "", "director"); !errors.Is(err, ErrUntriaged) {
		t.Fatalf("director move out of Untriaged error = %v, want ErrUntriaged", err)
	}
	if _, err := s.Move(tk.Slug, "Backlog", "", "worker"); !errors.Is(err, ErrUntriaged) {
		t.Fatalf("worker move out of Untriaged error = %v, want ErrUntriaged", err)
	}
	if moved, err := s.Move(tk.Slug, "Backlog", "", "user"); err != nil || moved.Column != "Backlog" {
		t.Fatalf("user move out of Untriaged = %+v, %v", moved, err)
	}

	// The director may move a ticket out once the user has answered it.
	tk2, err := s.Create(Ticket{Title: "Ask first"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ask(tk2.Slug, "Is this worth doing?", nil, "director"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(tk2.Slug, "Backlog", "", "director"); !errors.Is(err, ErrUntriaged) {
		t.Fatalf("director move before answer error = %v, want ErrUntriaged", err)
	}
	if _, err := s.Answer(tk2.Slug, "yes", "user"); err != nil {
		t.Fatal(err)
	}
	if moved, err := s.Move(tk2.Slug, "Backlog", "", "director"); err != nil || moved.Column != "Backlog" {
		t.Fatalf("director move after answer = %+v, %v", moved, err)
	}

	// An agent answering its own question does not unlock the director move.
	tk3, err := s.Create(Ticket{Title: "Self answered"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ask(tk3.Slug, "Should this move?", nil, "director"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Answer(tk3.Slug, "yes", "director"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(tk3.Slug, "Backlog", "", "director"); !errors.Is(err, ErrUntriaged) {
		t.Fatalf("director move after agent answer error = %v, want ErrUntriaged", err)
	}

	labels, err := s.SetLabels(tk.Slug, []string{"feature", " chore ", "feature", ""}, "user")
	if err != nil {
		t.Fatal(err)
	}
	if len(labels.Labels) != 2 || labels.Labels[0] != "feature" || labels.Labels[1] != "chore" {
		t.Fatalf("SetLabels = %v, want [feature chore]", labels.Labels)
	}
}
