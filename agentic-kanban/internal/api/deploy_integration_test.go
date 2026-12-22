package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/deploy"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/testenv"
)

// buildTestProbeBinary compiles a tiny Go executable that handles
// `serve --addr <addr> --data-dir <dir>` and serves GET / and GET /api/boards
// so deploy integration tests exercise the real SmokeTest path in temp dirs.
func buildTestProbeBinary(t *testing.T, label string) string {
	t.Helper()
	dir := t.TempDir()
	src := `package main

import (
	"flag"
	"net/http"
	"os"
)

func main() {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:0", "")
	_ = fs.String("data-dir", "", "")
	_ = fs.Parse(os.Args[2:])
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("` + label + `"))
	})
	mux.HandleFunc("/api/boards", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("[]"))
	})
	_ = http.ListenAndServe(*addr, mux)
}
`
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module probebin\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "kanban-server")
	cmd := exec.Command("go", "build", "-o", out, ".")
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile probe binary: %v\n%s", err, output)
	}
	return out
}

func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

type deployHarness struct {
	srv          *httptest.Server
	store        *db.Store
	dataDir      string
	binPath      string
	repoDir      string
	commit1      string
	commit2      string
	restartCount atomic.Int32
	restartCh    chan struct{}
}

func newDeployHarness(t *testing.T, probeBin string) *deployHarness {
	t.Helper()
	t.Setenv("KANBAN_SERVER_BIN", "")
	t.Setenv("KANBAN_SOURCE_DIR", "")

	dataDir := t.TempDir()
	store, err := db.Open(filepath.Join(dataDir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	// Create a real monorepo-shaped git repo with agentic-kanban/go.mod.
	repoDir := t.TempDir()
	mustGit(t, repoDir, "init", "-b", "master")
	mustGit(t, repoDir, "config", "user.name", "Test User")
	mustGit(t, repoDir, "config", "user.email", "test@example.com")
	mustGit(t, repoDir, "config", "commit.gpgsign", "false")

	subDir := filepath.Join(repoDir, "agentic-kanban")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "go.mod"), []byte("module github.com/jmelahman/kanban\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "rev.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, repoDir, "add", "-A")
	mustGit(t, repoDir, "commit", "--no-verify", "-m", "v1")
	commit1 := gitOut(t, repoDir, "rev-parse", "HEAD")

	if err := os.WriteFile(filepath.Join(subDir, "rev.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, repoDir, "add", "-A")
	mustGit(t, repoDir, "commit", "--no-verify", "-m", "v2")
	commit2 := gitOut(t, repoDir, "rev-parse", "HEAD")

	// Register an agentic-kanban board so SourceDir auto-discovery is exercised.
	b := &db.Board{
		Name:         "agentic-kanban",
		Slug:         "agentic-kanban",
		RepoPath:     repoDir,
		ProjectDir:   "agentic-kanban",
		WorktreeRoot: filepath.Join(dataDir, "worktrees", "agentic-kanban"),
		BaseBranch:   "master",
	}
	if err := store.CreateBoard(context.Background(), b); err != nil {
		t.Fatal(err)
	}

	h := &deployHarness{
		store:     store,
		dataDir:   dataDir,
		binPath:   filepath.Join(dataDir, "bin", "kanban-server"),
		repoDir:   repoDir,
		commit1:   commit1,
		commit2:   commit2,
		restartCh: make(chan struct{}, 4),
	}

	mux := api.NewMux(api.Deps{
		Store:  store,
		Config: &config.Config{DataDir: dataDir},
		Build:  api.BuildInfo{Version: deploy.ShortSHA(commit1), Commit: commit1},
		Deploy: &api.DeployConfig{
			RestartDelay: 10 * time.Millisecond,
			BuildFunc: func(_ context.Context, workDir, outBin, _, _ string) error {
				if _, err := os.Stat(filepath.Join(workDir, "rev.txt")); err != nil {
					return err
				}
				return copyExecutable(probeBin, outBin)
			},
			RequestRestart: func() {
				h.restartCount.Add(1)
				select {
				case h.restartCh <- struct{}{}:
				default:
				}
			},
		},
	})
	h.srv = testenv.NewServer(t, mux)
	t.Cleanup(h.srv.Close)
	return h
}

func (h *deployHarness) doReq(t *testing.T, method, path string, body any, headers map[string]string) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, h.srv.URL+path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestServerDeployAuthz(t *testing.T) {
	probe := buildTestProbeBinary(t, "ok")
	h := newDeployHarness(t, probe)

	// Worker session must be rejected on both deploy and rollback.
	for _, path := range []string{"/api/server/deploy", "/api/server/rollback"} {
		resp := h.doReq(t, http.MethodPost, path, nil, map[string]string{
			api.SessionIDHeader: "42",
		})
		assertStatus(t, resp, http.StatusForbidden)
		resp.Body.Close()

		// Spoofing director actor while carrying a worker session header is still 403.
		resp = h.doReq(t, http.MethodPost, path, nil, map[string]string{
			api.SessionIDHeader: "42",
			api.ActorHeader:     director.Actor,
		})
		assertStatus(t, resp, http.StatusForbidden)
		resp.Body.Close()

		// Unknown actor is 403.
		resp = h.doReq(t, http.MethodPost, path, nil, map[string]string{
			api.ActorHeader: "stranger",
		})
		assertStatus(t, resp, http.StatusForbidden)
		resp.Body.Close()
	}
}

func TestServerDeployVersionAndRollback(t *testing.T) {
	probe := buildTestProbeBinary(t, "ok")
	h := newDeployHarness(t, probe)

	// Initial version reflects running build metadata and no .prev.
	vResp := h.doReq(t, http.MethodGet, "/api/server/version", nil, nil)
	assertStatus(t, vResp, http.StatusOK)
	v0 := decodeJSON[client.ServerVersion](t, vResp)
	if v0.Commit != h.commit1 || v0.HasPrev {
		t.Fatalf("unexpected initial version: %+v", v0)
	}

	// Rollback with no .prev returns 409 Conflict.
	rbFail := h.doReq(t, http.MethodPost, "/api/server/rollback", nil, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, rbFail, http.StatusConflict)
	rbFail.Body.Close()

	// Dry-run deploy as director builds and smoke-tests without swapping or restarting.
	dryResp := h.doReq(t, http.MethodPost, "/api/server/deploy", map[string]any{"dry_run": true}, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, dryResp, http.StatusOK)
	dryRes := decodeJSON[client.ServerDeployResult](t, dryResp)
	if !dryRes.DryRun || dryRes.Restarting || dryRes.NewCommit != h.commit2 || dryRes.OldCommit != h.commit1 {
		t.Fatalf("unexpected dry-run deploy result: %+v", dryRes)
	}
	if _, err := os.Stat(h.binPath); !os.IsNotExist(err) {
		t.Fatalf("dry-run should not write %s", h.binPath)
	}
	if h.restartCount.Load() != 0 {
		t.Fatalf("dry-run should not trigger restart")
	}

	// First real deploy as director swaps binary and requests restart.
	resp1 := h.doReq(t, http.MethodPost, "/api/server/deploy", map[string]any{"ref": h.commit1}, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp1, http.StatusOK)
	res1 := decodeJSON[client.ServerDeployResult](t, resp1)
	if !res1.Restarting || res1.NewCommit != h.commit1 {
		t.Fatalf("unexpected first deploy result: %+v", res1)
	}
	select {
	case <-h.restartCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for restart callback after deploy 1")
	}

	// Second real deploy as user backs up first binary to .prev.
	resp2 := h.doReq(t, http.MethodPost, "/api/server/deploy", nil, nil)
	assertStatus(t, resp2, http.StatusOK)
	res2 := decodeJSON[client.ServerDeployResult](t, resp2)
	if !res2.Restarting || res2.OldCommit != h.commit1 || res2.NewCommit != h.commit2 || !strings.HasSuffix(res2.PrevPath, ".prev") {
		t.Fatalf("unexpected second deploy result: %+v", res2)
	}
	select {
	case <-h.restartCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for restart callback after deploy 2")
	}

	// /api/server/version now shows has_prev=true and last deploy metadata.
	vResp2 := h.doReq(t, http.MethodGet, "/api/server/version", nil, nil)
	assertStatus(t, vResp2, http.StatusOK)
	v2 := decodeJSON[client.ServerVersion](t, vResp2)
	if !v2.HasPrev || v2.Action != "deploy" || v2.DeployedBy != "user" {
		t.Fatalf("unexpected version after deploy 2: %+v", v2)
	}

	// Rollback as director restores .prev and requests restart.
	rbResp := h.doReq(t, http.MethodPost, "/api/server/rollback", nil, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, rbResp, http.StatusOK)
	rbRes := decodeJSON[client.ServerRollbackResult](t, rbResp)
	if !rbRes.Restarting || rbRes.OldCommit != h.commit2 || rbRes.NewCommit != h.commit1 {
		t.Fatalf("unexpected rollback result: %+v", rbRes)
	}
	select {
	case <-h.restartCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for restart callback after rollback")
	}

	vResp3 := h.doReq(t, http.MethodGet, "/api/server/version", nil, nil)
	assertStatus(t, vResp3, http.StatusOK)
	v3 := decodeJSON[client.ServerVersion](t, vResp3)
	if v3.Action != "rollback" || v3.DeployedBy != director.Actor {
		t.Fatalf("unexpected version after rollback: %+v", v3)
	}
}
