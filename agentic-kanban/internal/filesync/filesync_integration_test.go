package filesync

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/session"
)

type recordedTicketEvent struct {
	typ    string
	ticket db.Ticket
}

// recorder is a real Publisher that keeps the event types and ticket payloads it saw.
type recorder struct {
	mu      sync.Mutex
	types   []string
	tickets []recordedTicketEvent
	kick    func(int64)
}

func (r *recorder) Publish(boardID int64, typ string, data any) {
	var tk *db.Ticket
	if t, ok := data.(*db.Ticket); ok && t != nil {
		copied := *t
		tk = &copied
	}
	r.mu.Lock()
	r.types = append(r.types, typ)
	if tk != nil {
		r.tickets = append(r.tickets, recordedTicketEvent{typ: typ, ticket: *tk})
	}
	kick := r.kick
	r.mu.Unlock()
	if kick != nil {
		kick(boardID)
	}
}

func (r *recorder) ticketEvents() []recordedTicketEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.tickets)
}

type fixture struct {
	t           *testing.T
	db          *db.Store
	board       *db.Board
	root        string
	rec         *recorder
	cols        map[string]int64
	syncer      *Syncer
	watchReady  chan struct{}
	started     chan struct{}
	startedOnce sync.Once
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	root := t.TempDir()
	b := &db.Board{Name: "Demo", Slug: "demo", RepoPath: root, BaseBranch: "main"}
	if err := store.CreateBoard(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(context.Background(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, db: store, board: b, root: root, rec: &recorder{}, cols: map[string]int64{}, watchReady: make(chan struct{}, 4), started: make(chan struct{})}
	for _, c := range cols {
		f.cols[c.Name] = c.ID
	}
	return f
}

// start runs a Syncer until the test ends.
func (f *fixture) start() *Syncer {
	f.t.Helper()
	return f.startWithOptions(Options{})
}

func (f *fixture) startWithOptions(opts Options) *Syncer {
	f.t.Helper()
	opts.Settle = 20 * time.Millisecond
	s := New(f.db, f.rec, opts)
	f.syncer = s
	f.rec.mu.Lock()
	f.rec.kick = s.Kick
	f.rec.mu.Unlock()
	s.onWatchReady = func() {
		f.startedOnce.Do(func() { close(f.started) })
		select {
		case f.watchReady <- struct{}{}:
		default:
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := s.Run(ctx); err != nil {
			f.t.Error(err)
		}
	}()
	f.t.Cleanup(func() { cancel(); <-done })
	return s
}

func (f *fixture) newTicket(title, slug, column string) db.Ticket {
	f.t.Helper()
	t := db.Ticket{BoardID: f.board.ID, ColumnID: f.cols[column], Title: title, Slug: slug}
	if err := f.db.CreateTicket(context.Background(), &t); err != nil {
		f.t.Fatal(err)
	}
	return t
}

func (f *fixture) files() *board.Store {
	f.t.Helper()
	var s *board.Store
	f.eventually("the board's files exist", func() bool {
		var err error
		s, err = board.Open(f.root)
		return err == nil
	})
	return s
}

// dbTicket returns the database's ticket with slug, or false.
func (f *fixture) dbTicket(slug string) (db.Ticket, bool) {
	ts, err := f.db.ListTickets(context.Background(), f.board.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	arch, err := f.db.ListArchivedTickets(context.Background(), f.board.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, t := range append(ts, arch...) {
		if t.Slug == slug {
			return t, true
		}
	}
	return db.Ticket{}, false
}

func (f *fixture) dbOrder(column string) []string {
	ts, err := f.db.ListTicketsInColumn(context.Background(), f.cols[column])
	if err != nil {
		f.t.Fatal(err)
	}
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.Slug)
	}
	return out
}

func (f *fixture) eventually(what string, ok func() bool) {
	f.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			f.t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitBaselined waits until a sync has completed after the ticket files
// last changed, so the syncer's activity baseline (what it has already
// reported) reflects the current files. An edit made before the baseline is
// treated as made while the server was down: it reports activity, but no
// ticket event. See REGRESSIONS.md: "A file edit between a sync's write and
// its snapshot is un-synced, not carried".
func (f *fixture) waitBaselined() {
	f.t.Helper()
	f.sync()
}

// waitStarted waits until the syncer has adopted the board and its watcher is
// ready.
func (f *fixture) waitStarted() {
	f.t.Helper()
	select {
	case <-f.started:
	case <-time.After(5 * time.Second):
		f.t.Fatal("syncer did not start watching the board")
	}
}

// sync runs a board sync and waits for it to finish, so tests don't depend on
// the watcher debounce or the syncer's settle timer to pick up their edits.
func (f *fixture) sync() {
	f.t.Helper()
	f.waitStarted()
	if err := f.syncer.Sync(context.Background(), f.board.ID); err != nil {
		f.t.Fatal(err)
	}
}

func TestAdoptWritesTheDatabasesTickets(t *testing.T) {
	f := newFixture(t)
	f.newTicket("First", "first", "Backlog")
	f.newTicket("Second", "second", "Backlog")
	done := f.newTicket("Old", "old", "Done")
	if err := f.db.ArchiveTicket(context.Background(), done.ID); err != nil {
		t.Fatal(err)
	}
	f.start()

	fs := f.files()
	f.eventually("three ticket files", func() bool {
		ts, _, err := fs.List(true)
		return err == nil && len(ts) == 3
	})
	b, err := fs.Board()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(b.Columns, []string{"Backlog", "Ready", "Doing", "Review", "Done"}) {
		t.Errorf("columns = %v", b.Columns)
	}
	ts, _, _ := fs.List(false)
	if len(ts) != 2 || ts[0].Slug != "first" || ts[1].Slug != "second" {
		t.Errorf("active tickets = %+v, want first then second", ts)
	}
	if old, err := fs.Get("old"); err != nil || !old.Archived {
		t.Errorf("old = %+v, %v; want archived", old, err)
	}
	if data, err := os.ReadFile(filepath.Join(f.root, board.Dir, ".gitignore")); err != nil || !strings.Contains(string(data), ".lock") {
		t.Errorf(".gitignore = %q, %v", data, err)
	}
}

// TestAdoptKeepsTheDatabasesTimes checks that writing .board/ from the
// database keeps when each ticket was made and archived, not when the files
// were written.
func TestAdoptKeepsTheDatabasesTimes(t *testing.T) {
	f := newFixture(t)
	old := f.newTicket("Old", "old", "Done")
	if err := f.db.ArchiveTicket(context.Background(), old.ID); err != nil {
		t.Fatal(err)
	}
	f.newTicket("Open", "open", "Backlog")
	made, archived := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC), time.Date(2026, 4, 2, 10, 30, 0, 0, time.UTC)
	if _, err := f.db.DB().Exec(`UPDATE tickets SET created_at=?, archived_at=CASE WHEN archived_at IS NULL THEN NULL ELSE ? END WHERE board_id=?`,
		made.Unix(), archived.Unix(), f.board.ID); err != nil {
		t.Fatal(err)
	}
	f.start()

	fs := f.files()
	f.eventually("both ticket files", func() bool {
		ts, _, err := fs.List(true)
		return err == nil && len(ts) == 2
	})
	got, err := fs.Get("old")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Created.Equal(made) {
		t.Errorf("created = %v, want %v", got.Created, made)
	}
	want := []board.Event{
		{At: made, Actor: Actor, Kind: board.EventCreated, To: "Done"},
		{At: archived, Actor: Actor, Kind: board.EventArchived},
	}
	if !slices.Equal(got.History, want) {
		t.Errorf("old's history = %+v, want %+v", got.History, want)
	}
	open, err := fs.Get("open")
	if err != nil {
		t.Fatal(err)
	}
	if want := []board.Event{{At: made, Actor: Actor, Kind: board.EventCreated, To: "Backlog"}}; !slices.Equal(open.History, want) {
		t.Errorf("open's history = %+v, want %+v", open.History, want)
	}
}

func TestFileEditsReachTheDatabase(t *testing.T) {
	f := newFixture(t)
	f.newTicket("Existing", "existing", "Backlog")
	f.start()
	fs := f.files()
	f.eventually("existing's file", func() bool { _, err := fs.Get("existing"); return err == nil })

	if _, err := fs.Create(board.Ticket{Title: "From an agent", Body: "hello"}, "agent"); err != nil {
		t.Fatal(err)
	}
	f.eventually("the agent's ticket in the database", func() bool {
		tk, ok := f.dbTicket("from-an-agent")
		return ok && tk.Body == "hello" && tk.ColumnID == f.cols["Backlog"]
	})

	if _, err := fs.Update("existing", "agent", func(t *board.Ticket) error {
		t.Title, t.Column = "Renamed", "Review"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.eventually("the rename and move", func() bool {
		tk, ok := f.dbTicket("existing")
		return ok && tk.Title == "Renamed" && tk.ColumnID == f.cols["Review"]
	})

	if _, err := fs.Update("from-an-agent", "agent", func(t *board.Ticket) error { t.Archived = true; return nil }); err != nil {
		t.Fatal(err)
	}
	f.eventually("the archive", func() bool {
		tk, ok := f.dbTicket("from-an-agent")
		return ok && tk.ArchivedAt != nil
	})

	if err := fs.Remove("existing"); err != nil {
		t.Fatal(err)
	}
	f.eventually("the delete", func() bool { _, ok := f.dbTicket("existing"); return !ok })
	// The row goes before its event is published. This sync waits for the one
	// that deleted it, which publishes while it still holds the board.
	f.sync()

	f.rec.mu.Lock()
	types := slices.Clone(f.rec.types)
	f.rec.mu.Unlock()
	for _, want := range []string{"ticket_created", "ticket_updated", "ticket_moved", "ticket_archived", "ticket_deleted"} {
		if !slices.Contains(types, want) {
			t.Errorf("events %v lack %s", types, want)
		}
	}
}

func TestDatabaseEditsReachTheFiles(t *testing.T) {
	f := newFixture(t)
	f.start()
	fs := f.files()

	tk := f.newTicket("From the UI", "from-the-ui", "Backlog")
	f.sync()
	f.eventually("its file", func() bool { _, err := fs.Get("from-the-ui"); return err == nil })

	// Agents' notes survive the server rewriting the ticket.
	if _, err := fs.AddNote("from-the-ui", board.Note{Author: "agent", Text: "keep me"}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.MoveTicket(context.Background(), tk.ID, f.cols["Doing"], 1); err != nil {
		t.Fatal(err)
	}
	tk.Body = "now with a body"
	if err := f.db.UpdateTicket(context.Background(), &tk); err != nil {
		t.Fatal(err)
	}
	f.sync()
	f.eventually("the move and body in the file", func() bool {
		ft, err := fs.Get("from-the-ui")
		return err == nil && ft.Column == "Doing" && ft.Body == "now with a body"
	})
	ft, _ := fs.Get("from-the-ui")
	if len(ft.Notes) != 1 || ft.Notes[0].Text != "keep me" {
		t.Errorf("notes = %+v, want the agent's note kept", ft.Notes)
	}
	if kinds := historyKinds(ft); !slices.Contains(kinds, board.EventMoved) {
		t.Errorf("history %v lacks the move", kinds)
	}

	if err := f.db.DeleteTicket(context.Background(), tk.ID); err != nil {
		t.Fatal(err)
	}
	f.sync()
	f.eventually("the file removed", func() bool { _, err := fs.Get("from-the-ui"); return err != nil })
}

func TestReorderInFilesReachesTheDatabase(t *testing.T) {
	f := newFixture(t)
	for _, sl := range []string{"a", "b", "c"} {
		f.newTicket(strings.ToUpper(sl), sl, "Backlog")
	}
	f.start()
	fs := f.files()
	f.eventually("three files", func() bool { ts, _, _ := fs.List(false); return len(ts) == 3 })

	if _, err := fs.Move("c", "Backlog", "a", "agent"); err != nil {
		t.Fatal(err)
	}
	f.eventually("c on top in the database", func() bool {
		return slices.Equal(f.dbOrder("Backlog"), []string{"c", "a", "b"})
	})
}

func TestEditsWhileStoppedWinOnStart(t *testing.T) {
	f := newFixture(t)
	f.newTicket("Before", "before", "Backlog")
	ctx, cancel := context.WithCancel(context.Background())
	first := New(f.db, f.rec, Options{Settle: 20 * time.Millisecond})
	done := make(chan struct{})
	go func() { defer close(done); _ = first.Run(ctx) }()
	fs := f.files()
	f.eventually("before's file", func() bool { _, err := fs.Get("before"); return err == nil })
	cancel()
	<-done

	if _, err := fs.Update("before", "agent", func(t *board.Ticket) error { t.Title = "Edited offline"; return nil }); err != nil {
		t.Fatal(err)
	}
	f.start()
	f.eventually("the offline edit in the database", func() bool {
		tk, ok := f.dbTicket("before")
		return ok && tk.Title == "Edited offline"
	})
}

// Deleting a piece of the mirror, or the whole .board directory, must never
// read as deleting tickets from the database: the server re-exports the
// missing files from the database.
func TestDeletedMirrorIsReExportedFromDatabase(t *testing.T) {
	for _, tc := range []struct {
		name        string
		remove      string
		waitRewatch bool
	}{
		{"tickets dir", filepath.Join(board.Dir, "tickets"), true},
		{"board.json", filepath.Join(board.Dir, "board.json"), false},
		{"whole .board dir", board.Dir, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.newTicket("First", "first", "Backlog")
			f.newTicket("Second", "second", "Doing")
			f.start()
			fs := f.files()
			f.eventually("both ticket files", func() bool {
				_, errA := fs.Get("first")
				_, errB := fs.Get("second")
				return errA == nil && errB == nil
			})
			// Consume the initial watcher-ready signal; the next one is the
			// watcher re-attaching after the mirror is recreated.
			select {
			case <-f.watchReady:
			case <-time.After(5 * time.Second):
				t.Fatal("watcher did not become ready")
			}

			if err := os.RemoveAll(filepath.Join(f.root, tc.remove)); err != nil {
				t.Fatal(err)
			}

			var restored *board.Store
			f.eventually("board.json and both ticket files restored", func() bool {
				var err error
				restored, err = board.Open(f.root)
				if err != nil {
					return false
				}
				_, errA := restored.Get("first")
				_, errB := restored.Get("second")
				return errA == nil && errB == nil
			})
			for _, slug := range []string{"first", "second"} {
				if _, ok := f.dbTicket(slug); !ok {
					t.Errorf("%s disappeared from the database", slug)
				}
			}
			cols, err := f.db.ListColumns(context.Background(), f.board.ID)
			if err != nil || len(cols) != 5 {
				t.Errorf("columns = %d, %v; want 5", len(cols), err)
			}
			// The recreated mirror is still watched: if its directory was
			// replaced, wait for the watcher to re-attach, then a later file
			// edit syncs.
			if tc.waitRewatch {
				select {
				case <-f.watchReady:
				case <-time.After(5 * time.Second):
					t.Fatal("watcher did not re-attach after the mirror was restored")
				}
			}
			if _, err := restored.Update("first", "director", func(t *board.Ticket) error {
				t.Title = "Edited after restore"
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			f.eventually("the edit after restore in the database", func() bool {
				tk, ok := f.dbTicket("first")
				return ok && tk.Title == "Edited after restore"
			})
		})
	}
}

func TestBrokenFileLeavesItsTicketAlone(t *testing.T) {
	f := newFixture(t)
	f.newTicket("Fragile", "fragile", "Backlog")
	s := f.start()
	fs := f.files()
	f.eventually("fragile's file", func() bool { _, err := fs.Get("fragile"); return err == nil })

	if err := os.WriteFile(filepath.Join(f.root, board.Dir, "tickets", "fragile.json"), []byte("{oops"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(context.Background(), f.board.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.dbTicket("fragile"); !ok {
		t.Fatal("a broken file deleted its ticket")
	}
}

func TestGitCommitRecordsOnlyTheBoard(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q", "-b", "main")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.com")
	git("config", "commit.gpgsign", "false")
	sub := filepath.Join(root, "game")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "other.txt"), []byte("not mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "game/other.txt")
	fs, err := board.Init(sub, board.Board{Name: "Game", Columns: []string{"Backlog"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Create(board.Ticket{Title: "One"}, "agent"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	if err := GitCommit(context.Background(), sub); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(git("log", "--format=%s")); got != "chore(game): update the board" {
		t.Errorf("log = %q", got)
	}
	files := git("show", "--name-only", "--format=")
	if strings.Contains(files, "other.txt") || strings.Contains(files, ".lock") || !strings.Contains(files, "game/.board/tickets/one.json") {
		t.Errorf("committed %q, want only the board's files", files)
	}
	if staged := git("diff", "--cached", "--name-only"); !strings.Contains(staged, "other.txt") {
		t.Errorf("other.txt should still be staged, staged = %q", staged)
	}
	// Nothing changed: no commit.
	if err := GitCommit(context.Background(), sub); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(git("log", "--format=%s"), "\n"); n != 1 {
		t.Errorf("%d commits, want 1", n)
	}
}

func TestGitCommitIncludesIgnoredResearchReports(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q", "-b", "main")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.com")
	git("config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(".board/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".gitignore")
	git("commit", "-q", "-m", "root")
	fs, err := board.Init(root, board.Board{Name: "Game", Columns: []string{"Backlog"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Create(board.Ticket{Title: "One"}, "agent"); err != nil {
		t.Fatal(err)
	}
	researchDir := filepath.Join(root, board.Dir, "research")
	if err := os.MkdirAll(researchDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(researchDir, "renderer.md"), []byte("# Renderer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	if err := GitCommit(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	files := git("show", "--name-only", "--format=")
	if !strings.Contains(files, ".board/research/renderer.md") {
		t.Errorf("committed %q; want the ignored research report included", files)
	}
	if strings.Contains(files, "board.json") || strings.Contains(files, "tickets/") {
		t.Errorf("committed %q; want only research reports from ignored board state", files)
	}
}

func historyKinds(t board.Ticket) []string {
	out := make([]string, 0, len(t.History))
	for _, e := range t.History {
		out = append(out, e.Kind)
	}
	return out
}

// A column added in the middle of board.json lands in the middle of the
// database's columns, and an existing board follows board.json's reorder.
func TestColumnsFollowBoardJSONOrder(t *testing.T) {
	f := newFixture(t)
	f.start()
	fs := f.files()
	f.eventually("board.json", func() bool {
		_, err := fs.Board()
		return err == nil
	})
	columns := func() []string {
		t.Helper()
		cols, err := f.db.ListColumns(context.Background(), f.board.ID)
		if err != nil {
			t.Fatal(err)
		}
		names := make([]string, len(cols))
		for i, c := range cols {
			names[i] = c.Name
			if c.Position != i {
				t.Errorf("column %q position = %d, want %d", c.Name, c.Position, i)
			}
		}
		return names
	}
	if got := columns(); !slices.Equal(got, []string{"Backlog", "Ready", "Doing", "Review", "Done"}) {
		t.Fatalf("initial columns = %v", got)
	}

	if _, err := fs.UpdateBoard(func(b *board.Board) error {
		b.Columns = []string{"Backlog", "Ready", "Blocked", "Doing", "Review", "Done"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.sync()
	f.eventually("Blocked in the middle", func() bool {
		return slices.Equal(columns(), []string{"Backlog", "Ready", "Blocked", "Doing", "Review", "Done"})
	})

	if _, err := fs.UpdateBoard(func(b *board.Board) error {
		b.Columns = []string{"Backlog", "Review", "Done", "Ready", "Blocked", "Doing"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.sync()
	f.eventually("existing columns reordered", func() bool {
		return slices.Equal(columns(), []string{"Backlog", "Review", "Done", "Ready", "Blocked", "Doing"})
	})
}

// A column taken out of board.json is deleted from the database, and its
// tickets, archived ones too, move to the board's first column in both
// places instead of being left broken (or deleted by the cascade).
func TestColumnRemovedFromFilesLeavesTheDatabase(t *testing.T) {
	f := newFixture(t)
	f.newTicket("Started", "started", "Doing")
	gone := f.newTicket("Shelved", "shelved", "Doing")
	if err := f.db.ArchiveTicket(context.Background(), gone.ID); err != nil {
		t.Fatal(err)
	}
	f.newTicket("Queued", "queued", "Backlog")
	f.start()
	fs := f.files()
	f.eventually("three ticket files", func() bool {
		ts, _, err := fs.List(true)
		return err == nil && len(ts) == 3
	})

	if _, err := fs.UpdateBoard(func(b *board.Board) error {
		b.Columns = slices.DeleteFunc(b.Columns, func(c string) bool { return c == "Doing" })
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.sync()

	f.eventually("Doing gone from the database", func() bool {
		_, err := f.db.FindColumnByName(context.Background(), f.board.ID, "Doing")
		return err != nil
	})
	f.eventually("the tickets in Backlog on both sides", func() bool {
		for _, sl := range []string{"started", "shelved"} {
			ft, err := fs.Get(sl)
			if err != nil || ft.Column != "Backlog" {
				return false
			}
			dt, ok := f.dbTicket(sl)
			if !ok || dt.ColumnID != f.cols["Backlog"] {
				return false
			}
		}
		return true
	})
	if dt, _ := f.dbTicket("shelved"); dt.ArchivedAt == nil {
		t.Error("the archived ticket was unarchived")
	}
	if got := f.dbOrder("Backlog"); !slices.Equal(got, []string{"queued", "started"}) {
		t.Errorf("Backlog = %v, want queued then started", got)
	}
	ft, _ := fs.Get("started")
	last := ft.History[len(ft.History)-1]
	if last.Kind != board.EventMoved || last.From != "Doing" || last.To != "Backlog" || last.Actor != Actor {
		t.Errorf("last history event = %+v, want a move Doing → Backlog by %s", last, Actor)
	}
	_, problems, _ := fs.List(true)
	if len(problems) != 0 {
		t.Errorf("broken ticket files: %v", problems)
	}

	// The column stays gone: another sync doesn't put it back in board.json.
	f.sync()
	b, _ := fs.Board()
	if slices.Contains(b.Columns, "Doing") {
		t.Errorf("board.json columns = %v, Doing came back", b.Columns)
	}

	// A column added in the database still reaches board.json.
	if err := f.db.CreateColumn(context.Background(), &db.Column{BoardID: f.board.ID, Name: "Parked", Position: 99}); err != nil {
		t.Fatal(err)
	}
	f.sync()
	f.eventually("Parked in board.json", func() bool {
		b, err := fs.Board()
		return err == nil && slices.Contains(b.Columns, "Parked")
	})
}

// archiveLifecycleRecorder records the session lifecycle calls filesync makes
// while archiving a ticket.
type archiveLifecycleRecorder struct {
	mu       sync.Mutex
	stops    int
	cleanups int
}

func (r *archiveLifecycleRecorder) StopSessionForTicket(context.Context, int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stops++
	return nil
}

func (r *archiveLifecycleRecorder) DestroySessionForTicket(context.Context, int64) error {
	return nil
}

func (r *archiveLifecycleRecorder) CleanupArchivedSessionForTicket(context.Context, int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cleanups++
	return nil
}

func (r *archiveLifecycleRecorder) counts() (int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stops, r.cleanups
}

func TestArchiveCleanupFollowsSuccessfulArchiveWrite(t *testing.T) {
	f := newFixture(t)
	tk := f.newTicket("Archive me", "archive-me", "Backlog")
	rec := &archiveLifecycleRecorder{}
	s := f.startWithOptions(Options{Sessions: rec})
	fs := f.files()
	f.eventually("the archive-me ticket file", func() bool {
		_, err := fs.Get("archive-me")
		return err == nil
	})
	ctx := context.Background()

	// A failing archive write must stop the session but keep its worktree
	// cleanup from running against a still-active ticket.
	if _, err := f.db.DB().Exec(`CREATE TRIGGER block_archive BEFORE UPDATE OF archived_at ON tickets BEGIN SELECT RAISE(ABORT, 'archive blocked'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Update("archive-me", "agent", func(tk *board.Ticket) error {
		tk.Archived = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(ctx, f.board.ID); err != nil {
		t.Fatal(err)
	}
	got, err := f.db.GetTicket(ctx, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ArchivedAt != nil {
		t.Fatalf("blocked archive still wrote archived_at: %v", got.ArchivedAt)
	}
	if stops, cleanups := rec.counts(); stops == 0 || cleanups != 0 {
		t.Fatalf("after failed archive stops=%d cleanups=%d, want stop with no cleanup", stops, cleanups)
	}

	if _, err := f.db.DB().Exec(`DROP TRIGGER block_archive`); err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(ctx, f.board.ID); err != nil {
		t.Fatal(err)
	}
	got, err = f.db.GetTicket(ctx, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ArchivedAt == nil {
		t.Fatal("retry did not archive the ticket")
	}
	if _, cleanups := rec.counts(); cleanups != 1 {
		t.Fatalf("after successful archive cleanups=%d, want 1", cleanups)
	}
}

func TestFileDeleteAndArchiveTearDownSessions(t *testing.T) {
	f := newFixture(t)
	archived := f.newTicket("Archive me", "archive-me", "Backlog")
	removed := f.newTicket("Delete me", "delete-me", "Backlog")
	mgr := session.NewManager(f.db, hooks.NewRunner(f.db))
	container := "sbx-test"
	for _, tk := range []db.Ticket{archived, removed} {
		wt := t.TempDir()
		sess := &db.Session{
			TicketID: tk.ID, WorktreePath: wt, BranchName: "kanban/demo/" + tk.Slug,
			Status: db.SessionStatusWorking, ContainerID: &container,
		}
		if err := f.db.UpsertSession(context.Background(), sess); err != nil {
			t.Fatal(err)
		}
	}
	f.startWithOptions(Options{Sessions: mgr})
	fs := f.files()
	f.eventually("both ticket files", func() bool {
		_, errA := fs.Get("archive-me")
		_, errB := fs.Get("delete-me")
		return errA == nil && errB == nil
	})

	if _, err := fs.Update("archive-me", "agent", func(t *board.Ticket) error {
		t.Archived = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.eventually("the archive stops its session", func() bool {
		sess, err := f.db.GetSessionByTicket(context.Background(), archived.ID)
		return err == nil && sess.Status == db.SessionStatusStopped && (sess.ContainerID == nil || *sess.ContainerID == "")
	})

	if err := fs.Remove("delete-me"); err != nil {
		t.Fatal(err)
	}
	f.eventually("the delete destroys its session", func() bool {
		_, err := f.db.GetSessionByTicket(context.Background(), removed.ID)
		return errors.Is(err, db.ErrNotFound)
	})
}

func TestReboardMovesWatcherToTheNewRoot(t *testing.T) {
	f := newFixture(t)
	f.newTicket("Mover", "mover", "Backlog")
	s := f.start()
	oldFS := f.files()
	f.eventually("the old ticket file", func() bool {
		_, err := oldFS.Get("mover")
		return err == nil
	})
	s.mu.Lock()
	oldBoard := s.boards[f.board.ID]
	s.mu.Unlock()

	newRoot := t.TempDir()
	updated := *f.board
	updated.RepoPath = newRoot
	if err := f.db.UpdateBoard(context.Background(), &updated); err != nil {
		t.Fatal(err)
	}
	if err := s.Reboard(context.Background(), &updated); err != nil {
		t.Fatal(err)
	}
	select {
	case <-oldBoard.watchDone:
	case <-time.After(2 * time.Second):
		t.Fatal("old watcher did not stop after Reboard")
	}
	// The old watcher must be gone and the syncer must point at a fresh
	// fileBoard for the new root before the old-root edit below.
	s.mu.Lock()
	currentBoard := s.boards[f.board.ID]
	s.mu.Unlock()
	if currentBoard == nil || currentBoard == oldBoard {
		t.Fatal("Reboard did not replace the old board entry")
	}
	newFS, err := board.Open(newRoot)
	if err != nil {
		t.Fatalf("new root has no board: %v", err)
	}
	f.eventually("the ticket in the new files", func() bool {
		_, err := newFS.Get("mover")
		return err == nil
	})

	if _, err := oldFS.Update("mover", "agent", func(t *board.Ticket) error {
		t.Title = "Old root edit"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// No watcher remains on the old root, so the edit must not reach the
	// database; a sync now only reads the new root.
	if tk, ok := f.dbTicket("mover"); !ok || tk.Title == "Old root edit" {
		t.Errorf("old root edit reached the database: %+v, %v", tk, ok)
	}

	if _, err := newFS.Update("mover", "agent", func(t *board.Ticket) error {
		t.Title = "New root edit"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.eventually("the new root edit in the database", func() bool {
		tk, ok := f.dbTicket("mover")
		return ok && tk.Title == "New root edit"
	})
}

func TestForgetBoardStopsItsWatcher(t *testing.T) {
	f := newFixture(t)
	f.newTicket("Gone", "gone", "Backlog")
	s := f.start()
	fs := f.files()
	f.eventually("the ticket file", func() bool {
		_, err := fs.Get("gone")
		return err == nil
	})
	s.mu.Lock()
	fb := s.boards[f.board.ID]
	s.mu.Unlock()

	if err := f.db.DeleteBoard(context.Background(), f.board.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.ForgetBoard(context.Background(), f.board.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-fb.watchDone:
	case <-time.After(2 * time.Second):
		t.Fatal("watcher did not stop after ForgetBoard")
	}
	s.mu.Lock()
	_, still := s.boards[f.board.ID]
	s.mu.Unlock()
	if still {
		t.Error("forgotten board is still in the syncer")
	}
}

func TestReboardBeforeRunWaitsForScan(t *testing.T) {
	f := newFixture(t)
	f.newTicket("Mover", "mover", "Backlog")
	newRoot := t.TempDir()
	updated := *f.board
	updated.RepoPath = newRoot
	if err := f.db.UpdateBoard(context.Background(), &updated); err != nil {
		t.Fatal(err)
	}
	s := New(f.db, f.rec, Options{Settle: 20 * time.Millisecond})
	if err := s.Reboard(context.Background(), &updated); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(newRoot, board.Dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Reboard before Run touched the new root: %v", err)
	}
	s.mu.Lock()
	known := len(s.boards)
	s.mu.Unlock()
	if known != 0 {
		t.Fatalf("Reboard before Run adopted %d boards, want none", known)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := s.Run(ctx); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
	newFS, err := board.Open(newRoot)
	if err != nil {
		f.eventually("the new board files after Run", func() bool {
			newFS, err = board.Open(newRoot)
			return err == nil
		})
	}
	f.eventually("the ticket in the new root", func() bool {
		_, err := newFS.Get("mover")
		return err == nil
	})
}

// Labels and reporter travel with a ticket both ways.
func TestLabelsAndReporterSyncBothWays(t *testing.T) {
	f := newFixture(t)
	f.start()
	f.eventually("board files", func() bool {
		_, err := board.Open(f.root)
		return err == nil
	})
	fs, err := board.Open(f.root)
	if err != nil {
		t.Fatal(err)
	}
	tk, err := fs.Create(board.Ticket{Title: "Agent bug", Column: "Backlog", Labels: []string{"bug", "performance"}}, "director")
	if err != nil {
		t.Fatal(err)
	}
	f.sync()
	f.eventually("labels and reporter in the database", func() bool {
		dt, ok := f.dbTicket(tk.Slug)
		return ok && dt.Reporter == "director" && slices.Equal(dt.Labels, []string{"bug", "performance"})
	})
	dt, _ := f.dbTicket(tk.Slug)
	dt.Labels = []string{"chore"}
	if err := f.db.UpdateTicket(context.Background(), &dt); err != nil {
		t.Fatal(err)
	}
	f.sync()
	f.eventually("labels from the database in the file", func() bool {
		ft, err := fs.Get(tk.Slug)
		return err == nil && slices.Equal(ft.Labels, []string{"chore"}) && ft.Reporter == "director"
	})
}

// Removing a column rehomes its tickets to the first non-Untriaged column,
// not into the Untriaged review queue.
func TestRemovedColumnRehomesPastUntriaged(t *testing.T) {
	f := newFixture(t)
	f.start()
	f.eventually("board files", func() bool {
		_, err := board.Open(f.root)
		return err == nil
	})
	fs, err := board.Open(f.root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.UpdateBoard(func(b *board.Board) error {
		b.Columns = append([]string{"Untriaged"}, b.Columns...)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.sync()
	f.eventually("Untriaged in the database", func() bool {
		_, err := f.db.FindColumnByName(context.Background(), f.board.ID, "Untriaged")
		return err == nil
	})
	tk, err := fs.Create(board.Ticket{Title: "Mover", Column: "Doing"}, "user")
	if err != nil {
		t.Fatal(err)
	}
	f.sync()
	f.eventually("Mover in Doing in the database", func() bool {
		dt, ok := f.dbTicket(tk.Slug)
		return ok && dt.ColumnID == f.cols["Doing"]
	})
	if _, err := fs.UpdateBoard(func(b *board.Board) error {
		b.Columns = slices.DeleteFunc(b.Columns, func(c string) bool { return c == "Doing" })
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.sync()
	f.eventually("Mover rehomed to Backlog, not Untriaged", func() bool {
		ft, err := fs.Get(tk.Slug)
		if err != nil || ft.Column != "Backlog" {
			return false
		}
		dt, ok := f.dbTicket(tk.Slug)
		return ok && dt.ColumnID == f.cols["Backlog"]
	})
	untriaged, err := f.db.FindColumnByName(context.Background(), f.board.ID, "Untriaged")
	if err != nil {
		t.Fatal(err)
	}
	if tickets, err := f.db.ListTicketsInColumn(context.Background(), untriaged.ID); err != nil || len(tickets) != 0 {
		t.Fatalf("Untriaged tickets = %+v, %v; want none", tickets, err)
	}
}

// A ticket created in the database keeps its reporter as the creation
// history actor when written to its file.
func TestAdoptedCreationActorMatchesReporter(t *testing.T) {
	f := newFixture(t)
	tk := db.Ticket{BoardID: f.board.ID, ColumnID: f.cols["Backlog"], Title: "From the API", Slug: "from-the-api", Reporter: "director"}
	if err := f.db.CreateTicket(context.Background(), &tk); err != nil {
		t.Fatal(err)
	}
	f.start()
	f.eventually("the ticket file", func() bool {
		_, err := board.Open(f.root)
		return err == nil
	})
	fs, err := board.Open(f.root)
	if err != nil {
		t.Fatal(err)
	}
	var ft board.Ticket
	f.eventually("the ticket file with history", func() bool {
		ft, err = fs.Get("from-the-api")
		return err == nil && len(ft.History) > 0
	})
	if ft.Reporter != "director" || ft.History[0].Kind != board.EventCreated || ft.History[0].Actor != "director" {
		t.Fatalf("file reporter=%q history[0]=%+v, want reporter and created actor director", ft.Reporter, ft.History[0])
	}
}

func TestFileNoteEditsPublishDecoratedTicketProgress(t *testing.T) {
	f := newFixture(t)
	f.newTicket("Watched", "watched", "Doing")
	s := f.startWithOptions(Options{})
	// Install after start so the initial adopt/report has already run.
	s.SetTicketEventDecorator(func(_ context.Context, tk *db.Ticket) {
		tk.Progress = &db.TicketProgress{ReviewRound: 7}
	})
	fs := f.files()
	// The sync that wrote the file baselines it on its next report; a note
	// added before that reads as made while the server was down (activity
	// only, no ticket event). Wait for a completed sync before editing.
	f.waitBaselined()
	before := len(f.rec.ticketEvents())

	if _, err := fs.AddNote("watched", board.Note{
		At: time.Now().UTC(), Author: "auto-review", Text: "Auto-review (round 7): LGTM",
	}); err != nil {
		t.Fatal(err)
	}
	// Trigger the sync directly instead of waiting for the file watcher and
	// its settle debounce; the next sync publishes the ticket event.
	f.sync()
	events := f.rec.ticketEvents()
	for _, ev := range events[min(before, len(events)):] {
		if ev.typ == "ticket_updated" && ev.ticket.Slug == "watched" &&
			ev.ticket.Progress != nil && ev.ticket.Progress.ReviewRound == 7 {
			return
		}
	}
	t.Fatalf("no decorated ticket_updated for the note edit; events = %+v", events[min(before, len(events)):])
}
