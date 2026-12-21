package api

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/git"
)

// Git history and blame are cached per repository rather than recomputed on
// every /api/insights request. Entries key on the repository path and are
// rebuilt after insightsTTL or when a board/ticket update invalidates the
// insights cache, so a new landing commit is picked up promptly and repeated
// polls shell out to git zero times.
const (
	insightsGitTTL         = 35 * time.Second
	insightsReworkWindow   = 14 * 24 * time.Hour
	insightsFollowUpWindow = 7 * 24 * time.Hour
	insightsGitRetention   = time.Duration(maxInsightsHours) * time.Hour
)

type insightsRework struct {
	added    int
	reworked int
}

type insightsGitEntry struct {
	ready   chan struct{}
	expires time.Time
	head    string
	commits []git.CommitChange

	mu     sync.Mutex
	blame  map[string]map[string]int
	rework map[string]insightsRework
}

type insightsGitCache struct {
	mu      sync.Mutex
	entries map[string]*insightsGitEntry
}

func (c *insightsGitCache) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.entries)
}

func (c *insightsGitCache) get(ctx context.Context, repo string) (*insightsGitEntry, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c.mu.Lock()
		if entry := c.entries[repo]; entry != nil {
			if entry.ready != nil {
				ready := entry.ready
				c.mu.Unlock()
				select {
				case <-ready:
					continue
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			if time.Now().Before(entry.expires) {
				c.mu.Unlock()
				return entry, nil
			}
			delete(c.entries, repo)
		}
		entry := &insightsGitEntry{ready: make(chan struct{})}
		if c.entries == nil {
			c.entries = make(map[string]*insightsGitEntry)
		}
		c.entries[repo] = entry
		c.mu.Unlock()

		head, commits, err := git.RepoCommits(ctx, repo, time.Now().Add(-insightsGitRetention))
		entry.head = head
		entry.commits = commits
		entry.blame = map[string]map[string]int{}
		entry.rework = map[string]insightsRework{}

		c.mu.Lock()
		if c.entries[repo] == entry {
			if err != nil || ctx.Err() != nil {
				delete(c.entries, repo)
			} else {
				entry.expires = time.Now().Add(insightsGitTTL)
			}
		}
		close(entry.ready)
		entry.ready = nil
		c.mu.Unlock()
		return entry, err
	}
}

func (e *insightsGitEntry) revAt(cutoff time.Time) string {
	if len(e.commits) == 0 || !cutoff.Before(e.commits[len(e.commits)-1].CommittedAt) {
		if e.head != "" {
			return e.head
		}
		return "HEAD"
	}
	rev := e.commits[0].SHA
	for _, c := range e.commits {
		if c.CommittedAt.After(cutoff) {
			break
		}
		rev = c.SHA
	}
	return rev
}

func (e *insightsGitEntry) blameAt(ctx context.Context, repo, rev, path string) map[string]int {
	key := rev + "\x00" + path
	e.mu.Lock()
	if counts, ok := e.blame[key]; ok {
		e.mu.Unlock()
		return counts
	}
	e.mu.Unlock()
	counts, err := git.BlameLineCounts(ctx, repo, rev, path)
	if err != nil || ctx.Err() != nil {
		return map[string]int{}
	}
	e.mu.Lock()
	e.blame[key] = counts
	e.mu.Unlock()
	return counts
}

// reworkForCommit counts lines added by c that do not survive blame at the
// commit fourteen days after c (or at HEAD when c is younger than that).
func (e *insightsGitEntry) reworkForCommit(ctx context.Context, repo string, c git.CommitChange) insightsRework {
	e.mu.Lock()
	if r, ok := e.rework[c.SHA]; ok {
		e.mu.Unlock()
		return r
	}
	e.mu.Unlock()
	rev := e.revAt(c.CommittedAt.Add(insightsReworkWindow))
	surviving := 0
	for _, path := range c.Paths {
		surviving += e.blameAt(ctx, repo, rev, path)[c.SHA]
	}
	reworked := max(c.Additions-surviving, 0)
	r := insightsRework{added: c.Additions, reworked: reworked}
	if ctx.Err() == nil {
		e.mu.Lock()
		e.rework[c.SHA] = r
		e.mu.Unlock()
	}
	return r
}

// commitsInRange returns the cached commits whose committer time is in the
// window, preserving chronological order.
func (e *insightsGitEntry) commitsInRange(since, until time.Time) []git.CommitChange {
	var out []git.CommitChange
	for _, c := range e.commits {
		if c.CommittedAt.Before(since) {
			continue
		}
		if c.CommittedAt.After(until) {
			break
		}
		// An empty commit (for example a repository's init commit) lands no
		// code and carries no numstat to measure.
		if c.Files == 0 {
			continue
		}
		out = append(out, c)
	}
	return out
}

func subjectIsFixCommit(subject string) bool {
	subject = strings.TrimSpace(subject)
	lower := strings.ToLower(subject)
	if !strings.HasPrefix(lower, "fix") {
		return false
	}
	rest := subject[len("fix"):]
	if strings.HasPrefix(rest, "(") {
		end := strings.IndexByte(rest, ')')
		if end < 0 {
			return false
		}
		rest = rest[end+1:]
	}
	rest = strings.TrimPrefix(rest, "!")
	return strings.HasPrefix(rest, ":")
}
