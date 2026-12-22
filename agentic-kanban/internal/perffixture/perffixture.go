// Package perffixture builds a seeded kanban server for benchmarks: the real
// HTTP handler over an on-disk SQLite database and file-backed boards, at a
// few fixed sizes, with every file the handlers read under one temp dir. It
// is a test helper: import it only from _test.go files.
//
// The seed is deterministic apart from its timestamps, which are relative to
// when New runs, so counted work (statements, file opens) is the same on
// every run while time windows such as "the last 24h" stay populated.
package perffixture

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/perftest"
	"github.com/jmelahman/kanban/internal/secrets"
	"github.com/jmelahman/kanban/internal/session"
)

// Size is how much a fixture holds.
type Size struct {
	Name string
	// Boards is the number of file-backed boards.
	Boards int
	// Tickets is the ticket count per board, archived ones included.
	Tickets int
	// Sessions is the session count per board, one per ticket.
	Sessions int
	// Research is the research report count per board.
	Research int
	// ErrorTickets is the ticket count on the one errors board.
	ErrorTickets int
}

// The fixture sizes. S is a fresh install, M a busy week, L a long-lived
// server. Changing one changes every budget measured at it.
var (
	S = Size{Name: "S", Boards: 1, Tickets: 25, Sessions: 10, Research: 3, ErrorTickets: 5}
	M = Size{Name: "M", Boards: 3, Tickets: 120, Sessions: 60, Research: 10, ErrorTickets: 30}
	L = Size{Name: "L", Boards: 6, Tickets: 400, Sessions: 200, Research: 25, ErrorTickets: 100}
)

// Sizes lists the fixture sizes, smallest first.
var Sizes = []Size{S, M, L}

// columns are the file boards' columns, matching the database's defaults.
var columns = []string{"Backlog", "Ready", "Doing", "Review", "Done"}

// Fixture is a seeded server.
type Fixture struct {
	Size Size
	// Dir holds everything: db/, boards/, home/ and state/.
	Dir     string
	Store   *db.Store
	Handler http.Handler
	// Boards are the file-backed boards; ErrorBoard is the DB-only one.
	Boards     []db.Board
	ErrorBoard db.Board
	// Files counts opens under boards/, home/ and state/ (not the database,
	// whose files stay open).
	Files *perftest.FileWatch
}

// New builds a fixture of size. It points HOME, KANBAN_CONFIG and
// KANBAN_AGENTS_BIN into the fixture so no handler reads the caller's
// machine or runs an agent CLI, so tb must not be parallel.
func New(tb testing.TB, size Size) *Fixture {
	tb.Helper()
	perftest.Install()
	dir := tb.TempDir()
	for _, sub := range []string{"db", "boards", "home", "state", "agents-bin"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			tb.Fatal(err)
		}
	}
	tb.Setenv("HOME", filepath.Join(dir, "home"))
	// Usage readers also honor these overrides. An inherited real harness
	// home can both skew the budgets and read a user's local session data.
	for _, name := range []string{"XDG_DATA_HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		tb.Setenv(name, "")
	}
	tb.Setenv("KANBAN_CONFIG", os.DevNull)
	// An empty pinned-agents dir: insights would otherwise shell out to an
	// `opencode stats` found on PATH.
	tb.Setenv("KANBAN_AGENTS_BIN", filepath.Join(dir, "agents-bin"))

	store, err := db.Open(filepath.Join(dir, "db", "kanban.db"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = store.Close() })
	key, err := secrets.NewRandomKey()
	if err != nil {
		tb.Fatal(err)
	}
	box, err := secrets.NewBox(key)
	if err != nil {
		tb.Fatal(err)
	}
	store.SetEnvCipher(box)

	f := &Fixture{Size: size, Dir: dir, Store: store}
	now := time.Now().UTC().Truncate(time.Second)
	ctx := context.Background()
	for i := range size.Boards {
		f.Boards = append(f.Boards, seedFileBoard(ctx, tb, store, dir, i, size, now))
	}
	f.ErrorBoard = seedErrorBoard(ctx, tb, store, size)

	hookRunner := hooks.NewRunner(store)
	sessions := session.NewManager(store, hookRunner)
	directors := director.New(director.Config{
		Store: store, Sessions: sessions, StateDir: filepath.Join(dir, "state", "director"),
	})
	f.Handler = api.NewMux(api.Deps{
		Store: store, Sessions: sessions, Hooks: hookRunner,
		Config: &config.Config{DataDir: filepath.Join(dir, "state")}, Director: directors,
	})

	w, err := perftest.WatchFiles(filepath.Join(dir, "boards"), filepath.Join(dir, "home"), filepath.Join(dir, "state"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = w.Close() })
	f.Files = w
	return f
}

// Get serves a GET of path and fails tb unless it answers 200.
func (f *Fixture) Get(tb testing.TB, path string) {
	tb.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
	req.Host = "127.0.0.1:7474" // the API refuses non-loopback Hosts
	f.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		tb.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
	}
}

func seedFileBoard(ctx context.Context, tb testing.TB, store *db.Store, dir string, i int, size Size, now time.Time) db.Board {
	tb.Helper()
	root := filepath.Join(dir, "boards", fmt.Sprintf("board-%d", i))
	limits := map[string]int{"claude": 3, "codex": 2}
	if _, err := board.Init(root, board.Board{
		Name: fmt.Sprintf("Board %d", i), Columns: columns,
		Director: &board.Director{MaxSessions: 4, HarnessLimits: limits},
	}); err != nil {
		tb.Fatal(err)
	}
	b := db.Board{
		Name: fmt.Sprintf("Board %d", i), Slug: fmt.Sprintf("board-%d", i), RepoPath: root,
		WorktreeRoot: filepath.Join(dir, "worktrees", fmt.Sprintf("board-%d", i)), BaseBranch: "main",
	}
	if err := store.CreateBoard(ctx, &b); err != nil {
		tb.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil {
		tb.Fatal(err)
	}
	colID := map[string]int64{}
	for _, c := range cols {
		colID[c.Name] = c.ID
	}

	ticketDir := filepath.Join(root, board.Dir, "tickets")
	for n := range size.Tickets {
		t := fileTicket(n, now)
		slug := fmt.Sprintf("ticket-%d-%d", i, n)
		writeJSON(tb, filepath.Join(ticketDir, slug+".json"), t)
		row := db.Ticket{BoardID: b.ID, ColumnID: colID[t.Column], Title: t.Title, Slug: slug, Body: t.Body}
		if err := store.CreateTicket(ctx, &row); err != nil {
			tb.Fatal(err)
		}
		if t.Archived {
			if err := store.ArchiveTicket(ctx, row.ID); err != nil {
				tb.Fatal(err)
			}
		}
		if n < size.Sessions {
			seedSession(ctx, tb, store, dir, row.ID, n, now)
			seedUsage(ctx, tb, store, row, n, now)
		}
	}

	research := filepath.Join(root, board.Dir, "research")
	if err := os.MkdirAll(research, 0o755); err != nil {
		tb.Fatal(err)
	}
	for n := range size.Research {
		body := fmt.Sprintf("# Report %d\n\nFindings for board %d.\n", n, i)
		if err := os.WriteFile(filepath.Join(research, fmt.Sprintf("report-%d.md", n)), []byte(body), 0o644); err != nil {
			tb.Fatal(err)
		}
	}
	return b
}

// fileTicket is ticket n's file: spread over the columns and the last ten
// days, with the notes and history insights reads, and every seventh one
// waiting on the user.
func fileTicket(n int, now time.Time) board.Ticket {
	created := now.Add(-time.Duration(n%240) * time.Hour)
	column := columns[n%len(columns)]
	t := board.Ticket{
		Title:   fmt.Sprintf("Ticket %d", n),
		Column:  column,
		Rank:    float64(n + 1),
		Labels:  []string{"perf"},
		Body:    fmt.Sprintf("What and why for ticket %d.\n\nAccept: it works.", n),
		Created: created,
		Updated: created,
		History: []board.Event{
			{At: created, Actor: "user", Kind: board.EventCreated, To: "Ready"},
		},
		Archived: n%11 == 10,
	}
	if column != "Backlog" && column != "Ready" {
		t.History = append(t.History, board.Event{At: created.Add(time.Hour), Actor: "director", Kind: board.EventMoved, From: "Ready", To: "Doing"})
	}
	if column == "Done" {
		at := created.Add(2 * time.Hour)
		t.History = append(t.History, board.Event{At: at, Actor: "director", Kind: board.EventMoved, From: "Doing", To: "Done"})
		t.Notes = append(t.Notes,
			board.Note{At: at, Author: "director", Text: fmt.Sprintf("Auto-review (round 1): LGTM %d", n)},
			board.Note{At: at, Author: "director", Text: fmt.Sprintf("Landed onto master:\n- %07x first\n- %07x second", 0xabc0000+n, 0xdef0000+n)},
		)
	}
	if column == "Review" {
		t.Notes = append(t.Notes, board.Note{At: created.Add(90 * time.Minute), Author: "worker", Text: "Auto-review (round 1): CHANGES NEEDED"})
	}
	if n%7 == 3 {
		t.NeedsUser = &board.Question{Question: fmt.Sprintf("Ship ticket %d?", n), Options: []string{"yes", "no"}, Asked: created}
	}
	return t
}

func seedSession(ctx context.Context, tb testing.TB, store *db.Store, dir string, ticketID int64, n int, now time.Time) {
	tb.Helper()
	started := now.Add(-time.Duration(n%200) * time.Hour).Unix()
	stopped := started + int64(30+n%90)*60
	s := db.Session{
		TicketID:     ticketID,
		WorktreePath: filepath.Join(dir, "worktrees", fmt.Sprintf("t%d", ticketID)),
		BranchName:   fmt.Sprintf("kanban/perf/%d", ticketID),
		Status:       db.SessionStatusStopped,
		StartedAt:    &started,
		StoppedAt:    &stopped,
	}
	if err := store.UpsertSession(ctx, &s); err != nil {
		tb.Fatal(err)
	}
}

// seedUsage gives a ticket an estimate and a finished attempt whose tokens are
// known: a worker on two models over two days, and one automatic review.
func seedUsage(ctx context.Context, tb testing.TB, store *db.Store, t db.Ticket, n int, now time.Time) {
	tb.Helper()
	run := fmt.Sprintf("run-%d", t.ID)
	started := now.Add(-time.Duration(n%240) * time.Hour)
	if err := store.AddEstimates(ctx, t.BoardID, map[string][]db.Estimate{
		t.Slug: {{Difficulty: []string{"S", "M", "L"}[n%3], SetAt: started}},
	}); err != nil {
		tb.Fatal(err)
	}
	if err := store.OpenAttempt(ctx, t.ID, db.Attempt{RunID: run, Harness: "claude", RequestedModel: "claude-opus-5-6", StartedAt: started}); err != nil {
		tb.Fatal(err)
	}
	if _, err := store.CloseAttempt(ctx, run, db.AttemptFinished, started.Add(2*time.Hour)); err != nil {
		tb.Fatal(err)
	}
	usage := make([]db.TokenUsage, 0, 4)
	for i, model := range []string{"claude-opus-5-6", "claude-sonnet-5-6", "claude-opus-5-6"} {
		u := db.TokenUsage{
			Role: db.UsageWorker, Harness: "claude", Conversation: run, RunID: run, Model: model,
			Day: db.UsageDay(started) + int64(i/2), Calls: 40, Input: 1000, CacheRead: 2_000_000, CacheWrite: 90_000, Output: 20_000,
			FirstAt: started, LastAt: started.Add(time.Hour),
		}
		usage = append(usage, u)
	}
	usage = append(usage, db.TokenUsage{
		Role: db.UsageReview, Harness: "claude", Conversation: run + "-review", Model: "claude-sonnet-5-6",
		Day: db.UsageDay(started), Calls: 5, Input: 500, CacheWrite: 30_000, Output: 3000, FirstAt: started, LastAt: started.Add(time.Hour),
	})
	if _, err := store.ReplaceTicketUsage(ctx, t.ID, usage); err != nil {
		tb.Fatal(err)
	}
}

func seedErrorBoard(ctx context.Context, tb testing.TB, store *db.Store, size Size) db.Board {
	tb.Helper()
	b := db.Board{Name: "Errors", Slug: "errors", Kind: db.BoardKindErrors, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, &b); err != nil {
		tb.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil {
		tb.Fatal(err)
	}
	for n := range size.ErrorTickets {
		body := fmt.Sprintf("TypeError at app.js:%d", n)
		if n%3 == 0 {
			body += "\n\nNoise: a browser extension."
		}
		row := db.Ticket{BoardID: b.ID, ColumnID: cols[n%len(cols)].ID, Title: fmt.Sprintf("Error %d", n), Slug: fmt.Sprintf("error-%d", n), Body: body}
		if err := store.CreateTicket(ctx, &row); err != nil {
			tb.Fatal(err)
		}
	}
	return b
}

func writeJSON(tb testing.TB, path string, v any) {
	tb.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		tb.Fatal(err)
	}
}
