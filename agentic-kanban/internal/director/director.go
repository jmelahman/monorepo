// Package director runs each board's director: an agent session the server
// starts at the board's checkout when the user explicitly starts it. Depending
// on board.json's director.mode, it runs either in interactive mode (the
// default: waits for instructions before starting workers or jobs) or in
// operator mode (keeps worker slots filled from the queue, runs a background wait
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
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/eventbus"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/kanbantoml"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/systemone"
	"github.com/jmelahman/kanban/internal/usage"
)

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
	// PermissionThreshold is the minimum class probability shown on a notice.
	PermissionThreshold *float64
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
	// ScoreTimeout bounds finished-work triage, notice attention and
	// permission classification per notice (default systemone.DefaultTimeout, 30s).
	ScoreTimeout *time.Duration
	// CheckinTimeout bounds one check-in worker_state call (default 30s) and
	// CheckinTotalTimeout caps a whole check-in's decision scoring (default 2m).
	CheckinTimeout      *time.Duration
	CheckinTotalTimeout *time.Duration
	// DataDir is the server's data directory, used to find job logs and
	// kanban-owned caches for the disk-space warning. Empty disables the
	// default free-space reader (except for DiskFree overrides in tests).
	DataDir string
	// DiskWarnGB and DiskWarnPercent configure the free-space warning limit:
	// the smaller of the GB bound and the percent of the filesystem. Nil uses
	// kanbantoml defaults (20 GB and 5%); zero disables a bound.
	DiskWarnGB      *float64
	DiskWarnPercent *float64
	// DiskFree overrides the filesystem free-space reader in tests.
	DiskFree func(path string) (free, total int64, err error)
	Bus      eventbus.Publisher
	// StateDir keeps each board's director state across restarts.
	StateDir string
	// APIBase is the server URL the director's CLI calls.
	APIBase string
	// ServerVersion reports the running binary metadata for the restart
	// resumed-state summary. Nil leaves the commit unknown.
	ServerVersion func() ServerVersion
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
	// Disk is set when the data filesystem is below its free-space warning
	// limit. It reports the largest kanban-owned directories and never deletes.
	Disk *DiskStatus `json:"disk,omitempty"`
}

// Director starts, stops and talks to the boards' directors.
type Director struct {
	readUsage       func(context.Context) (map[string]usage.Limit, error)
	limited         map[string]db.HarnessLimitNotice
	limitsLoaded    bool
	cfg             Config
	notices         *noticeQueue
	checkinDecision systemone.Asker
	checkins        *checkinTracker
	disk            diskMonitor

	mu        sync.Mutex
	sbs       map[int64]*sandbox.Sandbox
	agy       map[int64]agyStart
	staff     map[staffKey]staffRun
	nextStaff int // protected by life

	// life holds a start or stop from its check to its saved state, so two
	// at once can't both start the director, and serializes global pauses.
	life  sync.Mutex
	codex map[int64]*codexStart // protected by life

	// limitsMu guards the last observed worker limits and any notice burst
	// being coalesced for a board.
	limitsMu        sync.Mutex
	limitsKnown     map[int64]limitState
	limitBursts     map[int64]*limitBurst
	limitQueuedBase map[int64]limitState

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
	if cfg.ScoreTimeout != nil && *cfg.ScoreTimeout > 0 {
		notices.scoreTimeout = *cfg.ScoreTimeout
	}
	if cfg.Sessions != nil {
		notices.runID = cfg.Sessions.AgentMarker
	}
	notices.decision = systemone.Record(cfg.Decision, systemone.SiteNoticeAttention, cfg.Store)
	if source, ok := cfg.Decision.(interface{ Source() string }); ok && source.Source() == "kev" {
		notices.permission = systemone.Record(cfg.Decision, systemone.SitePermission, cfg.Store)
	}
	notices.permissionThreshold = (&kanbantoml.DecisionSection{PermissionThreshold: cfg.PermissionThreshold}).PermissionMinProbability()
	d := &Director{
		cfg:             cfg,
		codex:           make(map[int64]*codexStart),
		notices:         notices,
		checkinDecision: systemone.Record(cfg.Decision, systemone.SiteCheckinWorkerState, cfg.Store),
		checkins:        newCheckinTracker(),
		sbs:             map[int64]*sandbox.Sandbox{},
		agy:             map[int64]agyStart{},
		staff:           map[staffKey]staffRun{},
	}
	notices.onDrop = d.onNoticeDropped
	notices.onDelivered = d.onNoticeDelivered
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
	return d.startLockedWithSummary(ctx, boardID, "")
}

// startLockedWithSummary starts the board's director, passing restartSummary
// in the operator resume prompt when a restart is what started it.
func (d *Director) startLockedWithSummary(ctx context.Context, boardID int64, restartSummary string) (*Status, error) {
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
		var plan commandPlan
		if restartSummary == "" {
			plan, err = d.commandPlan(h, &st, fb, projects, root, spec.StateHome, spec.Env)
		} else {
			plan, err = d.commandPlanResume(h, &st, fb, projects, root, spec.StateHome, spec.Env, restartSummary)
		}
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
		// Whatever the director runs on, its skill has it run `agy models`.
		spec.SecretService = true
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
