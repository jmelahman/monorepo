// Package kanbantest is the shared harness for tests that need the real HTTP
// server: a temp data dir, a temp git repo, an on-disk SQLite DB and the full
// mux behind an httptest.Server.
package kanbantest

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/docker"
	"github.com/jmelahman/kanban/internal/gittest"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/push"
	"github.com/jmelahman/kanban/internal/secrets"
	"github.com/jmelahman/kanban/internal/session"
)

// IsolateEnv is what every TestMain that boots the server calls: git is cut
// off from the caller's environment and gitconfig (gittest.IsolateEnv), the
// developer's kanban user config is hidden, and docker is pointed at a dead
// socket.
//
// The user config layers over every test board's .kanban.toml: a [merge]
// section there would otherwise decide which strategies these tests see. See
// REGRESSIONS.md: "Tests inherit the developer's kanban user config". A test
// that needs a user file points $KANBAN_CONFIG at its own with t.Setenv.
//
// Docker is dead so sessions can't reach a daemon and really spawn (and
// leak) containers. None of these tests need docker.
func IsolateEnv() {
	gittest.IsolateEnv()
	os.Setenv("KANBAN_CONFIG", os.DevNull)
	os.Setenv("DOCKER_HOST", "unix:///nonexistent/docker.sock")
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
// up the full HTTP stack against ephemeral, real dependencies, including the
// actual Docker SDK client (which constructs without contacting the daemon —
// calls that try to reach Docker fail fast and are asserted as such).
type Env struct {
	Dir      string // temp data dir
	RepoPath string // git repo with one empty commit on main
	Store    *db.Store
	Config   *config.Config
	Server   *httptest.Server
	Sessions *session.Manager
}

// New boots the server. Everything is torn down by t.Cleanup.
func New(t testing.TB) *Env {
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

	cfg := &config.Config{DataDir: dir, PortRangeStart: 13000, PortRangeEnd: 13099}
	dockerCli, err := docker.NewClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dockerCli.Close() })
	hookRunner := hooks.NewRunner(store)
	sessionMgr := session.NewManager(store, dockerCli, hookRunner)

	// The default push client refuses non-public addresses, and the fake push
	// service in these tests lives on loopback.
	pushSvc := push.New(store)
	pushSvc.SetHTTPClient(http.DefaultClient)

	handler := api.NewMux(api.Deps{
		Store: store, Docker: dockerCli, Sessions: sessionMgr, Hooks: hookRunner, Config: cfg,
		Push: pushSvc,
	})
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	return &Env{Dir: dir, RepoPath: repoPath, Store: store, Config: cfg, Server: srv, Sessions: sessionMgr}
}
