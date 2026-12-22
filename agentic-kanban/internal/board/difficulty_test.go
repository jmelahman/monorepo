package board

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newDifficultyStore(t *testing.T) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	s, err := Init(root, Board{Name: "b", Columns: []string{"Ready", "Doing"}})
	if err != nil {
		t.Fatal(err)
	}
	return s, root
}

func TestDifficultyIsKeptInHistory(t *testing.T) {
	s, root := newDifficultyStore(t)
	tk, err := s.Create(Ticket{Title: "Work", Column: "Ready", Difficulty: "s"}, "director")
	if err != nil || tk.Difficulty != "S" {
		t.Fatalf("create = %q, %v", tk.Difficulty, err)
	}
	if _, err := s.Update(tk.Slug, "kanban", func(t *Ticket) error {
		t.History = append(t.History, Event{At: t.Updated, Kind: EventDispatched, Actor: "kanban", Harness: "agy"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for range 2 { // setting the same value again adds nothing
		if _, err := s.SetDifficulty(tk.Slug, "L", "director"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SetDifficulty(tk.Slug, "XL", "director"); err == nil {
		t.Error("XL was accepted")
	}
	got, err := s.Get(tk.Slug)
	if err != nil || got.Difficulty != "L" {
		t.Fatalf("difficulty = %q, %v; want L", got.Difficulty, err)
	}
	es := got.Estimates()
	if len(es) != 2 || es[0].To != "S" || es[0].AfterDispatch || es[1].From != "S" || es[1].To != "L" || !es[1].AfterDispatch {
		t.Fatalf("estimates = %+v", es)
	}
	raw, err := os.ReadFile(filepath.Join(root, Dir, "tickets", tk.Slug+".json"))
	if err != nil {
		t.Fatal(err)
	}
	// A server from before the field refuses a file with a key it doesn't know.
	if strings.Contains(string(raw), `"difficulty"`) {
		t.Errorf("the ticket file has a difficulty key:\n%s", raw)
	}
}

func TestDifficultyFromOlderOrNewerFiles(t *testing.T) {
	s, root := newDifficultyStore(t)
	for name, c := range map[string]struct{ extra, want string }{
		"plain":  {``, ""},
		"title":  {`,"title":"Fix (M)"`, "M"},
		"label":  {`,"labels":["bug","l"]`, "L"},
		"byhand": {`,"difficulty":"s"`, "S"},
		"newer":  {`,"history":[{"at":"2026-12-01T00:00:00Z","actor":"x","kind":"estimated","to":"XXL"}]`, ""},
	} {
		title := `"title":"Fix",`
		if strings.Contains(c.extra, "title") {
			title = ""
		}
		raw := `{` + title + `"column":"Ready","created":"2026-12-01T00:00:00Z","updated":"2026-12-01T00:00:00Z"` + c.extra + `}`
		if err := os.WriteFile(filepath.Join(root, Dir, "tickets", name+".json"), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		tk, err := s.Get(name)
		if err != nil || tk.Difficulty != c.want {
			t.Errorf("%s: difficulty = %q, %v; want %q", name, tk.Difficulty, err, c.want)
		}
	}
	// Relabelling a ticket estimates it, by whoever did it.
	tk, err := s.SetLabels("plain", []string{"M"}, "director")
	if err != nil || tk.Difficulty != "M" || len(tk.Estimates()) != 1 || tk.Estimates()[0].Actor != "director" {
		t.Errorf("after a size label: %q, %+v, %v", tk.Difficulty, tk.Estimates(), err)
	}
}

func TestChangesNeededTakesBackAnApproval(t *testing.T) {
	const tip = "1111111111111111111111111111111111111111"
	tk := Ticket{Notes: []Note{{Author: "director", Text: "Review: approved", ReviewedSHA: tip}}}
	if !tk.HasReview(tip) {
		t.Fatal("approval not seen")
	}
	tk.Notes = append(tk.Notes, Note{Author: "worker", Text: ChangesNeededPrefix + " (bug): no" + ReviewedSuffix(tip)})
	if !tk.HasReview(tip) {
		t.Error("a worker took back the approval")
	}
	tk.Notes = append(tk.Notes, Note{Author: "director", Text: ChangesNeededPrefix + " (bug): no" + ReviewedSuffix(tip)})
	if tk.HasReview(tip) {
		t.Error("still approved after changes needed")
	}
}
