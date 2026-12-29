package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/push"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/testenv"
	"github.com/jmelahman/kanban/internal/usage"

	_ "modernc.org/sqlite"
)

type noticeSink struct {
	mu      sync.Mutex
	notices []string
}

func (s *noticeSink) AgentActivity(int64) session.AgentActivity {
	return session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-10 * time.Second),
	}
}

func (s *noticeSink) SendAgent(_ int64, text string) error {
	s.mu.Lock()
	s.notices = append(s.notices, text)
	s.mu.Unlock()
	return nil
}

func (s *noticeSink) workerNotices() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, n := range s.notices {
		if !strings.HasPrefix(n, "[kanban] idle capacity:") {
			out = append(out, n)
		}
	}
	return out
}

type finishHarness struct {
	t        *testing.T
	repo     string
	home     string
	store    *db.Store
	sessions *session.Manager
	bus      *EventBus
	dir      *director.Director
	h        *handlers
	srv      *httptest.Server
	sink     *noticeSink
	board    *db.Board
	fs       *board.Store
	ticket   *db.Ticket
	sess     *db.Session
	cols     map[string]int64
}

func newFinishHarness(t *testing.T, waitLimit time.Duration) *finishHarness {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("CODEX_HOME", "")

	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("init\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "init")

	fs, err := board.Init(repo, board.Board{
		Version:  board.Version,
		Name:     "FinishOps",
		Columns:  []string{"Ready", "Doing", "Review", "Done"},
		Director: &board.Director{Mode: board.ModeOperator},
	})
	if err != nil {
		t.Fatalf("board.Init: %v", err)
	}
	b := &db.Board{Name: "FinishOps", Slug: "finishops", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(t.Context(), b); err != nil {
		t.Fatalf("CreateBoard: %v", err)
	}
	dbCols, err := store.ListColumns(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	colIDs := map[string]int64{}
	for _, c := range dbCols {
		colIDs[c.Name] = c.ID
	}
	ft, err := fs.Create(board.Ticket{Title: "Finish notice test", Column: "Doing", Body: "body"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	tk := &db.Ticket{
		BoardID:  b.ID,
		ColumnID: colIDs["Doing"],
		Title:    ft.Title,
		Slug:     ft.Slug,
		Position: 1,
	}
	if err := store.CreateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	branch := "kanban/" + tk.Slug
	runGit("branch", branch)
	runGit("checkout", branch)
	if err := os.WriteFile(filepath.Join(repo, "work.txt"), []byte("done\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "work.txt")
	runGit("commit", "-m", "work")
	runGit("checkout", "main")

	sess := &db.Session{
		TicketID:   tk.ID,
		BranchName: branch,
		Status:     db.SessionStatusWorking,
	}
	if err := store.UpsertSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}

	bus := NewEventBus()
	sink := &noticeSink{}
	mgr := session.NewManager(store, hooks.NewRunner(store))
	dir := director.New(director.Config{
		Store:    store,
		AgentIO:  sink,
		Bus:      bus,
		StateDir: t.TempDir(),
	})
	h := &handlers{
		store:               store,
		sessions:            mgr,
		hooks:               hooks.NewRunner(store),
		config:              &config.Config{DataDir: t.TempDir()},
		bus:                 bus,
		push:                push.New(store),
		director:            dir,
		backgroundWaitLimit: waitLimit,
		deferredFinishPoll:  20 * time.Millisecond,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/sessions/{id}/activity", h.reportSessionActivity)
	mux.HandleFunc("GET /api/boards/{id}/activity", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, []any{})
	})
	srv := testenv.NewServer(t, withSecurity(mux))
	t.Cleanup(srv.Close)

	return &finishHarness{
		t:        t,
		repo:     repo,
		home:     home,
		store:    store,
		sessions: mgr,
		bus:      bus,
		dir:      dir,
		h:        h,
		srv:      srv,
		sink:     sink,
		board:    b,
		fs:       fs,
		ticket:   tk,
		sess:     sess,
		cols:     colIDs,
	}
}

func (f *finishHarness) postActivity(query string, body any) {
	f.t.Helper()
	var reader *bytes.Reader
	if body == nil {
		reader = bytes.NewReader(nil)
	} else {
		raw, err := json.Marshal(body)
		if err != nil {
			f.t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	url := fmt.Sprintf("%s/api/sessions/%d/activity%s", f.srv.URL, f.sess.ID, query)
	req, err := http.NewRequest(http.MethodPost, url, reader)
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatalf("POST %s: %v", url, err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		f.t.Fatalf("POST %s status = %d, want 204", url, resp.StatusCode)
	}
}

func (f *finishHarness) ticketColumn() string {
	f.t.Helper()
	tk, err := f.store.GetTicket(f.t.Context(), f.ticket.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	for name, id := range f.cols {
		if id == tk.ColumnID {
			return name
		}
	}
	return ""
}

func (f *finishHarness) sessionStatus() string {
	f.t.Helper()
	s, err := f.store.GetSession(f.t.Context(), f.sess.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return s.Status
}

func (f *finishHarness) waitFor(timeout time.Duration, desc string, fn func() bool) {
	f.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if fn() {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("timed out waiting for %s (notices=%v status=%s col=%s)",
				desc, f.sink.workerNotices(), f.sessionStatus(), f.ticketColumn())
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func (f *finishHarness) startAgent(harnessID, script string) string {
	f.t.Helper()
	sb := &sandbox.Sandbox{
		ID:   fmt.Sprintf("finish-%s-%d-%d", harnessID, f.sess.ID, time.Now().UnixNano()),
		Spec: sandbox.Spec{Dir: f.repo, Direct: true},
	}
	started, err := f.sessions.StartStandalone(f.sess.ID, sb, harnessID, []string{"bash", "-c", script}, f.repo)
	if err != nil || !started {
		f.t.Fatalf("StartStandalone(%s) = %v, %v; want started", harnessID, started, err)
	}
	f.t.Cleanup(func() { f.sessions.StopAgent(context.Background(), f.sess.ID) })
	marker, ok := f.sessions.AgentMarker(f.sess.ID)
	if !ok || marker == "" {
		f.t.Fatalf("missing marker for %s", harnessID)
	}
	return marker
}

func pbFieldBytes(num int, data []byte) []byte {
	var out []byte
	out = binary.AppendUvarint(out, uint64(num<<3|2))
	out = binary.AppendUvarint(out, uint64(len(data)))
	return append(out, data...)
}

func writeAgyConvDB(t *testing.T, home, id, assistantText string) {
	t.Helper()
	dir := filepath.Join(home, ".gemini", "antigravity-cli", "conversations")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, id+".db")
	dbConn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer dbConn.Close()
	if _, err := dbConn.Exec(`CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, step_payload BLOB)`); err != nil {
		t.Fatal(err)
	}
	payload := pbFieldBytes(20, pbFieldBytes(1, []byte(assistantText)))
	if _, err := dbConn.Exec(`INSERT INTO steps (idx, step_type, step_payload) VALUES (1, 15, ?)`, payload); err != nil {
		t.Fatal(err)
	}
}

func writeAgyConvTurns(t *testing.T, home, id string, turns []struct{ role, text string }) {
	t.Helper()
	dir := filepath.Join(home, ".gemini", "antigravity-cli", "conversations")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, id+".db")
	dbConn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer dbConn.Close()
	if _, err := dbConn.Exec(`CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, step_payload BLOB)`); err != nil {
		t.Fatal(err)
	}
	for i, turn := range turns {
		var stepType int
		var payload []byte
		if turn.role == "user" {
			stepType = 14
			payload = pbFieldBytes(19, pbFieldBytes(2, []byte(turn.text)))
		} else {
			stepType = 15
			payload = pbFieldBytes(20, pbFieldBytes(1, []byte(turn.text)))
		}
		if _, err := dbConn.Exec(`INSERT INTO steps (idx, step_type, step_payload) VALUES (?, ?, ?)`, i+1, stepType, payload); err != nil {
			t.Fatal(err)
		}
	}
}

func TestClaudeTurnWithBackgroundTasksWaitsForRealFinish(t *testing.T) {
	f := newFinishHarness(t, 15*time.Minute)
	marker := f.startAgent("claude", `printf 'All clear.\r\n❯\r\n'; sleep 30`)
	f.waitFor(3*time.Second, "claude screen output", func() bool {
		raw, err := f.sessions.AgentScreen(f.sess.ID)
		return err == nil && strings.Contains(string(raw), "All clear.")
	})

	// Turn starts.
	f.postActivity("", map[string]any{"state": "working", "pty_id": marker})
	// Turn ends with a background shell still running; screen shows no shell count.
	f.postActivity("?state=finished&pty_id="+marker, map[string]any{
		"background_tasks":       []map[string]string{{"id": "bg-1"}},
		"last_assistant_message": "Waiting for background test run.",
	})

	// Structured background_tasks must hold the worker even though the screen is clear.
	time.Sleep(150 * time.Millisecond)
	if got := f.sessionStatus(); got != db.SessionStatusWorking {
		t.Fatalf("status while waiting on background_tasks = %q, want working", got)
	}
	if got := f.ticketColumn(); got != "Doing" {
		t.Fatalf("column while waiting on background_tasks = %q, want Doing", got)
	}
	if got := f.sink.workerNotices(); len(got) != 0 {
		t.Fatalf("unexpected notices while waiting on background_tasks: %v", got)
	}

	// Worker writes a closing note during the turn and finishes for real.
	time.Sleep(5 * time.Millisecond)
	if _, err := f.fs.AddNote(f.ticket.Slug, board.Note{
		Author: "worker",
		Text:   "Fixed finish notices for background shells.\nVerified: go test passed.\nFriction: none",
	}); err != nil {
		t.Fatal(err)
	}
	f.postActivity("?state=finished&pty_id="+marker, map[string]any{
		"background_tasks":       []any{},
		"last_assistant_message": "Done waiting on background tests.",
	})

	f.waitFor(5*time.Second, "real finish notice", func() bool {
		return len(f.sink.workerNotices()) == 1
	})
	want := fmt.Sprintf("[kanban] session %d (%s) finished: Fixed finish notices for background shells.", f.sess.ID, f.ticket.Slug)
	if got := f.sink.workerNotices()[0]; got != want {
		t.Fatalf("notice = %q, want %q", got, want)
	}
	if got := f.sessionStatus(); got != db.SessionStatusIdle {
		t.Fatalf("status after real finish = %q, want idle", got)
	}
	if got := f.ticketColumn(); got != "Review" {
		t.Fatalf("column after real finish = %q, want Review", got)
	}
}

func TestClaudeBackgroundShellFooterFallbackAndEmptyStructured(t *testing.T) {
	t.Run("footer fallback holds finish when background_tasks absent", func(t *testing.T) {
		f := newFinishHarness(t, 15*time.Minute)
		marker := f.startAgent("claude", `printf 'Waiting.\r\n────────────────────\r\n❯\r\n  ? for shortcuts · 1 shell still running\r\n'; sleep 30`)
		f.waitFor(3*time.Second, "claude footer", func() bool {
			raw, err := f.sessions.AgentScreen(f.sess.ID)
			return err == nil && strings.Contains(string(raw), "1 shell still running")
		})
		f.postActivity("?state=finished&pty_id="+marker, map[string]any{
			"last_assistant_message": "Waiting for tests.",
		})
		time.Sleep(150 * time.Millisecond)
		if got := f.sessionStatus(); got != db.SessionStatusWorking {
			t.Fatalf("status = %q, want working", got)
		}
		if got := f.ticketColumn(); got != "Doing" {
			t.Fatalf("column = %q, want Doing", got)
		}
		if got := f.sink.workerNotices(); len(got) != 0 {
			t.Fatalf("unexpected notices: %v", got)
		}
	})

	t.Run("explicit empty background_tasks overrides stale footer", func(t *testing.T) {
		f := newFinishHarness(t, 15*time.Minute)
		marker := f.startAgent("claude", `printf 'Done.\r\n────────────────────\r\n❯\r\n  ? for shortcuts · 1 shell still running\r\n'; sleep 30`)
		f.waitFor(3*time.Second, "claude stale footer", func() bool {
			raw, err := f.sessions.AgentScreen(f.sess.ID)
			return err == nil && strings.Contains(string(raw), "1 shell still running")
		})
		f.postActivity("?state=finished&pty_id="+marker, map[string]any{
			"background_tasks":       []any{},
			"last_assistant_message": "All tests passed.",
		})
		f.waitFor(5*time.Second, "finish notice despite stale footer", func() bool {
			return len(f.sink.workerNotices()) == 1
		})
		want := fmt.Sprintf("[kanban] session %d (%s) finished: All tests passed. (no closing note)", f.sess.ID, f.ticket.Slug)
		if got := f.sink.workerNotices()[0]; got != want {
			t.Fatalf("notice = %q, want %q", got, want)
		}
		if got := f.ticketColumn(); got != "Review" {
			t.Fatalf("column = %q, want Review", got)
		}
	})
}

func TestAgyFinishUsesConversationDBAndIgnoresPromptScreen(t *testing.T) {
	f := newFinishHarness(t, 15*time.Minute)
	const convID = "conv-agy-1234"
	writeAgyConvDB(t, f.home, convID, "Implemented the structured agy finish hook.")

	marker := f.startAgent("agy", `printf '╭─── prompt ───╮\r\n│ > │\r\n╰──────────────╯\r\n> \r\n'; sleep 30`)
	f.waitFor(3*time.Second, "agy prompt screen", func() bool {
		raw, err := f.sessions.AgentScreen(f.sess.ID)
		return err == nil && strings.Contains(string(raw), "prompt")
	})

	// fullyIdle=false defers finish even when screen has no task count/spinner.
	fullyFalse := false
	f.postActivity("", map[string]any{"state": "working", "pty_id": marker})
	f.postActivity("?state=finished&pty_id="+marker, map[string]any{
		"conversationId": convID,
		"fullyIdle":      fullyFalse,
	})
	time.Sleep(150 * time.Millisecond)
	if got := f.sessionStatus(); got != db.SessionStatusWorking {
		t.Fatalf("status with fullyIdle=false = %q, want working", got)
	}
	if got := f.ticketColumn(); got != "Doing" {
		t.Fatalf("column with fullyIdle=false = %q, want Doing", got)
	}

	// fullyIdle=true uses the conversation DB message, never ">" or box borders.
	fullyTrue := true
	f.postActivity("?state=finished&pty_id="+marker, map[string]any{
		"conversationId": convID,
		"fullyIdle":      fullyTrue,
	})
	f.waitFor(5*time.Second, "agy finish notice", func() bool {
		return len(f.sink.workerNotices()) == 1
	})
	want := fmt.Sprintf("[kanban] session %d (%s) finished: Implemented the structured agy finish hook. (no closing note)", f.sess.ID, f.ticket.Slug)
	if got := f.sink.workerNotices()[0]; got != want {
		t.Fatalf("notice = %q, want %q", got, want)
	}
	if got := f.ticketColumn(); got != "Review" {
		t.Fatalf("column = %q, want Review", got)
	}
}

func TestFinishWithAndWithoutClosingNote(t *testing.T) {
	t.Run("ignores prior turn note and non-worker note", func(t *testing.T) {
		f := newFinishHarness(t, 15*time.Minute)
		if _, err := f.fs.AddNote(f.ticket.Slug, board.Note{
			Author: "worker",
			Text:   "Old turn closing note.",
		}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
		f.postActivity("", map[string]any{"state": "working"})
		time.Sleep(5 * time.Millisecond)
		if _, err := f.fs.AddNote(f.ticket.Slug, board.Note{
			Author: "director",
			Text:   "Director note should not be used.",
		}); err != nil {
			t.Fatal(err)
		}
		f.postActivity("?state=finished", map[string]any{
			"background_tasks":       []any{},
			"last_assistant_message": "Turn 2 reply from hook.",
		})
		f.waitFor(5*time.Second, "turn 2 notice", func() bool {
			return len(f.sink.workerNotices()) == 1
		})
		want := fmt.Sprintf("[kanban] session %d (%s) finished: Turn 2 reply from hook. (no closing note)", f.sess.ID, f.ticket.Slug)
		if got := f.sink.workerNotices()[0]; got != want {
			t.Fatalf("notice = %q, want %q", got, want)
		}
	})

	t.Run("long message preserves no closing note suffix", func(t *testing.T) {
		f := newFinishHarness(t, 15*time.Minute)
		f.postActivity("", map[string]any{"state": "working"})
		f.postActivity("?state=finished", map[string]any{
			"background_tasks":       []any{},
			"last_assistant_message": strings.Repeat("a", 220),
		})
		f.waitFor(5*time.Second, "truncated notice", func() bool {
			return len(f.sink.workerNotices()) == 1
		})
		got := f.sink.workerNotices()[0]
		if !strings.HasSuffix(got, " (no closing note)") {
			t.Fatalf("notice = %q, want suffix %q", got, " (no closing note)")
		}
	})

	t.Run("empty message without closing note says no closing note", func(t *testing.T) {
		f := newFinishHarness(t, 15*time.Minute)
		f.postActivity("", map[string]any{"state": "working"})
		f.postActivity("?state=finished", map[string]any{
			"background_tasks": []any{},
		})
		f.waitFor(5*time.Second, "empty notice", func() bool {
			return len(f.sink.workerNotices()) == 1
		})
		want := fmt.Sprintf("[kanban] session %d (%s) finished: no closing note", f.sess.ID, f.ticket.Slug)
		if got := f.sink.workerNotices()[0]; got != want {
			t.Fatalf("notice = %q, want %q", got, want)
		}
	})
}

func TestBackgroundWaitLimitSendsOneWaitingNotice(t *testing.T) {
	f := newFinishHarness(t, 120*time.Millisecond)
	marker := f.startAgent("claude", `printf 'Waiting.\r\n❯\r\n'; sleep 30`)
	f.waitFor(3*time.Second, "claude screen", func() bool {
		raw, err := f.sessions.AgentScreen(f.sess.ID)
		return err == nil && strings.Contains(string(raw), "Waiting.")
	})

	f.postActivity("", map[string]any{"state": "working", "pty_id": marker})
	f.postActivity("?state=finished&pty_id="+marker, map[string]any{
		"background_tasks":       []map[string]string{{"id": "sh-1"}},
		"last_assistant_message": "Still running tests.",
	})

	f.waitFor(5*time.Second, "waiting on background work notice", func() bool {
		return len(f.sink.workerNotices()) == 1
	})
	got := f.sink.workerNotices()[0]
	wantPrefix := fmt.Sprintf("[kanban] session %d (%s) waiting on background work: 1 background task(s) still running after ", f.sess.ID, f.ticket.Slug)
	if !strings.HasPrefix(got, wantPrefix) {
		t.Fatalf("notice = %q, want prefix %q", got, wantPrefix)
	}
	if got := f.sessionStatus(); got != db.SessionStatusWorking {
		t.Fatalf("status after wait limit = %q, want working", got)
	}
	if got := f.ticketColumn(); got != "Doing" {
		t.Fatalf("column after wait limit = %q, want Doing", got)
	}

	// Waiting past another limit interval must not emit a duplicate notice.
	time.Sleep(250 * time.Millisecond)
	if got := f.sink.workerNotices(); len(got) != 1 {
		t.Fatalf("notices after extra wait = %v, want exactly 1", got)
	}

	// Real finish afterwards still delivers cleanly and moves to Review.
	f.postActivity("?state=finished&pty_id="+marker, map[string]any{
		"background_tasks":       []any{},
		"last_assistant_message": "Background tests finished and passed.",
	})
	f.waitFor(5*time.Second, "real finish after wait limit", func() bool {
		return len(f.sink.workerNotices()) == 2
	})
	wantFinish := fmt.Sprintf("[kanban] session %d (%s) finished: Background tests finished and passed. (no closing note)", f.sess.ID, f.ticket.Slug)
	if got := f.sink.workerNotices()[1]; got != wantFinish {
		t.Fatalf("second notice = %q, want %q", got, wantFinish)
	}
	if got := f.ticketColumn(); got != "Review" {
		t.Fatalf("column after real finish = %q, want Review", got)
	}
}

func TestAgyUsageLimitStopNotice(t *testing.T) {
	const errorID = "e3c0fcdd-fa43-4cfe-97a4-e9176b125fc4-164"
	const banner = "⚠ Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 14m23s.\r\n\r\nError ID: " + errorID + "\r\n\r\n──────\r\n"

	t.Run("screen banner reports usage limit instead of finished work", func(t *testing.T) {
		f := newFinishHarness(t, 15*time.Minute)
		now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
		f.h.quotas.now = func() time.Time { return now }

		finishedEvents := make(chan any, 4)
		f.bus.OnEvent(func(boardID int64, typ string, data any) {
			if boardID == f.board.ID && typ == "session.finished" {
				finishedEvents <- data
			}
		})

		marker := f.startAgent("agy", fmt.Sprintf(`printf '%%b' %q; sleep 30`, banner))
		f.waitFor(3*time.Second, "agy limit screen", func() bool {
			raw, err := f.sessions.AgentScreen(f.sess.ID)
			return err == nil && strings.Contains(string(raw), errorID)
		})

		f.postActivity("", map[string]any{"state": "working", "pty_id": marker})
		f.postActivity("?state=finished&pty_id="+marker, map[string]any{
			"fullyIdle": true,
		})

		sessionNotices := func() []string {
			var out []string
			for _, n := range f.sink.workerNotices() {
				if strings.HasPrefix(n, "[kanban] session ") {
					out = append(out, n)
				}
			}
			return out
		}
		f.waitFor(5*time.Second, "usage limit notice", func() bool {
			return len(sessionNotices()) == 1
		})
		got := sessionNotices()[0]
		want := fmt.Sprintf("[kanban] session %d (%s) hit a usage limit: resets 2026-12-22 15:14:23Z (in 14m23s)", f.sess.ID, f.ticket.Slug)
		if got != want {
			t.Fatalf("notice = %q, want %q", got, want)
		}
		for _, bad := range []string{"finished", "Error ID", "no closing note", "weekly", "5-hour"} {
			if strings.Contains(got, bad) {
				t.Errorf("notice %q unexpectedly contains %q", got, bad)
			}
		}
		if col := f.ticketColumn(); col != "Doing" {
			t.Fatalf("ticket column = %q, want Doing", col)
		}
		select {
		case ev := <-finishedEvents:
			t.Fatalf("unexpected session.finished event emitted: %v", ev)
		default:
		}

		// Queue slot reflects the real reset without labelling it weekly/5-hour.
		limits, err := f.h.usageLimits(context.Background(), true)
		if err != nil {
			t.Fatalf("usageLimits: %v", err)
		}
		wantLimitStatus := "limited until 2026-12-22 15:14:23Z (resets in 14m23s)"
		if st := limits["agy"].Status(); st != wantLimitStatus {
			t.Fatalf("agy limit status = %q, want %q", st, wantLimitStatus)
		}

		// After the reset passes, the stale banner still on screen must not
		// block a subsequent normal finish notice.
		now = now.Add(20 * time.Minute)
		f.postActivity("", map[string]any{"state": "working", "pty_id": marker})
		f.postActivity("?state=finished&pty_id="+marker, map[string]any{
			"fullyIdle": true,
		})
		f.waitFor(5*time.Second, "normal finish after reset", func() bool {
			return len(sessionNotices()) == 2
		})
		if got := sessionNotices()[1]; !strings.Contains(got, "finished:") {
			t.Fatalf("second notice after reset = %q, want finished notice", got)
		}
	})

	t.Run("last_assistant_message banner without screen reports usage limit", func(t *testing.T) {
		f := newFinishHarness(t, 15*time.Minute)
		if err := f.store.UpdateSessionHarness(context.Background(), f.sess.ID, "agy"); err != nil {
			t.Fatal(err)
		}
		now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
		f.h.quotas.now = func() time.Time { return now }

		f.postActivity("", map[string]any{"state": "working"})
		f.postActivity("?state=finished", map[string]any{
			"fullyIdle":              true,
			"last_assistant_message": "Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 14m23s.\n\nError ID: " + errorID,
		})
		f.waitFor(5*time.Second, "usage limit notice from message", func() bool {
			return len(f.sink.workerNotices()) == 1
		})
		want := fmt.Sprintf("[kanban] session %d (%s) hit a usage limit: resets 2026-12-22 15:14:23Z (in 14m23s)", f.sess.ID, f.ticket.Slug)
		if got := f.sink.workerNotices()[0]; got != want {
			t.Fatalf("notice = %q, want %q", got, want)
		}
		if col := f.ticketColumn(); col != "Doing" {
			t.Fatalf("ticket column = %q, want Doing", col)
		}
	})
}

func TestAgyFullyIdleTrueStillDefersWhileTasksRunAndFiltersTaskLine(t *testing.T) {
	f := newFinishHarness(t, 15*time.Minute)
	settled := filepath.Join(t.TempDir(), "settled")
	const bgFrame = "────────────────────────────────────────────────────────────\r\n" +
		"> \r\n" +
		"────────────────────────────────────────────────────────────\r\n" +
		"  ● [08:53:11] bash tests/run.sh running\r\n" +
		"  ● [08:50:23] timeout 1560 kanban job wait 291 --timeout 25m running\r\n" +
		"────────────────────────────────────────────────────────────\r\n" +
		"  ? for shortcuts · accept-edits · Gemini Helium · high · 2 task(s) · /tasks" +
		"\x1b[5A\r\x1b[2K> "
	script := fmt.Sprintf(`printf '%%b' %q; %s; printf '\x1b[2J\x1b[HAll done.\r\n> \r\n? for shortcuts\r\n'; sleep 30`,
		bgFrame, testenv.WaitForFileShell(settled))
	marker := f.startAgent("agy", script)
	f.waitFor(3*time.Second, "agy task footer", func() bool {
		raw, err := f.sessions.AgentScreen(f.sess.ID)
		return err == nil && strings.Contains(string(raw), "2 task(s)")
	})

	// Even with fullyIdle:true and a partial prompt redraw hiding the footer
	// from raw tail bytes, the rendered screen still shows 2 running tasks.
	f.postActivity("", map[string]any{"state": "working", "pty_id": marker})
	f.postActivity("?state=finished&pty_id="+marker, map[string]any{
		"fullyIdle": true,
	})
	time.Sleep(700 * time.Millisecond)
	if got := f.sessionStatus(); got != db.SessionStatusWorking {
		t.Fatalf("status while tasks run (fullyIdle:true) = %q, want working", got)
	}
	if got := f.ticketColumn(); got != "Doing" {
		t.Fatalf("column while tasks run (fullyIdle:true) = %q, want Doing", got)
	}
	if notices := f.sink.workerNotices(); len(notices) != 0 {
		t.Fatalf("notices while tasks run = %v, want none", notices)
	}

	// Once the tasks clear from the rendered screen, the finish lands without
	// quoting any running task status line.
	if err := os.WriteFile(settled, []byte("done\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.waitFor(5*time.Second, "deferred finish after tasks clear", func() bool {
		return len(f.sink.workerNotices()) == 1
	})
	got := f.sink.workerNotices()[0]
	want := fmt.Sprintf("[kanban] session %d (%s) finished: All done. (no closing note)", f.sess.ID, f.ticket.Slug)
	if got != want {
		t.Fatalf("notice = %q, want %q", got, want)
	}
	if strings.Contains(got, "[08:50:23]") || strings.Contains(got, "kanban job wait 291") {
		t.Errorf("notice %q leaked running task status line", got)
	}
}

func TestAgyUsageLimitDoesNotSwallowRealFinish(t *testing.T) {
	const errorID = "e3c0fcdd-fa43-4cfe-97a4-e9176b125fc4-222"
	const bannerMsg = "Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 14m23s.\n\nError ID: " + errorID

	sessionNotices := func(f *finishHarness) []string {
		var out []string
		for _, n := range f.sink.workerNotices() {
			if strings.HasPrefix(n, "[kanban] session ") {
				out = append(out, n)
			}
		}
		return out
	}

	// (a) Limit, resume, real finish with a closing note while the old banner
	// is still in the last 4 DB turns — both before and after the reset time.
	for _, tc := range []struct {
		name   string
		offset time.Duration
	}{
		{"before reset", 5 * time.Minute},
		{"after reset", 20 * time.Minute},
	} {
		t.Run("old banner in DB with closing note "+tc.name, func(t *testing.T) {
			f := newFinishHarness(t, 15*time.Minute)
			if err := f.store.UpdateSessionHarness(context.Background(), f.sess.ID, "agy"); err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
			f.h.quotas.now = func() time.Time { return now }

			const convID = "conv-resume-note"
			// Simulate turn 1 hitting the limit and persisting it.
			writeAgyConvTurns(t, f.home, convID, []struct{ role, text string }{
				{"user", "implement feature"},
				{"assistant", bannerMsg},
			})
			f.postActivity("", map[string]any{"state": "working"})
			f.postActivity("?state=finished", map[string]any{
				"fullyIdle":      true,
				"conversationId": convID,
			})
			f.waitFor(5*time.Second, "initial limit notice", func() bool {
				return len(sessionNotices(f)) == 1
			})

			// Resume after tc.offset: write new user turn + real assistant finish
			// (old banner is still inside the last 4 DB entries) + closing note.
			now = now.Add(tc.offset)
			if err := os.Remove(filepath.Join(f.home, ".gemini", "antigravity-cli", "conversations", convID+".db")); err != nil {
				t.Fatal(err)
			}
			writeAgyConvTurns(t, f.home, convID, []struct{ role, text string }{
				{"user", "implement feature"},
				{"assistant", bannerMsg},
				{"user", "resume and finish"},
				{"assistant", "Finished the implementation and all tests pass."},
			})
			f.postActivity("", map[string]any{"state": "working"})
			if _, err := f.fs.AddNote(f.ticket.Slug, board.Note{
				Author: "worker",
				Text:   "Completed the feature and verified tests.",
			}); err != nil {
				t.Fatal(err)
			}
			f.postActivity("?state=finished", map[string]any{
				"fullyIdle":      true,
				"conversationId": convID,
			})
			f.waitFor(5*time.Second, "real finish notice", func() bool {
				return len(sessionNotices(f)) == 2
			})
			want := fmt.Sprintf("[kanban] session %d (%s) finished: Completed the feature and verified tests.", f.sess.ID, f.ticket.Slug)
			if got := sessionNotices(f)[1]; got != want {
				t.Fatalf("second notice = %q, want %q", got, want)
			}
			if col := f.ticketColumn(); col != "Review" {
				t.Fatalf("ticket column = %q, want Review", col)
			}
		})
	}

	// (b) Same without a closing note, after the reset.
	t.Run("old banner in DB without closing note after reset", func(t *testing.T) {
		f := newFinishHarness(t, 15*time.Minute)
		if err := f.store.UpdateSessionHarness(context.Background(), f.sess.ID, "agy"); err != nil {
			t.Fatal(err)
		}
		now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
		f.h.quotas.now = func() time.Time { return now }

		const convID = "conv-resume-no-note"
		writeAgyConvTurns(t, f.home, convID, []struct{ role, text string }{
			{"user", "implement feature"},
			{"assistant", bannerMsg},
		})
		f.postActivity("", map[string]any{"state": "working"})
		f.postActivity("?state=finished", map[string]any{
			"fullyIdle":      true,
			"conversationId": convID,
		})
		f.waitFor(5*time.Second, "initial limit notice", func() bool {
			return len(sessionNotices(f)) == 1
		})

		now = now.Add(20 * time.Minute)
		if err := os.Remove(filepath.Join(f.home, ".gemini", "antigravity-cli", "conversations", convID+".db")); err != nil {
			t.Fatal(err)
		}
		writeAgyConvTurns(t, f.home, convID, []struct{ role, text string }{
			{"user", "implement feature"},
			{"assistant", bannerMsg},
			{"user", "resume and finish"},
			{"assistant", "Finished after quota reset."},
		})
		f.postActivity("", map[string]any{"state": "working"})
		f.postActivity("?state=finished", map[string]any{
			"fullyIdle":      true,
			"conversationId": convID,
		})
		f.waitFor(5*time.Second, "real finish after reset without note", func() bool {
			return len(sessionNotices(f)) == 2
		})
		want := fmt.Sprintf("[kanban] session %d (%s) finished: Finished after quota reset. (no closing note)", f.sess.ID, f.ticket.Slug)
		if got := sessionNotices(f)[1]; got != want {
			t.Fatalf("second notice = %q, want %q", got, want)
		}
		if col := f.ticketColumn(); col != "Review" {
			t.Fatalf("ticket column = %q, want Review", col)
		}
	})

	// (c) Final message quotes the banner in the middle of a normal summary.
	t.Run("final message quoting banner in middle reports finished", func(t *testing.T) {
		f := newFinishHarness(t, 15*time.Minute)
		if err := f.store.UpdateSessionHarness(context.Background(), f.sess.ID, "agy"); err != nil {
			t.Fatal(err)
		}
		now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
		f.h.quotas.now = func() time.Time { return now }

		f.postActivity("", map[string]any{"state": "working"})
		f.postActivity("?state=finished", map[string]any{
			"fullyIdle":              true,
			"last_assistant_message": "Fixed parsing for \"Individual quota reached. Resets in 14m23s.\" so it no longer says weekly.",
		})
		f.waitFor(5*time.Second, "quoted banner finished notice", func() bool {
			return len(sessionNotices(f)) == 1
		})
		want := fmt.Sprintf("[kanban] session %d (%s) finished: Fixed parsing for \"Individual quota reached. Resets in 14m23s.\" so it no longer says weekly. (no closing note)", f.sess.ID, f.ticket.Slug)
		if got := sessionNotices(f)[0]; got != want {
			t.Fatalf("notice = %q, want %q", got, want)
		}
		if col := f.ticketColumn(); col != "Review" {
			t.Fatalf("ticket column = %q, want Review", col)
		}
		// Must not arm a global limit from quoted prose.
		if f.h.atUsageLimit("agy", "") {
			t.Fatal("quoted banner armed global agy usage limit")
		}
	})

	// (d) Real limit stop found only in the conversation DB still reports usage limit.
	t.Run("real limit stop only in conversation DB reports usage limit", func(t *testing.T) {
		f := newFinishHarness(t, 15*time.Minute)
		if err := f.store.UpdateSessionHarness(context.Background(), f.sess.ID, "agy"); err != nil {
			t.Fatal(err)
		}
		now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
		f.h.quotas.now = func() time.Time { return now }

		const convID = "conv-db-only-limit"
		writeAgyConvTurns(t, f.home, convID, []struct{ role, text string }{
			{"user", "implement feature"},
			{"assistant", bannerMsg},
		})
		f.postActivity("", map[string]any{"state": "working"})
		f.postActivity("?state=finished", map[string]any{
			"fullyIdle":      true,
			"conversationId": convID,
		})
		f.waitFor(5*time.Second, "db-only limit notice", func() bool {
			return len(sessionNotices(f)) == 1
		})
		want := fmt.Sprintf("[kanban] session %d (%s) hit a usage limit: resets 2026-12-22 15:14:23Z (in 14m23s)", f.sess.ID, f.ticket.Slug)
		if got := sessionNotices(f)[0]; got != want {
			t.Fatalf("notice = %q, want %q", got, want)
		}
		if col := f.ticketColumn(); col != "Doing" {
			t.Fatalf("ticket column = %q, want Doing", col)
		}
	})
}

func TestCodexInterimReviewAndJobWaitRefreshDoNotFalseFinish(t *testing.T) {
	t.Run("transient interim image-review frames followed by working do not emit false finish", func(t *testing.T) {
		f := newFinishHarness(t, 15*time.Minute)
		if err := f.store.UpdateSessionHarness(t.Context(), f.sess.ID, "codex"); err != nil {
			t.Fatal(err)
		}
		f.h.deferredFinishPoll = 80 * time.Millisecond
		step2 := filepath.Join(t.TempDir(), "step2")
		finishNow := filepath.Join(t.TempDir(), "finish")

		// Synthetic Codex PTY:
		// 1. Prints interim review table #1 (f_00000.png) with Ask Codex
		//    placeholder and no busy line, then resumes working after 120ms.
		// 2. On step2, prints interim review table #2 (Avenue4.png) with a
		//    long parenthesized busy status line.
		// 3. On finishNow, settles cleanly at the idle prompt with no closing note.
		script := fmt.Sprintf(`
printf '\033[2J\033[H| Frame       | Sky | Notes |\r\n| f_00000.png | ok  | warm  |\r\n\r\n› Ask Codex to do anything\r\n? for shortcuts\r\n'
sleep 0.12
printf '\033[2J\033[H| Frame       | Sky | Notes |\r\n| f_00000.png | ok  | warm  |\r\n\r\n• Working (14s • esc to interrupt)\r\n› Ask Codex to do anything\r\n? for shortcuts\r\n'
%s
printf '\033[2J\033[H| Frame       | Sky | Notes |\r\n| Avenue4.png | ok  | crisp |\r\n\r\n• Reviewing rendered frames (Avenue4.png) (22s • esc to interrupt)\r\n› Ask Codex to do anything\r\n? for shortcuts\r\n'
%s
printf '\033[2J\033[HAll rendered frames verified.\r\n\r\n› Ask Codex to do anything\r\n? for shortcuts\r\n'
sleep 30
`, testenv.WaitForFileShell(step2), testenv.WaitForFileShell(finishNow))

		f.startAgent("codex", script)
		f.waitFor(3*time.Second, "first interim review frame", func() bool {
			raw, err := f.sessions.AgentScreen(f.sess.ID)
			return err == nil && strings.Contains(string(raw), "f_00000.png")
		})

		// Reconciling right during the transient f_00000.png frame must not
		// emit a false finish notice while working resumes.
		f.h.reconcileSessionActivity(t.Context(), f.sess.ID)
		if got := f.sessionStatus(); got != db.SessionStatusWorking {
			t.Fatalf("status after interim f_00000.png frame = %q, want working", got)
		}
		if got := f.ticketColumn(); got != "Doing" {
			t.Fatalf("column after interim f_00000.png frame = %q, want Doing", got)
		}
		if notices := f.sink.workerNotices(); len(notices) != 0 {
			t.Fatalf("false notices after f_00000.png frame: %v", notices)
		}

		// Advance to the second interim review table (Avenue4.png) with busy status.
		if err := os.WriteFile(step2, []byte("go\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.waitFor(3*time.Second, "second interim review frame", func() bool {
			raw, err := f.sessions.AgentScreen(f.sess.ID)
			return err == nil && strings.Contains(string(raw), "Avenue4.png")
		})
		f.h.reconcileSessionActivity(t.Context(), f.sess.ID)
		if got := f.sessionStatus(); got != db.SessionStatusWorking {
			t.Fatalf("status after interim Avenue4.png frame = %q, want working", got)
		}
		if got := f.ticketColumn(); got != "Doing" {
			t.Fatalf("column after interim Avenue4.png frame = %q, want Doing", got)
		}
		if notices := f.sink.workerNotices(); len(notices) != 0 {
			t.Fatalf("false notices after Avenue4.png frame: %v", notices)
		}

		// True turn completion with no closing note must still finish cleanly
		// and never duplicate on a follow-up reconcile.
		if err := os.WriteFile(finishNow, []byte("done\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.waitFor(3*time.Second, "settled true finish frame", func() bool {
			raw, err := f.sessions.AgentScreen(f.sess.ID)
			return err == nil && strings.Contains(string(raw), "All rendered frames verified.")
		})
		f.h.reconcileSessionActivity(t.Context(), f.sess.ID)
		f.waitFor(5*time.Second, "true no-note finish notice", func() bool {
			return len(f.sink.workerNotices()) == 1
		})
		want := fmt.Sprintf("[kanban] session %d (%s) finished: All rendered frames verified. (no closing note)", f.sess.ID, f.ticket.Slug)
		if got := f.sink.workerNotices()[0]; got != want {
			t.Fatalf("notice = %q, want %q", got, want)
		}
		if got := f.sessionStatus(); got != db.SessionStatusIdle {
			t.Fatalf("status after true finish = %q, want idle", got)
		}
		if got := f.ticketColumn(); got != "Review" {
			t.Fatalf("column after true finish = %q, want Review", got)
		}

		f.h.reconcileSessionActivity(t.Context(), f.sess.ID)
		time.Sleep(150 * time.Millisecond)
		if notices := f.sink.workerNotices(); len(notices) != 1 {
			t.Fatalf("notices after repeat reconcile = %v, want 1", notices)
		}
	})

	t.Run("tool-wait refresh during job wait 962 stays working and defers premature finish", func(t *testing.T) {
		f := newFinishHarness(t, 15*time.Minute)
		if err := f.store.UpdateSessionHarness(t.Context(), f.sess.ID, "codex"); err != nil {
			t.Fatal(err)
		}
		f.h.deferredFinishPoll = 80 * time.Millisecond
		settled := filepath.Join(t.TempDir(), "settled")

		script := fmt.Sprintf(`
printf '\033[2J\033[H• Waited for background terminal\r\n  └ job 962 still running (exit 75)\r\n\r\n› Ask Codex to do anything\r\n? for shortcuts\r\n'
sleep 0.12
printf '\033[2J\033[H• Running kanban job wait 962 --timeout 15m (4m 12s • esc to interrupt)\r\n› Ask Codex to do anything\r\n? for shortcuts · 1 background terminal running\r\n'
%s
printf '\033[2J\033[H› Ask Codex to do anything\r\n? for shortcuts\r\n'
sleep 30
`, testenv.WaitForFileShell(settled))

		marker := f.startAgent("codex", script)
		f.waitFor(3*time.Second, "job wait refresh frame", func() bool {
			raw, err := f.sessions.AgentScreen(f.sess.ID)
			return err == nil && strings.Contains(string(raw), "job 962")
		})

		// Reconcile during transient refresh must not emit a no-note finish.
		f.h.reconcileSessionActivity(t.Context(), f.sess.ID)
		if got := f.sessionStatus(); got != db.SessionStatusWorking {
			t.Fatalf("status during job wait refresh = %q, want working", got)
		}
		if notices := f.sink.workerNotices(); len(notices) != 0 {
			t.Fatalf("false notices during job wait refresh: %v", notices)
		}

		// Wait until the busy job-wait line is rendered, then post a premature
		// finished report: Codex busy-screen deferral must hold it in working.
		f.waitFor(3*time.Second, "job wait busy status line", func() bool {
			raw, err := f.sessions.AgentScreen(f.sess.ID)
			return err == nil && strings.Contains(string(raw), "4m 12s")
		})
		f.postActivity("?state=finished&pty_id="+marker, map[string]any{})
		time.Sleep(300 * time.Millisecond)
		if got := f.sessionStatus(); got != db.SessionStatusWorking {
			t.Fatalf("status while job 962 busy on screen = %q, want working", got)
		}
		if got := f.ticketColumn(); got != "Doing" {
			t.Fatalf("column while job 962 busy on screen = %q, want Doing", got)
		}
		if notices := f.sink.workerNotices(); len(notices) != 0 {
			t.Fatalf("false notices while job 962 busy on screen: %v", notices)
		}

		// Once job 962 finishes and the screen settles at the idle prompt with
		// no closing note, the deferred finish lands cleanly.
		if err := os.WriteFile(settled, []byte("done\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.waitFor(5*time.Second, "deferred no-note finish after job 962 settles", func() bool {
			return len(f.sink.workerNotices()) == 1
		})
		want := fmt.Sprintf("[kanban] session %d (%s) finished: no closing note", f.sess.ID, f.ticket.Slug)
		if got := f.sink.workerNotices()[0]; got != want {
			t.Fatalf("notice = %q, want %q", got, want)
		}
		if got := f.ticketColumn(); got != "Review" {
			t.Fatalf("column after settled finish = %q, want Review", got)
		}
	})

	t.Run("open Codex rollout turn blocks premature reconcile and finishes once on task_complete", func(t *testing.T) {
		f := newFinishHarness(t, 15*time.Minute)
		if err := f.store.UpdateSessionHarness(t.Context(), f.sess.ID, "codex"); err != nil {
			t.Fatal(err)
		}
		f.sessions.SetActivityNotifier(f.h.reportAgentActivity)
		finishRollout := filepath.Join(t.TempDir(), "finish-rollout")

		// Screen sits completely quiet on an interim table with Ask Codex
		// placeholder while the rollout has an open task_started turn.
		script := fmt.Sprintf(`
d="$HOME/.codex/sessions/$(date -u +%%Y/%%m/%%d)"
mkdir -p "$d"
f="$d/rollout-2026-12-29T00-00-00-open-turn.jsonl"
printf '{"type":"session_meta","payload":{"id":"open-turn","cwd":"%%s"}}\n' "$PWD" > "$f"
printf '{"type":"event_msg","payload":{"type":"task_started"}}\n' >> "$f"
printf '\033[2J\033[H| f_00000.png | interim |\r\n\r\n› Ask Codex to do anything\r\n? for shortcuts\r\n'
%s
printf '{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"Finished review."}}\n' >> "$f"
sleep 30
`, testenv.WaitForFileShell(finishRollout))

		f.startAgent("codex", script)
		f.waitFor(5*time.Second, "open rollout turn tracked", func() bool {
			return f.sessions.CodexRolloutTurnActive(f.sess.ID)
		})

		// Even though the screen is quiet at Ask Codex, the open rollout turn
		// must keep reconcile from emitting a false finish.
		f.h.reconcileSessionActivity(t.Context(), f.sess.ID)
		if got := f.sessionStatus(); got != db.SessionStatusWorking {
			t.Fatalf("status with open rollout turn = %q, want working", got)
		}
		if got := f.ticketColumn(); got != "Doing" {
			t.Fatalf("column with open rollout turn = %q, want Doing", got)
		}
		if notices := f.sink.workerNotices(); len(notices) != 0 {
			t.Fatalf("false notices with open rollout turn: %v", notices)
		}

		// Once task_complete is written, the watcher emits exactly one finish
		// notice and a subsequent reconcile stays silent.
		if err := os.WriteFile(finishRollout, []byte("done\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.waitFor(5*time.Second, "rollout task_complete notice", func() bool {
			return len(f.sink.workerNotices()) == 1
		})
		want := fmt.Sprintf("[kanban] session %d (%s) finished: Finished review. (no closing note)", f.sess.ID, f.ticket.Slug)
		if got := f.sink.workerNotices()[0]; got != want {
			t.Fatalf("notice = %q, want %q", got, want)
		}
		f.h.reconcileSessionActivity(t.Context(), f.sess.ID)
		time.Sleep(150 * time.Millisecond)
		if notices := f.sink.workerNotices(); len(notices) != 1 {
			t.Fatalf("notices after post-completion reconcile = %v, want 1", notices)
		}
	})

	t.Run("Codex permission dialog still reports waiting and quota screen still parses", func(t *testing.T) {
		f := newFinishHarness(t, 15*time.Minute)
		if err := f.store.UpdateSessionHarness(t.Context(), f.sess.ID, "codex"); err != nil {
			t.Fatal(err)
		}
		const dialog = "Would you like to run the following command?\r\n$ ls\r\n\r\n" +
			"1. Yes, proceed (y)\r\n2. No, and tell Codex what to do differently (esc)\r\n\r\n" +
			"Press enter to confirm or esc to cancel\r\n\r\n" +
			"› Ask Codex to do anything\r\n? for shortcuts\r\n"
		f.startAgent("codex", fmt.Sprintf(`printf '%%b' %q; sleep 30`, dialog))
		f.waitFor(3*time.Second, "codex permission dialog", func() bool {
			raw, err := f.sessions.AgentScreen(f.sess.ID)
			return err == nil && strings.Contains(string(raw), "Press enter to confirm")
		})
		f.h.reconcileSessionActivity(t.Context(), f.sess.ID)
		if got := f.sessionStatus(); got != db.SessionStatusAwaitingPerm {
			t.Fatalf("status on Codex permission dialog = %q, want awaiting_perm", got)
		}
		f.waitFor(5*time.Second, "codex waiting notice", func() bool {
			return len(f.sink.workerNotices()) == 1
		})
		if got := f.sink.workerNotices()[0]; !strings.Contains(got, "waiting:") {
			t.Fatalf("notice = %q, want waiting notice", got)
		}
		if got := f.ticketColumn(); got != "Doing" {
			t.Fatalf("column on permission dialog = %q, want Doing", got)
		}

		// Quota banner parsing stays intact on a Codex screen.
		now := time.Date(2026, 12, 29, 13, 0, 0, 0, time.UTC)
		limits := usage.ParseCodexScreen("You've hit your usage limit. Upgrade to Pro or try again at 3:32 PM.\n› Ask Codex to do anything\n", now)
		if len(limits) != 1 || limits[0].ResetText != "3:32 PM" {
			t.Fatalf("ParseCodexScreen = %+v, want 1 limit at 3:32 PM", limits)
		}
	})
}
