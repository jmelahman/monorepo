// Package kanbantest is the shared harness for tests that need the real HTTP
// server: a temp data dir, a temp git repo, an on-disk SQLite DB and the full
// mux behind an httptest.Server.
package kanbantest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/attachstore"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/friction"
	"github.com/jmelahman/kanban/internal/gittest"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/jobs"
	"github.com/jmelahman/kanban/internal/push"
	"github.com/jmelahman/kanban/internal/secrets"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/systemone"
	"github.com/jmelahman/kanban/internal/testenv"
	"github.com/jmelahman/kanban/internal/usagerecord"
)

// IsolateEnv is what every TestMain that boots the server calls: git is cut
// off from the caller's environment and gitconfig (gittest.IsolateEnv), the
// and the developer's kanban user config is hidden.
//
// The user config layers over every test board's .kanban.toml: a [merge]
// section there would otherwise decide which strategies these tests see. See
// REGRESSIONS.md: "Tests inherit the developer's kanban user config". A test
// that needs a user file points $KANBAN_CONFIG at its own with t.Setenv.
//
// The variables a kanban session or director gives its processes are cleared
// too (gittest.IsolateEnv calls testenv.ClearKanbanEnv): a test run by an
// agent would otherwise have its CLI default to the agent's board, session or
// server. The user config is still hidden by pointing KANBAN_CONFIG at the
// null device; a test that needs its own sets it with t.Setenv.
func IsolateEnv() {
	gittest.IsolateEnv()
	os.Setenv("KANBAN_CONFIG", os.DevNull)
}

// MustGit runs git in dir (the process cwd when dir is "") and fails the
// test on error.
func MustGit(t testing.TB, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
}

// Env is a running server over a temp data dir and a temp git repo. It wires
// up the full HTTP stack against ephemeral, real dependencies. Sessions run
// unsandboxed (SetDirect), so starting one needs no bubblewrap.
type Env struct {
	Dir       string // temp data dir
	RepoPath  string // git repo with one empty commit on main
	Store     *db.Store
	Config    *config.Config
	Server    *httptest.Server
	Sessions  *session.Manager
	Directors *director.Director
	// Usage counts tokens once a test runs it.
	Usage *usagerecord.Recorder
}

// Options customizes a test server.
type Options struct {
	UsageNow func() time.Time
	// InsightsNow is when insights reports end; nil is the real clock.
	InsightsNow func() time.Time
	// DirectorIO overrides the director's agent PTY edge, so tests can observe
	// the one-line notices it would receive. Nil uses the session manager.
	DirectorIO director.AgentIO
	// Triage overrides the finished-work decision-model seam; nil disables it.
	Triage systemone.Asker
	// MetaReviewRunner overrides the headless reviewer for friction
	// meta-reviews; nil uses the configured harness CLI.
	MetaReviewRunner friction.Runner
	// Decision overrides the pending-notice attention scorer; nil disables it.
	Decision systemone.Asker
	// DecisionModel overrides the configured decision-model name in Insights.
	DecisionModel string
	// ScoreTimeout overrides the per-notice decision timeout (nil uses default).
	ScoreTimeout *time.Duration
	// Sandbox leaves sessions non-direct so restricted-profile state/config
	// tests exercise the real sandbox spec without starting bubblewrap.
	Sandbox bool
	// ServerVersion supplies build metadata for resumed-state summaries.
	ServerVersion func() director.ServerVersion
	// Jobs are the job records on disk when the queue loads, as an earlier
	// server would have left them.
	Jobs []jobs.Job
	// ProcRoot is where disk clearing looks for processes; "" is /proc.
	ProcRoot string
}

// NoticeRecorder is a director AgentIO that records notices sent to it, for
// tests of director notifications.
type NoticeRecorder struct {
	mu      sync.Mutex
	sent    []string
	targets []int64
}

// AgentActivity reports a settled running director prompt.
func (r *NoticeRecorder) AgentActivity(int64) session.AgentActivity {
	return session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Hour),
	}
}

// SendAgent records a notice typed into the director.
func (r *NoticeRecorder) SendAgent(target int64, text string) error {
	r.mu.Lock()
	r.sent = append(r.sent, text)
	r.targets = append(r.targets, target)
	r.mu.Unlock()
	return nil
}

// Notices returns the notices recorded so far.
func (r *NoticeRecorder) Notices() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.sent...)
}

// SentTo returns the notices recorded for one director target (its board's
// negative board ID, as ptyID uses).
func (r *NoticeRecorder) SentTo(target int64) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for i, id := range r.targets {
		if id == target {
			out = append(out, r.sent[i])
		}
	}
	return out
}

// New boots the server. Everything is torn down by t.Cleanup.
func New(t testing.TB) *Env {
	t.Helper()
	return NewWithOptions(t, Options{})
}

// NewWithOptions boots the server with options. Everything is torn down by
// t.Cleanup.
func NewWithOptions(t testing.TB, opts Options) *Env {
	t.Helper()
	dir := t.TempDir()

	repoPath := filepath.Join(dir, "repo")
	MustGit(t, "", "init", "-q", "-b", "main", repoPath)
	MustGit(t, repoPath, "config", "user.email", "test@example.com")
	MustGit(t, repoPath, "config", "user.name", "Test")
	MustGit(t, repoPath, "commit", "--allow-empty", "-q", "-m", "init")

	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	// Board env var values are encrypted inside the Store; production wires
	// a key in run(), tests get an ephemeral one.
	envKey, err := secrets.NewRandomKey()
	if err != nil {
		t.Fatal(err)
	}
	box, err := secrets.NewBox(envKey)
	if err != nil {
		t.Fatal(err)
	}
	store.SetEnvCipher(box)

	cfg := &config.Config{DataDir: dir}
	hookRunner := hooks.NewRunner(store)
	// Hooks fire in the background and read the database, like the stop
	// notifiers below.
	t.Cleanup(hookRunner.Wait)
	sessionMgr := session.NewManager(store, hookRunner)
	// Stopping a session starts an analysis that keeps using the database;
	// closing the store under it leaves files behind in the temp dir.
	t.Cleanup(sessionMgr.WaitStopNotifiers)
	sessionMgr.SetSandboxStateDir(filepath.Join(dir, "sandbox-state"))
	sessionMgr.SetBeforeWorktreeRemoval(attachstore.New(dir).RescueBoard)
	// Sessions run their processes straight on the host by default: tests
	// don't need bubblewrap, and only short-lived fakes get started.
	if !opts.Sandbox {
		sessionMgr.SetDirect(true)
	}

	// The default push client refuses non-public addresses, and the fake push
	// service in these tests lives on loopback.
	pushSvc := push.New(store)
	pushSvc.SetHTTPClient(http.DefaultClient)

	bus := api.NewEventBus()
	writeJobs(t, filepath.Join(dir, "jobs"), opts.Jobs)
	jobQueue, err := jobs.Load(filepath.Join(dir, "jobs"), bus, true)
	if err != nil {
		t.Fatal(err)
	}
	jobQueue.Resume()
	t.Cleanup(jobQueue.Close)

	directors := director.New(director.Config{
		Store: store, Sessions: sessionMgr, AgentIO: opts.DirectorIO, Decision: opts.Decision,
		ScoreTimeout: opts.ScoreTimeout,
		StateDir:     filepath.Join(dir, "director"), ServerVersion: opts.ServerVersion,
	})

	usage := usagerecord.New(store, sessionMgr)

	apiCtx, cancelAPI := context.WithCancel(context.Background())
	// A test can return while an auto-review is still firing hooks and using
	// the store. Cleanups run last first: cancel, then wait, then close.
	var background sync.WaitGroup
	t.Cleanup(background.Wait)
	t.Cleanup(cancelAPI)

	handler := api.NewMux(api.Deps{
		Context: apiCtx, Background: &background,
		UsageNow: opts.UsageNow, InsightsNow: opts.InsightsNow, ProcRoot: opts.ProcRoot,
		Store: store, Sessions: sessionMgr, Hooks: hookRunner, Config: cfg,
		Bus: bus, Push: pushSvc, Jobs: jobQueue, Director: directors, Triage: opts.Triage,
		DecisionModel: opts.DecisionModel, MetaReviewRunner: opts.MetaReviewRunner, Usage: usage,
	})
	srv := testenv.NewServer(t, handler)

	return &Env{Dir: dir, RepoPath: repoPath, Store: store, Config: cfg, Server: srv, Sessions: sessionMgr, Directors: directors, Usage: usage}
}

func writeJobs(t testing.TB, dir string, list []jobs.Job) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, j := range list {
		data, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, strconv.FormatInt(j.ID, 10)+".json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
