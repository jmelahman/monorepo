// Package director runs each board's director: an agent session the server
// starts at the board's checkout when the user explicitly starts it. Depending
// on board.json's director.mode, it runs either in interactive mode (the
// default: waits for instructions before starting workers or jobs) or in
// operator mode (keeps worker slots filled from Ready, runs a background wait
// loop, reviews and lands finished work). Its whole interface is the kanban
// CLI and the board's files. See internal/skills/director and
// internal/skills/director-operator.
//
// It runs in a sandbox that may write only .board/. When the server launches,
// Autostart resumes the directors that were on before a restart or redeploy,
// unless board.json sets director.autostart to false; it never starts one
// that wasn't running.
package director

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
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
	"github.com/jmelahman/kanban/internal/systemone"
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

// leanBuiltinTools are the only built-in Claude Code tools the director uses
// when lean_context is on: Bash for kanban and git, reading files, and REPL
// for Code Mode. Delegation runs through kanban, not Claude subagents.
var leanBuiltinTools = []string{"Bash", "Read", "Grep", "Glob", "REPL"}

// leanClaudeSettings builds the --settings JSON for lean mode: bundled skills
// are disabled, and every plugin enabled in the user's or project's Claude
// Code settings is turned off. Claude Code's setting sources stay enabled so
// the user's model, effort, env (auto-memory, 1M context), permissions and
// autoMode still apply. Missing or unparseable settings files are ignored.
func leanClaudeSettings(root string) string {
	plugins := map[string]bool{}
	paths := []string{}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		paths = append(paths, filepath.Join(home, ".claude", "settings.json"))
	}
	if root != "" {
		paths = append(paths,
			filepath.Join(root, ".claude", "settings.json"),
			filepath.Join(root, ".claude", "settings.local.json"),
		)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var doc struct {
			EnabledPlugins map[string]json.RawMessage `json:"enabledPlugins"`
		}
		if json.Unmarshal(data, &doc) != nil {
			continue
		}
		for id, raw := range doc.EnabledPlugins {
			var enabled bool
			if json.Unmarshal(raw, &enabled) == nil && enabled {
				plugins[id] = false
			}
		}
	}
	out, err := json.Marshal(struct {
		DisableBundledSkills bool            `json:"disableBundledSkills"`
		EnabledPlugins       map[string]bool `json:"enabledPlugins"`
	}{DisableBundledSkills: true, EnabledPlugins: plugins})
	if err != nil {
		return `{"disableBundledSkills":true}`
	}
	return string(out)
}

const (
	startPrompt = "You are this board's director. Read " + Brief + " (if present) and the current board state, then wait for the user's instructions. Do not start worker sessions, submit jobs, or run a background wait loop unless the user explicitly asks you to."

	operatorStartPrompt  = "You are this board's director in operator mode. Read " + Brief + " (if present) and the current board state, and fill open worker slots from Ready. The server will notify you here as workers finish or wait for input."
	operatorResumePrompt = "The kanban server restarted; carry on."
)

// Handover limits keep the fresh conversation's seed short when a resumed
// Antigravity, Codex or OpenCode conversation reaches autocompact_tokens.
const (
	handoverMaxTurns  = 12
	handoverTurnRunes = 1500
	handoverMaxRunes  = 6000
)

func isServerPrompt(text string) bool {
	for _, p := range []string{startPrompt, operatorStartPrompt, operatorResumePrompt} {
		// Harnesses without a system-prompt flag get the skill body ahead of
		// the start prompt, separated by a blank line.
		if strings.HasPrefix(text, p) || strings.Contains(text, "\n\n"+p) {
			return true
		}
	}
	if strings.Contains(text, " staff agent. Read ") && strings.Contains(text, "wait for messages") {
		return true
	}
	return false
}

// Config wires a Director to the server.
type Config struct {
	Store    *db.Store
	Sessions *session.Manager
	// AgentIO overrides Sessions for notice-queue PTY checks and sends;
	// nil uses Sessions.
	AgentIO AgentIO
	// Decision optionally ranks pending worker notices by how much the
	// director needs to see them now. Nil keeps arrival order.
	Decision systemone.Asker
	// CheckinProgressing is [decision].checkin_progressing_threshold: the
	// probability at or above which a check-in counts a long-running worker
	// as progressing. Nil uses kanbantoml.DefaultCheckinProgressingThreshold.
	CheckinProgressing *float64
	// CapacityAlerts is [decision].capacity_alerts_enabled. Nil enables alerts.
	CapacityAlerts *bool
	// IdleCapacityCooldown and ReadyStallAfter come from [decision].
	// Nil uses the default; zero disables the corresponding warning.
	IdleCapacityCooldown *time.Duration
	ReadyStallAfter      *time.Duration
	Bus                  eventbus.Publisher
	// StateDir keeps each board's director state across restarts.
	StateDir string
	// APIBase is the server URL the director's CLI calls.
	APIBase string
}

// State is what the server remembers about a board's director.
type State struct {
	// Enabled means it should be running: it's started again after a
	// server restart, unless everything is paused.
	Enabled bool `json:"enabled"`
	// Agent is the harness the director runs on: "agy" (the default),
	// "claude", "codex" or "opencode". Its state is all files, so any of them can
	// pick up from another.
	Agent string `json:"agent,omitempty"`
	// ClaudeSessionID is the director's conversation, resumed on restart.
	ClaudeSessionID string `json:"claude_session_id,omitempty"`
	// AgyConversationID is its Antigravity conversation, once found.
	AgyConversationID string `json:"agy_conversation_id,omitempty"`
	// OpencodeSessionID is its OpenCode session, resumed on restart.
	OpencodeSessionID string `json:"opencode_session_id,omitempty"`
	CodexSessionID    string `json:"codex_session_id,omitempty"`
	codexPath         string
	// Staff holds each staff agent's conversation ids, keyed by its name.
	Staff map[string]StaffState `json:"staff,omitempty"`
}

// StaffState is what the server remembers about one staff agent.
type StaffState struct {
	ClaudeSessionID   string `json:"claude_session_id,omitempty"`
	AgyConversationID string `json:"agy_conversation_id,omitempty"`
	OpencodeSessionID string `json:"opencode_session_id,omitempty"`
}

// Agents are the harnesses a director can run on.
var Agents = []string{"agy", "claude", "opencode", "codex"}

// agent is the harness the director runs on.
func (s State) agent() string {
	if s.Agent == "" {
		return "agy"
	}
	return s.Agent
}

// agyStart is a new Antigravity conversation not yet found on disk: the
// ids saved before it started, and when.
type agyStart struct {
	before    map[string]bool
	since     time.Time
	stateHome string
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
	// PendingNotices counts worker notices queued for this director and not
	// yet typed into it; OldestNoticeAge is how long, in seconds, the oldest
	// has waited. A count that stays up with a growing age is a stall.
	PendingNotices  int     `json:"pending_notices"`
	OldestNoticeAge float64 `json:"oldest_notice_age_seconds,omitempty"`
}

// Director starts, stops and talks to the boards' directors.
type Director struct {
	cfg      Config
	notices  *noticeQueue
	checkins *checkinTracker

	mu        sync.Mutex
	sbs       map[int64]*sandbox.Sandbox
	agy       map[int64]agyStart
	staff     map[staffKey]staffRun
	nextStaff int // protected by life

	// life holds a start or stop from its check to its saved state, so two
	// at once can't both start the director, and serializes global pauses.
	life  sync.Mutex
	codex map[int64]*codexStart // protected by life

	pauseMu sync.RWMutex
	paused  bool
}

// New returns a Director. Call Autostart to start the directors that were on.
func New(cfg Config) *Director {
	io := cfg.AgentIO
	if io == nil && cfg.Sessions != nil {
		io = cfg.Sessions
	}
	notices := newNoticeQueue(io)
	notices.decision = systemone.Record(cfg.Decision, systemone.SiteNoticeAttention, cfg.Store)
	d := &Director{
		cfg:      cfg,
		codex:    make(map[int64]*codexStart),
		notices:  notices,
		checkins: newCheckinTracker(),
		sbs:      map[int64]*sandbox.Sandbox{},
		agy:      map[int64]agyStart{},
		staff:    map[staffKey]staffRun{},
	}
	d.paused = readPaused(cfg.StateDir)
	return d
}

// ptyID keys a director's agent among the session manager's PTYs, which
// sessions key by their positive ids.
func ptyID(boardID int64) int64 { return -boardID }

// Start starts the board's director. Starting one that's running only marks it
// on. While everything is paused, starts are refused.
func (d *Director) Start(ctx context.Context, boardID int64) (*Status, error) {
	d.life.Lock()
	defer d.life.Unlock()
	return d.startLocked(ctx, boardID)
}

func (d *Director) startLocked(ctx context.Context, boardID int64) (*Status, error) {
	if d.Paused() {
		return nil, ErrPaused
	}
	b, root, fb, err := d.open(ctx, boardID)
	if err != nil {
		return nil, err
	}
	st := d.load(boardID)
	if !d.cfg.Sessions.AgentRunning(ptyID(boardID)) {
		h := harness.Get(st.agent())
		d.findAgy(boardID, &st)
		projects, dirs := d.projects(ctx, b)
		env := map[string]string{
			"KANBAN_BOARD_ID": strconv.FormatInt(boardID, 10),
			"KANBAN_API_URL":  d.cfg.APIBase,
			"KANBAN_ACTOR":    Actor,
		}
		if len(projects) > 0 {
			ids := make([]string, len(projects))
			for i, p := range projects {
				ids[i] = strconv.FormatInt(p.ID, 10)
			}
			env["KANBAN_PROJECT_BOARDS"] = strings.Join(ids, ",")
		}
		// The bind of .board/ is lost if the host recreates the directory;
		// `kanban files` then writes through the server. See REGRESSIONS.md:
		// "A bind of a directory git can recreate goes read-only".
		spec, err := d.cfg.Sessions.StandaloneSpec(ctx, b, root, append([]string{filepath.Join(root, board.Dir)}, dirs...), env, fmt.Sprintf("director-%d", boardID))
		if err != nil {
			return nil, fmt.Errorf("start the director: %w", err)
		}
		d.finishCodex(boardID, &st)
		home := harness.CodexStateHome(spec.StateHome, spec.Env)
		if h.ID == "codex" {
			h.PTYCommand = h.CommandWithModel(h.PTYCommand, harness.DirectorModelForFrom(b.RepoPath, root, h.ID))
			if !codexPathUnderHome(home, st.codexPath) {
				st.codexPath = ""
			}
		}
		plan, err := d.commandPlan(h, &st, fb, projects, root, spec.StateHome, spec.Env)
		if err != nil {
			return nil, err
		}
		cmd := plan.argv
		if _, set := spec.Env["CLAUDE_CODE_EXPERIMENTAL_CODE_MODE"]; !set && h.ID == "claude" {
			spec.Env["CLAUDE_CODE_EXPERIMENTAL_CODE_MODE"] = "1"
		}
		if !spec.Direct {
			if err := sandbox.Available(); err != nil {
				return nil, err
			}
		}
		sb := &sandbox.Sandbox{ID: fmt.Sprintf("director-%d", boardID), Spec: spec}
		if h.ID == "agy" && st.AgyConversationID == "" {
			d.mu.Lock()
			d.agy[boardID] = agyStart{before: harness.AgyIDsFor(spec.StateHome), since: time.Now().Add(-time.Second), stateHome: spec.StateHome}
			d.mu.Unlock()
		}
		cmd, err = harness.ResolveCommand(cmd)
		if err != nil {
			return nil, fmt.Errorf("start the director: %w", err)
		}
		sb, cmd, err = session.ConfigureAgent(sb, h.ID, cmd, root, fb.Limits())
		if err != nil {
			return nil, fmt.Errorf("start the director: %w", err)
		}
		var pending *codexStart
		if h.ID == "codex" && st.CodexSessionID == "" && home != "" {
			pending = &codexStart{home: home, cwd: root, before: harness.CodexRollouts(home), since: time.Now().Add(-time.Second)}
		}
		if _, err := d.cfg.Sessions.StartStandalone(ptyID(boardID), sb, h.ID, cmd, root); err != nil {
			return nil, fmt.Errorf("start the director: %w", err)
		}
		d.mu.Lock()
		d.sbs[boardID] = sb
		d.mu.Unlock()
		if pending != nil {
			d.codex[boardID] = pending
			go d.watchCodex(boardID, pending)
		}
	}
	if err := d.startStaff(ctx, boardID, b, root, fb, &st); err != nil {
		return nil, err
	}
	st.Enabled = true
	if err := d.save(boardID, st); err != nil {
		return nil, err
	}
	return d.published(ctx, boardID)
}

// command is the director's argv, resuming its conversation when there is
// one: Claude Code with the director skill as its system prompt and its
// allowed tools, or Antigravity/Codex/OpenCode with the skill ahead of their
// first prompt. Their permissions are approved
// with their permissive flags; the sandbox still lets them write only the
// board.
func (d *Director) command(h harness.Harness, st *State, fb *board.Board, projects []db.Board) ([]string, error) {
	plan, err := d.commandPlan(h, st, fb, projects, "", "", nil)
	return plan.argv, err
}

// commandPlan is the director's command line.
type commandPlan struct {
	argv []string
}

func (d *Director) commandPlan(h harness.Harness, st *State, fb *board.Board, projects []db.Board, root, stateHome string, stateEnv map[string]string) (commandPlan, error) {
	limits := fb.Limits()
	skillName := "director"
	start, resume := startPrompt, ""
	if limits.Mode == board.ModeOperator {
		skillName = "director-operator"
		start, resume = operatorStartPrompt, operatorResumePrompt
	}
	brief, err := skills.Body(skillName)
	if err != nil {
		return commandPlan{}, err
	}
	if note := projectsNote(projects); note != "" {
		start += " " + note
	}
	cmd := append([]string(nil), h.PTYCommand...)
	if h.ID == "agy" {
		// Use --dangerously-skip-permissions rather than --mode auto: auto
		// mode forces Antigravity's nested terminal sandbox back on, overriding
		// PTYCommand's --settings. Kanban's bwrap still limits writes to .board/.
		// See REGRESSIONS.md: "Antigravity's nested terminal sandbox breaks inside kanban bwrap"
		cmd = append(cmd, "--dangerously-skip-permissions")
		if st.AgyConversationID != "" {
			if path := harness.AgyConversationFor(stateHome, st.AgyConversationID); path != "" {
				if tokens, err := harness.AgyContextTokens(path); err == nil && tokens >= limits.AutocompactTokens {
					summary := ""
					if turns, err := harness.AgyTail(path, handoverMaxTurns); err == nil {
						summary = transcriptHandover(turns)
					}
					// Antigravity has no resume-time context flag, so start a
					// fresh conversation (found on disk again by findAgy) seeded
					// with a handover from the old transcript.
					st.AgyConversationID = ""
					return commandPlan{argv: append(cmd, "-i", freshHandoverPrompt(brief, start, resume, summary))}, nil
				}
				cmd = append(cmd, "--conversation", st.AgyConversationID)
				if resume != "" {
					cmd = append(cmd, "-i", resume)
				}
				return commandPlan{argv: cmd}, nil
			}
		}
		st.AgyConversationID = ""
		return commandPlan{argv: append(cmd, "-i", brief+"\n\n"+start)}, nil
	}
	if h.ID == "codex" {
		prompt := brief + "\n\n" + start
		if id := st.CodexSessionID; id != "" && harness.CodexSessionID(st.codexPath, root) == id {
			tokens, err := harness.CodexContextTokens(st.codexPath)
			if err != nil || tokens < limits.AutocompactTokens {
				cmd = append(cmd, "resume", id)
				if resume != "" {
					cmd = append(cmd, resume)
				}
				return commandPlan{argv: cmd}, nil
			}
			turns, _ := harness.CodexTail(st.codexPath, handoverMaxTurns)
			prompt = freshHandoverPrompt(brief, start, resume, transcriptHandover(turns))
		}
		st.CodexSessionID, st.codexPath = "", ""
		return commandPlan{argv: append(cmd, prompt)}, nil
	}
	if h.ID == "opencode" {
		// OpenCode takes a session id on every launch, and --session creates
		// the session when it doesn't exist yet, so the id can be chosen at
		// the fresh start and resumed after a restart. The id must start with
		// "ses": OpenCode rejects anything else.
		// See REGRESSIONS.md: "OpenCode director session tracking".
		if st.OpencodeSessionID != "" {
			if path := harness.OpencodeSessionFor(stateHome, stateEnv, st.OpencodeSessionID); path != "" {
				if tokens, err := harness.OpencodeContextTokens(path, st.OpencodeSessionID); err == nil && tokens >= limits.AutocompactTokens {
					summary := ""
					if turns, err := harness.OpencodeTail(path, st.OpencodeSessionID, handoverMaxTurns); err == nil {
						summary = transcriptHandover(turns)
					}
					// Keep the handover for older sessions that were already over
					// the limit before they received live compaction settings.
					st.OpencodeSessionID = newOpencodeSessionID()
					cmd = append(cmd, "--session", st.OpencodeSessionID)
					return commandPlan{argv: append(cmd, "--prompt", freshHandoverPrompt(brief, start, resume, summary))}, nil
				}
				cmd = append(cmd, "--session", st.OpencodeSessionID)
				if resume != "" {
					cmd = append(cmd, "--prompt", resume)
				}
				return commandPlan{argv: cmd}, nil
			}
		}
		st.OpencodeSessionID = newOpencodeSessionID()
		cmd = append(cmd, "--session", st.OpencodeSessionID)
		return commandPlan{argv: append(cmd, "--prompt", brief+"\n\n"+start)}, nil
	}
	if h.ID != "claude" {
		return commandPlan{}, fmt.Errorf("the director runs on Claude Code, Antigravity, Codex or OpenCode, not %q", h.ID)
	}
	if st.ClaudeSessionID != "" && harness.ClaudeTranscriptFor(stateHome, stateEnv, st.ClaudeSessionID) != "" {
		if resume != "" {
			cmd = append(cmd, resume)
		}
		cmd = append(cmd, "--resume", st.ClaudeSessionID)
	} else {
		st.ClaudeSessionID = newUUID()
		cmd = append(cmd, start, "--session-id", st.ClaudeSessionID)
	}
	if limits.AutocompactTokens > 0 {
		cmd = append(cmd, "--autocompact", strconv.Itoa(limits.AutocompactTokens))
	}
	// Claude Code records a conversation's system prompt on its first
	// request and replays that record on every resume, ignoring a later
	// --append-system-prompt, so a resumed director would keep the skill it
	// was first started with. Turning the snapshot off sends this build's.
	// See REGRESSIONS.md: "A resumed Claude conversation keeps its first
	// system prompt".
	cmd = append(cmd, "--system-prompt-snapshot", "off")
	cmd = append(cmd, "--append-system-prompt", brief, "--allowedTools")
	cmd = append(cmd, baseTools...)
	cmd = append(cmd, limits.AllowedTools...)
	if limits.LeanContextEnabled() {
		// --strict-mcp-config with no --mcp-config drops user/project MCP
		// servers, plugin servers and claude.ai connectors. --settings turns
		// off bundled skills and every plugin enabled in the user/project
		// Claude settings, without dropping those setting sources: the user's
		// model, effort, env (auto-memory, 1M context), permissions and
		// autoMode still apply. We do NOT use --disable-slash-commands: it
		// removes every command, including /compact and /context, nor --bare
		// (skips hooks and OAuth/keychain auth), nor --setting-sources local
		// (discards the user's model, env and permission settings).
		cmd = append(cmd,
			"--strict-mcp-config",
			"--settings", leanClaudeSettings(root),
			"--tools", strings.Join(leanBuiltinTools, ","),
		)
	}
	return commandPlan{argv: cmd}, nil
}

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

// Settings is a change to the director settings in board.json. Nil fields
// are left unchanged.
type Settings struct {
	MaxSessions *int `json:"max_sessions,omitempty"`
	// HarnessLimits replaces the per-harness worker session caps. An empty map
	// clears all per-harness caps; nil leaves them unchanged.
	HarnessLimits     *map[string]int `json:"harness_limits,omitempty"`
	MaxJobsPerHour    *int            `json:"max_jobs_per_hour,omitempty"`
	AutocompactTokens *int            `json:"autocompact_tokens,omitempty"`
	// Mode is board.ModeInteractive or board.ModeOperator.
	Mode *string `json:"mode,omitempty"`
	// WorkerHarness is a harness id, or "" to let the director pick.
	WorkerHarness *string `json:"worker_harness,omitempty"`
	// Forbid replaces the list of what the director may not do.
	Forbid *[]string `json:"forbid,omitempty"`
}

func (c Settings) validate() error {
	if c.MaxSessions != nil && *c.MaxSessions < 1 {
		return errors.New("max_sessions must be at least 1")
	}
	if c.HarnessLimits != nil {
		for id, limit := range *c.HarnessLimits {
			if !harness.IsKnown(id) {
				return fmt.Errorf("unknown harness %q in harness_limits", id)
			}
			if limit < 0 {
				return fmt.Errorf("harness_limits[%q] must be at least 0", id)
			}
		}
	}
	if c.MaxJobsPerHour != nil && *c.MaxJobsPerHour < 1 {
		return errors.New("max_jobs_per_hour must be at least 1")
	}
	if c.AutocompactTokens != nil && *c.AutocompactTokens < board.MinAutocompactTokens {
		return fmt.Errorf("autocompact_tokens must be at least %d", board.MinAutocompactTokens)
	}
	if c.Mode != nil && *c.Mode != board.ModeInteractive && *c.Mode != board.ModeOperator {
		return fmt.Errorf("mode must be %q or %q, not %q", board.ModeInteractive, board.ModeOperator, *c.Mode)
	}
	if c.WorkerHarness != nil && *c.WorkerHarness != "" && !harness.IsKnown(*c.WorkerHarness) {
		return fmt.Errorf("unknown worker_harness %q", *c.WorkerHarness)
	}
	if c.Forbid != nil {
		for _, act := range *c.Forbid {
			if !slices.Contains(board.Acts, act) {
				return fmt.Errorf("forbid takes %v, not %q", board.Acts, act)
			}
		}
	}
	return nil
}

// SetLimits updates the director settings in the board's .board/board.json.
// A new mode takes effect the next time the director starts.
func (d *Director) SetLimits(ctx context.Context, boardID int64, c Settings) (*Status, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	_, root, _, err := d.open(ctx, boardID)
	if err != nil {
		return nil, err
	}
	fs, err := board.Open(root)
	if err != nil {
		return nil, err
	}
	_, err = fs.UpdateDirector(func(dir *board.Director) {
		if c.MaxSessions != nil {
			dir.MaxSessions = *c.MaxSessions
		}
		if c.HarnessLimits != nil {
			if len(*c.HarnessLimits) == 0 {
				dir.HarnessLimits = nil
			} else {
				dir.HarnessLimits = maps.Clone(*c.HarnessLimits)
			}
		}
		if c.MaxJobsPerHour != nil {
			dir.MaxJobsPerHour = *c.MaxJobsPerHour
		}
		if c.AutocompactTokens != nil {
			dir.AutocompactTokens = *c.AutocompactTokens
		}
		if c.Mode != nil {
			dir.Mode = *c.Mode
		}
		if c.WorkerHarness != nil {
			dir.WorkerHarness = *c.WorkerHarness
		}
		if c.Forbid != nil {
			// Kept in board.Acts order, without repeats, so the file is stable.
			dir.Forbid = nil
			for _, act := range board.Acts {
				if slices.Contains(*c.Forbid, act) {
					dir.Forbid = append(dir.Forbid, act)
				}
			}
		}
	})
	if err != nil {
		return nil, err
	}
	return d.published(ctx, boardID)
}

// ReadBrief returns the board's .board/director.md, and whether it exists.
func (d *Director) ReadBrief(ctx context.Context, boardID int64) (string, bool, error) {
	_, root, _, err := d.open(ctx, boardID)
	if err != nil {
		return "", false, err
	}
	data, err := os.ReadFile(filepath.Join(root, Brief))
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(data), true, nil
}

// WriteBrief replaces the board's .board/director.md. A running director
// reads it again when it next looks; it isn't restarted.
func (d *Director) WriteBrief(ctx context.Context, boardID int64, text string) (*Status, error) {
	_, root, _, err := d.open(ctx, boardID)
	if err != nil {
		return nil, err
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if err := writeFileAtomic(filepath.Join(root, Brief), []byte(text)); err != nil {
		return nil, err
	}
	return d.published(ctx, boardID)
}

// writeFileAtomic writes data to a temporary file beside path and renames it
// over path, so a reader never sees half a file.
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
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
	raw, _, _, err := d.cfg.Sessions.AgentScreenSize(ptyID(boardID))
	return raw, err
}

// ScreenSize returns the director's raw terminal output and PTY size.
func (d *Director) ScreenSize(boardID int64) ([]byte, uint, uint, error) {
	return d.cfg.Sessions.AgentScreenSize(ptyID(boardID))
}

// Log returns the last n messages of the director's conversation.
func (d *Director) Log(boardID int64, n int) ([]harness.Turn, error) {
	st := d.load(boardID)
	state := d.sandboxStateFor(context.Background(), boardID, fmt.Sprintf("director-%d", boardID))
	var (
		turns []harness.Turn
		err   error
	)
	switch st.agent() {
	case "claude":
		path := harness.ClaudeTranscriptFor(state.Home, state.Env, st.ClaudeSessionID)
		if path == "" {
			return []harness.Turn{}, nil
		}
		turns, err = harness.ClaudeTail(path, n)
	case "codex":
		if st.codexPath == "" || !codexPathAllowed(state, st.codexPath) || harness.CodexSessionID(st.codexPath, "") != st.CodexSessionID {
			return []harness.Turn{}, nil
		}
		turns, err = harness.CodexTail(st.codexPath, n)
	case "opencode":
		path := harness.OpencodeSessionFor(state.Home, state.Env, st.OpencodeSessionID)
		if path == "" {
			return []harness.Turn{}, nil
		}
		turns, err = harness.OpencodeTail(path, st.OpencodeSessionID, n)
	default:
		// Antigravity's conversations aren't a format we read; the UI shows
		// its terminal instead.
		return []harness.Turn{}, nil
	}
	if err != nil {
		return nil, err
	}
	// The prompts the server starts it with aren't the user's words.
	return slices.DeleteFunc(turns, func(t harness.Turn) bool {
		return t.Role == "user" && isServerPrompt(t.Text)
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

// AttachShell connects a browser terminal to a plain shell at the board's
// checkout: its repo root, or its project_dir under that. The shell runs in
// its own standalone sandbox built like a ticket session's (the full checkout,
// mount path and the repo's .git directory writable, the user's agent-state
// home binds, and the board's [sandbox] config; [sandbox] enabled = false runs
// it on the host). It is keyed under the director's negative id with kind
// "shell", so it is independent of the director agent and survives director
// pauses and tab switches, just as a ticket's shell outlives its pane.
func (d *Director) AttachShell(ctx context.Context, boardID int64, w http.ResponseWriter, r *http.Request) error {
	b, err := d.cfg.Store.GetBoard(ctx, boardID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return err
	}
	root := filesync.Root(b)
	if root == "" {
		err := fmt.Errorf("board %q has no repo checkout for a shell", b.Slug)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return err
	}
	binds := []string{root}
	if b.RepoPath != "" && b.RepoPath != root {
		binds = append(binds, b.RepoPath)
	}
	if b.MountPath != "" && b.MountPath != root && b.MountPath != b.RepoPath {
		binds = append(binds, b.MountPath)
	}
	if b.RepoPath != "" {
		gitDir := filepath.Join(b.RepoPath, ".git")
		if fi, err := os.Stat(gitDir); err == nil && fi.IsDir() {
			binds = append(binds, gitDir)
		}
	}
	spec, err := d.cfg.Sessions.StandaloneSpec(ctx, b, root, binds, map[string]string{
		"KANBAN_BOARD_ID": strconv.FormatInt(b.ID, 10),
		"KANBAN_API_URL":  d.cfg.APIBase,
	}, fmt.Sprintf("director-shell-%d", b.ID))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return err
	}
	// A board shell is not a worker session, even if the server environment
	// or an old board env row still carries KANBAN_SESSION_ID.
	delete(spec.Env, "KANBAN_SESSION_ID")
	spec.Unset = append(spec.Unset, "KANBAN_SESSION_ID")
	if !spec.Direct {
		if err := sandbox.Available(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return err
		}
	}
	sb := &sandbox.Sandbox{ID: fmt.Sprintf("director-shell-%d", boardID), Spec: spec}
	return d.cfg.Sessions.AttachStandaloneShell(ptyID(boardID), sb, w, r, root)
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
	return os.Rename(tmp, d.statePath(boardID))
}

func trimExt(name string) string { return name[:len(name)-len(filepath.Ext(name))] }

// newOpencodeSessionID returns a fresh OpenCode session id, which must start
// with "ses".
func newOpencodeSessionID() string {
	return "ses_" + strings.ReplaceAll(newUUID(), "-", "")
}

// freshHandoverPrompt seeds a fresh Antigravity, Codex or OpenCode conversation after
// its predecessor reached autocompact_tokens. It carries the skill, start
// prompt (and operator resume prompt, if any) plus a distilled handover from
// the recent transcript.
func freshHandoverPrompt(brief, start, resume, summary string) string {
	var b strings.Builder
	b.WriteString(brief)
	b.WriteString("\n\n")
	b.WriteString(start)
	if resume != "" {
		b.WriteString("\n\n")
		b.WriteString(resume)
	}
	b.WriteString("\n\nThis is a fresh conversation seeded with a handover because the previous conversation reached its context limit. Continue the work from this handover; do not ask the user to repeat what is here.")
	if summary != "" {
		b.WriteString("\n\n")
		b.WriteString(summary)
	}
	return b.String()
}

// transcriptHandover distills the most recent turns into a short text summary
// for a fresh conversation, skipping the server's own startup prompts.
func transcriptHandover(turns []harness.Turn) string {
	var lines []string
	for _, t := range turns {
		text := strings.TrimSpace(t.Text)
		if text == "" || isServerPrompt(text) {
			continue
		}
		label := "User"
		if t.Role == "assistant" {
			label = "Assistant"
		}
		lines = append(lines, label+": "+clipRunes(text, handoverTurnRunes))
	}
	// Keep the newest lines that fit in the budget, then restore their order.
	var kept []string
	used := 0
	for _, line := range slices.Backward(lines) {
		cost := len([]rune(line))
		if len(kept) > 0 {
			cost += 2 // blank line between entries
		}
		if used+cost > handoverMaxRunes && len(kept) > 0 {
			break
		}
		kept = append(kept, line)
		used += cost
	}
	slices.Reverse(kept)
	return strings.Join(kept, "\n\n")
}

func clipRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

// newUUID returns a random version 4 UUID, the form Claude Code's
// --session-id takes.
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// findAgy fills in the Antigravity conversation the director started, once
// it's on disk, and saves it so a restart resumes it.
func (d *Director) findAgy(boardID int64, st *State) {
	if st.AgyConversationID != "" {
		return
	}
	d.mu.Lock()
	start, ok := d.agy[boardID]
	d.mu.Unlock()
	if !ok {
		return
	}
	id := harness.AgyNewFor(start.stateHome, start.before, start.since)
	if id == "" {
		return
	}
	st.AgyConversationID = id
	d.mu.Lock()
	delete(d.agy, boardID)
	d.mu.Unlock()
	if err := d.save(boardID, *st); err != nil {
		log.Printf("director: board %d: %v", boardID, err)
	}
}

// transcript is the file of the director's current conversation, or "".
func (d *Director) transcript(boardID int64, st State) string {
	state := d.sandboxStateFor(context.Background(), boardID, fmt.Sprintf("director-%d", boardID))
	switch st.agent() {
	case "agy":
		d.findAgy(boardID, &st)
		return harness.AgyConversationFor(state.Home, st.AgyConversationID)
	case "codex":
		if !codexPathAllowed(state, st.codexPath) {
			return ""
		}
		return st.codexPath
	case "opencode":
		return harness.OpencodeSessionFor(state.Home, state.Env, st.OpencodeSessionID)
	}
	return harness.ClaudeTranscriptFor(state.Home, state.Env, st.ClaudeSessionID)
}

// codexPathUnderHome reports whether path is under home's sessions directory.
// An empty home is never usable.
func codexPathUnderHome(home, path string) bool {
	if home == "" || path == "" || !filepath.IsAbs(path) {
		return false
	}
	rel, err := filepath.Rel(filepath.Join(home, "sessions"), filepath.Clean(path))
	if err != nil || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

// codexPathAllowed lets the default profile use its persisted host path, and
// in the restricted profile requires the path to live under the dedicated
// state home's Codex sessions directory.
func codexPathAllowed(state session.SandboxState, path string) bool {
	if state.Home == "" {
		return true
	}
	return codexPathUnderHome(harness.CodexStateHome(state.Home, state.Env), path)
}

func (d *Director) sandboxStateFor(ctx context.Context, boardID int64, key string) session.SandboxState {
	b, err := d.cfg.Store.GetBoard(ctx, boardID)
	if err != nil {
		return session.SandboxState{}
	}
	return d.cfg.Sessions.StandaloneSandboxState(ctx, b, filesync.Root(b), key)
}

// SetAgent switches the harness the director runs on, restarting it if it
// was running. The board, brief and roadmap are files, so the new agent
// picks up the work where the old one left it.
func (d *Director) SetAgent(ctx context.Context, boardID int64, agent string) (*Status, error) {
	if !slices.Contains(Agents, agent) {
		return nil, fmt.Errorf("the director runs on %v, not %q", Agents, agent)
	}
	st := d.load(boardID)
	if st.agent() == agent {
		return d.Status(ctx, boardID)
	}
	running := d.cfg.Sessions.AgentRunning(ptyID(boardID))
	if running {
		if _, err := d.Stop(ctx, boardID); err != nil {
			return nil, err
		}
		st = d.load(boardID)
	}
	st.Agent = agent
	d.mu.Lock()
	delete(d.agy, boardID)
	d.mu.Unlock()
	if err := d.save(boardID, st); err != nil {
		return nil, err
	}
	if running {
		return d.Start(ctx, boardID)
	}
	return d.published(ctx, boardID)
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
