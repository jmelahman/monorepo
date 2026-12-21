package git

import (
	"context"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// CommitNumstat is the size of one landed commit: lines added plus removed,
// and the number of files it touched. Binary files count as a file but add no
// lines.
type CommitNumstat struct {
	Lines int
	Files int
}

var numstatSHA = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// CommitNumstats measures landed commits in repo, returning a result per
// requested commit. Callers treat a missing entry as unavailable evidence.
// It runs a bounded batch of read-only `git show --numstat` commands, one per
// chunk of commits, so a board with many landed tickets does not spawn one
// process per ticket. A missing or non-git repo yields an empty map.
func CommitNumstats(ctx context.Context, repo string, shas []string) map[string]CommitNumstat {
	out := map[string]CommitNumstat{}
	if strings.TrimSpace(repo) == "" || len(shas) == 0 {
		return out
	}
	want := make([]string, 0, len(shas))
	for _, sha := range shas {
		sha = strings.ToLower(strings.TrimSpace(sha))
		if numstatSHA.MatchString(sha) && !slices.Contains(want, sha) {
			want = append(want, sha)
		}
	}
	if len(want) == 0 {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// A non-git directory (for example a benchmark fixture or a board whose
	// repo was moved) would otherwise fail once per chunk.
	if err := exec.CommandContext(ctx, "git", "-C", repo, "rev-parse", "--git-dir").Run(); err != nil {
		return out
	}
	const chunk = 128
	for start := 0; start < len(want); start += chunk {
		end := min(start+chunk, len(want))
		args := []string{"-C", repo, "show", "--no-ext-diff", "--no-textconv", "--numstat", "--format=@@%H", "--end-of-options"}
		args = append(args, want[start:end]...)
		raw, err := exec.CommandContext(ctx, "git", args...).Output()
		if err != nil {
			continue
		}
		parseNumstat(string(raw), out)
	}
	return out
}

func parseNumstat(raw string, out map[string]CommitNumstat) {
	current := ""
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if after, ok := strings.CutPrefix(line, "@@"); ok {
			current = strings.ToLower(strings.TrimSpace(after))
			if current != "" {
				if _, ok := out[current]; !ok {
					out[current] = CommitNumstat{}
				}
			}
			continue
		}
		if current == "" || line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 3 {
			continue
		}
		stat := out[current]
		stat.Files++
		if fields[0] != "-" {
			if add, err := strconv.Atoi(fields[0]); err == nil {
				stat.Lines += add
			}
		}
		if fields[1] != "-" {
			if del, err := strconv.Atoi(fields[1]); err == nil {
				stat.Lines += del
			}
		}
		out[current] = stat
	}
}
