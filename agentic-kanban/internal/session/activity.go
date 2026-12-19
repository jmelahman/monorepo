package session

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

// Activity states for a session's agent PTY.
const (
	ActivityWorking         = "working"
	ActivityWaitingForInput = "waiting-for-input"
	ActivityPromptBlocked   = "prompt-blocked"
	ActivityReviewing       = "reviewing"
	ActivityExited          = "exited"
)

const (
	// WorkingWindow is how recently a PTY must have produced output to be
	// considered actively working without a hook update.
	WorkingWindow = 30 * time.Second
	// StartupGrace treats a newly spawned agent PTY with no output yet as
	// working while its TUI initializes.
	StartupGrace = 15 * time.Second
	// PromptBlockedGrace avoids falsely flagging streaming output that mentions
	// confirmation words while the agent is still actively printing.
	PromptBlockedGrace = 5 * time.Second
	// HookWorkingMaxIdle caps how long a "working" DB hook status keeps an
	// agent classified as working with zero PTY output.
	HookWorkingMaxIdle = 2 * time.Minute
)

// ActivityInfo summarizes the live activity state of a session's agent.
type ActivityInfo struct {
	State        string     `json:"activity"`
	AgentRunning bool       `json:"agent_running"`
	LastOutputAt *time.Time `json:"last_output_at,omitempty"`
	IdleSeconds  int64      `json:"idle_seconds,omitempty"`
	Harness      string     `json:"harness,omitempty"`
}

func (b *sessionPTY) activitySnapshot() (harnessID string, startedAt, lastOutputAt time.Time, screen []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.harness, b.started, b.lastOutput, b.buf.Snapshot()
}

// SessionActivity classifies the live activity of a session's agent PTY using
// PTY output recency, the screen tail's prompt markers, and the DB status.
func (m *Manager) SessionActivity(id int64, dbStatus string) ActivityInfo {
	if m == nil {
		return ClassifyActivity(time.Now().UTC(), false, dbStatus, "", time.Time{}, time.Time{}, nil)
	}
	b := m.brokers.get(id, "agent")
	if b == nil {
		return ClassifyActivity(time.Now().UTC(), false, dbStatus, "", time.Time{}, time.Time{}, nil)
	}
	harnessID, startedAt, lastOutputAt, screen := b.activitySnapshot()
	return ClassifyActivity(time.Now().UTC(), true, dbStatus, harnessID, startedAt, lastOutputAt, screen)
}

// ClassifyActivity computes an ActivityInfo from raw broker observations.
// Exposed for deterministic unit tests.
func ClassifyActivity(now time.Time, running bool, dbStatus, harnessID string, startedAt, lastOutputAt time.Time, rawScreen []byte) ActivityInfo {
	if !running {
		state := ActivityExited
		if dbStatus == ActivityReviewing {
			state = ActivityReviewing
		}
		return ActivityInfo{
			State:        state,
			AgentRunning: false,
			Harness:      harnessID,
		}
	}

	ref := startedAt
	var lastOut *time.Time
	if !lastOutputAt.IsZero() {
		ref = lastOutputAt
		t := lastOutputAt.UTC()
		lastOut = &t
	}
	var idle time.Duration
	if !ref.IsZero() && now.After(ref) {
		idle = now.Sub(ref)
	}
	info := ActivityInfo{
		AgentRunning: true,
		LastOutputAt: lastOut,
		IdleSeconds:  int64(idle.Seconds()),
		Harness:      harnessID,
	}

	if dbStatus == ActivityReviewing {
		info.State = ActivityReviewing
		return info
	}

	if dbStatus == "awaiting_perm" {
		info.State = ActivityPromptBlocked
		return info
	}

	tailLines := screenTailLines(rawScreen)
	if idle >= PromptBlockedGrace && looksPromptBlocked(tailLines) {
		info.State = ActivityPromptBlocked
		return info
	}

	// agy fires its Stop hook when a turn ends even while a background task is
	// still running. Its footer keeps showing the task count or a spinner, so
	// the worker is still working even if the hook reported idle.
	// See REGRESSIONS.md: "agy's Stop hook fires while background tasks still run"
	if harnessID == "agy" && AgyBackgroundTasksRunning(rawScreen) {
		info.State = ActivityWorking
		return info
	}

	if harnessID == "opencode" && len(tailLines) > 0 && OpenCodeBusyLine(tailLines[0]) {
		info.State = ActivityWorking
		return info
	}

	// If a harness hook explicitly reported idle and the screen shows a ready
	// input prompt, report waiting-for-input immediately rather than waiting
	// for WorkingWindow to expire.
	if dbStatus == "idle" && looksWaitingForInput(harnessID, tailLines) {
		info.State = ActivityWaitingForInput
		return info
	}

	if !lastOutputAt.IsZero() && idle <= WorkingWindow {
		info.State = ActivityWorking
		return info
	}
	if lastOutputAt.IsZero() && !startedAt.IsZero() && idle <= StartupGrace {
		info.State = ActivityWorking
		return info
	}
	if dbStatus == "working" && idle <= HookWorkingMaxIdle {
		info.State = ActivityWorking
		return info
	}

	info.State = ActivityWaitingForInput
	return info
}

var activityAnsiRe = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])`)

// screenTailLines strips ANSI control sequences from the tail of raw PTY bytes
// and returns up to promptTailLines non-empty trimmed lines from the end.
func screenTailLines(raw []byte) []string {
	const maxLines = promptTailLines
	if len(raw) == 0 {
		return nil
	}
	const maxScan = 4096
	if len(raw) > maxScan {
		raw = raw[len(raw)-maxScan:]
	}
	cleaned := activityAnsiRe.ReplaceAllString(string(raw), "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")
	parts := strings.Split(cleaned, "\n")
	lines := make([]string, 0, maxLines)
	for i := len(parts) - 1; i >= 0 && len(lines) < maxLines; i-- {
		line := strings.TrimSpace(parts[i])
		if line == "" {
			continue
		}
		lines = append(lines, line)
	}
	return lines
}

const (
	// promptTailLines is how many of the screen's last lines are searched for
	// a prompt. Escape sequences split a TUI's footer into many short pieces:
	// agy's "Run this command?" sits 14 pieces above the bottom of its screen.
	promptTailLines = 20
	// agyFooterLines bounds the fallback search when no prompt line anchors
	// the live footer, so old scrollback frames can't keep a worker working.
	agyFooterLines = 5
)

var promptBlockedPatterns = []string{
	// Antigravity (agy): "Requesting permission for: <cmd>", "Run this
	// command?", then "1. Yes, run command", "2. Yes, and always allow ...".
	// See testdata/agy-run-command-prompt.raw.
	"requesting permission for",
	"run this command?",
	"yes, and always allow",
	// Codex CLI approval menu: "Yes, proceed (y)", "Yes, and don't ask again
	// for commands that..." under a "Press enter to confirm or esc to cancel"
	// footer. --ask-for-approval never keeps it away, so this is a backstop.
	// See https://github.com/openai/codex/blob/main/codex-rs/tui/src/bottom_pane/approval_overlay.rs
	"yes, proceed",
	"and don't ask again",
	"no, and tell codex",
	"would you like to run the following command?",
	"press enter to confirm or esc to cancel",
	"do you want to proceed",
	"allow once",
	"allow always",
	"allow for this session",
	"approve this",
	"permission required",
	"needs your permission",
	"trust this folder",
	"press enter to continue",
	"(y/n)",
	"[y/n]",
	"[y/n/a]",
}

// permissionPromptShown reports whether rawScreen ends on a permission or
// approval prompt rather than the agent's ready input prompt, whose footer
// replaces the prompt's once it is answered.
func permissionPromptShown(rawScreen []byte) bool {
	tail := screenTailLines(rawScreen)
	return looksPromptBlocked(tail) && !looksWaitingForInput("", tail)
}

func looksPromptBlocked(tailLines []string) bool {
	for _, line := range tailLines {
		lower := strings.ToLower(line)
		for _, pat := range promptBlockedPatterns {
			if strings.Contains(lower, pat) {
				return true
			}
		}
	}
	return false
}

var readyPromptMarkers = []string{
	"type your message",
	"ask anything",
	"send a message",
	"enter a prompt",
	"? for shortcuts",
	"shift+tab to cycle",
}

// OpenCodeBusyLine checks the newest line only. Old spinner frames remain
// in PTY history even after OpenCode returns to its input prompt.
// See REGRESSIONS.md: "OpenCode can report finished during a spinner redraw"
func OpenCodeBusyLine(line string) bool {
	return strings.ContainsAny(line, "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏") ||
		strings.Contains(strings.ToLower(line), "esc to interrupt")
}

var agyTaskCountRe = regexp.MustCompile(`[1-9][0-9]*task\(s\)`)

// AgyBackgroundTasksRunning reports whether an agy screen's live footer still
// shows a running background task: its "<N> task(s)" footer or the spinner
// glyph it animates with. A turn's Stop hook can fire while one is running.
// Only the current footer/prompt area below the newest prompt line is
// checked, so old redraw frames earlier in the raw PTY history are ignored.
func AgyBackgroundTasksRunning(rawScreen []byte) bool {
	lines := screenTailLines(rawScreen)
	if len(lines) == 0 {
		return false
	}
	end := len(lines)
	anchored := false
	for i, line := range lines {
		if isAgyPromptLine(line) {
			end = i + 1
			anchored = true
			break
		}
		if isAgyShortcutsFooter(lines, i) {
			end = i + 3
			anchored = true
			break
		}
	}
	if !anchored {
		end = min(end, agyFooterLines)
	}
	// screenTailLines returns newest-first pieces. Reverse them, then strip
	// escapes/whitespace so text the TUI split with cursor moves (such as
	// "1 task(s)") still matches.
	var b strings.Builder
	for i := end - 1; i >= 0; i-- {
		b.WriteString(lines[i])
	}
	text := string(screenText([]byte(b.String())))
	if agyTaskCountRe.MatchString(text) {
		return true
	}
	for _, r := range text {
		// Braille patterns are the spinner agy animates in its footer.
		if r >= 0x2800 && r <= 0x28ff {
			return true
		}
	}
	return false
}

func isAgyPromptLine(line string) bool {
	if line == ">" || line == "❯" || strings.HasPrefix(line, "> ") || strings.HasPrefix(line, "❯ ") {
		return true
	}
	lower := strings.ToLower(line)
	for _, pat := range readyPromptMarkers {
		if strings.Contains(lower, pat) {
			return true
		}
	}
	return false
}

// isAgyShortcutsFooter spots agy's "? for shortcuts" footer when cursor moves
// split it into three screenTailLines pieces (newest-first: shortcuts, for, ?).
func isAgyShortcutsFooter(lines []string, i int) bool {
	return i+2 < len(lines) &&
		strings.EqualFold(lines[i], "shortcuts") &&
		strings.EqualFold(lines[i+1], "for") &&
		lines[i+2] == "?"
}

func looksWaitingForInput(_ string, tailLines []string) bool {
	limit := min(len(tailLines), 5)
	for _, line := range tailLines[:limit] {
		lower := strings.ToLower(line)
		if line == ">" || line == "❯" || strings.HasPrefix(line, "❯ ") || strings.HasPrefix(line, "> ") {
			return true
		}
		for _, pat := range readyPromptMarkers {
			if strings.Contains(lower, pat) {
				return true
			}
		}
	}
	return false
}

// ScreenTail returns up to n of the last non-empty lines of a raw PTY
// screen, oldest first, with ANSI control sequences stripped.
func ScreenTail(raw []byte, n int) []string {
	if n <= 0 || len(raw) == 0 {
		return nil
	}
	const maxScan = 16384
	if len(raw) > maxScan {
		raw = raw[len(raw)-maxScan:]
	}
	cleaned := activityAnsiRe.ReplaceAllString(string(raw), "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")
	parts := strings.Split(cleaned, "\n")
	lines := make([]string, 0, n)
	for i := len(parts) - 1; i >= 0 && len(lines) < n; i-- {
		if line := strings.TrimSpace(parts[i]); line != "" {
			lines = append(lines, line)
		}
	}
	slices.Reverse(lines)
	return lines
}
