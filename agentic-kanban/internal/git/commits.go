package git

import (
	"context"
	"fmt"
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
		if ctx.Err() != nil {
			return "", nil, ctx.Err()
		}
		return "", nil, nil
	}
	headBytes, err := exec.CommandContext(ctx, "git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", nil, ctx.Err()
		}
		return "", nil, nil
	}
	head := strings.TrimSpace(string(headBytes))
	args := []string{
		"-C", repo, "log",
		"--no-ext-diff", "--no-textconv", "-M", "--no-color",
		"--format=@@%H%x09%ct%x09%s",
		"--since=" + since.Add(-48*time.Hour).Format(time.RFC3339),
		"--numstat", "-z",
		"--end-of-options", "HEAD",
	}
	raw, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		if ctx.Err() != nil {
			return head, nil, ctx.Err()
		}
		return head, nil, fmt.Errorf("git log %s: %w", repo, err)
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
	tokens := strings.Split(raw, "\x00")
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		if token == "" {
			continue
		}
		if after, ok := strings.CutPrefix(token, "@@"); ok {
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
		if current < 0 {
			continue
		}
		// With -z, git separates the commit header from its numstat lines with
		// a newline that is part of the next NUL-delimited token.
		token = strings.TrimPrefix(token, "\n")
		fields := strings.SplitN(token, "\t", 3)
		if len(fields) < 3 {
			continue
		}
		c := &out[current]
		c.Files++
		path := fields[2]
		if path == "" {
			// Rename/copy records carry an empty path followed by the old and
			// new paths as their own NUL-delimited tokens. Attribute the line
			// delta and path to the destination: a pure rename has 0/0
			// numstat and no longer looks like a full delete plus add.
			if i+2 >= len(tokens) {
				break
			}
			path = tokens[i+2]
			i += 2
		}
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
// to each originating commit SHA. A non-nil error means git could not produce
// blame output (for example a timeout); callers must not treat that as a path
// with zero surviving lines. Missing paths are checked with PathAtRev first.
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

// PathAtRev resolves where path (as it existed at fromRev) lives at rev.
// It returns exists=false when the path was genuinely deleted; an error means
// git could not inspect the revisions. Renames between the two revisions are
// followed through the cumulative diff, so a file renamed after the commit
// that touched it still reports the lines that survive at its new path.
func PathAtRev(ctx context.Context, repo, fromRev, rev, path string) (string, bool, error) {
	if strings.TrimSpace(repo) == "" || strings.TrimSpace(fromRev) == "" || strings.TrimSpace(rev) == "" || strings.TrimSpace(path) == "" {
		return "", false, nil
	}
	exists, err := pathExistsAt(ctx, repo, rev, path)
	if err != nil {
		return "", false, err
	}
	if exists {
		return path, true, nil
	}
	renames, err := renamedPathsBetween(ctx, repo, fromRev, rev)
	if err != nil {
		return "", false, err
	}
	cur := path
	seen := map[string]bool{cur: true}
	for {
		next, ok := renames[cur]
		if !ok || seen[next] {
			break
		}
		seen[next] = true
		cur = next
	}
	if cur == path {
		return "", false, nil
	}
	exists, err = pathExistsAt(ctx, repo, rev, cur)
	if err != nil {
		return "", false, err
	}
	if !exists {
		return "", false, nil
	}
	return cur, true, nil
}

func pathExistsAt(ctx context.Context, repo, rev, path string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", repo, "--literal-pathspecs", "ls-tree", "-z", "--full-tree", rev, "--", path).Output()
	if err != nil {
		return false, err
	}
	for rec := range strings.SplitSeq(string(out), "\x00") {
		if i := strings.IndexByte(rec, '\t'); i >= 0 && rec[i+1:] == path {
			return true, nil
		}
	}
	return false, nil
}

func renamedPathsBetween(ctx context.Context, repo, fromRev, rev string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", repo, "diff", "--name-status", "-z", "-M", "--no-ext-diff", fromRev, rev).Output()
	if err != nil {
		return nil, err
	}
	renames := map[string]string{}
	tokens := strings.Split(string(out), "\x00")
	for i := 0; i < len(tokens); {
		status := tokens[i]
		i++
		if status == "" {
			continue
		}
		if status[0] == 'R' || status[0] == 'C' {
			if i+1 >= len(tokens) {
				break
			}
			oldPath, newPath := tokens[i], tokens[i+1]
			i += 2
			if status[0] == 'R' {
				renames[oldPath] = newPath
			}
			continue
		}
		if i >= len(tokens) {
			break
		}
		i++
	}
	return renames, nil
}

func isHexSHA(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}
	return s != ""
}
