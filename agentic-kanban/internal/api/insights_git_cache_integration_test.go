package api

import (
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// tracedRepo is a real repository whose git processes are recorded.
type tracedRepo struct {
	t     *testing.T
	dir   string
	trace string
}

func newTracedRepo(t *testing.T) *tracedRepo {
	t.Helper()
	r := &tracedRepo{t: t, dir: t.TempDir(), trace: filepath.Join(t.TempDir(), "trace")}
	r.git(time.Now(), "init", "-q", "-b", "main")
	r.git(time.Now(), "config", "user.name", "test")
	r.git(time.Now(), "config", "user.email", "test@example.com")
	t.Setenv("GIT_TRACE", r.trace)
	return r
}

func (r *tracedRepo) git(at time.Time, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	stamp := at.UTC().Format(time.RFC3339)
	cmd.Env = append(os.Environ(), "GIT_TRACE=0", "GIT_AUTHOR_DATE="+stamp, "GIT_COMMITTER_DATE="+stamp)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *tracedRepo) commit(at time.Time, files map[string]string) string {
	r.t.Helper()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(r.dir, name), []byte(content), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	r.git(at, "add", "-A")
	r.git(at, "commit", "-q", "-m", "change")
	return r.git(at, "rev-parse", "HEAD")
}

// blamed returns the paths blamed since the last call, sorted.
func (r *tracedRepo) blamed() []string {
	r.t.Helper()
	raw, err := os.ReadFile(r.trace)
	if err != nil && !os.IsNotExist(err) {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(r.trace, nil, 0o644); err != nil {
		r.t.Fatal(err)
	}
	var paths []string
	for line := range strings.SplitSeq(string(raw), "\n") {
		if strings.Contains(line, "built-in: git blame") {
			_, path, _ := strings.Cut(line, " -- ")
			paths = append(paths, strings.TrimSpace(path))
		}
	}
	slices.Sort(paths)
	return paths
}

// TestInsightsGitCacheBlamesEachFixOnce covers the cost of a report: a fix
// commit is blamed in the first report that needs it and in no later one.
func TestInsightsGitCacheBlamesEachFixOnce(t *testing.T) {
	r := newTracedRepo(t)
	now := time.Now().Truncate(time.Second)
	day := 24 * time.Hour
	one := r.commit(now.Add(-4*day), map[string]string{"one.go": "a\nb\n"})
	two := r.commit(now.Add(-3*day), map[string]string{"two.go": "a\nb\n"})
	fixOne := r.commit(now.Add(-2*day), map[string]string{"one.go": "a\nz\n"})

	var cache insightsGitCache
	origins := func(fixes ...string) map[string]map[string]int {
		t.Helper()
		history, err := cache.get(t.Context(), r.dir)
		if err != nil {
			t.Fatal(err)
		}
		return history.repo.fixOrigins(t.Context(), fixes)
	}
	if got := origins(fixOne); len(got) != 1 || !maps.Equal(got[fixOne], map[string]int{one: 1}) {
		t.Fatalf("origins = %v, want one line of %s", got, one)
	}
	if paths := r.blamed(); !slices.Equal(paths, []string{"one.go"}) {
		t.Fatalf("first report blamed %v", paths)
	}
	fixTwo := r.commit(now.Add(-day), map[string]string{"two.go": "z\nb\n"})
	if got := origins(fixOne, fixTwo); len(got) != 2 || !maps.Equal(got[fixTwo], map[string]int{two: 1}) {
		t.Fatalf("origins after a landing = %v", got)
	}
	if paths := r.blamed(); !slices.Equal(paths, []string{"two.go"}) {
		t.Fatalf("a landing blamed %v, want only its own file", paths)
	}

	// Rewritten history takes the answers of the commits it dropped along.
	r.git(now, "reset", "-q", "--hard", fixOne)
	origins(fixOne)
	if kept := cache.repo(r.dir).fixes; len(kept) != 1 || kept[fixOne] == nil {
		t.Fatalf("kept %v after a reset, want only %s", kept, fixOne)
	}
}

func TestInsightsGitCacheDoesNotKeepFailures(t *testing.T) {
	r := newTracedRepo(t)
	now := time.Now()
	r.commit(now.Add(-2*time.Hour), map[string]string{"a.go": "a\nb\n"})
	fix := r.commit(now.Add(-time.Hour), map[string]string{"a.go": "a\nz\n"})
	var cache insightsGitCache
	history, err := cache.get(t.Context(), r.dir)
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if got := history.repo.fixOrigins(cancelled, []string{fix}); len(got) != 0 {
		t.Fatalf("interrupted git reported %v", got)
	}
	missing := strings.Repeat("0", 40)
	if got := history.repo.fixOrigins(t.Context(), []string{fix, missing}); len(got) != 1 || len(got[fix]) != 1 {
		t.Fatalf("after a failure = %v, want an answer for %s alone", got, fix)
	}
}

func TestInsightsGitCacheDoesNotCacheRepoError(t *testing.T) {
	repo := t.TempDir()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.name", "test"}, {"config", "user.email", "test@example.com"}, {"commit", "--allow-empty", "-q", "-m", "init"}} {
		cmd := exec.Command(realGit, args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	binDir := t.TempDir()
	script := "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = \"log\" ]; then\n    echo 'simulated git log failure' >&2\n    exit 128\n  fi\ndone\nexec " + realGit + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	cache := &insightsGitCache{}
	if _, err := cache.get(context.Background(), repo); err == nil {
		t.Fatal("cache.get treated failed git log as success")
	}
	if history := cache.repo(repo).history; history != nil {
		t.Fatalf("failed repository was cached: %+v", history)
	}
}
