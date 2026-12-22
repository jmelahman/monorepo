package api_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/jobs"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/session"
)

func limitsTestBoard(t *testing.T, e *testEnv, name string, d *board.Director) *db.Board {
	t.Helper()
	b := e.seedBoard(name)
	if _, err := board.Init(e.repoPath, board.Board{
		Name:     name,
		Columns:  []string{"Backlog", "Doing"},
		Director: d,
	}); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestWorkerLimitRefusalExplainsRoleAndTerminal(t *testing.T) {
	e := newEnv(t)
	b := limitsTestBoard(t, e, "open cycle", &board.Director{
		Mode: board.ModeOperator, MaxSessions: 4, HarnessLimits: map[string]int{"claude": 2},
	})
	for _, tc := range []struct {
		name    string
		headers map[string]string
		role    string
	}{
		{"director", map[string]string{api.ActorHeader: director.Actor}, "the director's session"},
		{"worker", map[string]string{api.SessionIDHeader: "7"}, "a worker session"},
		{"worker-and-director", map[string]string{api.SessionIDHeader: "7", api.ActorHeader: director.Actor}, "a worker session"},
		{"other-actor", map[string]string{api.ActorHeader: "stranger"}, "stranger's session"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paths := []struct {
				path string
				body map[string]any
			}{
				{fmt.Sprintf("/api/boards/%d", b.ID), map[string]any{"max_sessions": 9}},
				{fmt.Sprintf("/api/boards/%d/director/limits", b.ID), map[string]any{"harness_limits": map[string]int{"claude": 9}}},
			}
			for _, p := range paths {
				resp := e.sendAs("PATCH", p.path, p.body, tc.headers)
				assertStatus(t, resp, http.StatusForbidden)
				body := string(readBody(t, resp))
				for _, want := range []string{tc.role, "own terminal", "not with `!`", "kanban board update"} {
					if !strings.Contains(body, want) {
						t.Errorf("%s refusal = %q, want %q", p.path, body, want)
					}
				}
			}
			// Mixed body (limits + non-limit director setting) is still refused.
			resp := e.sendAs("PATCH", fmt.Sprintf("/api/boards/%d/director/limits", b.ID),
				map[string]any{"max_sessions": 9, "mode": board.ModeInteractive}, tc.headers)
			assertStatus(t, resp, http.StatusForbidden)
		})
	}
	if got := e.boardFile().Director; got.MaxSessions != 4 || got.HarnessLimits["claude"] != 2 {
		t.Fatalf("refused requests changed limits: %+v", got)
	}
}

func TestDirectorLimitChangeNotice(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	e := newEnvWith(t, kanbantest.Options{DirectorIO: rec})
	b := limitsTestBoard(t, e, "opencycle", &board.Director{
		Mode: board.ModeOperator, MaxSessions: 5, HarnessLimits: map[string]int{"claude": 2},
	})
	limitsPath := fmt.Sprintf("/api/boards/%d/director/limits", b.ID)

	// Settings UI / PATCH /director/limits.
	assertStatus(t, e.patch(limitsPath, map[string]any{
		"max_sessions": 7, "harness_limits": map[string]int{"claude": 4},
	}), http.StatusOK)
	waitFor(t, 5*time.Second, "limit change notice", func() bool { return len(rec.Notices()) >= 1 })
	want := "[kanban] worker limits changed on opencycle: max 5 -> 7, claude 2 -> 4"
	if got := rec.Notices()[0]; got != want {
		t.Fatalf("notice = %q, want %q", got, want)
	}

	// No notice when nothing changed, including a settings patch that
	// touches non-limit fields, invalid patches, and refused patches.
	assertStatus(t, e.patch(limitsPath, map[string]any{
		"max_sessions": 7, "harness_limits": map[string]int{"claude": 4},
	}), http.StatusOK)
	assertStatus(t, e.patch(limitsPath, map[string]any{"worker_harness": "claude"}), http.StatusOK)
	assertStatus(t, e.patch(limitsPath, map[string]any{"max_sessions": 0}), http.StatusBadRequest)
	assertStatus(t, e.sendAs("PATCH", limitsPath, map[string]any{"max_sessions": 9}, map[string]string{api.ActorHeader: director.Actor}), http.StatusForbidden)
	assertStatus(t, e.sendAs("PATCH", limitsPath, map[string]any{"max_sessions": 9}, map[string]string{api.SessionIDHeader: "7"}), http.StatusForbidden)
	time.Sleep(400 * time.Millisecond)
	if got := len(rec.Notices()); got != 1 {
		t.Fatalf("unchanged/refused limits queued notices: %q", rec.Notices())
	}

	// The CLI's PATCH /api/boards/{id} path.
	assertStatus(t, e.patch(fmt.Sprintf("/api/boards/%d", b.ID), map[string]any{
		"max_sessions": 8, "harness_limits": map[string]int{"claude": 3},
	}), http.StatusOK)
	waitFor(t, 5*time.Second, "board CLI limit change notice", func() bool { return len(rec.Notices()) >= 2 })
	want2 := "[kanban] worker limits changed on opencycle: max 7 -> 8, claude 4 -> 3"
	if got := rec.Notices()[1]; got != want2 {
		t.Fatalf("notice = %q, want %q", got, want2)
	}

	// Clearing harness_limits reports unset.
	assertStatus(t, e.patch(limitsPath, map[string]any{"harness_limits": map[string]int{}}), http.StatusOK)
	waitFor(t, 5*time.Second, "cleared harness limit notice", func() bool { return len(rec.Notices()) >= 3 })
	want3 := "[kanban] worker limits changed on opencycle: claude 3 -> unset"
	if got := rec.Notices()[2]; got != want3 {
		t.Fatalf("notice = %q, want %q", got, want3)
	}
}

func TestDirectorLimitChangeNoticeCoalesces(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	e := newEnvWith(t, kanbantest.Options{DirectorIO: rec})
	b := limitsTestBoard(t, e, "burst", &board.Director{
		Mode: board.ModeOperator, MaxSessions: 2, HarnessLimits: map[string]int{"claude": 1},
	})
	limitsPath := fmt.Sprintf("/api/boards/%d/director/limits", b.ID)
	assertStatus(t, e.patch(limitsPath, map[string]any{"max_sessions": 4}), http.StatusOK)
	assertStatus(t, e.patch(limitsPath, map[string]any{"max_sessions": 6}), http.StatusOK)
	assertStatus(t, e.patch(limitsPath, map[string]any{"harness_limits": map[string]int{"claude": 3}}), http.StatusOK)
	waitFor(t, 5*time.Second, "coalesced limit notice", func() bool { return len(rec.Notices()) >= 1 })
	time.Sleep(400 * time.Millisecond)
	got := rec.Notices()
	if len(got) != 1 || got[0] != "[kanban] worker limits changed on burst: max 2 -> 6, claude 1 -> 3" {
		t.Fatalf("coalesced notices = %q", got)
	}

	// A change reverted within the coalesce window sends nothing.
	assertStatus(t, e.patch(limitsPath, map[string]any{"max_sessions": 10}), http.StatusOK)
	assertStatus(t, e.patch(limitsPath, map[string]any{"max_sessions": 6}), http.StatusOK)
	time.Sleep(400 * time.Millisecond)
	if got := rec.Notices(); len(got) != 1 {
		t.Fatalf("reverted burst queued notices: %q", got)
	}

	// A later change is a new line rather than repeating the burst.
	assertStatus(t, e.patch(limitsPath, map[string]any{"max_sessions": 9}), http.StatusOK)
	waitFor(t, 5*time.Second, "later limit notice", func() bool { return len(rec.Notices()) >= 2 })
	if got := rec.Notices()[1]; got != "[kanban] worker limits changed on burst: max 6 -> 9" {
		t.Fatalf("later notice = %q", got)
	}
}

func TestDirectorLimitChangeRespectsNotifyOff(t *testing.T) {
	off := false
	rec := &kanbantest.NoticeRecorder{}
	e := newEnvWith(t, kanbantest.Options{DirectorIO: rec})
	b := limitsTestBoard(t, e, "quiet", &board.Director{
		Mode: board.ModeOperator, Notify: &off, MaxSessions: 2,
	})
	assertStatus(t, e.patch(fmt.Sprintf("/api/boards/%d/director/limits", b.ID), map[string]any{"max_sessions": 5}), http.StatusOK)
	time.Sleep(500 * time.Millisecond)
	if got := rec.Notices(); len(got) != 0 {
		t.Fatalf("notify=false queued notices: %q", got)
	}
}

func TestProjectBoardLimitChangeRoutesToRootDirector(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	e := newEnvWith(t, kanbantest.Options{DirectorIO: rec})
	root := e.seedBoard("Root")
	if _, err := board.Init(e.repoPath, board.Board{
		Name: "Root", Columns: []string{"Backlog", "Doing"},
		Director: &board.Director{Mode: board.ModeOperator, MaxSessions: 4},
	}); err != nil {
		t.Fatal(err)
	}
	subRoot := filepath.Join(e.repoPath, "sub")
	if err := os.MkdirAll(subRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := board.Init(subRoot, board.Board{
		Name: "Sub", Columns: []string{"Backlog", "Doing"},
		Director: &board.Director{Mode: board.ModeInteractive, MaxSessions: 2},
	}); err != nil {
		t.Fatal(err)
	}
	sub := &db.Board{
		Name: "Sub", Slug: "sub", RepoPath: e.repoPath, ProjectDir: "sub",
		WorktreeRoot: filepath.Join(e.dir, "worktrees", "sub"), BaseBranch: "main",
	}
	if err := e.store.CreateBoard(t.Context(), sub); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, e.patch(fmt.Sprintf("/api/boards/%d/director/limits", sub.ID), map[string]any{"max_sessions": 6}), http.StatusOK)
	waitFor(t, 5*time.Second, "root director limit notice", func() bool {
		return len(rec.SentTo(-root.ID)) >= 1
	})
	want := "[kanban] worker limits changed on sub: max 2 -> 6"
	if got := rec.SentTo(-root.ID)[0]; got != want {
		t.Fatalf("root notice = %q, want %q", got, want)
	}
	if got := rec.SentTo(-sub.ID); len(got) != 0 {
		t.Fatalf("project director received limit notice: %q", got)
	}

	// Explicit notify=false on the project board stops notices from reaching
	// the repo-root director.
	off := false
	subFS, err := board.Open(subRoot)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := subFS.UpdateDirector(func(d *board.Director) { d.Notify = &off }); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, e.patch(fmt.Sprintf("/api/boards/%d/director/limits", sub.ID), map[string]any{"max_sessions": 8}), http.StatusOK)
	time.Sleep(400 * time.Millisecond)
	if got := rec.SentTo(-root.ID); len(got) != 1 {
		t.Fatalf("project board notify=false still notified root: %q", got)
	}
}

func newFilesyncLimitEnv(t *testing.T, d *board.Director) (*db.Store, *db.Board, string, *kanbantest.NoticeRecorder, *filesync.Syncer, *httptest.Server) {
	t.Helper()
	rec := &kanbantest.NoticeRecorder{}
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repo := filepath.Join(dir, "repo")
	kanbantest.MustGit(t, "", "init", "-q", "-b", "main", repo)
	kanbantest.MustGit(t, repo, "config", "user.email", "test@example.com")
	kanbantest.MustGit(t, repo, "config", "user.name", "Test")
	kanbantest.MustGit(t, repo, "commit", "--allow-empty", "-q", "-m", "init")
	b := &db.Board{Name: "fileedit", Slug: "fileedit", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	if _, err := board.Init(repo, board.Board{
		Name: "fileedit", Columns: []string{"Backlog", "Doing"},
		Director: d,
	}); err != nil {
		t.Fatal(err)
	}
	bus := api.NewEventBus()
	jobQueue, err := jobs.Load(filepath.Join(dir, "jobs"), bus, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(jobQueue.Close)
	sessions := session.NewManager(store, nil)
	directors := director.New(director.Config{Store: store, Sessions: sessions, Bus: bus, AgentIO: rec, StateDir: filepath.Join(dir, "director")})
	syncer := filesync.New(store, bus, filesync.Options{Settle: 20 * time.Millisecond})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := syncer.Run(ctx); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
	srv := httptest.NewServer(api.NewMux(api.Deps{
		Context: ctx, Store: store, Sessions: sessions, Jobs: jobQueue,
		Hooks: hooks.NewRunner(store), Config: &config.Config{DataDir: dir},
		Bus: bus, Director: directors, Syncer: syncer,
		Sync: syncer.Sync, Kick: syncer.Kick,
	}))
	t.Cleanup(srv.Close)
	if err := syncer.Sync(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	return store, b, repo, rec, syncer, srv
}

func TestBoardFileLimitEditNotifiesDirector(t *testing.T) {
	store, b, repo, rec, syncer, srv := newFilesyncLimitEnv(t, &board.Director{
		Mode: board.ModeOperator, MaxSessions: 3, HarnessLimits: map[string]int{"claude": 1},
	})

	// Startup adoption sent nothing.
	time.Sleep(350 * time.Millisecond)
	if got := rec.SentTo(-b.ID); len(got) != 0 {
		t.Fatalf("startup adoption queued notices: %q", got)
	}

	// Server write-back of board.json (a new DB column synced to the file)
	// sends no notice.
	if err := store.CreateColumn(t.Context(), &db.Column{BoardID: b.ID, Name: "Review", Position: 2}); err != nil {
		t.Fatal(err)
	}
	if err := syncer.Sync(t.Context(), b.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(350 * time.Millisecond)
	if got := rec.SentTo(-b.ID); len(got) != 0 {
		t.Fatalf("server column write-back queued notices: %q", got)
	}

	// A broken board.json write sends no bogus reset-to-defaults notice.
	boardPath := filepath.Join(repo, board.Dir, "board.json")
	orig, err := os.ReadFile(boardPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(boardPath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(350 * time.Millisecond)
	if err := os.WriteFile(boardPath, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(350 * time.Millisecond)
	if got := rec.SentTo(-b.ID); len(got) != 0 {
		t.Fatalf("broken board.json queued notices: %q", got)
	}

	// Direct board.json edit notifies the director.
	fs, err := board.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.UpdateDirector(func(d *board.Director) {
		d.MaxSessions = 5
		d.HarnessLimits["claude"] = 2
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "board.json edit limit notice", func() bool {
		return len(rec.SentTo(-b.ID)) >= 1
	})
	want := "[kanban] worker limits changed on fileedit: max 3 -> 5, claude 1 -> 2"
	if got := rec.SentTo(-b.ID)[0]; got != want {
		t.Fatalf("board.json edit notice = %q, want %q", got, want)
	}

	// API change with filesync watching board.json sends one notice, not two.
	req, err := http.NewRequest(http.MethodPatch, srv.URL+fmt.Sprintf("/api/boards/%d/director/limits", b.ID),
		strings.NewReader(`{"max_sessions":7}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, resp, http.StatusOK)
	waitFor(t, 5*time.Second, "API limit notice with filesync", func() bool {
		return len(rec.SentTo(-b.ID)) >= 2
	})
	time.Sleep(450 * time.Millisecond)
	got := rec.SentTo(-b.ID)
	want2 := "[kanban] worker limits changed on fileedit: max 5 -> 7"
	if len(got) != 2 || got[1] != want2 {
		t.Fatalf("notices after API change with filesync = %q, want 2 ending with %q", got, want2)
	}
}

func TestBoardFileLimitEditRespectsNotifyOff(t *testing.T) {
	off := false
	_, b, repo, rec, syncer, _ := newFilesyncLimitEnv(t, &board.Director{
		Mode: board.ModeOperator, Notify: &off, MaxSessions: 3,
	})
	fs, err := board.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.UpdateDirector(func(d *board.Director) {
		d.MaxSessions = 6
	}); err != nil {
		t.Fatal(err)
	}
	if err := syncer.Sync(t.Context(), b.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(650 * time.Millisecond)
	if got := rec.SentTo(-b.ID); len(got) != 0 {
		t.Fatalf("notify=false board.json edit queued notices: %q", got)
	}
}
