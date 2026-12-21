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
// requested commit and a map from each requested lowercase SHA/prefix to the
// full commit ID git showed. Callers use the resolved IDs to deduplicate a
// note that names the same commit by both its abbreviated and full SHA.
// Callers treat a missing entry as unavailable evidence. It runs a bounded
// batch of read-only `git show --numstat` commands, one per chunk of commits,
// so a board with many landed tickets does not spawn one process per ticket.
// A missing or non-git repo yields empty maps.
func CommitNumstats(ctx context.Context, repo string, shas []string) (map[string]CommitNumstat, map[string]string) {
	out := map[string]CommitNumstat{}
	resolved := map[string]string{}
	if strings.TrimSpace(repo) == "" || len(shas) == 0 {
		return out, resolved
	}
	want := make([]string, 0, len(shas))
	for _, sha := range shas {
		sha = strings.ToLower(strings.TrimSpace(sha))
		if numstatSHA.MatchString(sha) && !slices.Contains(want, sha) {
			want = append(want, sha)
		}
	}
	if len(want) == 0 {
		return out, resolved
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// A non-git directory (for example a benchmark fixture or a board whose
	// repo was moved) would otherwise fail once per chunk.
	if err := exec.CommandContext(ctx, "git", "-C", repo, "rev-parse", "--git-dir").Run(); err != nil {
		return out, resolved
	}
	const chunk = 128
	show := func(shas []string) ([]byte, error) {
		args := make([]string, 0, 8+len(shas))
		args = append(args, "-C", repo, "show", "--no-ext-diff", "--no-textconv", "--numstat", "--format=@@%H", "--end-of-options")
		args = append(args, shas...)
		return exec.CommandContext(ctx, "git", args...).Output()
	}
	rawStats := map[string]CommitNumstat{}
	for start := 0; start < len(want); start += chunk {
		end := min(start+chunk, len(want))
		raw, err := show(want[start:end])
		if err == nil {
			parseNumstat(string(raw), rawStats)
			continue
		}
		// One missing or unreadable commit makes git show fail for the whole
		// batch. Retry individually so the other commits in the chunk still
		// get measurements and only the missing commit is unavailable.
		for _, sha := range want[start:end] {
			if ctx.Err() != nil {
				return out, resolved
			}
			if raw, err := show([]string{sha}); err == nil {
				parseNumstat(string(raw), rawStats)
			}
		}
	}
	// git show reports full commit IDs; key results by the requested SHA
	// (which may be an abbreviated landing-note prefix) so callers hit their
	// own lookup key, and record the canonical full ID for deduplication.
	for _, requested := range want {
		for full, stat := range rawStats {
			if strings.HasPrefix(full, requested) {
				out[requested] = stat
				resolved[requested] = full
				break
			}
		}
	}
	return out, resolved
}

func parseNumstat(raw string, out map[string]CommitNumstat) {
	current := ""
	skip := false
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if after, ok := strings.CutPrefix(line, "@@"); ok {
			current = strings.ToLower(strings.TrimSpace(after))
			skip = false
			if current != "" {
				if _, ok := out[current]; ok {
					skip = true
				} else {
					out[current] = CommitNumstat{}
				}
			}
			continue
		}
		if current == "" || skip || line == "" {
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
