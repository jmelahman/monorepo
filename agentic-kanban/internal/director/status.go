package director

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/sandbox"
)

// Stop stops the board's director and turns it off, so it stays off until
// started, even across restarts.
func (d *Director) Stop(ctx context.Context, boardID int64) (*Status, error) {
	d.life.Lock()
	defer d.life.Unlock()
	return d.stopLocked(ctx, boardID, false)
}

// stopLocked stops the board's director and its staff. keepEnabled leaves the
// board's Enabled flag as it was, for operations that only restart it or
// pause everything.
func (d *Director) stopLocked(ctx context.Context, boardID int64, keepEnabled bool) (*Status, error) {
	st := d.load(boardID)
	d.findAgy(boardID, &st)
	d.notices.Clear(boardID)
	d.cfg.Sessions.StopAgent(ctx, ptyID(boardID))
	d.finishCodex(boardID, &st)
	d.mu.Lock()
	delete(d.sbs, boardID)
	d.mu.Unlock()
	d.reconcileStaff(ctx, boardID, nil, &st)
	if !keepEnabled {
		st.Enabled = false
	}
	if err := d.save(boardID, st); err != nil {
		return nil, err
	}
	return d.published(ctx, boardID)
}

// Status reports on the board's director.
func (d *Director) Status(ctx context.Context, boardID int64) (*Status, error) {
	saved := d.load(boardID)
	saved.Agent = saved.agent()
	st := &Status{BoardID: boardID, State: saved, Running: d.cfg.Sessions.AgentRunning(ptyID(boardID))}
	st.Disk = d.diskStatus()
	if n, oldest := d.notices.PendingStats(boardID); n > 0 {
		st.PendingNotices = n
		st.OldestNoticeAge = time.Since(oldest).Seconds()
	}
	_, root, fb, err := d.open(ctx, boardID)
	if err != nil {
		return st, nil //nolint:nilerr // a board without files has a director that can't start, not a broken status
	}
	st.Root = root
	st.Limits = fb.Limits()
	if path := d.transcript(boardID, st.State); path != "" {
		// Antigravity's SQLite writes land in the -wal file first.
		for _, p := range []string{path, path + "-wal"} {
			if fi, err := os.Stat(p); err == nil && (st.LastActive == nil || fi.ModTime().After(*st.LastActive)) {
				at := fi.ModTime().UTC()
				st.LastActive = &at
			}
		}
	}
	_, err = os.Stat(filepath.Join(root, Brief))
	st.Brief = err == nil
	return st, nil
}

// Sandbox returns the running director's sandbox, for the jobs it submits.
func (d *Director) Sandbox(boardID int64) *sandbox.Sandbox {
	if !d.cfg.Sessions.AgentRunning(ptyID(boardID)) {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sbs[boardID]
}

// SandboxFor is the sandbox a director job for the board runs in: the board's
// own director's, or, when that isn't running, that of the repo-root director
// running the board as one of its projects. Nil when neither runs.
func (d *Director) SandboxFor(ctx context.Context, boardID int64) *sandbox.Sandbox {
	if sb := d.Sandbox(boardID); sb != nil {
		return sb
	}
	b, err := d.cfg.Store.GetBoard(ctx, boardID)
	if err != nil || b.ProjectDir == "" {
		return nil
	}
	all, err := d.cfg.Store.ListBoards(ctx)
	if err != nil {
		return nil
	}
	for _, o := range all {
		if o.RepoPath == b.RepoPath && o.ProjectDir == "" && o.Kind == "" {
			return d.Sandbox(o.ID)
		}
	}
	return nil
}

// RunningFor reports whether the board's own director or its repo-root
// director is currently running.
func (d *Director) RunningFor(ctx context.Context, boardID int64) bool {
	if d.cfg.Sessions.AgentRunning(ptyID(boardID)) {
		return true
	}
	b, err := d.cfg.Store.GetBoard(ctx, boardID)
	if err != nil || b.ProjectDir == "" {
		return false
	}
	all, err := d.cfg.Store.ListBoards(ctx)
	if err != nil {
		return false
	}
	for _, o := range all {
		if o.RepoPath == b.RepoPath && o.ProjectDir == "" && o.Kind == "" {
			return d.cfg.Sessions.AgentRunning(ptyID(o.ID))
		}
	}
	return false
}

// Limits returns the board's director limits from its board.json.
func (d *Director) Limits(ctx context.Context, boardID int64) board.Director {
	_, _, fb, err := d.open(ctx, boardID)
	if err != nil {
		return (*board.Board)(nil).Limits()
	}
	return fb.Limits()
}

func (d *Director) open(ctx context.Context, boardID int64) (*db.Board, string, *board.Board, error) {
	b, err := d.cfg.Store.GetBoard(ctx, boardID)
	if err != nil {
		return nil, "", nil, err
	}
	root := filesync.Root(b)
	if root == "" {
		return nil, "", nil, fmt.Errorf("board %q has no repo checkout for its files", b.Slug)
	}
	fs, err := board.Open(root)
	if err != nil {
		return nil, "", nil, err
	}
	fb, err := fs.Board()
	if err != nil {
		return nil, "", nil, err
	}
	return b, root, &fb, nil
}

func (d *Director) published(ctx context.Context, boardID int64) (*Status, error) {
	st, err := d.Status(ctx, boardID)
	if err == nil && d.cfg.Bus != nil {
		d.cfg.Bus.Publish(boardID, EventType, st)
	}
	return st, err
}

func (d *Director) statePath(boardID int64) string {
	return filepath.Join(d.cfg.StateDir, strconv.FormatInt(boardID, 10)+".json")
}

// Keep the local rollout path out of API status responses.
type savedState struct {
	State
	CodexPath string `json:"codex_path,omitempty"`
}

func (d *Director) load(boardID int64) State {
	var st savedState
	if data, err := os.ReadFile(d.statePath(boardID)); err == nil {
		_ = json.Unmarshal(data, &st)
	}
	st.codexPath = st.CodexPath
	return st.State
}

func (d *Director) save(boardID int64, st State) error {
	if err := os.MkdirAll(d.cfg.StateDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(savedState{State: st, CodexPath: st.codexPath}, "", "  ")
	if err != nil {
		return err
	}
	tmp := d.statePath(boardID) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, d.statePath(boardID)); err != nil {
		return err
	}
	d.logConversations(boardID, st)
	return nil
}

// logConversations keeps the ids of the director's and staff's conversations in
// the database, where their tokens are counted from: the state holds only the
// latest of each.
func (d *Director) logConversations(boardID int64, st State) {
	if d.cfg.Store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	add := func(role, name, harnessID, id string) {
		if id == "" {
			return
		}
		if err := d.cfg.Store.AddAgentConversation(ctx, db.AgentConversation{
			BoardID: boardID, Role: role, Name: name, Harness: harnessID, Conversation: id,
		}); err != nil {
			log.Printf("director: board %d: log conversation: %v", boardID, err)
		}
	}
	add(db.UsageDirector, "", "claude", st.ClaudeSessionID)
	add(db.UsageDirector, "", "agy", st.AgyConversationID)
	add(db.UsageDirector, "", "opencode", st.OpencodeSessionID)
	add(db.UsageDirector, "", "codex", st.CodexSessionID)
	for name, s := range st.Staff {
		add(db.UsageStaff, name, "claude", s.ClaudeSessionID)
		add(db.UsageStaff, name, "agy", s.AgyConversationID)
		add(db.UsageStaff, name, "opencode", s.OpencodeSessionID)
	}
}

// LogConversations logs the conversations that every board's saved state names.
func (d *Director) LogConversations(ctx context.Context) {
	boards, err := d.cfg.Store.ListBoards(ctx)
	if err != nil {
		log.Printf("director: list boards: %v", err)
		return
	}
	for _, b := range boards {
		d.logConversations(b.ID, d.load(b.ID))
	}
}

// projects are the other boards a repo-root board's director runs: those on
// the same repo under a project directory, as in a monorepo. It returns them
// with the board directories its sandbox may write. A board under a project
// directory runs only itself.
func (d *Director) projects(ctx context.Context, b *db.Board) ([]db.Board, []string) {
	if b.ProjectDir != "" || b.RepoPath == "" {
		return nil, nil
	}
	all, err := d.cfg.Store.ListBoards(ctx)
	if err != nil {
		log.Printf("director: board %d: list boards: %v", b.ID, err)
		return nil, nil
	}
	var out []db.Board
	var dirs []string
	for _, o := range all {
		if o.ID == b.ID || o.RepoPath != b.RepoPath || o.ProjectDir == "" {
			continue
		}
		root := filesync.Root(&o)
		if root == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, board.Dir)); err != nil {
			continue
		}
		out = append(out, o)
		dirs = append(dirs, filepath.Join(root, board.Dir))
	}
	return out, dirs
}

// projectsNote tells a director which project boards it runs besides its own,
// in its start prompt.
func projectsNote(projects []db.Board) string {
	if len(projects) == 0 {
		return ""
	}
	parts := make([]string, len(projects))
	for i, p := range projects {
		parts[i] = fmt.Sprintf("%s (board %d, %s/.board/)", p.ProjectDir, p.ID, p.ProjectDir)
	}
	return "You also direct these projects' boards: " + strings.Join(parts, ", ") +
		". Read each one's brief and board too; see \"Projects\" in your skill."
}
