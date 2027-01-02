package session

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"

	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/ptyhold"
	"github.com/jmelahman/kanban/internal/sandbox"
)

// replayBufferSize bounds the recent-output buffer that gets replayed to
// reconnecting clients. 64 KiB comfortably covers a screenful or two of
// output for a typical terminal.
const replayBufferSize = 64 * 1024

// clientWriteTimeout caps how long a single broadcast write to one client
// may block. Keeps a stalled device (e.g. a mobile in a tunnel) from
// backing up the read loop and starving the other attached clients.
const clientWriteTimeout = 5 * time.Second

// reconnectTiming configures retry pacing when reconnecting to a live PTY
// holder after a dropped connection. Zero values select production defaults.
type reconnectTiming struct {
	fastWindow   time.Duration // default 10s
	initialDelay time.Duration // default 50ms
	maxFastDelay time.Duration // default 500ms
	slowDelay    time.Duration // default 5s
	dialTimeout  time.Duration // default 0 (ptyhold.Dial default)
}

func (rt reconnectTiming) withDefaults() reconnectTiming {
	if rt.fastWindow <= 0 {
		rt.fastWindow = holderReconnectWindow
	}
	if rt.initialDelay <= 0 {
		rt.initialDelay = 50 * time.Millisecond
	}
	if rt.maxFastDelay <= 0 {
		rt.maxFastDelay = 500 * time.Millisecond
	}
	if rt.slowDelay <= 0 {
		rt.slowDelay = holderReconnectSlowDelay
	}
	return rt
}

// holderReconnectWindow bounds the initial fast-backoff reconnect phase;
// after it expires, readLoop keeps retrying every holderReconnectSlowDelay
// while the verified holder process remains alive.
const (
	holderReconnectWindow    = 10 * time.Second
	holderReconnectSlowDelay = 5 * time.Second
)

// ringBuffer retains the most-recent bytes written to it, up to a fixed
// capacity. Not safe for concurrent use; the caller serializes access.
type ringBuffer struct {
	buf  []byte
	n    int // number of valid bytes (clamped at len(buf))
	head int // next write index
}

func newRingBuffer(size int) *ringBuffer {
	return &ringBuffer{buf: make([]byte, size)}
}

func (r *ringBuffer) Write(p []byte) {
	if len(r.buf) == 0 {
		return
	}
	if len(p) >= len(r.buf) {
		copy(r.buf, p[len(p)-len(r.buf):])
		r.head = 0
		r.n = len(r.buf)
		return
	}
	for len(p) > 0 {
		space := len(r.buf) - r.head
		n := min(len(p), space)
		copy(r.buf[r.head:], p[:n])
		r.head = (r.head + n) % len(r.buf)
		if r.n < len(r.buf) {
			r.n += n
			if r.n > len(r.buf) {
				r.n = len(r.buf)
			}
		}
		p = p[n:]
	}
}

// Snapshot returns the buffered bytes in oldest-first order.
func (r *ringBuffer) Snapshot() []byte {
	if r.n < len(r.buf) {
		out := make([]byte, r.n)
		copy(out, r.buf[:r.n])
		return out
	}
	out := make([]byte, len(r.buf))
	n := copy(out, r.buf[r.head:])
	copy(out[n:], r.buf[:r.head])
	return out
}

// clientView is the per-attached-client state held by a sessionPTY.
// cols/rows are zero until the client sends its first resize control frame.
type clientView struct {
	cols uint
	rows uint
}

// ptyProc is the process behind a broker: a *sandbox.PTY, or a fake in tests.
type ptyProc interface {
	io.ReadWriter
	Resize(cols, rows uint) error
	Close()
}

// exitCoder is a ptyProc that knows how its process ended.
type exitCoder interface {
	ExitCode() (code int, ok bool)
}

// AgentActivity reports a running agent PTY's recent output and user input,
// used by the director notice queue to wait until the agent is settled at its
// prompt and the user is not mid-typing.
type AgentActivity struct {
	Running    bool
	HasOutput  bool
	LastOutput time.Time
	LastInput  time.Time
	UserTyping bool
}

// sessionPTY brokers a single PTY process for a session. It owns the
// process's terminal and survives WebSocket attach/detach so that
// clients can reconnect (e.g. after a page refresh) without killing the
// underlying agent process.
//
// Multiple clients may attach concurrently; output is broadcast to every
// attached client and stdin is accepted from any of them — shared-session
// semantics, similar to `tmux attach`. The single reader goroutine is the
// only writer of binary output frames; WS handlers call register / unregister
// / write / resize.
type sessionPTY struct {
	key  brokerKey
	proc ptyProc
	set  *brokerSet

	// harness is the harness id the agent was launched with ("" for other
	// kinds). marker is the process's unique $KANBAN_PTY_ID, so hooks and
	// logs can tell which PTY a process belongs to.
	harness string
	model   string // agy launch model; empty when the CLI default or unknown
	marker  string

	// readyMarker is the harness's ReadyMarker, waited for before typing
	// into an agent started at started; ready latches once it was seen (or
	// the agent was recovered running). waitModelReady makes waitReady also
	// wait for the OpenCode plugin to confirm the configured model loaded.
	// lastOutput is when the process last wrote to its terminal. See waitReady.
	readyMarker    string
	waitModelReady bool
	started        time.Time

	// sendMu serializes SendAgent bracketed-paste + Enter writes so
	// concurrent callers never interleave.
	sendMu sync.Mutex

	mu           sync.Mutex
	ready        bool
	modelReady   bool
	modelReadyAt time.Time
	lastOutput   time.Time
	buf          *ringBuffer
	cols         uint // currently-applied PTY size (aggregated across clients)
	rows         uint
	clients      map[*websocket.Conn]*clientView
	closed       bool
	closedCh     chan struct{}
	hasOutput    bool
	lastInput    time.Time
	// submittedAt is when input last entered or cancelled the prompt.
	submittedAt time.Time
	typingLen   int
	// codexRolloutPath and codexRolloutState track the Codex rollout file
	// followed by watchCodexRollout and the last lifecycle state it delivered
	// ("working" or "finished"), so reconciliation does not finish an open
	// Codex turn on a transient screen frame.
	codexRolloutPath  string
	codexRolloutState string
}

// brokerKey identifies a broker by session id and kind ("agent", "shell"),
// so a single session can host multiple independent PTYs.
type brokerKey struct {
	sessionID int64
	kind      string
}

// brokerSet manages the set of active brokers, one per (session id, kind).
type brokerSet struct {
	mu        sync.Mutex
	perSess   map[brokerKey]*sessionPTY
	ptyDir    string          // when non-empty, sessionID > 0 PTYs run in detached ptyhold processes
	holderCmd []string        // optional holder binary override for tests
	reconnect reconnectTiming // retry timing overrides for tests; zero uses defaults
	// onPermission hears about permission prompts on agents' screens; see
	// watchPermission. Nil when nothing is listening.
	onPermission PermissionNotifier
	// onActivity hears rollout-derived turn activity from Codex agents; see
	// watchCodexRollout. Nil when nothing is listening.
	onActivity ActivityNotifier
	// onReconcile re-derives worker activity at startup and on reconnect; see
	// Manager.ReconcileActivity. Nil when nothing is listening.
	onReconcile ActivityReconciler
	// onTurns receives observed per-turn metadata and usage from Codex
	// rollouts so the manager can persist attributed evidence. onTurnsSet
	// distinguishes an explicit SetTurnNotifier override (including nil to
	// disable recording) from the manager's per-watcher default factory.
	onTurns         TurnNotifier
	onTurnsSet      bool
	turnRecorderFor func(sessionID int64) TurnNotifier
	// onAgentExit records how a session's agent ended: nil when a new one
	// starts, its exit code when it exits on its own. A PTY the server closes
	// records nothing. Nil when nothing is listening.
	onAgentExit func(sessionID int64, code *int)
	// onRunStart and onRunEnd follow each agent process by its marker, for
	// its attempt. A rejoined process starts nothing. onRunEnd also hears of
	// one that went away without a code (nil), but not of one the server
	// closes. Nil when nothing is listening.
	onRunStart func(sessionID int64, harnessID, marker string)
	onRunEnd   func(sessionID int64, marker string, code *int)
	// onFinalScreen gets a worker agent's terminal output as its broker
	// closes, the last chance to read it.
	onFinalScreen func(sessionID int64, harnessID, model string, screen []byte)
}

func newBrokerSet() *brokerSet {
	return &brokerSet{perSess: map[brokerKey]*sessionPTY{}}
}

// ptyMarkerEnv names the env var that tags each brokered process with its
// broker's marker.
const ptyMarkerEnv = "KANBAN_PTY_ID"

func (s *brokerSet) tryRejoinHolder(ptyDir, sbID string, sessionID int64, kind, harnessID string) (proc ptyProc, replay []byte, meta ptyhold.Meta, cols, rows uint, rejoined bool, err error) {
	sockPath := ptyhold.SocketPath(ptyDir, sessionID, kind)
	metaPath := ptyhold.MetaPath(ptyDir, sessionID, kind)
	meta, hasMeta := ptyhold.ReadMeta(metaPath)
	if !hasMeta {
		meta = ptyhold.Meta{SessionID: sessionID, Kind: kind}
	}
	existing, existingReplay, dialErr := ptyhold.Dial(context.Background(), sockPath, metaPath, meta)
	if dialErr != nil {
		if _, ok := errors.AsType[*ptyhold.ExitedError](dialErr); !ptyhold.IsNotRunningError(dialErr) && !ok {
			err = fmt.Errorf("live %s pty holder unreachable: %w", kind, dialErr)
			log.Printf("session %d: refused to replace live %s pty holder: %v", sessionID, kind, err)
			return nil, nil, meta, 0, 0, false, err
		}
		return nil, nil, meta, 0, 0, false, nil
	}
	if meta.SandboxID != "" && meta.SandboxID != sbID {
		existing.Close()
		err = fmt.Errorf("session %d already has a live %s pty holder for sandbox %s (pid %d)", sessionID, kind, meta.SandboxID, existing.Pid())
		log.Printf("session %d: refused to replace live %s pty holder: %v", sessionID, kind, err)
		return nil, nil, meta, 0, 0, false, err
	}
	if meta.Harness != "" && harnessID != "" && meta.Harness != harnessID {
		existing.Close()
		err = fmt.Errorf("session %d already has a live %s pty holder running %s (pid %d); stop it before starting %s", sessionID, kind, meta.Harness, existing.Pid(), harnessID)
		log.Printf("session %d: refused to replace live %s pty holder: %v", sessionID, kind, err)
		return nil, nil, meta, 0, 0, false, err
	}
	cols, rows = existing.Size()
	return existing, existingReplay, meta, cols, rows, true, nil
}

// rejoin attaches to an already-running broker or live detached holder for
// (sessionID, kind) without launching a new process, touching harness state
// directories, or running startup hooks. Returns (nil, false, nil) when no
// live broker or holder exists, or an error when a live holder exists but
// cannot safely be rejoined.
func (s *brokerSet) rejoin(sb *sandbox.Sandbox, sessionID int64, kind, harnessID, workDir string) (*sessionPTY, bool, error) {
	key := brokerKey{sessionID: sessionID, kind: kind}
	s.mu.Lock()
	if b, ok := s.perSess[key]; ok {
		s.mu.Unlock()
		return b, true, nil
	}
	ptyDir := s.ptyDir
	if ptyDir == "" || sessionID <= 0 || sb == nil {
		s.mu.Unlock()
		return nil, false, nil
	}
	proc, replay, meta, cols, rows, rejoined, err := s.tryRejoinHolder(ptyDir, sb.ID, sessionID, kind, harnessID)
	if err != nil || !rejoined {
		s.mu.Unlock()
		return nil, false, err
	}
	if meta.Harness != "" {
		harnessID = meta.Harness
	}
	if meta.Marker == "" {
		meta.Marker = kind + "-" + rand.Text()
	}
	if cols == 0 || rows == 0 {
		cols, rows = 120, 40
	}
	b := s.registerBrokerLocked(key, proc, harnessID, meta.Marker, meta.Model, replay, cols, rows, true, false)
	onPermission := s.onPermission
	onActivity := s.onActivity
	onTurns := s.turnNotifierLocked(sessionID)
	s.mu.Unlock()
	log.Printf("session %d: rejoined %s pty (pid %d, holder pid %d, marker %s)", sessionID, kind, procPID(proc), procHolderPID(proc), meta.Marker)
	go b.readLoop()
	if onPermission != nil && watchesPermission(key.kind, harnessID) {
		go b.watchPermission(onPermission, permissionPoll, PromptBlockedGrace)
	}
	b.startCodexWatcher(kind, harnessID, onActivity, onTurns, true, sb.Spec, "", nil, time.Time{}, workDir)
	return b, true, nil
}

func (s *brokerSet) turnNotifierLocked(sessionID int64) TurnNotifier {
	if s.onTurnsSet {
		return s.onTurns
	}
	if s.turnRecorderFor != nil {
		return s.turnRecorderFor(sessionID)
	}
	return nil
}

func (s *brokerSet) registerBrokerLocked(key brokerKey, proc ptyProc, harnessID, marker, model string, replay []byte, cols, rows uint, rejoined, waitModelReady bool) *sessionPTY {
	buf := newRingBuffer(replayBufferSize)
	if len(replay) > 0 {
		buf.Write(replay)
	}
	readyMarker := readyMarkerFor(key.kind, harnessID)
	if rejoined {
		readyMarker = ""
		waitModelReady = false
	}
	b := &sessionPTY{
		key:            key,
		proc:           proc,
		set:            s,
		harness:        harnessID,
		model:          model,
		marker:         marker,
		readyMarker:    readyMarker,
		waitModelReady: waitModelReady,
		started:        time.Now(),
		ready:          rejoined,
		hasOutput:      rejoined && len(replay) > 0,
		buf:            buf,
		cols:           cols,
		rows:           rows,
		clients:        map[*websocket.Conn]*clientView{},
		closedCh:       make(chan struct{}),
	}
	s.perSess[key] = b
	return b
}

// attach returns the broker for this session and kind, creating it (and
// starting its process in sb) on first use. The returned bool is true only
// when a new process was started; false means an existing broker or live
// detached holder was rejoined and cmd was not used.
func (s *brokerSet) attach(sb *sandbox.Sandbox, sessionID int64, kind, harnessID string, cmd []string, workDir string) (*sessionPTY, bool, error) {
	key := brokerKey{sessionID: sessionID, kind: kind}
	s.mu.Lock()
	if b, ok := s.perSess[key]; ok {
		s.mu.Unlock()
		return b, false, nil
	}
	if sb == nil {
		s.mu.Unlock()
		return nil, false, errors.New("session not running")
	}
	ptyDir := s.ptyDir
	holderCmd := s.holderCmd
	marker := kind + "-" + rand.Text()
	model := ""
	if kind == "agent" && harnessID == "agy" {
		model = harness.AgyCommandModel(cmd)
	}
	var (
		proc     ptyProc
		replay   []byte
		rejoined bool
		initCols uint = 120
		initRows uint = 40
		err      error
	)
	onActivity := s.onActivity
	onTurns := s.turnNotifierLocked(sessionID)
	var (
		codexHome   string
		codexBefore map[string]bool
		codexSince  time.Time
	)
	if ptyDir != "" && sessionID > 0 {
		var meta ptyhold.Meta
		var cols, rows uint
		proc, replay, meta, cols, rows, rejoined, err = s.tryRejoinHolder(ptyDir, sb.ID, sessionID, kind, harnessID)
		if err != nil {
			s.mu.Unlock()
			return nil, false, err
		}
		if rejoined {
			model = meta.Model
			if meta.Harness != "" {
				harnessID = meta.Harness
			}
			if meta.Marker != "" {
				marker = meta.Marker
			}
			if cols > 0 && rows > 0 {
				initCols, initRows = cols, rows
			}
		}
	}
	if !rejoined {
		if kind == "agent" && harnessID == "codex" && (onActivity != nil || onTurns != nil) {
			codexHome = harness.CodexStateHome(sb.Spec.StateHome, sb.Spec.Env)
			codexBefore = harness.CodexRollouts(codexHome)
			codexSince = time.Now().Add(-2 * time.Second)
		}
		if ptyDir != "" && sessionID > 0 {
			cmdArgv, cmdDir, cmdEnv, cmdErr := sb.PTYCommand(cmd, workDir, []string{ptyMarkerEnv + "=" + marker})
			if cmdErr != nil {
				s.mu.Unlock()
				return nil, false, cmdErr
			}
			program := ""
			if len(cmd) > 0 {
				program = cmd[0]
			}
			proc, replay, err = ptyhold.Start(ptyDir, ptyhold.StartOptions{
				Argv:      cmdArgv,
				Program:   program,
				Dir:       cmdDir,
				Env:       cmdEnv,
				Cols:      120,
				Rows:      40,
				NoSystemd: len(holderCmd) > 0,
				HolderCmd: holderCmd,
				Meta: ptyhold.Meta{
					SessionID: sessionID,
					Kind:      kind,
					SandboxID: sb.ID,
					Harness:   harnessID,
					Model:     model,
					Marker:    marker,
				},
			})
		} else {
			proc, err = sb.StartPTY(cmd, workDir, []string{ptyMarkerEnv + "=" + marker})
		}
		if err != nil {
			s.mu.Unlock()
			return nil, false, err
		}
	}
	waitModelReady := !rejoined && waitOpencodeModelReady(kind, harnessID, sb)
	b := s.registerBrokerLocked(key, proc, harnessID, marker, model, replay, initCols, initRows, rejoined, waitModelReady)
	onPermission := s.onPermission
	s.mu.Unlock()
	if rejoined {
		log.Printf("session %d: rejoined %s pty (pid %d, holder pid %d, marker %s)", sessionID, kind, procPID(proc), procHolderPID(proc), marker)
	} else {
		logPTYStarted(sessionID, kind, proc, marker)
		// Before readLoop starts, so it cannot erase this agent's own exit.
		if kind == "agent" && s.onAgentExit != nil {
			s.onAgentExit(sessionID, nil)
		}
		if kind == "agent" && s.onRunStart != nil {
			s.onRunStart(sessionID, harnessID, marker)
		}
	}
	go b.readLoop()
	if onPermission != nil && watchesPermission(key.kind, harnessID) {
		go b.watchPermission(onPermission, permissionPoll, PromptBlockedGrace)
	}
	b.startCodexWatcher(kind, harnessID, onActivity, onTurns, rejoined, sb.Spec, codexHome, codexBefore, codexSince, workDir)
	return b, !rejoined, nil
}

func logPTYStarted(sessionID int64, kind string, proc ptyProc, marker string) {
	if hp := procHolderPID(proc); hp > 0 {
		log.Printf("session %d: started %s pty (pid %d, holder pid %d, marker %s)", sessionID, kind, procPID(proc), hp, marker)
		return
	}
	log.Printf("session %d: started %s pty (pid %d, marker %s)", sessionID, kind, procPID(proc), marker)
}

func (b *sessionPTY) startCodexWatcher(kind, harnessID string, onActivity ActivityNotifier, onTurns TurnNotifier, rejoined bool, spec sandbox.Spec, codexHome string, codexBefore map[string]bool, codexSince time.Time, workDir string) {
	if kind != "agent" || harnessID != "codex" || (onActivity == nil && onTurns == nil) {
		return
	}
	if rejoined {
		codexHome = harness.CodexStateHome(spec.StateHome, spec.Env)
		if path, offset := harness.CodexLatestRollout(codexHome, workDir); path != "" {
			b.setCodexRollout(path, "")
			go b.watchCodexRolloutFrom(onActivity, onTurns, path, offset, codexHome, nil, time.Time{}, workDir)
			return
		}
		go b.watchCodexRollout(onActivity, onTurns, codexHome, nil, time.Now().Add(-2*time.Second), workDir)
		return
	}
	go b.watchCodexRollout(onActivity, onTurns, codexHome, codexBefore, codexSince, workDir)
}

// attachExisting registers an already-running PTY (recovered from a detached
// holder after a server restart) into the broker set and starts pumping its
// output.
func (s *brokerSet) attachExisting(key brokerKey, proc ptyProc, harnessID, marker, model string, replay []byte, cols, rows uint, spec sandbox.Spec, workDir string) *sessionPTY {
	s.mu.Lock()
	if b, ok := s.perSess[key]; ok {
		s.mu.Unlock()
		proc.Close()
		return b
	}
	if cols == 0 {
		cols = 120
	}
	if rows == 0 {
		rows = 40
	}
	buf := newRingBuffer(replayBufferSize)
	if len(replay) > 0 {
		buf.Write(replay)
	}
	b := &sessionPTY{
		key:       key,
		proc:      proc,
		set:       s,
		harness:   harnessID,
		model:     model,
		marker:    marker,
		started:   time.Now(),
		ready:     true, // it was running before the server restarted
		hasOutput: len(replay) > 0,
		buf:       buf,
		cols:      cols,
		rows:      rows,
		clients:   map[*websocket.Conn]*clientView{},
		closedCh:  make(chan struct{}),
	}
	s.perSess[key] = b
	onPermission := s.onPermission
	onActivity := s.onActivity
	var onTurns TurnNotifier
	if s.onTurnsSet {
		onTurns = s.onTurns
	} else if s.turnRecorderFor != nil {
		onTurns = s.turnRecorderFor(key.sessionID)
	}
	s.mu.Unlock()
	go b.readLoop()
	if onPermission != nil && watchesPermission(key.kind, harnessID) {
		go b.watchPermission(onPermission, permissionPoll, PromptBlockedGrace)
	}
	if key.kind == "agent" && harnessID == "codex" && (onActivity != nil || onTurns != nil) {
		codexHome := harness.CodexStateHome(spec.StateHome, spec.Env)
		if path, offset := harness.CodexLatestRollout(codexHome, workDir); path != "" {
			b.setCodexRollout(path, "")
			go b.watchCodexRolloutFrom(onActivity, onTurns, path, offset, codexHome, nil, time.Time{}, workDir)
		} else {
			go b.watchCodexRollout(onActivity, onTurns, codexHome, nil, time.Now().Add(-2*time.Second), workDir)
		}
	}
	return b
}

// get returns the running broker for a session and kind, or nil.
func (s *brokerSet) get(sessionID int64, kind string) *sessionPTY {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.perSess[brokerKey{sessionID: sessionID, kind: kind}]
}

// isCurrent reports whether b is still the active broker for its key.
func (s *brokerSet) isCurrent(b *sessionPTY) bool {
	if s == nil || b == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.perSess[b.key] == b
}

// closeAgentUnless tears down the session's agent broker unless it was
// launched with harnessID, leaving the other kinds (the shell) running, and
// returns the broker it closed (nil if none). The broker leaves the set
// before its lock is released, so a concurrent attach starts a fresh agent
// rather than rejoining the one being closed.
func (s *brokerSet) closeAgentUnless(sessionID int64, harnessID string) *sessionPTY {
	key := brokerKey{sessionID: sessionID, kind: "agent"}
	s.mu.Lock()
	b, ok := s.perSess[key]
	if !ok || b.harness == harnessID {
		s.mu.Unlock()
		return nil
	}
	delete(s.perSess, key)
	s.mu.Unlock()
	b.shutdown()
	return b
}

// closeFor tears down all brokers for a session and returns them. Idempotent
// and safe when no broker exists.
func (s *brokerSet) closeFor(sessionID int64) []*sessionPTY {
	s.mu.Lock()
	var victims []*sessionPTY
	for k, b := range s.perSess {
		if k.sessionID == sessionID {
			victims = append(victims, b)
		}
	}
	s.mu.Unlock()
	for _, b := range victims {
		b.shutdown()
	}
	return victims
}

func procPID(proc ptyProc) int {
	if p, ok := proc.(interface{ Pid() int }); ok {
		return p.Pid()
	}
	return 0
}

func procHolderPID(proc ptyProc) int {
	if p, ok := proc.(interface{ HolderPid() int }); ok {
		return p.HolderPid()
	}
	return 0
}

func (b *sessionPTY) currentProc() ptyProc {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.proc
}

func (b *sessionPTY) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

func (b *sessionPTY) waitRetry(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	if b.closedCh == nil {
		<-t.C
		return !b.isClosed()
	}
	select {
	case <-b.closedCh:
		return false
	case <-t.C:
		return !b.isClosed()
	}
}

func (b *sessionPTY) reconnectHolder(old *ptyhold.Client) (*ptyhold.Client, []byte, error) {
	sockPath := old.SockPath()
	metaPath := old.MetaPath()
	meta := old.Meta()
	var timing reconnectTiming
	if b.set != nil {
		b.set.mu.Lock()
		timing = b.set.reconnect
		b.set.mu.Unlock()
	}
	timing = timing.withDefaults()
	fastDeadline := time.Now().Add(timing.fastWindow)
	delay := time.Duration(0)
	loggedSlow := false
	var notRunningAttempts int
	for {
		if b.isClosed() {
			return nil, nil, errors.New("broker closed")
		}
		if delay > 0 && !b.waitRetry(delay) {
			return nil, nil, errors.New("broker closed")
		}
		ctx := context.Background()
		var cancel context.CancelFunc
		if timing.dialTimeout > 0 {
			ctx, cancel = context.WithTimeout(ctx, timing.dialTimeout)
		}
		c, replay, err := ptyhold.Dial(ctx, sockPath, metaPath, meta)
		if cancel != nil {
			cancel()
		}
		if err == nil {
			return c, replay, nil
		}
		if _, ok := errors.AsType[*ptyhold.ExitedError](err); ok {
			return nil, nil, err
		}
		alive := old.HolderAlive()
		if !alive {
			return nil, nil, err
		}
		if ptyhold.IsNotRunningError(err) {
			notRunningAttempts++
			if notRunningAttempts >= 3 {
				return nil, nil, err
			}
		}
		if time.Now().Before(fastDeadline) {
			if delay == 0 {
				delay = timing.initialDelay
			} else {
				delay *= 2
				if delay > timing.maxFastDelay {
					delay = timing.maxFastDelay
				}
			}
			continue
		}
		if !loggedSlow {
			loggedSlow = true
			log.Printf("session %d: %s pty holder still alive (pid %d, holder pid %d) after %s; continuing slow reconnect every %s: %v", b.key.sessionID, b.key.kind, old.Pid(), old.HolderPid(), timing.fastWindow, timing.slowDelay, err)
		}
		delay = timing.slowDelay
	}
}

// handleDisconnect attempts to reconnect to a live holder after readLoop sees
// ErrDisconnected. It returns true when the broker rejoined the same child
// process and readLoop should continue reading.
func (b *sessionPTY) handleDisconnect(oldClient *ptyhold.Client, err error) bool {
	pid := oldClient.Pid()
	holderPID := oldClient.HolderPid()
	log.Printf("session %d: %s pty connection dropped (pid %d, holder pid %d): %v", b.key.sessionID, b.key.kind, pid, holderPID, err)
	newClient, replay, rerr := b.reconnectHolder(oldClient)
	if rerr != nil {
		if b.isClosed() {
			return false
		}
		log.Printf("session %d: %s pty reconnect failed (pid %d, holder pid %d): %v", b.key.sessionID, b.key.kind, pid, holderPID, rerr)
		if ex, ok := errors.AsType[*ptyhold.ExitedError](rerr); ok && ex.HasCode {
			b.recordExitCode(ex.Code)
			log.Printf("session %d: %s pty exited (pid %d, code %d)", b.key.sessionID, b.key.kind, pid, ex.Code)
			return false
		}
		b.recordExit()
		return false
	}
	if newClient.Pid() != pid {
		newClient.Close()
		b.recordRunEnd(nil)
		log.Printf("session %d: %s pty reconnect saw different pid %d (expected %d); refusing to adopt", b.key.sessionID, b.key.kind, newClient.Pid(), pid)
		return false
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		newClient.Close()
		return false
	}
	b.proc = newClient
	if cols, rows := newClient.Size(); cols > 0 && rows > 0 {
		b.cols = cols
		b.rows = rows
	}
	if len(replay) > 0 {
		b.buf = newRingBuffer(replayBufferSize)
		b.buf.Write(replay)
		b.hasOutput = true
		b.lastOutput = time.Now()
		b.broadcastBinaryLocked(replayPayload(replay))
	}
	b.mu.Unlock()
	oldClient.Close()
	log.Printf("session %d: rejoined %s pty (pid %d, holder pid %d, marker %s)", b.key.sessionID, b.key.kind, newClient.Pid(), newClient.HolderPid(), b.marker)
	return true
}

// readLoop pumps bytes from the process's terminal into the ring buffer and fans
// them out to every attached client. If a detached holder connection drops
// while the holder is still alive, it reconnects with replay instead of
// shutting down the broker. On real exit it records the exit and shuts down.
func (b *sessionPTY) readLoop() {
	defer b.shutdown()
	buf := make([]byte, 4096)
	for {
		proc := b.currentProc()
		n, err := proc.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			b.mu.Lock()
			if b.closed {
				b.mu.Unlock()
				if err != nil {
					return
				}
				// Drain: a hung-up process may still be writing.
				continue
			}
			b.buf.Write(chunk)
			b.hasOutput = true
			b.lastOutput = time.Now()
			b.broadcastBinaryLocked(chunk)
			b.mu.Unlock()
		}
		if err == nil {
			continue
		}
		if b.isClosed() {
			return
		}
		if errors.Is(err, ptyhold.ErrDisconnected) {
			if oldClient, ok := proc.(*ptyhold.Client); ok {
				if b.handleDisconnect(oldClient, err) {
					continue
				}
				return
			}
		}
		// A terminal whose process has exited reads EIO, not EOF.
		if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.EIO) && !errors.Is(err, os.ErrClosed) {
			log.Printf("session %d %s pty read: %v", b.key.sessionID, b.key.kind, err)
		}
		// Before shutdown drops the broker, so no reader sees the agent
		// exited without its code.
		b.recordExit()
		if ec, ok := proc.(exitCoder); ok {
			if code, hasCode := ec.ExitCode(); hasCode {
				log.Printf("session %d: %s pty exited (pid %d, code %d)", b.key.sessionID, b.key.kind, procPID(proc), code)
			}
		}
		return
	}
}

// recordExit reports an agent that ended on its own.
func (b *sessionPTY) recordExit() {
	if proc, known := b.currentProc().(exitCoder); known {
		if code, ok := proc.ExitCode(); ok {
			b.recordExitCode(code)
			return
		}
	}
	b.recordRunEnd(nil)
}

// recordRunEnd reports the end of an agent process the server didn't close.
func (b *sessionPTY) recordRunEnd(code *int) {
	if b.key.kind == "agent" && b.set.onRunEnd != nil && !b.isClosed() {
		b.set.onRunEnd(b.key.sessionID, b.marker, code)
	}
}

func (b *sessionPTY) recordExitCode(code int) {
	b.recordRunEnd(&code)
	if b.key.kind != "agent" || b.set.onAgentExit == nil {
		return
	}
	if !b.isClosed() {
		b.set.onAgentExit(b.key.sessionID, &code)
	}
}

// broadcastBinaryLocked writes a chunk to every attached client, dropping
// any client whose write fails or times out. Caller must hold b.mu.
func (b *sessionPTY) broadcastBinaryLocked(p []byte) {
	var dead []*websocket.Conn
	for ws := range b.clients {
		_ = ws.SetWriteDeadline(time.Now().Add(clientWriteTimeout))
		if err := ws.WriteMessage(websocket.BinaryMessage, p); err != nil {
			dead = append(dead, ws)
		}
	}
	for _, ws := range dead {
		delete(b.clients, ws)
		_ = ws.Close()
	}
}

// shutdown notifies every attached client, hangs up the terminal, and removes the broker from the set. Idempotent.
func (b *sessionPTY) shutdown() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	if b.closedCh != nil {
		close(b.closedCh)
	}
	proc := b.proc
	clients := b.clients
	b.clients = map[*websocket.Conn]*clientView{}
	var final []byte
	if b.key.kind == "agent" && b.key.sessionID > 0 && b.set.onFinalScreen != nil {
		final = b.buf.Snapshot()
	}
	b.mu.Unlock()

	// Before the broker leaves the set, so whoever sees the agent gone also
	// sees what its screen said.
	if len(final) > 0 {
		b.set.onFinalScreen(b.key.sessionID, b.harness, b.model, final)
	}

	for ws := range clients {
		_ = ws.SetWriteDeadline(time.Now().Add(clientWriteTimeout))
		_ = ws.WriteMessage(websocket.TextMessage, []byte("\r\n[session ended]\r\n"))
		_ = ws.Close()
	}
	proc.Close()

	b.set.mu.Lock()
	if cur, ok := b.set.perSess[b.key]; ok && cur == b {
		delete(b.set.perSess, b.key)
	}
	b.set.mu.Unlock()
}

// register adds ws to the set of attached clients and replays the recent
// output buffer to it. Other already-attached clients are left alone — the
// session is shared across all attached devices.
func (b *sessionPTY) register(ws *websocket.Conn) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return errors.New("session ended")
	}
	_ = ws.SetWriteDeadline(time.Now().Add(clientWriteTimeout))
	if err := ws.WriteMessage(websocket.BinaryMessage, replayPayload(b.buf.Snapshot())); err != nil {
		return err
	}
	b.clients[ws] = &clientView{}
	return nil
}

// replayPayload is the first frame sent to a newly-attached client: a
// terminal Reset to Initial State (RIS, ESC c) followed by the raw PTY
// snapshot. The reset gives the receiving terminal a known parser/mode/cursor
// state before replay; without it, a snapshot that begins mid-escape-sequence
// or carries over alt-screen state can leave visible artifacts on screen
// (the kind users would otherwise clear with Ctrl+L).
func replayPayload(snap []byte) []byte {
	out := make([]byte, 0, len(snap)+2)
	out = append(out, 0x1b, 'c')
	return append(out, snap...)
}

// unregister removes ws from the attached set and reapplies the aggregated
// PTY size now that this client's reported dimensions no longer constrain
// the others.
func (b *sessionPTY) unregister(ws *websocket.Conn) {
	b.mu.Lock()
	if _, ok := b.clients[ws]; !ok {
		b.mu.Unlock()
		return
	}
	delete(b.clients, ws)
	if len(b.clients) == 0 {
		b.typingLen = 0
	}
	cols, rows := b.aggregateSizeLocked()
	apply := cols != 0 && rows != 0 && (cols != b.cols || rows != b.rows)
	if apply {
		b.cols = cols
		b.rows = rows
	}
	proc := b.proc
	b.mu.Unlock()
	if apply {
		_ = proc.Resize(cols, rows)
	}
}

// write forwards stdin from an attached client to the process. Any
// currently-attached client may write — multiple devices share the session.
// Writes from a connection that is no longer attached are silently dropped.
func (b *sessionPTY) write(from *websocket.Conn, p []byte) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	if _, ok := b.clients[from]; !ok {
		b.mu.Unlock()
		return nil
	}
	b.lastInput = time.Now()
	b.typingLen = trackTyping(b.typingLen, p)
	if resetsPrompt(p) {
		b.submittedAt = b.lastInput
	}
	proc := b.proc
	b.mu.Unlock()
	_, err := proc.Write(p)
	return err
}

// resetsPrompt reports whether p enters or cancels what is at the prompt.
func resetsPrompt(p []byte) bool {
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '\r', '\n', 0x03:
			return true
		case 0x1b:
			end := skipEscape(p, i)
			if escapeResets(p[i : end+1]) {
				return true
			}
			i = end
		}
	}
	return false
}

// trackTyping updates an approximate count of unsubmitted characters typed by
// an attached terminal client. Escape sequences (focus events, arrows, mouse
// reports) are skipped so terminal chatter never looks like active typing,
// except the ones that submit or clear the prompt: a lone Esc, and Enter,
// Esc, Ctrl-C or Ctrl-U encoded by the kitty keyboard protocol (CSI code;mods
// u, which ghostty-web sends once a TUI such as Claude Code enables it) or by
// xterm's modifyOtherKeys (CSI 27;mods;code ~). The count is only an
// estimate: the director's notice queue lets it go stale once input stops.
func trackTyping(cur int, p []byte) int {
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c == '\r' || c == '\n' || c == 0x03 || c == 0x15:
			cur = 0
		case c == 0x7f || c == 0x08:
			if cur > 0 {
				cur--
			}
		case c == 0x1b:
			end := skipEscape(p, i)
			if escapeResets(p[i : end+1]) {
				cur = 0
			}
			i = end
		case c >= 0x20 && (c < 0x7f || c >= 0xc0):
			cur++
		}
	}
	return cur
}

// escapeResets reports whether seq, one escape sequence as skipEscape bounds
// it, is a key that submits or clears the prompt.
func escapeResets(seq []byte) bool {
	switch {
	case len(seq) == 1, len(seq) == 2 && seq[1] == 0x1b:
		return true // Esc pressed alone (or twice)
	case len(seq) < 4 || seq[1] != '[':
		return false
	}
	params := strings.Split(string(seq[2:len(seq)-1]), ";")
	var code, mods string
	switch seq[len(seq)-1] {
	case 'u': // kitty: CSI code[:alt...][;mods[:event]][;text] u
		code = params[0]
		if len(params) > 1 {
			mods = params[1]
		}
	case '~': // modifyOtherKeys: CSI 27;mods;code ~
		if len(params) != 3 || params[0] != "27" {
			return false
		}
		code, mods = params[2], params[1]
	default:
		return false
	}
	code, _, _ = strings.Cut(code, ":")
	mods, _, _ = strings.Cut(mods, ":")
	m := 1
	if mods != "" {
		n, err := strconv.Atoi(mods)
		if err != nil || n < 1 {
			return false
		}
		m = n
	}
	// Modifier bits are mods-1; ignore Caps Lock (64) and Num Lock (128).
	bits := (m - 1) &^ (64 | 128)
	const ctrl = 4
	switch code {
	case "13", "27": // Enter, Esc
		return bits == 0
	case "99", "117": // c, u
		return bits == ctrl
	}
	return false
}

// skipEscape advances past an ANSI escape sequence starting at p[i] == 0x1b
// and returns the index of its last byte.
func skipEscape(p []byte, i int) int {
	if i+1 >= len(p) {
		return i
	}
	switch p[i+1] {
	case '[': // CSI: parameters/intermediates then final byte 0x40..0x7e
		for j := i + 2; j < len(p); j++ {
			if p[j] >= 0x40 && p[j] <= 0x7e {
				return j
			}
		}
		return len(p) - 1
	case ']': // OSC: terminated by BEL or ST (ESC \)
		for j := i + 2; j < len(p); j++ {
			if p[j] == 0x07 {
				return j
			}
			if p[j] == 0x1b && j+1 < len(p) && p[j+1] == '\\' {
				return j + 1
			}
		}
		return len(p) - 1
	case 'O': // SS3: ESC O <byte>
		if i+2 < len(p) {
			return i + 2
		}
		return len(p) - 1
	default:
		return i + 1
	}
}

// resize records this client's reported dimensions and applies the
// aggregated PTY size (min cols, min rows across all attached clients) to
// the terminal. Aggregating to the minimum matches tmux's default
// non-aggressive resize: every viewer sees complete output, the larger
// device gets blank padding rather than the smaller one seeing wraparound.
func (b *sessionPTY) resize(from *websocket.Conn, cols, rows uint) error {
	if cols == 0 || rows == 0 {
		return nil
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	view, ok := b.clients[from]
	if !ok {
		b.mu.Unlock()
		return nil
	}
	view.cols = cols
	view.rows = rows
	aggCols, aggRows := b.aggregateSizeLocked()
	apply := aggCols != 0 && aggRows != 0 && (aggCols != b.cols || aggRows != b.rows)
	if apply {
		b.cols = aggCols
		b.rows = aggRows
	}
	proc := b.proc
	b.mu.Unlock()
	if !apply {
		return nil
	}
	return proc.Resize(aggCols, aggRows)
}

// aggregateSizeLocked returns the smallest non-zero cols and rows reported
// across all attached clients. Returns (0, 0) when no client has reported a
// size yet. Caller must hold b.mu.
func (b *sessionPTY) aggregateSizeLocked() (uint, uint) {
	var cols, rows uint
	for _, v := range b.clients {
		if v.cols != 0 && (cols == 0 || v.cols < cols) {
			cols = v.cols
		}
		if v.rows != 0 && (rows == 0 || v.rows < rows) {
			rows = v.rows
		}
	}
	return cols, rows
}
