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

func measureRework(t *testing.T, cache *insightsGitCache, repo string) map[string]insightsRework {
	t.Helper()
	history, err := cache.get(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	return history.rework(t.Context(), history.commits)
}

func TestInsightsGitCacheKeepsUnchangedCommitsAcrossLandings(t *testing.T) {
	r := newTracedRepo(t)
	now := time.Now().Truncate(time.Second)
	day := 24 * time.Hour
	settled := r.commit(now.Add(-40*day), map[string]string{"settled.go": "a\nb\n"})
	r.commit(now.Add(-30*day), map[string]string{"settled.go": "a\nc\n"})
	kept := r.commit(now.Add(-2*day), map[string]string{"kept.go": "a\nb\n"})
	edited := r.commit(now.Add(-day), map[string]string{"edited.go": "a\nb\n"})

	var cache insightsGitCache
	got := measureRework(t, &cache, r.dir)
	if got[settled] != (insightsRework{added: 2, reworked: 1}) || got[kept] != (insightsRework{added: 2}) || got[edited] != (insightsRework{added: 2}) {
		t.Fatalf("rework = %+v", got)
	}
	// Both settled.go commits are measured at the same revision, in one blame.
	if paths := r.blamed(); !slices.Equal(paths, []string{"edited.go", "kept.go", "settled.go"}) {
		t.Fatalf("cold build blamed %v", paths)
	}

	// A board edit moves nothing in git.
	if again := measureRework(t, &cache, r.dir); !maps.Equal(again, got) {
		t.Fatalf("rework after an edit = %+v, want %+v", again, got)
	}
	if paths := r.blamed(); len(paths) != 0 {
		t.Fatalf("an unchanged HEAD blamed %v again", paths)
	}

	// A landing leaves the commits it did not touch alone.
	landed := r.commit(now.Add(-time.Hour), map[string]string{"edited.go": "a\nz\n"})
	got = measureRework(t, &cache, r.dir)
	if got[edited] != (insightsRework{added: 2, reworked: 1}) || got[landed] != (insightsRework{added: 1}) || got[kept] != (insightsRework{added: 2}) {
		t.Fatalf("rework after a landing = %+v", got)
	}
	if paths := r.blamed(); !slices.Equal(paths, []string{"edited.go"}) {
		t.Fatalf("a landing on edited.go blamed %v", paths)
	}

	// The incremental history measures the same as reading it afresh.
	r.git(now, "mv", "kept.go", "moved.go")
	r.commit(now, map[string]string{"settled.go": "a\n"})
	got = measureRework(t, &cache, r.dir)
	if fresh := measureRework(t, &insightsGitCache{}, r.dir); !maps.Equal(got, fresh) {
		t.Fatalf("incremental rework = %+v, fresh = %+v", got, fresh)
	}
	if got[kept] != (insightsRework{added: 2}) {
		t.Fatalf("renamed file's rework = %+v", got[kept])
	}

	// Rewritten history is read again from the start.
	r.git(now, "reset", "-q", "--hard", edited)
	got = measureRework(t, &cache, r.dir)
	if _, ok := got[landed]; ok || got[edited] != (insightsRework{added: 2}) {
		t.Fatalf("rework after a reset = %+v", got)
	}
}

func TestInsightsGitCacheDoesNotKeepFailures(t *testing.T) {
	r := newTracedRepo(t)
	now := time.Now()
	sha := r.commit(now.Add(-40*24*time.Hour), map[string]string{"old.go": "a\n"})
	r.commit(now.Add(-time.Hour), map[string]string{"new.go": "a\nb\n"})
	var cache insightsGitCache
	history, err := cache.get(t.Context(), r.dir)
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if got := history.rework(cancelled, history.commits); len(got) != 0 {
		t.Fatalf("interrupted git reported rework %+v", got)
	}
	// With the tree known, blame is the call that fails.
	if _, err := history.treeAt(t.Context(), history.head); err != nil {
		t.Fatal(err)
	}
	if got := history.rework(cancelled, history.commits); len(got) != 0 {
		t.Fatalf("interrupted blame reported rework %+v", got)
	}
	if got := history.rework(t.Context(), history.commits); len(got) != 2 {
		t.Fatalf("rework after a failure = %+v, want both commits", got)
	}

	missing := strings.Repeat("0", 40)
	if stats, _ := cache.numstats(cancelled, r.dir, []string{sha}); len(stats) != 0 {
		t.Fatalf("interrupted numstat = %+v", stats)
	}
	for range 2 {
		stats, resolved := cache.numstats(t.Context(), r.dir, []string{sha[:8], missing})
		if len(stats) != 1 || stats[sha[:8]].Lines != 1 || resolved[sha[:8]] != sha {
			t.Fatalf("numstats = %+v, %v", stats, resolved)
		}
	}
	if kept := cache.repo(r.dir).numstats; len(kept) != 1 || kept[sha[:8]].stat.Files != 1 {
		t.Fatalf("kept numstats = %+v", kept)
	}
}
