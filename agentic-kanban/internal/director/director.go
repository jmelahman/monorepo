// Package director runs each board's director: a Claude Code agent the
// server starts at the board's checkout that keeps the board moving. It
// turns goals into tickets, hands them to worker sessions, runs jobs,
// reviews what comes back and asks the user only for decisions. Its whole
// interface is the kanban CLI and the board's files, so it needs nothing
// Claude-specific beyond how it's launched. See internal/skills/director.
//
// It runs in a sandbox that may write only .board/, and stops when paused.
// Whether each board's director is on survives restarts, in the state dir.
package director

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/eventbus"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/skills"
)

// Actor is the name the director's changes go under in a ticket's history.
const Actor = "director"

// EventType is the event bus type published when a director starts or stops.
const EventType = "director_updated"

// Brief is the project's charter for its director, under the board root.
const Brief = board.Dir + "/director.md"

// ErrNotRunning is returned when a board's director isn't running.
var ErrNotRunning = errors.New("the director isn't running")

// The director's allowed tools: the kanban CLI and reading the project and
// its history. A board adds its own in board.json's director.allowed_tools.
var baseTools = []string{
	"Bash(kanban:*)",
	"Bash(git log:*)",
	"Bash(git show:*)",
	"Bash(git diff:*)",
	"Bash(git status:*)",
	"Read", "Glob", "Grep",
}

const (
	startPrompt  = "You are this board's director. Read " + Brief + " and the board, then run your loop."
	resumePrompt = "You were restarted. Reread the board, since things may have changed, then carry on with your loop."
)

// Config wires a Director to the server.
type Config struct {
	Store    *db.Store
	Sessions *session.Manager
	Bus      eventbus.Publisher
	// StateDir keeps each board's director state across restarts.
	StateDir string
	// APIBase is the server URL the director's CLI calls.
	APIBase string
}

// State is what the server remembers about a board's director.
type State struct {
	// Enabled means it should be running: it's started again after a
	// server restart unless Paused.
	Enabled bool `json:"enabled"`
	Paused  bool `json:"paused"`
	// ClaudeSessionID is the director's conversation, resumed on restart.
	ClaudeSessionID string `json:"claude_session_id,omitempty"`
}

// Status is a board's director as the API shows it.
type Status struct {
	BoardID int64 `json:"board_id"`
	State
	Running bool   `json:"running"`
	Root    string `json:"root,omitempty"`
	// Brief reports whether the project has written .board/director.md.
	Brief  bool           `json:"brief"`
	Limits board.Director `json:"limits"`
	// LastActive is when its conversation last changed: recent while it
	// works, older while it waits for the board to change.
	LastActive *time.Time `json:"last_active,omitempty"`
}

// Director starts, stops and talks to the boards' directors.
type Director struct {
	cfg Config

	mu  sync.Mutex
	sbs map[int64]*sandbox.Sandbox

	// life holds a start or stop from its check to its saved state, so two
	// at once can't both start the director.
	life sync.Mutex
}

// New returns a Director. Call Restore to start the directors that were on.
func New(cfg Config) *Director {
	return &Director{cfg: cfg, sbs: map[int64]*sandbox.Sandbox{}}
}

// ptyID keys a director's agent among the session manager's PTYs, which
// sessions key by their positive ids.
func ptyID(boardID int64) int64 { return -boardID }

// Restore starts every director that was on and not paused when the server
// last stopped.
func (d *Director) Restore(ctx context.Context) {
	entries, err := os.ReadDir(d.cfg.StateDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		id, err := strconv.ParseInt(trimExt(e.Name()), 10, 64)
		if err != nil {
			continue
		}
		if st := d.load(id); st.Enabled && !st.Paused {
			if _, err := d.Start(ctx, id); err != nil {
				log.Printf("director: board %d: %v", id, err)
			}
		}
	}
}

// Start starts the board's director, or resumes it if paused. Starting one
// that's running only marks it on.
func (d *Director) Start(ctx context.Context, boardID int64) (*Status, error) {
	d.life.Lock()
	defer d.life.Unlock()
	b, root, fb, err := d.open(ctx, boardID)
	if err != nil {
		return nil, err
	}
	st := d.load(boardID)
	if !d.cfg.Sessions.AgentRunning(ptyID(boardID)) {
		h := harness.Resolve(b.RepoPath)
		if h.ID != "claude" {
			return nil, fmt.Errorf("the director runs on Claude Code, but this board's harness is %q", h.ID)
		}
		cmd, err := d.command(h, &st, fb)
		if err != nil {
			return nil, err
		}
		spec := d.cfg.Sessions.StandaloneSpec(ctx, b, root, []string{filepath.Join(root, board.Dir)}, map[string]string{
			"KANBAN_BOARD_ID": strconv.FormatInt(boardID, 10),
			"KANBAN_API_URL":  d.cfg.APIBase,
			"KANBAN_ACTOR":    Actor,
		})
		if _, set := spec.Env["CLAUDE_CODE_EXPERIMENTAL_CODE_MODE"]; !set {
			spec.Env["CLAUDE_CODE_EXPERIMENTAL_CODE_MODE"] = "1"
		}
		if !spec.Direct {
			if err := sandbox.Available(); err != nil {
				return nil, err
			}
		}
		sb := &sandbox.Sandbox{ID: fmt.Sprintf("director-%d", boardID), Spec: spec}
		if _, err := d.cfg.Sessions.StartStandalone(ptyID(boardID), sb, h.ID, cmd, root); err != nil {
			return nil, fmt.Errorf("start the director: %w", err)
		}
		d.mu.Lock()
		d.sbs[boardID] = sb
		d.mu.Unlock()
	}
	st.Enabled, st.Paused = true, false
	if err := d.save(boardID, st); err != nil {
		return nil, err
	}
	return d.published(ctx, boardID)
}

// command is the director's argv: Claude Code with the director skill as
// its system prompt, resuming its conversation when there is one.
func (d *Director) command(h harness.Harness, st *State, fb *board.Board) ([]string, error) {
	brief, err := skills.Body("director")
	if err != nil {
		return nil, err
	}
	cmd := append([]string(nil), h.PTYCommand...)
	if st.ClaudeSessionID != "" && harness.ClaudeTranscript(st.ClaudeSessionID) != "" {
		cmd = append(cmd, resumePrompt, "--resume", st.ClaudeSessionID)
	} else {
		st.ClaudeSessionID = newUUID()
		cmd = append(cmd, startPrompt, "--session-id", st.ClaudeSessionID)
	}
	cmd = append(cmd, "--append-system-prompt", brief, "--allowedTools")
	cmd = append(cmd, baseTools...)
	return append(cmd, fb.Limits().AllowedTools...), nil
}

// Stop stops the board's director. Pausing keeps it on, to be resumed;
// otherwise it stays off until started, even across restarts.
func (d *Director) Stop(ctx context.Context, boardID int64, pause bool) (*Status, error) {
	d.life.Lock()
	defer d.life.Unlock()
	d.cfg.Sessions.StopAgent(ctx, ptyID(boardID))
	d.mu.Lock()
	delete(d.sbs, boardID)
	d.mu.Unlock()
	st := d.load(boardID)
	if pause {
		st.Paused = st.Enabled
	} else {
		st.Enabled, st.Paused = false, false
	}
	if err := d.save(boardID, st); err != nil {
		return nil, err
	}
	return d.published(ctx, boardID)
}

// Status reports on the board's director.
func (d *Director) Status(ctx context.Context, boardID int64) (*Status, error) {
	st := &Status{BoardID: boardID, State: d.load(boardID), Running: d.cfg.Sessions.AgentRunning(ptyID(boardID))}
	_, root, fb, err := d.open(ctx, boardID)
	if err != nil {
		return st, nil //nolint:nilerr // a board without files has a director that can't start, not a broken status
	}
	st.Root = root
	st.Limits = fb.Limits()
	if path := harness.ClaudeTranscript(st.ClaudeSessionID); path != "" {
		if fi, err := os.Stat(path); err == nil {
			at := fi.ModTime().UTC()
			st.LastActive = &at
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

// Limits returns the board's director limits from its board.json.
func (d *Director) Limits(ctx context.Context, boardID int64) board.Director {
	_, _, fb, err := d.open(ctx, boardID)
	if err != nil {
		return (*board.Board)(nil).Limits()
	}
	return fb.Limits()
}

// Send types a message to the director, as the user would in its pane.
func (d *Director) Send(boardID int64, text string) error {
	if err := d.cfg.Sessions.SendAgent(ptyID(boardID), text); err != nil {
		if errors.Is(err, session.ErrAgentNotRunning) {
			return ErrNotRunning
		}
		return err
	}
	return nil
}

// Screen returns what the director's terminal has shown lately.
func (d *Director) Screen(boardID int64) ([]byte, error) {
	return d.cfg.Sessions.AgentScreen(ptyID(boardID))
}

// Log returns the last n messages of the director's conversation.
func (d *Director) Log(boardID int64, n int) ([]harness.Turn, error) {
	path := harness.ClaudeTranscript(d.load(boardID).ClaudeSessionID)
	if path == "" {
		return []harness.Turn{}, nil
	}
	turns, err := harness.ClaudeTail(path, n)
	if err != nil {
		return nil, err
	}
	// The prompts the server starts it with aren't the user's words.
	return slices.DeleteFunc(turns, func(t harness.Turn) bool {
		return t.Role == "user" && (t.Text == startPrompt || t.Text == resumePrompt)
	}), nil
}

// Attach connects a browser terminal to the running director.
func (d *Director) Attach(boardID int64, w http.ResponseWriter, r *http.Request) error {
	sb := d.Sandbox(boardID)
	if sb == nil {
		http.Error(w, ErrNotRunning.Error(), http.StatusConflict)
		return ErrNotRunning
	}
	return d.cfg.Sessions.AttachStandalone(ptyID(boardID), sb, w, r)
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

func (d *Director) load(boardID int64) State {
	var st State
	if data, err := os.ReadFile(d.statePath(boardID)); err == nil {
		_ = json.Unmarshal(data, &st)
	}
	return st
}

func (d *Director) save(boardID int64, st State) error {
	if err := os.MkdirAll(d.cfg.StateDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := d.statePath(boardID) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, d.statePath(boardID))
}

func trimExt(name string) string { return name[:len(name)-len(filepath.Ext(name))] }

// newUUID returns a random version 4 UUID, the form Claude Code's
// --session-id takes.
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
