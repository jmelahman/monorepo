package deploy

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func initTestRepo(t *testing.T) (repoDir, subDir, commit1, commit2 string) {
	t.Helper()
	repoDir = t.TempDir()
	runGit(t, repoDir, "init", "-b", "master")
	runGit(t, repoDir, "config", "user.name", "Test User")
	runGit(t, repoDir, "config", "user.email", "test@example.com")
	runGit(t, repoDir, "config", "commit.gpgsign", "false")

	subDir = filepath.Join(repoDir, "agentic-kanban")
	if err := os.MkdirAll(filepath.Join(subDir, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "go.mod"), []byte("module github.com/jmelahman/kanban\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "version.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "add", "-A")
	runGit(t, repoDir, "commit", "--no-verify", "-m", "initial")
	commit1 = strings.TrimSpace(runGit(t, repoDir, "rev-parse", "HEAD"))

	if err := os.WriteFile(filepath.Join(subDir, "version.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "add", "-A")
	runGit(t, repoDir, "commit", "--no-verify", "-m", "bump to v2")
	commit2 = strings.TrimSpace(runGit(t, repoDir, "rev-parse", "HEAD"))
	return repoDir, subDir, commit1, commit2
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// buildSmokeServer compiles a tiny standalone Go binary in dir that implements
// `serve --addr <addr> --data-dir <dir>` for testing SmokeTest without touching
// the live kanban binary or web assets.
func buildSmokeServer(t *testing.T, mode string) string {
	t.Helper()
	srcDir := t.TempDir()
	var mainSrc string
	switch mode {
	case "ok":
		mainSrc = `package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "serve" {
		fmt.Fprintln(os.Stderr, "expected serve subcommand")
		os.Exit(2)
	}
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:0", "")
	dataDir := fs.String("data-dir", "", "")
	_ = fs.Parse(os.Args[2:])
	if *dataDir == "" {
		fmt.Fprintln(os.Stderr, "missing --data-dir")
		os.Exit(2)
	}
	if os.Getenv("KANBAN_SESSION_ID") != "" || os.Getenv("KANBAN_DATA_DIR") != "" {
		fmt.Fprintln(os.Stderr, "KANBAN_* env leaked into smoke process")
		os.Exit(3)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/api/boards", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("[]"))
	})
	if err := http.ListenAndServe(*addr, mux); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
`
	case "bad-boards":
		mainSrc = `package main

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
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("/api/boards", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	_ = http.ListenAndServe(*addr, mux)
}
`
	case "crash":
		mainSrc = `package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "boom: simulated startup failure")
	os.Exit(1)
}
`
	default:
		t.Fatalf("unknown mode %q", mode)
	}

	if err := os.WriteFile(filepath.Join(srcDir, "go.mod"), []byte("module smoketest\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "main.go"), []byte(mainSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	outBin := filepath.Join(srcDir, "kanban-server")
	cmd := exec.Command("go", "build", "-o", outBin, ".")
	cmd.Dir = srcDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build smoke test binary: %v\n%s", err, out)
	}
	return outBin
}

func TestArchiveSubdir(t *testing.T) {
	_, subDir, _, commit2 := initTestRepo(t)
	dest := t.TempDir()

	if err := Archive(context.Background(), subDir, commit2, dest); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "version.txt"))
	if err != nil {
		t.Fatalf("read archived version.txt: %v", err)
	}
	if string(got) != "v2\n" {
		t.Fatalf("version.txt = %q; want %q", string(got), "v2\n")
	}
}

func TestSmokeTest(t *testing.T) {
	t.Run("passes_and_scrubs_env", func(t *testing.T) {
		t.Setenv("KANBAN_SESSION_ID", "999")
		t.Setenv("KANBAN_DATA_DIR", "/should/not/leak")
		bin := buildSmokeServer(t, "ok")
		if err := SmokeTest(context.Background(), bin, 5*time.Second); err != nil {
			t.Fatalf("SmokeTest failed: %v", err)
		}
	})

	t.Run("fails_on_crash", func(t *testing.T) {
		bin := buildSmokeServer(t, "crash")
		err := SmokeTest(context.Background(), bin, 5*time.Second)
		if err == nil {
			t.Fatal("expected SmokeTest error for crashing binary")
		}
		if !strings.Contains(err.Error(), "boom: simulated startup failure") {
			t.Fatalf("expected stderr in error, got: %v", err)
		}
	})

	t.Run("fails_on_unhealthy_endpoint", func(t *testing.T) {
		bin := buildSmokeServer(t, "bad-boards")
		err := SmokeTest(context.Background(), bin, 600*time.Millisecond)
		if err == nil {
			t.Fatal("expected SmokeTest timeout error for 500 /api/boards")
		}
		if !strings.Contains(err.Error(), "status 500") {
			t.Fatalf("expected status 500 in error, got: %v", err)
		}
	})
}

func TestSwapAndRollback(t *testing.T) {
	dataDir := t.TempDir()
	binPath := filepath.Join(dataDir, "bin", "kanban-server")

	v1Src := filepath.Join(t.TempDir(), "v1")
	v2Src := filepath.Join(t.TempDir(), "v2")
	if err := os.WriteFile(v1Src, []byte("binary-v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(v2Src, []byte("binary-v2"), 0o755); err != nil {
		t.Fatal(err)
	}

	// First swap: no existing binary, so no .prev yet.
	prev, err := Swap(v1Src, binPath)
	if err != nil {
		t.Fatalf("first Swap: %v", err)
	}
	if prev != "" {
		t.Fatalf("expected empty prevPath on first swap, got %q", prev)
	}
	if HasPrev(binPath) {
		t.Fatal("expected HasPrev=false before second swap")
	}

	// Record v1 state.
	if err := WriteState(binPath, &State{Commit: "aaaa1111aaaa1111", Short: "aaaa1111", BinPath: binPath}); err != nil {
		t.Fatal(err)
	}

	// Second swap: backs up v1 to .prev and activates v2.
	prev, err = Swap(v2Src, binPath)
	if err != nil {
		t.Fatalf("second Swap: %v", err)
	}
	if prev != PrevPath(binPath) {
		t.Fatalf("prevPath = %q; want %q", prev, PrevPath(binPath))
	}
	if !HasPrev(binPath) {
		t.Fatal("expected HasPrev=true after second swap")
	}
	gotCur, _ := os.ReadFile(binPath)
	gotPrev, _ := os.ReadFile(PrevPath(binPath))
	if string(gotCur) != "binary-v2" || string(gotPrev) != "binary-v1" {
		t.Fatalf("cur=%q prev=%q; want binary-v2 / binary-v1", gotCur, gotPrev)
	}
	if err := WriteState(binPath, &State{
		Commit:         "bbbb2222bbbb2222",
		Short:          "bbbb2222",
		PreviousCommit: "aaaa1111aaaa1111",
		PreviousShort:  "aaaa1111",
		BinPath:        binPath,
		Action:         "deploy",
	}); err != nil {
		t.Fatal(err)
	}

	// Rollback restores v1 from .prev.
	rb, err := Rollback(binPath, "director", "bbbb2222bbbb2222")
	if err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if rb.OldCommit != "bbbb2222bbbb2222" || rb.NewCommit != "aaaa1111aaaa1111" {
		t.Fatalf("unexpected rollback commits: %+v", rb)
	}
	gotCur, _ = os.ReadFile(binPath)
	if string(gotCur) != "binary-v1" {
		t.Fatalf("after rollback binary = %q; want binary-v1", gotCur)
	}
	st, err := ReadState(binPath)
	if err != nil || st == nil {
		t.Fatalf("ReadState after rollback: %v", err)
	}
	if st.Action != "rollback" || st.Commit != "aaaa1111aaaa1111" || st.DeployedBy != "director" {
		t.Fatalf("unexpected state after rollback: %+v", st)
	}
}

func TestDeployPipeline(t *testing.T) {
	_, subDir, commit1, commit2 := initTestRepo(t)
	dataDir := t.TempDir()
	binPath := filepath.Join(dataDir, "bin", "kanban-server")

	okBin := buildSmokeServer(t, "ok")
	crashBin := buildSmokeServer(t, "crash")

	copyBuilt := func(srcBin string) func(context.Context, string, string, string, string) error {
		return func(_ context.Context, workDir, outBin, _, _ string) error {
			// Verify the archive actually landed in workDir.
			if _, err := os.Stat(filepath.Join(workDir, "version.txt")); err != nil {
				return err
			}
			return copyFileAtomicStage(srcBin, outBin, 0o755)
		}
	}

	// Dry-run builds and smoke-tests without touching binPath or deploy.json.
	dryRes, err := Deploy(context.Background(), Options{
		SourceDir:    subDir,
		Ref:          "master",
		BinPath:      binPath,
		DataDir:      dataDir,
		Actor:        "director",
		OldCommit:    commit1,
		DryRun:       true,
		SmokeTimeout: 5 * time.Second,
		BuildFunc:    copyBuilt(okBin),
	})
	if err != nil {
		t.Fatalf("dry-run Deploy: %v", err)
	}
	if !dryRes.DryRun || dryRes.NewCommit != commit2 || dryRes.OldCommit != commit1 {
		t.Fatalf("unexpected dry-run result: %+v", dryRes)
	}
	if _, err := os.Stat(binPath); !os.IsNotExist(err) {
		t.Fatalf("dry-run should not write binPath")
	}

	// Real deploy swaps the binary and writes deploy.json.
	res, err := Deploy(context.Background(), Options{
		SourceDir:    subDir,
		Ref:          "master",
		BinPath:      binPath,
		DataDir:      dataDir,
		Actor:        "director",
		OldCommit:    commit1,
		SmokeTimeout: 5 * time.Second,
		BuildFunc:    copyBuilt(okBin),
	})
	if err != nil {
		t.Fatalf("real Deploy: %v", err)
	}
	if res.NewCommit != commit2 || res.OldCommit != commit1 {
		t.Fatalf("unexpected deploy result: %+v", res)
	}
	if fi, err := os.Stat(binPath); err != nil || fi.Mode().Perm()&0o111 == 0 {
		t.Fatalf("expected executable binary at %s, err=%v", binPath, err)
	}
	st, err := ReadState(binPath)
	if err != nil || st == nil || st.Commit != commit2 || st.PreviousCommit != commit1 {
		t.Fatalf("unexpected deploy state: %+v, err=%v", st, err)
	}

	// Failed smoke test must leave existing binary and state untouched.
	_, err = Deploy(context.Background(), Options{
		SourceDir:    subDir,
		Ref:          commit1,
		BinPath:      binPath,
		DataDir:      dataDir,
		Actor:        "director",
		SmokeTimeout: 5 * time.Second,
		BuildFunc:    copyBuilt(crashBin),
	})
	if err == nil {
		t.Fatal("expected Deploy to fail when smoke test crashes")
	}
	stAfter, err := ReadState(binPath)
	if err != nil || stAfter == nil || stAfter.Commit != commit2 {
		t.Fatalf("failed deploy should not overwrite state: %+v, err=%v", stAfter, err)
	}
}
