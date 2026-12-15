// Package github polls the GitHub REST API per board and records each
// session's pull request (number, URL, title and state) on its session row,
// and fetches a PR's review and check detail on demand.
package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/eventbus"
)

const (
	PRStateDraft  = "draft"
	PRStateOpen   = "open"
	PRStateMerged = "merged"
	PRStateClosed = "closed"

	defaultAPIBase = "https://api.github.com"
	prPageSize     = 100
	prMaxPages     = 2
)

type Poller struct {
	store    *db.Store
	bus      eventbus.Publisher
	interval time.Duration
	http     *http.Client
	// prCache memoises each `/pulls` page response keyed by request URL.
	// GitHub returns 304 Not Modified when If-None-Match matches, and 304s
	// don't count against the core rate limit — so a warm cache turns a
	// no-change poll into a free request.
	prCache sync.Map // url string -> prCacheEntry
}

type prCacheEntry struct {
	etag string
	data []ghPR
	next string // rel="next" Link from the cached response, or ""
}

// NewPoller constructs a poller. interval is the global tick rate.
func NewPoller(store *db.Store, bus eventbus.Publisher, interval time.Duration) *Poller {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	return &Poller{
		store:    store,
		bus:      bus,
		interval: interval,
		http: &http.Client{
			Timeout: 20 * time.Second,
		},
	}
}

// Start blocks until ctx is done, ticking once per interval.
func (p *Poller) Start(ctx context.Context) {
	t := time.NewTicker(p.interval)
	defer t.Stop()
	p.tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.tick(ctx)
		}
	}
}

func (p *Poller) tick(ctx context.Context) {
	boards, err := p.store.ListBoards(ctx)
	if err != nil {
		log.Printf("github poller: list boards: %v", err)
		return
	}
	for i := range boards {
		b := &boards[i]
		if b.RepoPath == "" {
			continue
		}
		if err := p.syncBoard(ctx, b); err != nil {
			log.Printf("github poller: board %d: %v", b.ID, err)
		}
	}
}

type ghPR struct {
	Number   int64   `json:"number"`
	HTMLURL  string  `json:"html_url"`
	Title    string  `json:"title"`
	State    string  `json:"state"` // "open" or "closed"
	Draft    bool    `json:"draft"`
	MergedAt *string `json:"merged_at"` // null until merged
	Head     struct {
		Ref string `json:"ref"`
	} `json:"head"`
}

func (p *Poller) syncBoard(ctx context.Context, board *db.Board) error {
	sessions, err := p.store.ListSessionsByBoard(ctx, board.ID)
	if err != nil {
		return fmt.Errorf("list sessions: %w", err)
	}
	branches := make(map[string]struct{}, len(sessions))
	for i := range sessions {
		if b := sessions[i].BranchName; b != "" {
			branches[b] = struct{}{}
		}
	}
	if len(branches) == 0 {
		return nil
	}
	prs, err := p.listPRs(ctx, board.RepoPath)
	if err != nil {
		return err
	}
	// API returns most-recent-first when sorted by updated desc, so the first
	// hit per branch wins.
	byBranch := make(map[string]ghPR, len(prs))
	for _, pr := range prs {
		if _, ok := branches[pr.Head.Ref]; !ok {
			continue
		}
		if _, seen := byBranch[pr.Head.Ref]; seen {
			continue
		}
		byBranch[pr.Head.Ref] = pr
	}
	for i := range sessions {
		sess := &sessions[i]
		pr, ok := byBranch[sess.BranchName]
		if !ok {
			continue
		}
		newState := classify(pr)
		stateChanged := newState != sess.PRState
		numberChanged := sess.PRNumber == nil || *sess.PRNumber != pr.Number
		urlChanged := sess.PRURL != pr.HTMLURL
		titleChanged := sess.PRTitle != pr.Title
		if !stateChanged && !numberChanged && !urlChanged && !titleChanged {
			continue
		}
		p.recordPR(ctx, board.ID, sess, newState, pr)
	}
	return nil
}

func classify(pr ghPR) string {
	switch pr.State {
	case "open":
		if pr.Draft {
			return PRStateDraft
		}
		return PRStateOpen
	case "closed":
		if pr.MergedAt != nil {
			return PRStateMerged
		}
		return PRStateClosed
	}
	return ""
}

// recordPR persists the PR observed for sess and publishes the refreshed
// session row.
func (p *Poller) recordPR(ctx context.Context, boardID int64, sess *db.Session, state string, pr ghPR) {
	number := pr.Number
	if err := p.store.UpdateSessionPR(ctx, sess.ID, state, &number, pr.HTMLURL, pr.Title); err != nil {
		log.Printf("github poller: persist pr_state %d: %v", sess.ID, err)
		return
	}
	// Refetch from the DB before publishing so concurrent writes to
	// other columns (status from the session manager) land on the wire
	// instead of the in-memory snapshot. Without this the UI flickers back
	// to a stale status whenever the poller and a Start/Stop overlap.
	fresh, err := p.store.GetSession(ctx, sess.ID)
	if err != nil || fresh == nil {
		sess.PRState = state
		sess.PRNumber = &number
		sess.PRURL = pr.HTMLURL
		sess.PRTitle = pr.Title
		p.bus.Publish(boardID, "session_updated", sess)
		return
	}
	*sess = *fresh
	p.bus.Publish(boardID, "session_updated", fresh)
}

func (p *Poller) listPRs(ctx context.Context, repoPath string) ([]ghPR, error) {
	owner, repo, host, err := ParseGitHubRepo(repoPath)
	if err != nil {
		return nil, err
	}
	apiBase := APIBaseFor(host)
	tok := Token(host)

	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	next := fmt.Sprintf("%s/repos/%s/%s/pulls?state=all&per_page=%d&sort=updated&direction=desc",
		apiBase, url.PathEscape(owner), url.PathEscape(repo), prPageSize)

	var all []ghPR
	for page := 0; page < prMaxPages && next != ""; page++ {
		pageURL := next
		var cached prCacheEntry
		if v, ok := p.prCache.Load(pageURL); ok {
			if c, ok := v.(prCacheEntry); ok {
				cached = c
			}
		}

		req, err := http.NewRequestWithContext(cctx, http.MethodGet, pageURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if cached.etag != "" {
			req.Header.Set("If-None-Match", cached.etag)
		}
		resp, err := p.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("github api: %w", err)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("github api: read body: %w", err)
		}
		switch {
		case resp.StatusCode == http.StatusNotModified:
			all = append(all, cached.data...)
			next = cached.next
		case resp.StatusCode/100 == 2:
			var pageData []ghPR
			if err := json.Unmarshal(body, &pageData); err != nil {
				return nil, fmt.Errorf("github api: parse: %w", err)
			}
			all = append(all, pageData...)
			nextLink := ParseNextLink(resp.Header.Get("Link"))
			if etag := resp.Header.Get("ETag"); etag != "" {
				p.prCache.Store(pageURL, prCacheEntry{
					etag: etag,
					data: pageData,
					next: nextLink,
				})
			} else {
				p.prCache.Delete(pageURL)
			}
			next = nextLink
		default:
			return nil, fmt.Errorf("github api %s: %s: %s",
				pageURL, resp.Status, strings.TrimSpace(string(body)))
		}
	}
	return all, nil
}

// ParseGitHubRepo resolves the owner, repo, and host from the origin remote
// of the git checkout at repoPath. Shared by the PR poller and the build-cop
// poller — both need the same translation from on-disk repo to GitHub coords.
func ParseGitHubRepo(repoPath string) (owner, repo, host string, err error) {
	cmd := exec.Command("git", "-C", repoPath, "remote", "get-url", "origin")
	out, err := cmd.Output()
	if err != nil {
		return "", "", "", fmt.Errorf("git remote get-url origin: %w", err)
	}
	return parseRemoteURL(strings.TrimSpace(string(out)))
}

// parseRemoteURL handles the common GitHub remote shapes:
//
//	git@github.com:owner/repo(.git)
//	ssh://git@github.com/owner/repo(.git)
//	https://github.com/owner/repo(.git)
func parseRemoteURL(remote string) (owner, repo, host string, err error) {
	r := strings.TrimSuffix(remote, ".git")
	if !strings.Contains(r, "://") && strings.Contains(r, ":") {
		// SCP-style: [user@]host:owner/repo
		at := strings.LastIndex(r, "@")
		colon := strings.Index(r, ":")
		if colon > at {
			host = r[at+1 : colon]
			path := strings.TrimPrefix(r[colon+1:], "/")
			parts := strings.SplitN(path, "/", 2)
			if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
				return parts[0], parts[1], host, nil
			}
		}
		return "", "", "", fmt.Errorf("unrecognized git remote: %s", remote)
	}
	u, err := url.Parse(r)
	if err != nil {
		return "", "", "", fmt.Errorf("parse remote %q: %w", remote, err)
	}
	parts := strings.SplitN(strings.TrimPrefix(u.Path, "/"), "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", "", fmt.Errorf("unrecognized git remote: %s", remote)
	}
	return parts[0], parts[1], u.Host, nil
}

// APIBaseFor returns the REST API root for a given git host. Honors
// GITHUB_API_URL (matching gh's convention) and falls back to the GitHub
// Enterprise Server convention of https://<host>/api/v3 for unknown hosts.
func APIBaseFor(host string) string {
	if v := os.Getenv("GITHUB_API_URL"); v != "" {
		return strings.TrimRight(v, "/")
	}
	if host == "" || host == "github.com" {
		return defaultAPIBase
	}
	return "https://" + host + "/api/v3"
}

var (
	ghTokenCache    sync.Map // host -> string
	ghTokenLookPath = exec.LookPath
	ghTokenRun      = func(name string, args ...string) ([]byte, error) {
		return exec.Command(name, args...).Output()
	}
)

// Token returns the GitHub API token for host, preferring $GH_TOKEN then
// $GITHUB_TOKEN, then shelling out to `gh auth token` (cached per host).
// Returns "" when no token is available — callers fall back to unauthenticated
// requests (rate-limited at 60/hr per IP).
func Token(host string) string {
	if v := os.Getenv("GH_TOKEN"); v != "" {
		return v
	}
	if v := os.Getenv("GITHUB_TOKEN"); v != "" {
		return v
	}
	key := host
	if key == "" {
		key = "github.com"
	}
	if v, ok := ghTokenCache.Load(key); ok {
		if tok, ok := v.(string); ok {
			return tok
		}
	}
	tok := ""
	if _, err := ghTokenLookPath("gh"); err == nil {
		args := []string{"auth", "token"}
		if key != "github.com" {
			args = append(args, "--hostname", key)
		}
		if out, err := ghTokenRun("gh", args...); err == nil {
			tok = strings.TrimSpace(string(out))
		}
	}
	ghTokenCache.Store(key, tok)
	return tok
}

// ParseNextLink extracts the URL of rel="next" from a GitHub Link header.
func ParseNextLink(h string) string {
	if h == "" {
		return ""
	}
	for part := range strings.SplitSeq(h, ",") {
		seg := strings.TrimSpace(part)
		end := strings.Index(seg, ">")
		if end < 0 || !strings.HasPrefix(seg, "<") {
			continue
		}
		u := seg[1:end]
		params := seg[end+1:]
		if strings.Contains(params, `rel="next"`) {
			return u
		}
	}
	return ""
}
