package git

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// CommitChange is one commit from a repository history with its numstat and
// metadata. Subject is the first line of the commit message; CommittedAt is
// the git committer time.
type CommitChange struct {
	SHA           string
	CommittedAt   time.Time
	Subject       string
	Additions     int
	Deletions     int
	TestAdditions int
	TestDeletions int
	Files         int
	Paths         []string
}

// RepoCommits reads commits reachable from HEAD with committer time at or
// after since, newest last. Commits outside since are filtered by git; a
// buffer is requested to avoid timezone-boundary surprises. It returns an
// empty slice for a missing or non-git repo. The returned head is HEAD's full
// SHA, or empty when unavailable.
func RepoCommits(ctx context.Context, repo string, since time.Time) (string, []CommitChange, error) {
	if strings.TrimSpace(repo) == "" {
		return "", nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "git", "-C", repo, "rev-parse", "--git-dir").Run(); err != nil {
		return "", nil, nil
	}
	headBytes, err := exec.CommandContext(ctx, "git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		return "", nil, nil
	}
	head := strings.TrimSpace(string(headBytes))
	args := []string{
		"-C", repo, "log",
		"--no-ext-diff", "--no-textconv", "--no-renames", "--no-color",
		"--format=@@%H%x09%ct%x09%s",
		"--since=" + since.Add(-48*time.Hour).Format(time.RFC3339),
		"--numstat",
		"--end-of-options", "HEAD",
	}
	raw, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		// An empty repository has nothing to report.
		return head, nil, nil
	}
	commits := parseRepoCommits(string(raw))
	// git log is newest first; expose chronological order for cutoffs and
	// follow-up scans.
	for i, j := 0, len(commits)-1; i < j; i, j = i+1, j-1 {
		commits[i], commits[j] = commits[j], commits[i]
	}
	return head, commits, nil
}

func parseRepoCommits(raw string) []CommitChange {
	var out []CommitChange
	current := -1
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if after, ok := strings.CutPrefix(line, "@@"); ok {
			fields := strings.SplitN(after, "\t", 3)
			if len(fields) < 2 {
				current = -1
				continue
			}
			secs, _ := strconv.ParseInt(strings.TrimSpace(fields[1]), 10, 64)
			subject := ""
			if len(fields) == 3 {
				subject = fields[2]
			}
			out = append(out, CommitChange{
				SHA:         strings.ToLower(strings.TrimSpace(fields[0])),
				CommittedAt: time.Unix(secs, 0).UTC(),
				Subject:     subject,
			})
			current = len(out) - 1
			continue
		}
		if current < 0 || line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 3 {
			continue
		}
		c := &out[current]
		c.Files++
		path := strings.Trim(strings.Join(fields[2:], "\t"), "\"")
		if path != "" {
			c.Paths = append(c.Paths, path)
		}
		testPath := IsTestPath(path)
		if fields[0] != "-" {
			if add, err := strconv.Atoi(fields[0]); err == nil {
				c.Additions += add
				if testPath {
					c.TestAdditions += add
				}
			}
		}
		if fields[1] != "-" {
			if del, err := strconv.Atoi(fields[1]); err == nil {
				c.Deletions += del
				if testPath {
					c.TestDeletions += del
				}
			}
		}
	}
	return out
}

// BlameLineCounts returns how many lines currently in path at rev are blamed
// to each originating commit SHA. A path absent at rev returns an empty map
// and no error is not required: callers treat a failed blame as zero
// surviving lines.
func BlameLineCounts(ctx context.Context, repo, rev, path string) (map[string]int, error) {
	if strings.TrimSpace(repo) == "" || strings.TrimSpace(rev) == "" || strings.TrimSpace(path) == "" {
		return map[string]int{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", repo, "blame", "--line-porcelain", "--no-progress", rev, "--", path).Output()
	if err != nil {
		return map[string]int{}, err
	}
	counts := map[string]int{}
	for line := range strings.SplitSeq(string(out), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if len(line) < 42 || line[40] != ' ' {
			continue
		}
		sha := line[:40]
		if !isHexSHA(sha) {
			continue
		}
		rest := strings.Fields(line[41:])
		if len(rest) < 2 {
			continue
		}
		if _, err := strconv.Atoi(rest[0]); err != nil {
			continue
		}
		if _, err := strconv.Atoi(rest[1]); err != nil {
			continue
		}
		counts[strings.ToLower(sha)]++
	}
	return counts, nil
}

func isHexSHA(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}
	return s != ""
}
