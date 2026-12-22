package api

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/git"
)

// Git results for the insights report outlive board edits and landings: a
// commit never changes, so what was measured for it stays true. HEAD is read
// on every build, and only what a new commit can have changed is read again.
// See REGRESSIONS.md: "Insights reports are cached and built behind the request".
const (
	insightsFollowUpWindow = 7 * 24 * time.Hour
	insightsGitRetention   = time.Duration(maxInsightsHours) * time.Hour
	// insightsGitParallel bounds the git processes that blame fix commits, over
	// all reports being built, so a cold start leaves cores for the workers.
	insightsGitParallel = 4
)

type insightsGitCache struct {
	mu    sync.Mutex
	repos map[string]*insightsGitRepo
	slots chan struct{}
}

// insightsGitRepo holds what is kept for one repository.
type insightsGitRepo struct {
	path  string
	slots chan struct{}
	// loading is held while history is read, so concurrent reports share it.
	loading chan struct{}

	mu      sync.Mutex
	history *insightsGitHistory
	fixes   map[string]*insightsFix
}

// insightsFix holds whose lines one fix commit changed: the number of changed
// lines by the commit that had added them. origins is set before done closes,
// and stays nil when git failed.
type insightsFix struct {
	done    chan struct{}
	origins map[string]int
}

// insightsGitHistory is a repository's history at one HEAD. It is immutable.
type insightsGitHistory struct {
	repo    *insightsGitRepo
	head    string
	commits []git.CommitChange
	index   map[string]int // commit SHA to its position in commits
}

func (c *insightsGitCache) repo(path string) *insightsGitRepo {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.repos[path]
	if r == nil {
		if c.repos == nil {
			c.repos = map[string]*insightsGitRepo{}
			c.slots = make(chan struct{}, insightsGitParallel)
		}
		r = &insightsGitRepo{
			path: path, slots: c.slots, loading: make(chan struct{}, 1), fixes: map[string]*insightsFix{},
		}
		c.repos[path] = r
	}
	return r
}

// get returns the repository's history at its current HEAD. A failed read is
// returned and never cached.
func (c *insightsGitCache) get(ctx context.Context, path string) (*insightsGitHistory, error) {
	r := c.repo(path)
	select {
	case r.loading <- struct{}{}:
		defer func() { <-r.loading }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	head, err := git.HeadSHA(ctx, path)
	if err != nil {
		return nil, err
	}
	if head == "" {
		return newInsightsGitHistory(r, "", nil), nil
	}
	r.mu.Lock()
	old := r.history
	r.mu.Unlock()
	if old != nil && old.head == head {
		return old, nil
	}
	since := time.Now().Add(-insightsGitRetention)
	var next *insightsGitHistory
	if old != nil {
		added, extends, err := git.CommitsBetween(ctx, path, old.head, head)
		if err != nil {
			return nil, err
		}
		if extends {
			next = old.extend(head, added, since)
		}
	}
	if next == nil {
		head, commits, err := git.RepoCommits(ctx, path, since)
		if err != nil {
			return nil, err
		}
		next = newInsightsGitHistory(r, head, commits)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.history = next
	maps.DeleteFunc(r.fixes, func(sha string, _ *insightsFix) bool {
		_, kept := next.index[sha]
		return !kept
	})
	return next, nil
}

func newInsightsGitHistory(r *insightsGitRepo, head string, commits []git.CommitChange) *insightsGitHistory {
	e := &insightsGitHistory{repo: r, head: head, commits: commits, index: make(map[string]int, len(commits))}
	for i, c := range commits {
		e.index[c.SHA] = i
	}
	return e
}

// extend returns the history after added landed on top of e.
func (e *insightsGitHistory) extend(head string, added []git.CommitChange, since time.Time) *insightsGitHistory {
	commits := make([]git.CommitChange, 0, len(e.commits)+len(added))
	for _, c := range slices.Concat(e.commits, added) {
		if !c.CommittedAt.Before(since) {
			commits = append(commits, c)
		}
	}
	git.SortCommits(commits)
	return newInsightsGitHistory(e.repo, head, commits)
}

// run holds one of the shared git slots while fn runs.
func (r *insightsGitRepo) run(ctx context.Context, fn func() error) error {
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	return fn()
}

// fixOrigins returns, for each fix commit, how many lines it changed of each
// earlier commit. A commit git failed to answer for is missing from the result.
func (r *insightsGitRepo) fixOrigins(ctx context.Context, shas []string) map[string]map[string]int {
	out := make(map[string]map[string]int, len(shas))
	jobs := make(chan string)
	var mu sync.Mutex
	var workers sync.WaitGroup
	for range min(insightsGitParallel, len(shas)) {
		workers.Go(func() {
			for sha := range jobs {
				if origins := r.originsOf(ctx, sha); origins != nil {
					mu.Lock()
					out[sha] = origins
					mu.Unlock()
				}
			}
		})
	}
	for _, sha := range shas {
		jobs <- sha
	}
	close(jobs)
	workers.Wait()
	return out
}

// originsOf measures one fix commit, or waits for the report that already
// does. It returns nil when git failed, which is never kept.
func (r *insightsGitRepo) originsOf(ctx context.Context, sha string) map[string]int {
	for {
		r.mu.Lock()
		f := r.fixes[sha]
		if f == nil {
			f = &insightsFix{done: make(chan struct{})}
			r.fixes[sha] = f
			r.mu.Unlock()
			var origins map[string]int
			err := r.run(ctx, func() (err error) {
				origins, err = git.ChangedLineOrigins(ctx, r.path, sha)
				return err
			})
			r.mu.Lock()
			if err != nil {
				origins = nil
				delete(r.fixes, sha)
			}
			f.origins = origins
			r.mu.Unlock()
			close(f.done)
			return origins
		}
		r.mu.Unlock()
		select {
		case <-f.done:
		case <-ctx.Done():
			return nil
		}
		if f.origins != nil {
			return f.origins
		}
		// The other caller's git call failed or was cancelled: try it here.
	}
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
