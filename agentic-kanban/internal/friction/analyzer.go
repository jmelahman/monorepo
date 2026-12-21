package friction

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/harness"
)

// Bounds on what one analysis reads, beyond each log's MaxLogBytes tail.
const (
	// maxSessionFiles caps the transcripts read from one project directory.
	maxSessionFiles = 20
	// maxCodexDays caps the rollout day directories scanned for a session.
	maxCodexDays = 31
	// maxCodexScan caps the rollouts whose header is read to match a cwd.
	maxCodexScan = 400
	// maxLandedSHAs caps the landed commits whose diff is measured.
	maxLandedSHAs = 20
	// gitTimeout bounds measuring the landed diff.
	gitTimeout = 10 * time.Second
	// medianWindow is how far back similar sessions are compared.
	medianWindow = 30 * 24 * time.Hour
	// medianMin is how many similar sessions a median needs.
	medianMin = 3
)

// Analyzer analyzes worker sessions and stores the results. It only reads
// agent logs; it never writes them.
type Analyzer struct {
	Store *db.Store
	// State resolves the session's sandbox state home and env, where its
	// harness keeps its logs. Nil reads the host's own state.
	State func(ctx context.Context, sess *db.Session) (home string, env map[string]string)
}

// sessionInput is everything Analyze and the meta-reviewer read for one
// session: its rows, resolved harness, normalized trace and note context.
type sessionInput struct {
	sess *db.Session
	tk   *db.Ticket
	b    *db.Board
	hid  string
	tr   Trace
	ctx  Context
}

// load reads one session's logs, ticket notes and peer context.
func (a *Analyzer) load(ctx context.Context, sessionID int64) (sessionInput, error) {
	sess, err := a.Store.GetSession(ctx, sessionID)
	if err != nil {
		return sessionInput{}, err
	}
	tk, err := a.Store.GetTicket(ctx, sess.TicketID)
	if err != nil {
		return sessionInput{}, err
	}
	b, err := a.Store.GetBoard(ctx, tk.BoardID)
	if err != nil {
		return sessionInput{}, err
	}
	hid := harness.ForSession(sess.Harness, b.RepoPath).ID
	var home string
	var env map[string]string
	if a.State != nil {
		home, env = a.State(ctx, sess)
	}
	tr, err := Locate(ctx, hid, home, env, sess)
	if err != nil {
		return sessionInput{}, err
	}
	c := NoteContext(ctx, notesFor(b, tk.Slug), b.RepoPath)
	if sess.StartedAt != nil && sess.TaskCategory != "" {
		c.MedianWall = a.medianWall(ctx, b.ID, sess)
	}
	c.Wall = sessionWall(sess)
	c.SessionRef = "session:" + strconv.FormatInt(sess.ID, 10)
	if hid == "codex" && tr.Tokens == 0 {
		tr.Tokens, tr.TokenRef, err = a.Store.SessionTurnTokens(ctx, sess.ID)
		if err != nil {
			return sessionInput{}, err
		}
	}
	return sessionInput{sess: sess, tk: tk, b: b, hid: hid, tr: tr, ctx: c}, nil
}

// AnalyzeSession reads one session's logs and ticket, scores it and stores
// the result.
func (a *Analyzer) AnalyzeSession(ctx context.Context, sessionID int64) (db.SessionFriction, error) {
	in, err := a.load(ctx, sessionID)
	if err != nil {
		return db.SessionFriction{}, err
	}
	res := Analyze(in.tr, in.ctx)
	signals, err := json.Marshal(res)
	if err != nil {
		return db.SessionFriction{}, err
	}
	sources := make([]string, len(in.tr.Sources))
	for i, s := range in.tr.Sources {
		sources[i] = Redact(s)
	}
	return a.Store.UpsertSessionFriction(ctx, db.SessionFriction{
		SessionID: in.sess.ID, BoardID: in.b.ID, TicketSlug: in.tk.Slug, Harness: in.hid,
		TaskCategory: in.sess.TaskCategory, Score: res.Score, Flagged: res.Flagged,
		Signals: signals, Sources: sources, Tokens: res.Tokens,
		DiffLines: res.DiffLines, WallSeconds: res.WallSeconds,
	})
}

// Backfill analyzes every session that stopped at or after since, on every
// board, and returns what it stored. A session whose logs cannot be read is
// skipped and named in the returned error; the rest are still analyzed.
func (a *Analyzer) Backfill(ctx context.Context, since time.Time) ([]db.SessionFriction, error) {
	boards, err := a.Store.ListBoards(ctx)
	if err != nil {
		return nil, err
	}
	var out []db.SessionFriction
	var errs []error
	for _, b := range boards {
		rows, err := a.Store.ListSessionsByBoardSince(ctx, b.ID, since.Unix())
		if err != nil {
			return out, err
		}
		for _, r := range rows {
			if r.StoppedAt == nil || *r.StoppedAt < since.Unix() {
				continue
			}
			if err := ctx.Err(); err != nil {
				return out, err
			}
			f, err := a.AnalyzeSession(ctx, r.ID)
			if err != nil {
				errs = append(errs, fmt.Errorf("session %d: %w", r.ID, err))
				continue
			}
			out = append(out, f)
		}
	}
	return out, errors.Join(errs...)
}

// OnStop returns a session-stop callback that analyzes the session in the
// background, one at a time, giving up after timeout.
func (a *Analyzer) OnStop(timeout time.Duration) func(sessionID int64) {
	sem := make(chan struct{}, 1)
	return func(sessionID int64) {
		sem <- struct{}{}
		defer func() { <-sem }()
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if _, err := a.AnalyzeSession(ctx, sessionID); err != nil {
			log.Printf("friction: analyze session %d: %v", sessionID, err)
		}
	}
}

// Locate finds and reads a session's logs for harness hid. home and env are
// the session's sandbox state (empty for the host's).
func Locate(ctx context.Context, hid, home string, env map[string]string, sess *db.Session) (Trace, error) {
	switch hid {
	case "claude":
		return locateClaude(home, env, sess)
	case "codex":
		return locateCodex(ctx, home, env, sess)
	case "opencode":
		path := harness.OpencodeDBPathFor(home, env)
		if path == "" || sess.WorktreePath == "" {
			return Trace{Harness: hid}, nil
		}
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return Trace{Harness: hid}, nil
		}
		ids, err := OpencodeSessions(ctx, path, sess.WorktreePath)
		if err != nil {
			return Trace{Harness: hid}, err
		}
		return ReadOpencode(ctx, path, ids)
	}
	return Trace{Harness: hid}, nil
}

// Prefer the exact Claude session. For older rows without an ID, fall back
// to the worktree project directory.
func locateClaude(home string, env map[string]string, sess *db.Session) (Trace, error) {
	dir := ""
	if p := harness.ClaudeTranscriptFor(home, env, sess.ClaudeSessionID); p != "" {
		return ReadClaude(p)
	} else if base := harness.ClaudeStateDir(home, env); base != "" && sess.WorktreePath != "" {
		dir = filepath.Join(base, "projects", claudeProjectName(sess.WorktreePath))
	}
	out := Trace{Harness: "claude"}
	if dir == "" {
		return out, nil
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	out.Truncated = len(files) > maxSessionFiles
	files = newestFirst(files, maxSessionFiles)
	for _, f := range files {
		t, err := ReadClaude(f)
		if err != nil {
			return out, err
		}
		out.Merge(t)
	}
	return out, nil
}

var claudeProjectRE = regexp.MustCompile(`[^A-Za-z0-9]`)

// claudeProjectName is the directory Claude Code keeps a cwd's transcripts
// in: the path with every non-alphanumeric replaced by '-'.
func claudeProjectName(cwd string) string { return claudeProjectRE.ReplaceAllString(cwd, "-") }

// locateCodex reads the rollouts whose session_meta cwd is the session's
// worktree or under it, from the days the session ran.
func locateCodex(ctx context.Context, home string, env map[string]string, sess *db.Session) (Trace, error) {
	out := Trace{Harness: "codex"}
	codexHome := harness.CodexStateHome(home, env)
	if codexHome == "" || sess.WorktreePath == "" || sess.StartedAt == nil {
		return out, nil
	}
	start := time.Unix(*sess.StartedAt, 0).Add(-24 * time.Hour)
	end := time.Now().Add(24 * time.Hour)
	if sess.StoppedAt != nil && *sess.StoppedAt >= *sess.StartedAt {
		end = time.Unix(*sess.StoppedAt, 0).Add(24 * time.Hour)
	}
	if end.Sub(start) > maxCodexDays*24*time.Hour {
		out.Truncated = true
		start = end.Add(-maxCodexDays * 24 * time.Hour)
	}
	wt := filepath.Clean(sess.WorktreePath)
	scanned := 0
	for day := start.UTC().Truncate(24 * time.Hour); !day.After(end); day = day.Add(24 * time.Hour) {
		dir := filepath.Join(codexHome, "sessions", day.Format("2006"), day.Format("01"), day.Format("02"))
		files, _ := filepath.Glob(filepath.Join(dir, "rollout-*.jsonl"))
		slices.Sort(files)
		for _, f := range files {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			if scanned >= maxCodexScan || len(out.Sources) >= maxSessionFiles {
				out.Truncated = true
				return out, nil
			}
			scanned++
			if fi, err := os.Lstat(f); err != nil || !fi.Mode().IsRegular() {
				continue
			}
			_, dir := harness.CodexRolloutHeader(f)
			if dir == "" {
				continue
			}
			cwd := filepath.Clean(dir)
			if cwd != wt && !strings.HasPrefix(cwd, wt+string(filepath.Separator)) {
				continue
			}
			t, err := ReadCodex(f)
			if err != nil {
				return out, err
			}
			out.Merge(t)
		}
	}
	return out, nil
}

func newestFirst(files []string, n int) []string {
	type fm struct {
		path string
		mod  time.Time
	}
	var all []fm
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil && fi.Mode().IsRegular() {
			all = append(all, fm{f, fi.ModTime()})
		}
	}
	slices.SortFunc(all, func(a, b fm) int { return b.mod.Compare(a.mod) })
	if len(all) > n {
		all = all[:n]
	}
	out := make([]string, len(all))
	for i, f := range all {
		out[i] = f.path
	}
	slices.Sort(out)
	return out
}

func notesFor(b *db.Board, slug string) []board.Note {
	root := filesync.Root(b)
	if root == "" {
		return nil
	}
	fs, err := board.Open(root)
	if err != nil {
		return nil
	}
	t, err := fs.Get(slug)
	if err != nil {
		return nil
	}
	return t.Notes
}

var (
	// autoReviewChangesRE is an auto-review round that sent work back.
	autoReviewChangesRE = regexp.MustCompile(`(?i)^Auto-review \(round \d+\):\s*CHANGES NEEDED\b`)
	// directorSendBackRE is a director note sending work back to its worker.
	directorSendBackRE = regexp.MustCompile(`(?i)\b(sen[dt]|sending)( it| this| the work)? back\b|\bback to (the )?worker\b|\bchanges needed\b|\breopen(ed|ing)?\b`)
	// noteConflictRE is a note reporting a merge or rebase conflict.
	noteConflictRE = regexp.MustCompile(`(?i)\b(merge|rebase|rebasing|cherry.pick)\b.{0,60}\bconflict(s|ed|ing)?\b|\bconflicts? (during|while|on) (the )?(merge|rebase|rebasing)\b`)
	// landedRE starts the note the server writes when it lands a branch.
	landedRE = regexp.MustCompile(`^Landed(?: \S+)? onto \S+`)
	// hexRE validates a SHA before it reaches git.
	hexRE = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
)

// IsDirectorSendBack reports whether a ticket note reads as the director
// sending work back to its worker. Insights uses the same rule so its review
// churn counts agree with friction signals.
func IsDirectorSendBack(author, text string) bool {
	return strings.EqualFold(strings.TrimSpace(author), "director") &&
		directorSendBackRE.MatchString(strings.TrimSpace(text))
}

// NoteContext reads send-backs, conflicts and the landed diff size from a
// ticket's notes. repo, when set, is where landed commits are measured.
func NoteContext(ctx context.Context, notes []board.Note, repo string) Context {
	var c Context
	var landed []string

	for i, n := range notes {
		ref := "note:" + strconv.Itoa(i+1)
		text := strings.TrimSpace(n.Text)
		switch {
		case autoReviewChangesRE.MatchString(text):
			c.SendBacks.add(ref)
		case IsDirectorSendBack(n.Author, text):
			c.SendBacks.add(ref)
		}
		if landedRE.MatchString(text) {
			c.DiffRef = ref
			for _, sha := range board.LandedCommits(text) {
				if !slices.Contains(landed, sha) {
					landed = append(landed, sha)
				}
			}
		} else if noteConflictRE.MatchString(text) {
			c.NoteConflicts.add(ref)
		}
	}
	if repo != "" && len(landed) > 0 {
		c.DiffLines = landedDiffLines(ctx, repo, landed)
	}
	return c
}

// landedDiffLines sums lines added and removed by the landed commits.
func landedDiffLines(ctx context.Context, repo string, shas []string) int {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	if len(shas) > maxLandedSHAs {
		return 0
	}
	args := []string{"-C", repo, "show", "--no-ext-diff", "--no-textconv", "--numstat", "--format=", "--end-of-options"}
	for _, s := range shas {
		if hexRE.MatchString(s) {
			args = append(args, s)
		}
	}
	out, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		return 0
	}
	total := 0
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 3 {
			continue
		}
		add, _ := strconv.Atoi(f[0])
		del, _ := strconv.Atoi(f[1])
		total += add + del
	}
	return total
}

func sessionWall(s *db.Session) time.Duration {
	if s.StartedAt == nil || s.StoppedAt == nil || *s.StoppedAt <= *s.StartedAt {
		return 0
	}
	return time.Duration(*s.StoppedAt-*s.StartedAt) * time.Second
}

// medianWall is the median run time of the board's other sessions in the
// same task category over medianWindow, or 0 with fewer than medianMin.
func (a *Analyzer) medianWall(ctx context.Context, boardID int64, sess *db.Session) time.Duration {
	ds, err := a.Store.SessionDurations(ctx, boardID, sess.TaskCategory, time.Unix(*sess.StartedAt, 0).Add(-medianWindow), sess.ID)
	if err != nil || len(ds) < medianMin {
		return 0
	}
	slices.Sort(ds)
	m := ds[len(ds)/2]
	if len(ds)%2 == 0 {
		m = (ds[len(ds)/2-1] + ds[len(ds)/2]) / 2
	}
	return time.Duration(m) * time.Second
}
