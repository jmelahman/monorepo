package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
)

func TestResolveBranchPrefix(t *testing.T) {
	// Neutralise the user-level config so tests don't pick up the dev
	// machine's ~/.config/kanban/config.toml.
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))

	t.Run("board override wins", func(t *testing.T) {
		repoDir := t.TempDir()
		writeProjectToml(t, repoDir, `[branches]
prefix = "proj/"`)
		got := resolveBranchPrefix(&db.Board{Slug: "demo", BranchPrefix: "feat"}, repoDir)
		if got != "feat" {
			t.Errorf("got %q; want feat", got)
		}
	})

	t.Run("toml fallback when board empty", func(t *testing.T) {
		repoDir := t.TempDir()
		writeProjectToml(t, repoDir, `[branches]
prefix = "proj"`)
		got := resolveBranchPrefix(&db.Board{Slug: "demo"}, repoDir)
		if got != "proj" {
			t.Errorf("got %q; want proj", got)
		}
	})

	t.Run("hardcoded default when neither set", func(t *testing.T) {
		got := resolveBranchPrefix(&db.Board{Slug: "demo"}, t.TempDir())
		if got != "kanban/demo" {
			t.Errorf("got %q; want kanban/demo", got)
		}
	})

	t.Run("whitespace-only board prefix falls through", func(t *testing.T) {
		got := resolveBranchPrefix(&db.Board{Slug: "demo", BranchPrefix: "   "}, t.TempDir())
		if got != "kanban/demo" {
			t.Errorf("got %q; want kanban/demo", got)
		}
	})
}

func writeProjectToml(t *testing.T, dir, body string) {
	t.Helper()
	path := filepath.Join(dir, ".kanban.toml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestMergeEnv_ProtectedKeysWin(t *testing.T) {
	base := map[string]string{
		"MY_API_KEY":        "s3cret",
		"KANBAN_SESSION_ID": "spoofed", // colliding board var must lose
	}
	protect := map[string]string{
		"KANBAN_SESSION_ID": "42",
		"KANBAN_API_URL":    "http://kanban:7474",
	}

	got := mergeEnv(base, protect)

	want := map[string]string{
		"MY_API_KEY":        "s3cret",
		"KANBAN_SESSION_ID": "42",
		"KANBAN_API_URL":    "http://kanban:7474",
	}
	if len(got) != len(want) {
		t.Fatalf("mergeEnv = %v; want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("mergeEnv[%q] = %q; want %q", k, got[k], v)
		}
	}
	// Inputs must not be mutated.
	if base["KANBAN_SESSION_ID"] != "spoofed" {
		t.Error("mergeEnv mutated its base map")
	}
}

// newReconcileEnv seeds a board, a ticket, and a session row claiming a live
// sandbox, wired to a manager that runs sessions without bubblewrap.
func newReconcileEnv(t *testing.T, status string) (*Manager, *db.Store, *db.Board, *db.Ticket, *db.Session) {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	ctx := context.Background()

	board := &db.Board{Name: "Reconcile", Slug: "reconcile"}
	if err := store.CreateBoard(ctx, board); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, board.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("columns: %v", err)
	}
	ticket := &db.Ticket{BoardID: board.ID, ColumnID: cols[0].ID, Title: "Dead container", Slug: "dead-container"}
	if err := store.CreateTicket(ctx, ticket); err != nil {
		t.Fatal(err)
	}
	container := "c0ffee"
	sess := &db.Session{
		TicketID:     ticket.ID,
		WorktreePath: t.TempDir(),
		Status:       status,
		ContainerID:  &container,
	}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}

	m := NewManager(store, hooks.NewRunner(store))
	m.SetDirect(true)
	return m, store, board, ticket, sess
}

func containerOf(s *db.Session) string {
	if s.ContainerID == nil {
		return ""
	}
	return *s.ContainerID
}

func TestReconcile(t *testing.T) {
	ctx := context.Background()

	t.Run("dead_container_stops_session", func(t *testing.T) {
		m, store, _, _, sess := newReconcileEnv(t, db.SessionStatusIdle)
		var probed []string
		m.SetContainerProbe(func(_ context.Context, id string) (bool, error) {
			probed = append(probed, id)
			return false, nil
		})
		got, err := m.Reconcile(ctx, sess)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != db.SessionStatusStopped || containerOf(got) != "" || got.StoppedAt == nil {
			t.Errorf("reconciled session = %+v, want stopped with no container", got)
		}
		if len(probed) != 1 || probed[0] != "c0ffee" {
			t.Errorf("probed %v, want [c0ffee]", probed)
		}
		fresh, err := store.GetSession(ctx, sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		if fresh.Status != db.SessionStatusStopped || containerOf(fresh) != "" {
			t.Errorf("persisted session = %+v, want stopped with no container", fresh)
		}
	})

	t.Run("dead_container_notifies_but_user_stop_does_not", func(t *testing.T) {
		m, _, _, _, sess := newReconcileEnv(t, db.SessionStatusWorking)
		var failed []int64
		m.SetFailureNotifier(func(id int64) { failed = append(failed, id) })
		m.SetContainerProbe(func(context.Context, string) (bool, error) { return false, nil })
		if _, err := m.Reconcile(ctx, sess); err != nil {
			t.Fatal(err)
		}
		if len(failed) != 1 || failed[0] != sess.ID {
			t.Fatalf("after reconcile, notified = %v, want [%d]", failed, sess.ID)
		}
		if err := m.Stop(ctx, sess.ID); err != nil {
			t.Fatal(err)
		}
		if len(failed) != 1 {
			t.Errorf("user stop notified: %v", failed)
		}
	})

	// Stop removes the container before it updates the row, so a Reconcile
	// racing a user's stop sees a "dead" container. It must not call that a
	// crash, whether the stop is still running or has already finished.
	t.Run("user_stop_is_not_reported_as_a_failure", func(t *testing.T) {
		m, _, _, _, sess := newReconcileEnv(t, db.SessionStatusWorking)
		var failed []int64
		m.SetFailureNotifier(func(id int64) { failed = append(failed, id) })
		m.SetContainerProbe(func(context.Context, string) (bool, error) { return false, nil })

		inFlight := new(atomic.Int32)
		inFlight.Add(1)
		m.userStops.Store(sess.ID, inFlight)
		got, err := m.Reconcile(ctx, sess)
		if err != nil {
			t.Fatal(err)
		}
		if len(failed) != 0 || got.Status != db.SessionStatusWorking {
			t.Fatalf("mid-stop reconcile: notified = %v, status = %q; want it left to the stop", failed, got.Status)
		}
		inFlight.Add(-1)

		stale := *sess
		if err := m.Stop(ctx, sess.ID); err != nil {
			t.Fatal(err)
		}
		got, err = m.Reconcile(ctx, &stale)
		if err != nil {
			t.Fatal(err)
		}
		if len(failed) != 0 {
			t.Errorf("reconcile of a stale row after a user stop notified: %v", failed)
		}
		if got.Status != db.SessionStatusStopped {
			t.Errorf("status = %q, want the fresh stopped row", got.Status)
		}
	})

	t.Run("dead_container_stops_its_task_runs", func(t *testing.T) {
		m, store, _, _, sess := newReconcileEnv(t, db.SessionStatusIdle)
		m.SetContainerProbe(func(context.Context, string) (bool, error) { return false, nil })
		tr := &db.TaskRun{SessionID: sess.ID, TaskLabel: "web", Command: "npm run dev", Status: db.TaskRunStatusRunning}
		if err := store.CreateTaskRun(ctx, tr); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Reconcile(ctx, sess); err != nil {
			t.Fatal(err)
		}
		got, err := store.GetTaskRun(ctx, tr.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != db.TaskRunStatusStopped {
			t.Errorf("task run status = %q, want %q", got.Status, db.TaskRunStatusStopped)
		}
	})

	t.Run("running_container_is_left_alone", func(t *testing.T) {
		m, _, _, _, sess := newReconcileEnv(t, db.SessionStatusWorking)
		m.SetContainerProbe(func(context.Context, string) (bool, error) { return true, nil })
		got, err := m.Reconcile(ctx, sess)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != db.SessionStatusWorking || containerOf(got) != "c0ffee" {
			t.Errorf("session = %+v, want untouched", got)
		}
	})

	t.Run("inspect_failure_is_not_evidence", func(t *testing.T) {
		m, _, _, _, sess := newReconcileEnv(t, db.SessionStatusIdle)
		m.SetContainerProbe(func(context.Context, string) (bool, error) { return false, errors.New("daemon unreachable") })
		got, err := m.Reconcile(ctx, sess)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != db.SessionStatusIdle || containerOf(got) != "c0ffee" {
			t.Errorf("session = %+v, want untouched", got)
		}
	})

	t.Run("rows_without_a_live_claim_are_not_probed", func(t *testing.T) {
		for _, status := range []string{db.SessionStatusStopped, db.SessionStatusError, db.SessionStatusStarting} {
			m, _, _, _, sess := newReconcileEnv(t, status)
			m.SetContainerProbe(func(context.Context, string) (bool, error) {
				t.Errorf("status %q: probe called", status)
				return false, nil
			})
			got, err := m.Reconcile(ctx, sess)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != status {
				t.Errorf("status %q became %q", status, got.Status)
			}
		}
		m, _, _, _, sess := newReconcileEnv(t, db.SessionStatusIdle)
		empty := ""
		sess.ContainerID = &empty
		m.SetContainerProbe(func(context.Context, string) (bool, error) {
			t.Error("probe called for a session with no container id")
			return false, nil
		})
		if _, err := m.Reconcile(ctx, sess); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("no_probe_disables_the_check", func(t *testing.T) {
		m, _, _, _, sess := newReconcileEnv(t, db.SessionStatusIdle)
		m.SetContainerProbe(nil)
		got, err := m.Reconcile(ctx, sess)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != db.SessionStatusIdle {
			t.Errorf("session = %+v, want untouched", got)
		}
	})

	t.Run("ensure_returns_the_reconciled_row", func(t *testing.T) {
		m, _, board, ticket, _ := newReconcileEnv(t, db.SessionStatusIdle)
		m.SetContainerProbe(func(context.Context, string) (bool, error) { return false, nil })
		got, err := m.Ensure(ctx, board, ticket)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != db.SessionStatusStopped || containerOf(got) != "" {
			t.Errorf("ensured session = %+v, want stopped with no container", got)
		}
	})

	t.Run("start_restarts_instead_of_returning_the_stale_row", func(t *testing.T) {
		m, store, _, _, sess := newReconcileEnv(t, db.SessionStatusIdle)
		probes := 0
		m.SetContainerProbe(func(context.Context, string) (bool, error) {
			probes++
			return false, nil
		})
		// The point is that Start brings up a new sandbox rather than
		// handing back the idle row as a no-op.
		if _, err := m.Start(ctx, sess.ID); err != nil {
			t.Fatalf("Start: %v", err)
		}
		if probes != 1 {
			t.Errorf("probes = %d, want 1", probes)
		}
		fresh, err := store.GetSession(ctx, sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		if fresh.Status != db.SessionStatusIdle || containerOf(fresh) == "c0ffee" || m.Sandbox(sess.ID) == nil {
			t.Errorf("session after restart = %+v, want idle in a new sandbox", fresh)
		}
	})
}

func TestStopAgentUnless(t *testing.T) {
	ctx := context.Background()
	stub := func(m *Manager, err error) *[]string {
		var calls []string
		m.endPTY = func(_ context.Context, b *sessionPTY) error {
			calls = append(calls, b.marker)
			return err
		}
		return &calls
	}
	statusOf := func(t *testing.T, store *db.Store, id int64) string {
		t.Helper()
		sess, err := store.GetSession(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return sess.Status
	}

	t.Run("different_harness_is_stopped", func(t *testing.T) {
		m, store, _, _, sess := newReconcileEnv(t, db.SessionStatusWorking)
		calls := stub(m, nil)
		addFakeBroker(t, m.brokers, sess.ID, "agent", "claude")
		shell, _ := addFakeBroker(t, m.brokers, sess.ID, "shell", "")

		if !m.StopAgentUnless(ctx, sess.ID, "agy") {
			t.Fatal("StopAgentUnless = false; want the claude agent stopped")
		}
		if len(*calls) != 1 || (*calls)[0] != "agent-TEST" {
			t.Errorf("endPTY calls = %v; want [agent-TEST]", *calls)
		}
		if got := statusOf(t, store, sess.ID); got != db.SessionStatusIdle {
			t.Errorf("status = %q; want idle once the agent that reported working is gone", got)
		}
		if shell.closed {
			t.Error("shell broker was closed")
		}
	})

	t.Run("failed_kill_still_resets_status", func(t *testing.T) {
		m, store, _, _, sess := newReconcileEnv(t, db.SessionStatusAwaitingPerm)
		stub(m, errors.New("exec failed"))
		addFakeBroker(t, m.brokers, sess.ID, "agent", "claude")
		if !m.StopAgentUnless(ctx, sess.ID, "agy") {
			t.Fatal("StopAgentUnless = false; want true")
		}
		if got := statusOf(t, store, sess.ID); got != db.SessionStatusIdle {
			t.Errorf("status = %q; want idle", got)
		}
	})

	t.Run("same_harness_is_left_running", func(t *testing.T) {
		m, store, _, _, sess := newReconcileEnv(t, db.SessionStatusWorking)
		calls := stub(m, nil)
		agent, _ := addFakeBroker(t, m.brokers, sess.ID, "agent", "agy")
		if m.StopAgentUnless(ctx, sess.ID, "agy") {
			t.Fatal("StopAgentUnless = true; want the agy agent kept")
		}
		if len(*calls) != 0 || agent.closed {
			t.Errorf("agent disturbed: endPTY calls %v, closed %v", *calls, agent.closed)
		}
		if got := statusOf(t, store, sess.ID); got != db.SessionStatusWorking {
			t.Errorf("status = %q; want working (untouched)", got)
		}
	})

	t.Run("no_agent_running", func(t *testing.T) {
		m, store, _, _, sess := newReconcileEnv(t, db.SessionStatusWorking)
		calls := stub(m, nil)
		if m.StopAgentUnless(ctx, sess.ID, "agy") {
			t.Fatal("StopAgentUnless = true with no agent running")
		}
		if len(*calls) != 0 {
			t.Errorf("endPTY calls = %v; want none", *calls)
		}
		if got := statusOf(t, store, sess.ID); got != db.SessionStatusWorking {
			t.Errorf("status = %q; want working (untouched)", got)
		}
	})
}

// newProjectDirEnv builds a board scoped to a monorepo subproject plus a
// pre-made worktree, so Ensure takes its "worktree already exists" path and
// the test never shells out to git.
func newProjectDirEnv(t *testing.T, projectDir string) (*Manager, *db.Store, *db.Board, *db.Ticket, string) {
	t.Helper()
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	ctx := context.Background()

	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	worktreeRoot := t.TempDir()

	board := &db.Board{
		Name:         "Monorepo",
		Slug:         "monorepo",
		RepoPath:     repo,
		WorktreeRoot: worktreeRoot,
		ProjectDir:   projectDir,
		BaseBranch:   "main",
	}
	if err := store.CreateBoard(ctx, board); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, board.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("columns: %v", err)
	}
	ticket := &db.Ticket{BoardID: board.ID, ColumnID: cols[0].ID, Title: "Work", Slug: "work"}
	if err := store.CreateTicket(ctx, ticket); err != nil {
		t.Fatal(err)
	}

	// Stand in for `git worktree add`: Ensure trusts an existing directory
	// that carries a .git entry.
	worktreePath := filepath.Join(worktreeRoot, ticket.Slug)
	if err := os.MkdirAll(worktreePath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktreePath, ".git"), []byte("gitdir: "+repo+"/.git/worktrees/work\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewManager(store, hooks.NewRunner(store))
	m.SetDirect(true)
	return m, store, board, ticket, worktreePath
}

func TestEnsure_ProjectDir(t *testing.T) {
	ctx := context.Background()

	t.Run("claude settings land in the project dir", func(t *testing.T) {
		// The bug this whole feature exists to fix: settings written at the
		// worktree root are never read, because the agent launches from the
		// subproject — so the SessionStart/Stop hooks never fire and the
		// ticket's status badge goes dead.
		m, _, board, ticket, worktreePath := newProjectDirEnv(t, "services/api")
		projectRoot := filepath.Join(worktreePath, "services", "api")
		if err := os.MkdirAll(projectRoot, 0o755); err != nil {
			t.Fatal(err)
		}

		if _, err := m.Ensure(ctx, board, ticket); err != nil {
			t.Fatalf("Ensure: %v", err)
		}

		if _, err := os.Stat(filepath.Join(projectRoot, ".claude", "settings.local.json")); err != nil {
			t.Errorf("settings not written to the project dir: %v", err)
		}
		if _, err := os.Stat(filepath.Join(worktreePath, ".claude")); !os.IsNotExist(err) {
			t.Errorf("settings also written at the worktree root (err = %v); want a single write", err)
		}
	})

	t.Run("missing project dir fails without creating anything", func(t *testing.T) {
		// A session started there would have no working directory, and
		// writing its settings would fabricate one.
		m, store, board, ticket, worktreePath := newProjectDirEnv(t, "services/api")

		sess, err := m.Ensure(ctx, board, ticket)
		if err == nil {
			t.Fatalf("Ensure = %+v, nil; want an error", sess)
		}
		if !strings.Contains(err.Error(), "services/api") {
			t.Errorf("error = %v; want it to name the project dir", err)
		}
		if _, err := store.GetSessionByTicket(ctx, ticket.ID); err == nil {
			t.Error("a session row was created despite the failure")
		}
		if _, err := os.Stat(filepath.Join(worktreePath, "services")); !os.IsNotExist(err) {
			t.Errorf("project dir was created on disk (err = %v); want it left alone", err)
		}
	})

	t.Run("escaping project dir is rejected", func(t *testing.T) {
		m, _, board, ticket, _ := newProjectDirEnv(t, "../../etc")

		if _, err := m.Ensure(ctx, board, ticket); err == nil {
			t.Fatal("Ensure succeeded; want an error")
		} else if !strings.Contains(err.Error(), "stay inside") {
			t.Errorf("error = %v; want it to reject the escape", err)
		}
	})

	t.Run("an edited project dir does not fabricate one on re-ensure", func(t *testing.T) {
		// Ensure's early return runs on every ticket open once a session row
		// exists. writeClaudeSettings MkdirAlls, so without the project-root
		// check this path would silently create <worktree>/<project_dir>/.claude
		// for a project_dir edited to point at nothing.
		m, store, board, ticket, worktreePath := newProjectDirEnv(t, "services/api")
		projectRoot := filepath.Join(worktreePath, "services", "api")
		if err := os.MkdirAll(projectRoot, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Ensure(ctx, board, ticket); err != nil {
			t.Fatalf("Ensure: %v", err)
		}

		board.ProjectDir = "services/renamed"
		if err := store.UpdateBoard(ctx, board); err != nil {
			t.Fatal(err)
		}

		// Reconcile still runs — the row and its container are unaffected by a
		// board edit — so this is not an error, it just writes nothing.
		if _, err := m.Ensure(ctx, board, ticket); err != nil {
			t.Fatalf("Ensure after edit: %v", err)
		}
		if _, err := os.Stat(filepath.Join(worktreePath, "services", "renamed")); !os.IsNotExist(err) {
			t.Errorf("renamed project dir was created on disk (err = %v); want it left alone", err)
		}
	})
}
