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

// CommitChange is one commit of a branch's history.
type CommitChange struct {
	SHA         string
	CommittedAt time.Time
	Subject     string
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
		"--no-merges", "--no-color", "--format=%H%x09%ct%x09%s",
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
	for line := range strings.SplitSeq(raw, "\n") {
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) < 3 {
			continue
		}
		secs, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			continue
		}
		out = append(out, CommitChange{SHA: strings.ToLower(fields[0]), CommittedAt: time.Unix(secs, 0).UTC(), Subject: fields[2]})
	}
	return out
}

func isHexSHA(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}
	return s != ""
}
