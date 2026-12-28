package session

import (
	"context"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/ptyhold"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/testenv"
)

// attemptEnv is a session on a ticket, with real PTY holders.
type attemptEnv struct {
	t        *testing.T
	store    *db.Store
	ptyDir   string
	sess     *db.Session
	uid      string
	sb       *sandbox.Sandbox
	managers []*Manager
	pids     []int
}

func newAttemptEnv(t *testing.T) *attemptEnv {
	t.Helper()
	t.Setenv("KANBAN_NO_SYSTEMD_SCOPE", "1")
	ctx := t.Context()
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	b := &db.Board{Name: "Test", Slug: "test"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Work", Slug: "work"}
	if err := store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	sandboxID := "sbx-attempt"
	sess := &db.Session{TicketID: tk.ID, WorktreePath: t.TempDir(), Status: db.SessionStatusIdle, ContainerID: &sandboxID}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSessionModel(ctx, sess.ID, "asked-for"); err != nil {
		t.Fatal(err)
	}
	uid, err := store.GetTicketUID(ctx, tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	e := &attemptEnv{
		t: t, store: store, ptyDir: testenv.ShortSocketDir(t), sess: sess, uid: uid,
		sb: &sandbox.Sandbox{ID: sandboxID, Spec: sandbox.Spec{Direct: true}},
	}
	t.Cleanup(func() {
		// Shut down every manager's brokers first so readLoop cannot race
		// reconnectHolder against EndSessionHolders while tearing down.
		for _, m := range e.managers {
			shutdownBrokerSet(m.brokers)
		}
		pids := append([]int(nil), e.pids...)
		for _, m := range ptyhold.Discover(e.ptyDir) {
			pids = append(pids, m.HolderPID, m.ChildPID)
		}
		ptyhold.EndSessionHolders(context.Background(), e.ptyDir, e.sess.ID, 2*time.Second, false)
		waitHolderPIDsGone(t, pids)
	})
	return e
}

func (e *attemptEnv) manager() *Manager {
	m := NewManager(e.store, hooks.NewRunner(e.store))
	m.SetDirect(true)
	m.SetPTYDir(e.ptyDir)
	m.SetHolderCmd(testHolderCmd())
	e.managers = append(e.managers, m)
	return m
}

func (e *attemptEnv) start(m *Manager, harnessID string) *sessionPTY {
	e.t.Helper()
	started, err := m.StartStandalone(e.sess.ID, e.sb, harnessID, []string{"sh", "-c", testAgentScript()}, e.sess.WorktreePath)
	if err != nil || !started {
		e.t.Fatalf("start %s = %v, %v", harnessID, started, err)
	}
	b := m.brokers.get(e.sess.ID, "agent")
	if c, ok := b.currentProc().(*ptyhold.Client); ok {
		e.pids = append(e.pids, c.HolderPid(), c.Pid())
	}
	waitForBrokerOutput(e.t, b, "READY pid=", 5*time.Second)
	return b
}

func agentPid(t *testing.T, b *sessionPTY) int {
	t.Helper()
	c, ok := b.currentProc().(*ptyhold.Client)
	if !ok {
		t.Fatalf("agent runs in a %T, want a holder", b.currentProc())
	}
	return c.Pid()
}

func (e *attemptEnv) attempts() []db.Attempt {
	e.t.Helper()
	as, err := e.store.TicketAttempts(context.Background(), e.uid)
	if err != nil {
		e.t.Fatal(err)
	}
	return as
}

// want waits for the ticket's attempts to have these endings, oldest first.
func (e *attemptEnv) want(endings ...string) []db.Attempt {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		as := e.attempts()
		ok := len(as) == len(endings)
		for i := 0; ok && i < len(as); i++ {
			ok = as[i].Ending == endings[i] && as[i].EndedAt.IsZero() == (endings[i] == "")
		}
		if ok {
			return as
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("attempts = %+v, want endings %q", as, endings)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAttemptEndings(t *testing.T) {
	exit := func(code string) func(*testing.T, *Manager, *sessionPTY, *attemptEnv) {
		return func(t *testing.T, _ *Manager, b *sessionPTY, _ *attemptEnv) {
			if _, err := b.currentProc().Write([]byte("EXIT " + code + "\n")); err != nil {
				t.Fatal(err)
			}
		}
	}
	stop := func(t *testing.T, m *Manager, _ *sessionPTY, e *attemptEnv) {
		if err := m.Stop(t.Context(), e.sess.ID); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name  string
		limit bool
		end   func(*testing.T, *Manager, *sessionPTY, *attemptEnv)
		want  string
	}{
		{"finish", true, exit("0"), db.AttemptFinished},
		{"crash", false, exit("3"), db.AttemptCrashed},
		{"killed", false, func(t *testing.T, _ *Manager, b *sessionPTY, _ *attemptEnv) {
			if err := syscall.Kill(agentPid(t, b), syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
		}, db.AttemptCrashed},
		{"limit", true, exit("1"), db.AttemptLimit},
		{"stop", false, stop, db.AttemptStopped},
		{"stop at the limit", true, stop, db.AttemptLimit},
		{"stop after hand-in", false, func(t *testing.T, m *Manager, b *sessionPTY, e *attemptEnv) {
			if err := e.store.ArchiveTicket(t.Context(), e.sess.TicketID); err != nil {
				t.Fatal(err)
			}
			stop(t, m, b, e)
		}, db.AttemptFinished},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newAttemptEnv(t)
			m := e.manager()
			m.SetLimitReader(func(id, _ string) bool { return c.limit && id == "agy" })
			b := e.start(m, "agy")
			e.want("")
			c.end(t, m, b, e)
			as := e.want(c.want)
			if as[0].Harness != "agy" || as[0].RequestedModel != "asked-for" || as[0].ObservedModel != "" {
				t.Errorf("attempt = %+v", as[0])
			}
		})
	}
}

func TestHandoffBetweenHarnessesIsTwoAttempts(t *testing.T) {
	e := newAttemptEnv(t)
	m := e.manager()
	e.start(m, "agy")
	if m.StopAgentUnless(t.Context(), e.sess.ID, "agy") {
		t.Fatal("asking for the running harness stopped it")
	}
	e.want("")
	if !m.StopAgentUnless(t.Context(), e.sess.ID, "claude") {
		t.Fatal("the old harness kept running")
	}
	e.start(m, "claude")
	as := e.want(db.AttemptHandedOff, "")
	if as[0].Harness != "agy" || as[1].Harness != "claude" {
		t.Errorf("harnesses = %s, %s", as[0].Harness, as[1].Harness)
	}
}

func TestRestartKeepsTheAttemptOfARunningWorker(t *testing.T) {
	e := newAttemptEnv(t)
	first := e.manager()
	run := e.start(first, "agy").marker
	first.brokers.get(e.sess.ID, "agent").shutdown() // the server goes away, its holder stays

	second := e.manager()
	if n := second.Recover(t.Context()); n != 1 {
		t.Fatalf("recovered %d agents, want 1", n)
	}
	if as := e.want(""); as[0].RunID != run {
		t.Errorf("run = %q, want %q", as[0].RunID, run)
	}
	if err := second.Stop(t.Context(), e.sess.ID); err != nil {
		t.Fatal(err)
	}
	e.want(db.AttemptStopped)
}

func TestRestartClosesTheAttemptOfAWorkerThatEnded(t *testing.T) {
	e := newAttemptEnv(t)
	first := e.manager()
	b := e.start(first, "agy")
	pid := agentPid(t, b)
	b.shutdown()
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); pidAlive(pid) && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}
	e.want("")
	e.manager().Recover(t.Context())
	e.want(db.AttemptCrashed)
}
