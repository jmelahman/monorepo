package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRepoCommitsSurfacesGitLogFailureAndCancellation(t *testing.T) {
	dir := t.TempDir()
	runGitTest(t, dir, "init", "-q")
	runGitTest(t, dir, "config", "user.name", "test")
	runGitTest(t, dir, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "a.txt")
	runGitTest(t, dir, "commit", "-q", "-m", "first")

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	script := "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = \"log\" ]; then\n    echo 'simulated git log failure' >&2\n    exit 128\n  fi\ndone\nexec " + realGit + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, _, err := RepoCommits(context.Background(), dir, time.Now().Add(-24*time.Hour)); err == nil {
		t.Fatal("failed git log was treated as an empty repository")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := RepoCommits(ctx, dir, time.Now().Add(-24*time.Hour)); err == nil {
		t.Fatal("canceled RepoCommits returned a nil error")
	}
}

func TestRepoCommitsEmptyAndUnbornRepositories(t *testing.T) {
	if _, commits, err := RepoCommits(context.Background(), t.TempDir(), time.Now()); err != nil || len(commits) != 0 {
		t.Fatalf("non-git dir = %v, %v want empty nil", commits, err)
	}
	unborn := t.TempDir()
	runGitTest(t, unborn, "init", "-q")
	if _, commits, err := RepoCommits(context.Background(), unborn, time.Now()); err != nil || len(commits) != 0 {
		t.Fatalf("unborn repo = %v, %v want empty nil", commits, err)
	}
}

func runGitTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
}
