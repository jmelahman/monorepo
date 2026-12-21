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
// See REGRESSIONS.md: "Insights reports are built once, behind the request".
const (
	insightsReworkWindow   = 14 * 24 * time.Hour
	insightsFollowUpWindow = 7 * 24 * time.Hour
	insightsGitRetention   = time.Duration(maxInsightsHours) * time.Hour
	// insightsGitParallel bounds the git processes that measure rework, over
	// all reports being built, so a cold start leaves cores for the workers.
	insightsGitParallel = 4
	// insightsNumstatLimit bounds the landed-commit sizes kept per repository.
	insightsNumstatLimit = 20_000
)

type insightsRework struct {
	added    int
	reworked int
}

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
	// settled holds rework measured at a fixed revision, by commit and
	// revision. Rework of commits younger than insightsReworkWindow is
	// measured at HEAD and is recomputed from the history's blame instead.
	settled  map[insightsReworkKey]insightsRework
	numstats map[string]insightsNumstat
}

type insightsReworkKey struct{ sha, rev string }

type insightsNumstat struct {
	stat git.CommitNumstat
	full string // the full commit ID the requested prefix resolved to
}

// insightsGitHistory is a repository's history at one HEAD. It is immutable
// except for the blame it collects.
type insightsGitHistory struct {
	repo    *insightsGitRepo
	head    string
	commits []git.CommitChange
	index   map[string]int              // commit SHA to its position in commits
	renames map[string][]insightsRename // old path to its renames, oldest first

	mu    sync.Mutex
	tree  map[string]string // path to blob at head; nil until needed
	blame map[string]*insightsBlame
}

type insightsRename struct {
	commit int
	path   string
}

// insightsBlame is the blame of one path at a history's HEAD. counts is set
// before done closes, and stays nil when git failed.
type insightsBlame struct {
	done   chan struct{}
	blob   string
	counts map[string]int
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
			path: path, slots: c.slots, loading: make(chan struct{}, 1),
			settled: map[insightsReworkKey]insightsRework{}, numstats: map[string]insightsNumstat{},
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
	maps.DeleteFunc(r.settled, func(key insightsReworkKey, _ insightsRework) bool {
		_, kept := next.index[key.sha]
		return !kept
	})
	return next, nil
}

func newInsightsGitHistory(r *insightsGitRepo, head string, commits []git.CommitChange) *insightsGitHistory {
	e := &insightsGitHistory{
		repo: r, head: head, commits: commits,
		index:   make(map[string]int, len(commits)),
		renames: map[string][]insightsRename{},
		blame:   map[string]*insightsBlame{},
	}
	for i, c := range commits {
		e.index[c.SHA] = i
		for _, rename := range c.Renames {
			e.renames[rename.Old] = append(e.renames[rename.Old], insightsRename{commit: i, path: rename.New})
		}
	}
	return e
}

// extend returns the history after added landed on top of e. It keeps the
// blame of every path that added left alone.
func (e *insightsGitHistory) extend(head string, added []git.CommitChange, since time.Time) *insightsGitHistory {
	commits := make([]git.CommitChange, 0, len(e.commits)+len(added))
	for _, c := range slices.Concat(e.commits, added) {
		if !c.CommittedAt.Before(since) {
			commits = append(commits, c)
		}
	}
	git.SortCommits(commits)
	next := newInsightsGitHistory(e.repo, head, commits)

	touched := map[string]bool{}
	for _, c := range added {
		for _, path := range c.Paths {
			touched[path] = true
		}
		for _, rename := range c.Renames {
			touched[rename.Old] = true
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for path, b := range e.blame {
		select {
		case <-b.done:
			if b.counts != nil && !touched[path] {
				next.blame[path] = b
			}
		default: // still running for the old HEAD
		}
	}
	return next
}

// revAt returns the last commit made by cutoff, or HEAD when nothing was
// committed after it.
func (e *insightsGitHistory) revAt(cutoff time.Time) string {
	if len(e.commits) == 0 || !cutoff.Before(e.commits[len(e.commits)-1].CommittedAt) {
		return e.head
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

// pathAt resolves where path, as commit c left it, lives in the tree at rev,
// following the renames that commits after c made. It reports false when the
// file was genuinely deleted.
func (e *insightsGitHistory) pathAt(c git.CommitChange, rev, path string, tree map[string]string) (string, bool) {
	if _, ok := tree[path]; ok {
		return path, true
	}
	last := len(e.commits) - 1
	if i, ok := e.index[rev]; ok && rev != e.head {
		last = i
	}
	at, ok := e.index[c.SHA]
	if !ok {
		return "", false
	}
	for {
		i := slices.IndexFunc(e.renames[path], func(r insightsRename) bool { return r.commit > at && r.commit <= last })
		if i < 0 {
			break
		}
		at, path = e.renames[path][i].commit, e.renames[path][i].path
	}
	_, ok = tree[path]
	return path, ok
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

func (e *insightsGitHistory) treeAt(ctx context.Context, rev string) (map[string]string, error) {
	if rev == e.head {
		e.mu.Lock()
		tree := e.tree
		e.mu.Unlock()
		if tree != nil {
			return tree, nil
		}
	}
	var tree map[string]string
	err := e.repo.run(ctx, func() (err error) {
		tree, err = git.TreeBlobs(ctx, e.repo.path, rev)
		return err
	})
	if err != nil {
		return nil, err
	}
	if rev == e.head {
		e.mu.Lock()
		e.tree = tree
		e.mu.Unlock()
	}
	return tree, nil
}

// blameAt counts path's lines at rev by the commit that wrote them. Blame at
// HEAD is shared by every report and kept until a commit changes the path.
func (e *insightsGitHistory) blameAt(ctx context.Context, rev, path, blob string) (map[string]int, error) {
	run := func() (counts map[string]int, err error) {
		err = e.repo.run(ctx, func() (err error) {
			counts, err = git.BlameLineCounts(ctx, e.repo.path, rev, path)
			return err
		})
		return counts, err
	}
	if rev != e.head {
		// The rework this feeds is itself kept in settled.
		return run()
	}
	for {
		e.mu.Lock()
		b := e.blame[path]
		if b == nil || b.blob != blob {
			b = &insightsBlame{done: make(chan struct{}), blob: blob}
			e.blame[path] = b
			e.mu.Unlock()
			counts, err := run()
			e.mu.Lock()
			if err != nil {
				counts = nil
				delete(e.blame, path)
			}
			b.counts = counts
			e.mu.Unlock()
			close(b.done)
			return counts, err
		}
		e.mu.Unlock()
		select {
		case <-b.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if b.counts != nil {
			return b.counts, nil
		}
		// The other caller's git call failed or was cancelled: try it here.
	}
}

// rework measures how many of the lines each commit added do not survive
// blame at the commit fourteen days later (or at HEAD when the commit is
// younger than that). Commits git failed to answer for are missing from the
// result; callers omit them from the aggregate rather than reporting a false
// 100% rework rate.
func (e *insightsGitHistory) rework(ctx context.Context, commits []git.CommitChange) map[string]insightsRework {
	out := make(map[string]insightsRework, len(commits))
	byRev := map[string][]git.CommitChange{}
	e.repo.mu.Lock()
	for _, c := range commits {
		rev := e.revAt(c.CommittedAt.Add(insightsReworkWindow))
		if r, ok := e.repo.settled[insightsReworkKey{c.SHA, rev}]; ok {
			out[c.SHA] = r
			continue
		}
		byRev[rev] = append(byRev[rev], c)
	}
	e.repo.mu.Unlock()

	type job struct {
		rev     string
		commits []git.CommitChange
	}
	jobs := make(chan job)
	var mu sync.Mutex
	var workers sync.WaitGroup
	for range min(insightsGitParallel, len(byRev)) {
		workers.Go(func() {
			for j := range jobs {
				measured := e.reworkAt(ctx, j.rev, j.commits)
				mu.Lock()
				maps.Copy(out, measured)
				mu.Unlock()
			}
		})
	}
	for rev, commits := range byRev {
		jobs <- job{rev, commits}
	}
	close(jobs)
	workers.Wait()
	return out
}

// reworkAt measures commits that share the cutoff revision rev.
func (e *insightsGitHistory) reworkAt(ctx context.Context, rev string, commits []git.CommitChange) map[string]insightsRework {
	out := make(map[string]insightsRework, len(commits))
	tree, err := e.treeAt(ctx, rev)
	if err != nil {
		return out
	}
	type blamed struct {
		counts map[string]int
		err    error
	}
	files := map[string]*blamed{}
	resolved := make([][]string, len(commits))
	for i, c := range commits {
		for _, path := range c.Paths {
			// A path that is really gone from rev had its surviving lines
			// removed; its missing blame is legitimately zero survival.
			if path, ok := e.pathAt(c, rev, path, tree); ok {
				resolved[i] = append(resolved[i], path)
				files[path] = &blamed{}
			}
		}
	}
	paths := make(chan string)
	var workers sync.WaitGroup
	for range min(insightsGitParallel, len(files)) {
		workers.Go(func() {
			for path := range paths {
				f := files[path]
				f.counts, f.err = e.blameAt(ctx, rev, path, tree[path])
			}
		})
	}
	for path := range files {
		paths <- path
	}
	close(paths)
	workers.Wait()

	for i, c := range commits {
		surviving, failed := 0, false
		for _, path := range resolved[i] {
			failed = failed || files[path].err != nil
			surviving += files[path].counts[c.SHA]
		}
		if !failed {
			out[c.SHA] = insightsRework{added: c.Additions, reworked: max(c.Additions-surviving, 0)}
		}
	}
	if rev != e.head {
		e.repo.mu.Lock()
		for sha, r := range out {
			e.repo.settled[insightsReworkKey{sha, rev}] = r
		}
		e.repo.mu.Unlock()
	}
	return out
}

// numstats is git.CommitNumstats with the commits already measured kept. A
// missing commit is asked for again, because it can still be fetched.
func (c *insightsGitCache) numstats(ctx context.Context, path string, shas []string) (map[string]git.CommitNumstat, map[string]string) {
	r := c.repo(path)
	stats := make(map[string]git.CommitNumstat, len(shas))
	resolved := make(map[string]string, len(shas))
	var missing []string
	r.mu.Lock()
	for _, sha := range shas {
		sha = strings.ToLower(strings.TrimSpace(sha))
		if n, ok := r.numstats[sha]; ok {
			stats[sha], resolved[sha] = n.stat, n.full
		} else {
			missing = append(missing, sha)
		}
	}
	r.mu.Unlock()
	if len(missing) == 0 {
		return stats, resolved
	}
	fresh, full := git.CommitNumstats(ctx, path, missing)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.numstats)+len(fresh) > insightsNumstatLimit {
		clear(r.numstats)
	}
	for sha, stat := range fresh {
		r.numstats[sha] = insightsNumstat{stat: stat, full: full[sha]}
		stats[sha], resolved[sha] = stat, full[sha]
	}
	return stats, resolved
}

// commitsInRange returns the cached commits whose committer time is in the
// window, preserving chronological order.
func (e *insightsGitHistory) commitsInRange(since, until time.Time) []git.CommitChange {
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
