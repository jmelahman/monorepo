package git

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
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
	// Renames lists the files this commit renamed, as git's rename detection
	// (-M) reported them. Paths holds only the new names.
	Renames []PathRename
}

// PathRename is one file rename made by a commit.
type PathRename struct {
	Old, New string
}

// HeadSHA returns HEAD's full SHA, or an empty string for a missing or
// non-git repo and for one without commits. A non-nil error means git was
// interrupted and the answer is unknown.
func HeadSHA(ctx context.Context, repo string) (string, error) {
	if strings.TrimSpace(repo) == "" {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", repo, "rev-parse", "--verify", "--quiet", "--end-of-options", "HEAD^{commit}").Output()
	if err != nil {
		// Only an interrupted call is an error; anything else means there is
		// no history to read.
		return "", ctx.Err()
	}
	return strings.TrimSpace(string(out)), nil
}

// RepoCommits reads commits reachable from HEAD with committer time at or
// after since, ordered by committer time. Commits outside since are filtered
// by git; a buffer is requested to avoid timezone-boundary surprises. It
// returns an empty slice for a missing or non-git repo. The returned head is
// HEAD's full SHA, or empty when unavailable.
func RepoCommits(ctx context.Context, repo string, since time.Time) (string, []CommitChange, error) {
	head, err := HeadSHA(ctx, repo)
	if err != nil || head == "" {
		return "", nil, err
	}
	commits, err := logCommits(ctx, repo, "--since="+since.Add(-48*time.Hour).Format(time.RFC3339), "--end-of-options", head)
	return head, commits, err
}

// CommitsBetween reads the commits reachable from newRev but not from oldRev,
// ordered by committer time. The boolean is false when oldRev is not an
// ancestor of newRev, so history was rewritten or another branch was checked
// out and newRev does not simply extend oldRev.
func CommitsBetween(ctx context.Context, repo, oldRev, newRev string) ([]CommitChange, bool, error) {
	checkCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := exec.CommandContext(checkCtx, "git", "-C", repo, "merge-base", "--is-ancestor", oldRev, newRev).Run(); err != nil {
		return nil, false, checkCtx.Err()
	}
	commits, err := logCommits(ctx, repo, "--end-of-options", oldRev+".."+newRev)
	return commits, err == nil, err
}

func logCommits(ctx context.Context, repo string, revArgs ...string) ([]CommitChange, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args := append([]string{
		"-C", repo, "log",
		"--no-ext-diff", "--no-textconv", "-M", "--no-color",
		"--format=@@%H%x09%ct%x09%s", "--numstat", "-z",
	}, revArgs...)
	raw, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("git log %s: %w", repo, err)
	}
	commits := parseRepoCommits(string(raw))
	// git log is newest first; expose chronological order for cutoffs and
	// follow-up scans.
	slices.Reverse(commits)
	SortCommits(commits)
	return commits, nil
}

// SortCommits orders commits by committer time, keeping the given order for
// commits made in the same second.
func SortCommits(commits []CommitChange) {
	slices.SortStableFunc(commits, func(a, b CommitChange) int {
		return a.CommittedAt.Compare(b.CommittedAt)
	})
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
			c.Renames = append(c.Renames, PathRename{Old: tokens[i+1], New: path})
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
// with zero surviving lines. Check that the path exists with TreeBlobs first.
func BlameLineCounts(ctx context.Context, repo, rev, path string) (map[string]int, error) {
	if strings.TrimSpace(repo) == "" || strings.TrimSpace(rev) == "" || strings.TrimSpace(path) == "" {
		return map[string]int{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// --incremental reports each run of lines once and leaves out their
	// content, so a large file costs no more to parse than a small one.
	out, err := exec.CommandContext(ctx, "git", "-C", repo, "blame", "--incremental", rev, "--", path).Output()
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for line := range strings.SplitSeq(string(out), "\n") {
		// A run starts with "<sha> <original line> <final line> <line count>".
		// Every other line starts with a lowercase keyword and a space.
		if len(line) < 42 || line[40] != ' ' || !isHexSHA(line[:40]) {
			continue
		}
		fields := strings.Fields(line[41:])
		if len(fields) != 3 {
			continue
		}
		if n, err := strconv.Atoi(fields[2]); err == nil {
			counts[strings.ToLower(line[:40])] += n
		}
	}
	return counts, nil
}

// TreeBlobs lists every file at rev with its blob ID. One call answers all
// "does this path exist at rev" questions for that revision.
func TreeBlobs(ctx context.Context, repo, rev string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", repo, "ls-tree", "-r", "-z", "--full-tree", rev).Output()
	if err != nil {
		return nil, err
	}
	blobs := map[string]string{}
	for rec := range strings.SplitSeq(string(out), "\x00") {
		// "<mode> <type> <object>\t<path>"
		meta, path, ok := strings.Cut(rec, "\t")
		if !ok {
			continue
		}
		if _, after, ok := strings.CutLast(meta, " "); ok {
			blobs[path] = after
		}
	}
	return blobs, nil
}

func isHexSHA(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}
	return s != ""
}
