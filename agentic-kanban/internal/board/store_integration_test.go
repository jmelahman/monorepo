package board

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newBoard(t *testing.T) *Store {
	t.Helper()
	s, err := Init(t.TempDir(), Board{
		Name:    "Veloverse",
		Columns: []string{"Backlog", "Ready", "Doing", "Done"},
		Lanes:   []string{"Environment", "Life"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func slugs(ts []Ticket) string {
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.Column+":"+t.Slug)
	}
	return strings.Join(out, " ")
}

func TestCreateListAndOrder(t *testing.T) {
	s := newBoard(t)
	for _, title := range []string{"Guardrail lab", "Harbour boats", "Guardrail lab"} {
		if _, err := s.Create(Ticket{Title: title, Lane: "Life"}, "director"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Create(Ticket{Title: "Sheep on the Moor", Column: "Ready"}, "user"); err != nil {
		t.Fatal(err)
	}
	ts, problems, err := s.List(false)
	if err != nil || len(problems) != 0 {
		t.Fatalf("List: %v %v", err, problems)
	}
	want := "Backlog:guardrail-lab Backlog:harbour-boats Backlog:guardrail-lab-2 Ready:sheep-on-the-moor"
	if got := slugs(ts); got != want {
		t.Fatalf("order:\n got %s\nwant %s", got, want)
	}
	got, err := s.Get("harbour-boats")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.History) != 1 || got.History[0].Kind != EventCreated || got.History[0].Actor != "director" {
		t.Fatalf("history %+v", got.History)
	}
	// The file is what an agent would edit: indented, newline-terminated, no slug inside.
	data, err := os.ReadFile(filepath.Join(s.Root(), Dir, "tickets", "harbour-boats.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "{\n  \"title\": \"Harbour boats\",") || !strings.HasSuffix(string(data), "}\n") {
		t.Fatalf("file:\n%s", data)
	}
	if _, err := s.Get("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get missing: %v", err)
	}
}

func TestMoveRanksAndHistory(t *testing.T) {
	s := newBoard(t)
	for _, title := range []string{"a", "b", "c"} {
		if _, err := s.Create(Ticket{Title: title}, "u"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Move("c", "Backlog", "a", "u"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move("a", "Backlog", "b", "u"); err != nil {
		t.Fatal(err)
	}
	ts, _, _ := s.List(false)
	if got := slugs(ts); got != "Backlog:c Backlog:a Backlog:b" {
		t.Fatalf("after reorders: %s", got)
	}
	moved, err := s.Move("a", "Doing", "", "director")
	if err != nil {
		t.Fatal(err)
	}
	last := moved.History[len(moved.History)-1]
	if last.Kind != EventMoved || last.From != "Backlog" || last.To != "Doing" || last.Actor != "director" {
		t.Fatalf("move event %+v", last)
	}
	if _, err := s.Move("b", "Nowhere", "", "u"); err == nil {
		t.Fatal("moved to a column that doesn't exist")
	}
	if _, err := s.Move("b", "Doing", "c", "u"); err == nil {
		t.Fatal("moved above a ticket in another column")
	}
}

// A hand edit that breaks one ticket shows as a problem on that ticket; the
// rest of the board keeps working, and a bad edit through the store is refused.
func TestBrokenTicketsAreReportedNotFatal(t *testing.T) {
	s := newBoard(t)
	if _, err := s.Create(Ticket{Title: "good"}, "u"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.Root(), Dir, "tickets")
	bad := map[string]string{
		"truncated":  `{"title": "x", "column": "Backlog"`,
		"typo-field": `{"title": "x", "colum": "Backlog"}`,
		"no-column":  `{"title": "x", "column": "Someday"}`,
	}
	for name, body := range bad {
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Not tickets: a write in progress and a stray file.
	for _, name := range []string{".tmp-123", "README.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("junk"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ts, problems, err := s.List(false)
	if err != nil {
		t.Fatal(err)
	}
	if slugs(ts) != "Backlog:good" {
		t.Fatalf("tickets %s", slugs(ts))
	}
	if len(problems) != len(bad) {
		t.Fatalf("problems %+v", problems)
	}
	for _, p := range problems {
		if _, ok := bad[p.Slug]; !ok || p.Err == "" {
			t.Fatalf("problem %+v", p)
		}
	}
	if _, err := s.Update("good", "u", func(t *Ticket) error { t.Lane = "Underwater"; return nil }); err == nil {
		t.Fatal("saved a ticket in a lane the board doesn't have")
	}
	if got, _ := s.Get("good"); got.Lane != "" {
		t.Fatalf("refused edit was written: %+v", got)
	}
}

// Separate stores, as separate processes would be, adding notes at once:
// the lock keeps every read-modify-write whole.
func TestConcurrentWritersLoseNothing(t *testing.T) {
	s := newBoard(t)
	if _, err := s.Create(Ticket{Title: "busy"}, "u"); err != nil {
		t.Fatal(err)
	}
	const writers, each = 4, 25
	var wg sync.WaitGroup
	errs := make(chan error, writers*each)
	for w := range writers {
		other, err := Open(s.Root())
		if err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			for i := range each {
				_, err := other.AddNote("busy", Note{Author: "w", Text: strings.Repeat("x", w+i+1)})
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Get("busy")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Notes) != writers*each {
		t.Fatalf("%d notes, want %d", len(got.Notes), writers*each)
	}
}

func TestQuestionsAndPinnedNotes(t *testing.T) {
	s := newBoard(t)
	if _, err := s.Create(Ticket{Title: "verge"}, "director"); err != nil {
		t.Fatal(err)
	}
	asked, err := s.Ask("verge", "Keep the wider verge?", []string{"keep", "revert"}, "director")
	if err != nil || !asked.Waiting() {
		t.Fatalf("Ask: %v %+v", err, asked.NeedsUser)
	}
	if _, err := s.Answer("verge", "", "user"); err == nil {
		t.Fatal("took an empty answer")
	}
	done, err := s.Answer("verge", "revert", "user")
	if err != nil || done.Waiting() {
		t.Fatalf("Answer: %v %+v", err, done.NeedsUser)
	}
	kinds := make([]string, 0, len(done.History))
	for _, e := range done.History {
		kinds = append(kinds, e.Kind)
	}
	if strings.Join(kinds, ",") != "created,asked,answered" {
		t.Fatalf("history %v", kinds)
	}
	if _, err := s.Answer("verge", "keep", "user"); err == nil {
		t.Fatal("answered a question twice")
	}
	x, y := 0.25, 0.8
	pinned, err := s.AddNote("verge", Note{Author: "user", Text: "grass too flat here", On: "vael.png", X: &x, Y: &y})
	if err != nil || len(pinned.Notes) != 1 || pinned.Notes[0].At.IsZero() {
		t.Fatalf("pinned note: %v %+v", err, pinned.Notes)
	}
	far := 1.5
	if _, err := s.AddNote("verge", Note{Author: "user", Text: "off the edge", X: &far, Y: &y}); err == nil {
		t.Fatal("pinned a note outside its picture")
	}
}

func TestWatchSeesEveryWriter(t *testing.T) {
	s := newBoard(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	changes := make(chan Change, 64)
	watching := make(chan error, 1)
	go func() { watching <- s.Watch(ctx, func(c Change) { changes <- c }) }()
	time.Sleep(50 * time.Millisecond) // let the watch start

	want := func(c Change) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case got := <-changes:
				if got == c {
					return
				}
			case <-deadline:
				t.Fatalf("no %+v", c)
			}
		}
	}
	if _, err := s.Create(Ticket{Title: "watched"}, "u"); err != nil {
		t.Fatal(err)
	}
	want(Change{Kind: ChangeTicket, Slug: "watched"})

	// An agent editing the file directly.
	path := filepath.Join(s.Root(), Dir, "tickets", "watched.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(data), `"title": "watched"`, `"title": "watched closely"`, 1)
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	want(Change{Kind: ChangeTicket, Slug: "watched"})
	if got, _ := s.Get("watched"); got.Title != "watched closely" {
		t.Fatalf("title %q", got.Title)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	want(Change{Kind: ChangeRemoved, Slug: "watched"})

	cancel()
	if err := <-watching; err != nil {
		t.Fatal(err)
	}
	close(changes)
	for c := range changes {
		if strings.HasPrefix(c.Slug, tmpPrefix) || strings.HasPrefix(c.Slug, ".") {
			t.Fatalf("reported a temporary file: %+v", c)
		}
	}
}

func TestInitAndOpen(t *testing.T) {
	root := t.TempDir()
	if _, err := Open(root); !errors.Is(err, ErrNoBoard) {
		t.Fatalf("Open empty: %v", err)
	}
	if _, err := Init(root, Board{Name: "x", Columns: []string{"A", "A"}}); err == nil {
		t.Fatal("made a board with a repeated column")
	}
	if _, err := Init(root, Board{Name: "x", Columns: []string{"A"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Init(root, Board{Name: "y", Columns: []string{"B"}}); err == nil {
		t.Fatal("Init overwrote a board")
	}
	if _, err := Open(root); err != nil {
		t.Fatal(err)
	}
}

func TestDirectorModeParsingAndValidation(t *testing.T) {
	// Nil board and board without director default to interactive.
	if got := (*Board)(nil).Limits().Mode; got != ModeInteractive {
		t.Fatalf("nil board mode = %q, want %q", got, ModeInteractive)
	}
	s := newBoard(t)
	b, err := s.Board()
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Limits().Mode; got != ModeInteractive {
		t.Fatalf("default mode = %q, want %q", got, ModeInteractive)
	}

	// Valid modes persist through board.json.
	for _, mode := range []string{ModeOperator, ModeInteractive} {
		updated, err := s.UpdateDirector(func(d *Director) { d.Mode = mode })
		if err != nil {
			t.Fatalf("UpdateDirector(%q): %v", mode, err)
		}
		if got := updated.Limits().Mode; got != mode {
			t.Fatalf("updated mode = %q, want %q", got, mode)
		}
		reopened, err := Open(s.Root())
		if err != nil {
			t.Fatalf("Open(%q): %v", mode, err)
		}
		rb, err := reopened.Board()
		if err != nil {
			t.Fatalf("Board(%q): %v", mode, err)
		}
		if got := rb.Limits().Mode; got != mode {
			t.Fatalf("reopened mode = %q, want %q", got, mode)
		}
	}

	// Invalid mode is rejected on Init, UpdateDirector, and hand-edited board.json.
	if _, err := Init(t.TempDir(), Board{
		Name:     "Bad",
		Columns:  []string{"Backlog"},
		Director: &Director{Mode: "autopilot"},
	}); err == nil {
		t.Fatal("Init accepted invalid director mode")
	}
	if _, err := s.UpdateDirector(func(d *Director) { d.Mode = "autopilot" }); err == nil {
		t.Fatal("UpdateDirector accepted invalid director mode")
	}
	raw := `{"version":1,"name":"Hand","columns":["Backlog"],"director":{"mode":"bogus"}}`
	badRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(badRoot, Dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badRoot, Dir, "board.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(badRoot); err == nil {
		t.Fatal("Open accepted invalid director mode in board.json")
	}
}

func TestDirectorHarnessLimitsValidation(t *testing.T) {
	s := newBoard(t)
	want := map[string]int{"claude": 0, "agy": 2, "opencode": 4}
	updated, err := s.UpdateDirector(func(d *Director) { d.HarnessLimits = want })
	if err != nil {
		t.Fatalf("UpdateDirector valid harness_limits: %v", err)
	}
	for id, lim := range want {
		got, ok := updated.Limits().HarnessLimit(id)
		if !ok || got != lim {
			t.Fatalf("HarnessLimit(%q) = (%d, %v), want (%d, true)", id, got, ok, lim)
		}
	}
	if _, ok := updated.Limits().HarnessLimit("codex"); ok {
		t.Fatal("unlisted harness should not report a limit")
	}

	// Negative limits and empty harness names are rejected on Init,
	// UpdateDirector, and hand-edited board.json.
	for _, bad := range []map[string]int{
		{"agy": -1},
		{"": 2},
		{"  ": 1},
	} {
		if _, err := Init(t.TempDir(), Board{
			Name:     "Bad",
			Columns:  []string{"Backlog"},
			Director: &Director{HarnessLimits: bad},
		}); err == nil {
			t.Fatalf("Init accepted invalid harness_limits %v", bad)
		}
		if _, err := s.UpdateDirector(func(d *Director) { d.HarnessLimits = bad }); err == nil {
			t.Fatalf("UpdateDirector accepted invalid harness_limits %v", bad)
		}
	}
	badRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(badRoot, Dir), 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `{"version":1,"name":"Hand","columns":["Backlog"],"director":{"harness_limits":{"claude":-1}}}`
	if err := os.WriteFile(filepath.Join(badRoot, Dir, "board.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(badRoot); err == nil {
		t.Fatal("Open accepted negative harness_limits in board.json")
	}
}

func TestInvalidSlugsRejectedBeforeFilesystemAccess(t *testing.T) {
	s := newBoard(t)
	if _, err := s.Create(Ticket{Title: "safe"}, "u"); err != nil {
		t.Fatal(err)
	}
	bad := []string{"", ".", "..", "../x", "..%2F..%2Fx", "/etc/passwd", "a/b", "UPPER", "-lead", "under_score"}
	for _, sl := range bad {
		if _, err := s.Get(sl); !errors.Is(err, ErrInvalidSlug) {
			t.Errorf("Get(%q) = %v; want ErrInvalidSlug", sl, err)
		}
		if _, err := s.Update(sl, "u", func(t *Ticket) error { return nil }); !errors.Is(err, ErrInvalidSlug) {
			t.Errorf("Update(%q) = %v; want ErrInvalidSlug", sl, err)
		}
		if _, err := s.Put(sl, "u", func(t *Ticket, created bool) error { return nil }); !errors.Is(err, ErrInvalidSlug) {
			t.Errorf("Put(%q) = %v; want ErrInvalidSlug", sl, err)
		}
		if _, err := s.Move(sl, "Doing", "", "u"); !errors.Is(err, ErrInvalidSlug) {
			t.Errorf("Move(%q) = %v; want ErrInvalidSlug", sl, err)
		}
		if err := s.Remove(sl); !errors.Is(err, ErrInvalidSlug) {
			t.Errorf("Remove(%q) = %v; want ErrInvalidSlug", sl, err)
		}
	}
	// A file named like a traversal target outside tickets is never created.
	if _, err := os.Stat(filepath.Join(s.Root(), "outside.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("outside.json exists after invalid slug operations: %v", err)
	}
}

func TestColumnSortValidation(t *testing.T) {
	s := newBoard(t)
	b, err := s.Board()
	if err != nil {
		t.Fatal(err)
	}
	if !b.NewestFirst("Done") {
		t.Fatalf("Done default = false; want newest-first")
	}
	if _, err := s.UpdateBoard(func(b *Board) error {
		b.ColumnSort = map[string]string{"Done": ColumnSortNewestFirst}
		return nil
	}); err != nil {
		t.Fatalf("UpdateBoard valid column_sort: %v", err)
	}
	reopened, err := Open(s.Root())
	if err != nil {
		t.Fatal(err)
	}
	rb, err := reopened.Board()
	if err != nil {
		t.Fatal(err)
	}
	if !rb.NewestFirst("Done") || rb.NewestFirst("Backlog") {
		t.Fatalf("NewestFirst modes = %v", rb.ColumnSort)
	}
	if _, err := s.UpdateBoard(func(b *Board) error {
		b.ColumnSort = nil
		return nil
	}); err != nil {
		t.Fatalf("UpdateBoard nil column_sort: %v", err)
	}
	rb, err = reopened.Board()
	if err != nil {
		t.Fatal(err)
	}
	if rb.ColumnSort != nil || !rb.NewestFirst("Done") || rb.NewestFirst("Backlog") {
		t.Fatalf("NewestFirst modes = %v, want Done default only", rb.ColumnSort)
	}

	for _, bad := range []map[string]string{
		{"Someday": ColumnSortNewestFirst},
		{"Done": "oldest-first"},
		{"Done": ""},
	} {
		if _, err := Init(t.TempDir(), Board{
			Name:       "Bad",
			Columns:    []string{"Backlog", "Done"},
			ColumnSort: bad,
		}); err == nil {
			t.Fatalf("Init accepted invalid column_sort %v", bad)
		}
		if _, err := s.UpdateBoard(func(b *Board) error {
			b.ColumnSort = bad
			return nil
		}); err == nil {
			t.Fatalf("UpdateBoard accepted invalid column_sort %v", bad)
		}
	}
}
