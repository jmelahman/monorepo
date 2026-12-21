package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestCommitNumstatsBatchesAndIgnoresInvalid(t *testing.T) {
	dir := t.TempDir()
	runGitTest(t, dir, "init", "-q")
	runGitTest(t, dir, "config", "user.name", "test")
	runGitTest(t, dir, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "a.txt")
	runGitTest(t, dir, "commit", "-q", "-m", "first")
	first := runGitTest(t, dir, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("three\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "b.txt")
	runGitTest(t, dir, "commit", "-q", "-m", "second")
	second := runGitTest(t, dir, "rev-parse", "HEAD")

	missing := strings.Repeat("a", 40)
	stats, resolved := CommitNumstats(context.Background(), dir, []string{first, second, "not-a-sha", missing, strings.ToUpper(first)})
	if len(stats) != 2 {
		t.Fatalf("stats = %+v, want 2 commits even with a missing one in the batch", stats)
	}
	if _, ok := stats[missing]; ok {
		t.Fatalf("missing commit got a stat: %+v", stats[missing])
	}
	if got := resolved[first]; got != first {
		t.Fatalf("resolved full = %q, want %q", got, first)
	}
	if got := resolved[strings.ToLower(first)]; got != first {
		t.Fatalf("resolved uppercase full = %q, want %q", got, first)
	}
	shortFirst := first[:7]
	abbrev, abbrevResolved := CommitNumstats(context.Background(), dir, []string{shortFirst, first})
	if st := abbrev[shortFirst]; st.Lines != 2 || st.Files != 1 {
		t.Fatalf("abbreviated first = %+v, want 2 lines / 1 file", st)
	}
	if st := abbrev[first]; st.Lines != 2 || st.Files != 1 {
		t.Fatalf("full first alongside short = %+v, want 2 lines / 1 file", st)
	}
	if abbrevResolved[shortFirst] != first || abbrevResolved[first] != first {
		t.Fatalf("resolved = %+v, want short and full both mapped to %s", abbrevResolved, first)
	}
	if st := stats[first]; st.Lines != 2 || st.Files != 1 {
		t.Fatalf("first = %+v, want 2 lines / 1 file", st)
	}
	if st := stats[second]; st.Lines != 1 || st.Files != 1 {
		t.Fatalf("second = %+v, want 1 line / 1 file", st)
	}
	if got, _ := CommitNumstats(context.Background(), t.TempDir(), []string{first}); len(got) != 0 {
		t.Fatalf("non-git repo stats = %+v, want empty", got)
	}
	if got, _ := CommitNumstats(context.Background(), dir, nil); len(got) != 0 {
		t.Fatalf("empty shas stats = %+v, want empty", got)
	}
}

func TestParseNumstatSkipsDuplicateCommitBlock(t *testing.T) {
	out := map[string]CommitNumstat{}
	parseNumstat("@@aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n1\t2\tfile\n@@aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n1\t2\tfile\n", out)
	got := out["aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"]
	if got.Lines != 3 || got.Files != 1 {
		t.Fatalf("duplicate block = %+v, want 3 lines / 1 file", got)
	}
}

func TestCommitNumstatsDeduplicatesShortAndFullInBatchAndFallback(t *testing.T) {
	dir := t.TempDir()
	runGitTest(t, dir, "init", "-q")
	runGitTest(t, dir, "config", "user.name", "test")
	runGitTest(t, dir, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "a.txt")
	runGitTest(t, dir, "commit", "-q", "-m", "single")
	full := runGitTest(t, dir, "rev-parse", "HEAD")
	short := full[:7]
	missing := strings.Repeat("b", 40)

	cases := []struct {
		name string
		shas []string
	}{
		{"batch", []string{short, full}},
		{"fallback", []string{missing, short, full}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stats, resolved := CommitNumstats(context.Background(), dir, tc.shas)
			for _, key := range []string{short, full} {
				st := stats[key]
				if st.Lines != 3 || st.Files != 1 {
					t.Fatalf("%s stat for %s = %+v, want 3 lines / 1 file", tc.name, key, st)
				}
				if resolved[key] != full {
					t.Fatalf("%s resolved[%s] = %q, want %q", tc.name, key, resolved[key], full)
				}
			}
		})
	}
}
