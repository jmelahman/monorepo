package session

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/vtscreen"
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

func (b *sessionPTY) activitySnapshot() (harnessID string, startedAt, lastOutputAt time.Time, screen []byte, cols, rows uint) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.harness, b.started, b.lastOutput, b.buf.Snapshot(), b.cols, b.rows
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
	harnessID, startedAt, lastOutputAt, screen, cols, rows := b.activitySnapshot()
	return ClassifyActivitySize(time.Now().UTC(), true, dbStatus, harnessID, startedAt, lastOutputAt, screen, int(cols), int(rows))
}

// ClassifyActivity computes an ActivityInfo from raw broker observations at
// the default terminal size. Exposed for deterministic unit tests.
func ClassifyActivity(now time.Time, running bool, dbStatus, harnessID string, startedAt, lastOutputAt time.Time, rawScreen []byte) ActivityInfo {
	return ClassifyActivitySize(now, running, dbStatus, harnessID, startedAt, lastOutputAt, rawScreen, 0, 0)
}

// ClassifyActivitySize is ClassifyActivity with the PTY's terminal size, so
// full-screen TUIs are rendered as the user saw them before their prompt and
// busy markers are classified.
func ClassifyActivitySize(now time.Time, running bool, dbStatus, harnessID string, startedAt, lastOutputAt time.Time, rawScreen []byte, cols, rows int) ActivityInfo {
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

	tailLines := screenTailLines(rawScreen)
	rendered := renderedTailLines(rawScreen, cols, rows)
	idleAt := renderedIdlePromptIndex(harnessID, rendered)

	// Scan rendered permission-dialog lines independently of a visible idle
	// prompt: Codex keeps its "› Ask Codex to do anything" placeholder below an
	// active approval dialog, so truncating at the prompt would hide the
	// dialog and misreport the worker as waiting-for-input.
	blockScan := min(len(rendered), promptTailLines)
	blocked := promptBlockedFor(harnessID, rendered[:blockScan])
	// A visible ready prompt below the dialog is the normal layout for a
	// Codex approval dialog; don't let it mask the dialog before the grace
	// period or rely on the stored awaiting_perm status.
	if blocked && (dbStatus == "awaiting_perm" || idleAt >= 0 || idle >= PromptBlockedGrace) {
		info.State = ActivityPromptBlocked
		return info
	}

	// agy and Claude can fire their Stop hooks while background tasks or shells
	// are still running. Their footers keep showing the active count (or agy's
	// spinner), so the worker is still working even if the hook reported idle.
	if screenSignalsWorking(harnessID, rawScreen, rendered, cols, rows) {
		info.State = ActivityWorking
		return info
	}

	// TUIs with a complete busy-screen signal (Codex and OpenCode) can trust
	// a rendered ready prompt over a stale working hook or recent status-line
	// repaint. Claude and agy keep their composer prompt or bare glyph visible
	// while a turn is still running, so for them only trust a prompt when the
	// idle hook reported idle; fresh output keeps the worker working.
	// See REGRESSIONS.md: "Server restart reconciles worker activity and idle prompts"
	if idleAt >= 0 && (renderedPromptOverridesWorking(harnessID) || dbStatus == "idle") {
		info.State = ActivityWaitingForInput
		return info
	}

	// If a harness hook explicitly reported idle and the raw tail shows a
	// ready input prompt, report waiting-for-input immediately rather than
	// waiting for WorkingWindow to expire. Bare prompt glyphs stay limited to
	// this idle-hook path: an approval dialog's "> 1. Yes" option starts with
	// one too.
	if dbStatus == "idle" && looksWaitingForInput(harnessID, tailLines) {
		info.State = ActivityWaitingForInput
		return info
	}

	// A stored awaiting_perm state can be stale after the prompt was answered
	// while the server or director was unavailable. A positive busy signal
	// (agy background tasks, an OpenCode spinner/busy line, or Codex's working
	// status, checked above) or a rendered idle prompt overrides it. Recent
	// output alone, including startup grace on a recovered PTY, must not: an
	// unrecognized dialog or screen keeps the stored prompt-blocked state
	// rather than inventing a working report.
	awaitingPermFallback := dbStatus == "awaiting_perm"
	// Claude Code fires no hook when a prompt is dismissed, and its idle
	// reminder reports waiting too: its input box, quiet and with no dialog,
	// outranks the stored status, as in classifyTurn.
	if awaitingPermFallback && harnessID == "claude" && idle >= PromptBlockedGrace &&
		bareInputIndex(rendered) >= 0 && !dialogShown(harnessID, rendered) && !busyShown(harnessID, rendered) {
		info.State = ActivityWaitingForInput
		return info
	}
	if !awaitingPermFallback && !lastOutputAt.IsZero() && idle <= WorkingWindow {
		info.State = ActivityWorking
		return info
	}
	if !awaitingPermFallback && lastOutputAt.IsZero() && !startedAt.IsZero() && idle <= StartupGrace {
		info.State = ActivityWorking
		return info
	}
	if dbStatus == "working" && idle <= HookWorkingMaxIdle {
		info.State = ActivityWorking
		return info
	}

	if awaitingPermFallback {
		info.State = ActivityPromptBlocked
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
	// renderedPromptLines bounds the rendered screen lines searched for an
	// idle prompt or busy status: enough to include OpenCode's input box
	// above its footer and Codex's status line above its prompt, but not old
	// scrollback.
	renderedPromptLines = 8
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
	"permission required",
	"needs your permission",
	"trust this folder",
	"press enter to continue",
	"(y/n)",
	"[y/n]",
	"[y/n/a]",
}

var (
	// codexIdleFooterRe matches Codex's persistent idle footer/status hints
	// (never dialog confirmation/cancel footers like "esc to cancel").
	codexIdleFooterRe = regexp.MustCompile(`(?i)(?:\?\s+for\s+shortcuts\b|\b\d+%\s+context\s+left\b|\b\d+[hd]\s+limit\s+resets\b)`)
	// codexDialogFooterRe matches Codex's approval/dialog confirmation footer,
	// anchored to the whole line so ordinary prose mentioning the keys does not match.
	codexDialogFooterRe = regexp.MustCompile(`(?i)^(?:press\s+enter\s+to\s+confirm(?:\s+or\s+esc\s+to\s+(?:cancel|go\s+back))?|enter\s+to\s+confirm(?:\s*[·•│┃|]\s*|\s+or\s+)esc\s+to\s+(?:cancel|go\s+back)|esc\s+to\s+(?:cancel|go\s+back)(?:\s+this\s+request)?)$`)
	// codexApprovalOptionRe matches a numbered Codex approval menu option at
	// the bottom of a dialog when the footer is absent or scrolled off.
	codexApprovalOptionRe = regexp.MustCompile(`(?i)^(?:[›>•*]\s*)?[1-9]\.\s+(?:yes,\s+(?:proceed|just\s+this\s+once|and\s+don't\s+ask\s+again|and\s+allow\b|grant\s+these\s+permissions\b|grant\s+for\s+this\s+turn\b)|no,\s+(?:and\s+tell\s+codex|continue\s+without\s+running|and\s+block\s+this\s+host))`)
	// codexApprovalQuestionRe matches a Codex approval prompt heading at the
	// bottom of the dialog before options render.
	codexApprovalQuestionRe = regexp.MustCompile(`(?i)^(?:would\s+you\s+like\s+to\s+(?:run\s+the\s+following\s+command|make\s+the\s+following\s+edits|grant\s+these\s+permissions|send\s+input\s+to\b).*\?|do\s+you\s+want\s+to\s+approve\s+network\s+access\s+to\b.*\?)$`)
)

func isCodexTrailingChrome(line string) bool {
	if line == "" || isPureBoxDrawingLine(line) || isBoxBorderLine(line) || isBareOrPlaceholderPrompt(line) {
		return true
	}
	if cancelFooterRe.MatchString(line) {
		return false
	}
	return codexIdleFooterRe.MatchString(line)
}

// codexPromptBlocked reports whether a rendered Codex screen (lines newest
// first) currently ends on a live approval or confirmation dialog, ignoring
// finished-turn prose or echoed user prompts above the composer. Codex keeps
// its "› Ask Codex to do anything" placeholder and "? for shortcuts" footer
// below a live approval overlay, so strip only that trailing idle chrome and
// require the bottom-most content line itself to be a Codex dialog footer,
// numbered approval option, or approval question.
func codexPromptBlocked(lines []string) bool {
	i := 0
	for i < len(lines) && i < renderedPromptLines && isCodexTrailingChrome(lines[i]) {
		i++
	}
	if i >= len(lines) {
		return false
	}
	rest := lines[i:]
	bottom := rest[0]
	if codexDialogFooterRe.MatchString(bottom) ||
		codexApprovalOptionRe.MatchString(bottom) ||
		codexApprovalQuestionRe.MatchString(bottom) {
		return true
	}
	if len(rest) >= 2 && codexDialogFooterRe.MatchString(rest[1]+" "+bottom) {
		return true
	}
	return false
}

// promptBlockedFor reports whether the rendered screen lines (newest first)
// show a live permission prompt for harnessID.
func promptBlockedFor(harnessID string, rendered []string) bool {
	if harnessID == "codex" {
		return codexPromptBlocked(rendered)
	}
	return looksPromptBlocked(rendered)
}

// permissionPromptShownFor reports whether rawScreen currently ends on a
// permission prompt for harnessID. Codex renders through vtscreen so its
// trailing placeholder/footer chrome is separated from live approval dialogs
// rather than flagging finished-turn text.
func permissionPromptShownFor(harnessID string, rawScreen []byte, cols, rows int) bool {
	if harnessID == "codex" {
		if cols <= 0 || rows <= 0 {
			cols, rows = 120, 40
		}
		rendered := renderedTailLines(rawScreen, cols, rows)
		return codexPromptBlocked(rendered[:min(len(rendered), promptTailLines)])
	}
	return permissionPromptShown(rawScreen)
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
		// A running agy background-task row ("● [HH:MM:SS] <cmd> running")
		// echoes the command text and is never a permission prompt; the
		// optional bullet covers raw lines split by ANSI color escapes.
		if agyTaskStatusRawRe.MatchString(line) {
			continue
		}
		lower := strings.ToLower(line)
		for _, pat := range promptBlockedPatterns {
			if strings.Contains(lower, pat) {
				return true
			}
		}
	}
	return false
}

// readyPromptMarkers are real input-placeholder anchors. Persistent footer
// hints such as "? for shortcuts" and "shift+tab to cycle" stay visible while
// a worker is busy, so they must not count as a ready prompt or truncate the
// permission-dialog scan.
var readyPromptMarkers = []string{
	"type your message",
	"ask anything",
	"ask codex",
	"ask a follow-up question",
	"send a message",
	"enter a prompt",
}

// OpenCodeBusyLine checks one rendered status line for a live spinner or
// interrupt hint. Old spinner frames remain in raw PTY history even after
// OpenCode returns to its input prompt, so callers pass rendered screen lines.
var (
	opencodeInterruptRe   = regexp.MustCompile(`(?i)\besc\s+(?:to\s+)?interrupt\b`)
	opencodeSpinnerBarRe  = regexp.MustCompile(`[⬝⬞▪▫■□]{3,}`)
	opencodeStatusModelRe = regexp.MustCompile(`(?i)^build\s*·.*\bopencode(?:\s+\w+)?$`)
	statusFooterHintRe    = regexp.MustCompile(`(?i)(?:\bctrl\+p\s+commands\b|\bshift\+tab\s+(?:agents|to\s+cycle)\b|\?\s+for\s+shortcuts\b|\besc\s+(?:to\s+)?(?:cancel|dismiss|interrupt)\b)`)
	bareVersionRe         = regexp.MustCompile(`^v?\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?$`)
	bareAgyTaskCountRe    = regexp.MustCompile(`^[1-9][0-9]*\s*task\(s\)$`)
	agyTaskStatusLineRe   = regexp.MustCompile(`(?i)^[●•◦○*]\s*\[\d{1,2}:\d{2}:\d{2}\]\s+.+\s+running$`)
	agyTaskStatusRawRe    = regexp.MustCompile(`(?i)^(?:[●•◦○*]\s*)?\[\d{1,2}:\d{2}:\d{2}\]\s+.+\s+running$`)
	claudeBackgroundRe    = regexp.MustCompile(`(?i)\b([1-9][0-9]*)\s+(?:background\s+)?(?:shell|task)s?\s+(?:still\s+)?running\b`)
	claudeStatusSegmentRe = regexp.MustCompile(`(?i)(?:^|[·•│┃|])\s*[1-9][0-9]*\s+(?:background\s+)?(?:shell|task)s?\s+(?:still\s+)?running\b(?:\s*(?:[·•│┃|()]|$))`)
)

func OpenCodeBusyLine(line string) bool {
	return strings.ContainsAny(line, "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏") ||
		opencodeInterruptRe.MatchString(line) ||
		opencodeSpinnerBarRe.MatchString(line)
}

// IsSpinnerOrStatusLine reports whether line is a terminal spinner, progress
// bar, box border, version badge, or TUI status-bar/footer line that should not
// be used as the summary line of a worker notice.
func IsSpinnerOrStatusLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return true
	}
	for _, r := range trimmed {
		// Braille patterns are animated spinners across agy, Claude, Codex and OpenCode.
		if r >= 0x2800 && r <= 0x28ff {
			return true
		}
	}
	if opencodeSpinnerBarRe.MatchString(trimmed) || OpenCodeBusyLine(trimmed) {
		return true
	}
	if isPureBoxDrawingLine(trimmed) || isBoxBorderLine(trimmed) {
		return true
	}
	inner := strings.TrimSpace(strings.Trim(trimmed, "┃│║"))
	if inner == "" || isBareOrPlaceholderPrompt(inner) {
		return true
	}
	if codexBusyLine(inner) {
		return true
	}
	if isOpencodeTurnCompleteLine(inner) || opencodeStatusModelRe.MatchString(inner) {
		return true
	}
	if statusFooterHintRe.MatchString(inner) || strings.EqualFold(inner, "ctrl+p") || strings.EqualFold(inner, "commands") {
		return true
	}
	if bareVersionRe.MatchString(inner) || bareAgyTaskCountRe.MatchString(inner) ||
		agyTaskStatusLineRe.MatchString(inner) || claudeStatusSegmentRe.MatchString(inner) {
		return true
	}
	return false
}

// isBoxBorderLine reports whether a line is framed by horizontal or corner
// box-drawing characters (such as "╭─── Title ───╮" or "╰─────╯"), rather
// than ordinary prose.
func isBoxBorderLine(s string) bool {
	runes := []rune(s)
	if len(runes) == 0 {
		return false
	}
	isFrame := func(r rune) bool {
		switch r {
		case '╭', '╮', '╰', '╯', '┌', '┐', '└', '┘', '├', '┤', '┬', '┴', '┼', '─', '━', '═', '▀', '▄', '▁', '▂', '▃', '▅', '▆', '▇', '█':
			return true
		}
		return false
	}
	return isFrame(runes[0]) || isFrame(runes[len(runes)-1])
}

func screenSignalsWorking(harnessID string, rawScreen []byte, rendered []string, cols, rows int) bool {
	switch harnessID {
	case "agy":
		return AgyBackgroundTasksRunning(rawScreen, cols, rows)
	case "claude":
		return ClaudeBackgroundTasksRunning(rawScreen, cols, rows)
	case "opencode":
		return len(rendered) > 0 && OpenCodeBusyLines(rendered)
	case "codex":
		return codexBusy(rendered)
	}
	return false
}

// isBareOrPlaceholderPrompt reports whether line is an empty input prompt
// glyph (">", "❯", "›") or an idle composer placeholder, never ordinary prose
// or a markdown blockquote carrying real text.
func isBareOrPlaceholderPrompt(line string) bool {
	switch line {
	case ">", "❯", "›", "$":
		return true
	}
	rest := line
	for _, prefix := range []string{"> ", "❯ ", "› "} {
		if after, ok := strings.CutPrefix(line, prefix); ok {
			rest = strings.TrimSpace(after)
			break
		}
	}
	if rest == "" {
		return true
	}
	lower := strings.ToLower(rest)
	for _, pat := range readyPromptMarkers {
		if strings.HasPrefix(lower, pat) {
			return true
		}
	}
	return false
}

// ClaudeBackgroundTasksRunning reports whether a Claude Code screen's live
// rendered footer still shows running background shells or tasks (e.g.
// "1 shell still running" or "2 background tasks running"). Only the bottom
// footer lines are checked, and lines above the composer prompt must be
// anchored as status segments so prose quoting the phrase does not match.
func ClaudeBackgroundTasksRunning(rawScreen []byte, cols, rows int) bool {
	lines := renderedTailLines(rawScreen, cols, rows)
	if len(lines) == 0 {
		return false
	}
	idleAt := renderedIdlePromptIndex("claude", lines)
	limit := min(len(lines), renderedPromptLines)
	for i, line := range lines[:limit] {
		if idleAt >= 0 && i <= idleAt {
			if claudeBackgroundRe.MatchString(line) {
				return true
			}
			continue
		}
		if i < 5 && claudeStatusSegmentRe.MatchString(line) {
			return true
		}
	}
	return false
}

func isPureBoxDrawingLine(s string) bool {
	has := false
	for _, r := range s {
		if r == ' ' || r == '\t' {
			continue
		}
		if r >= 0x2500 && r <= 0x259f {
			has = true
			continue
		}
		return false
	}
	return has
}

// OpenCodeBusyLines reports whether the live bottom of the rendered OpenCode
// screen still shows a spinner or interrupt hint. Newer OpenCode footers put
// the busy line below the prompt box (sometimes with a version line below it)
// and spell the hint "esc interrupt", so checking only the newest line misses
// a running turn.
func OpenCodeBusyLines(lines []string) bool {
	limit := min(len(lines), 5)
	return slices.ContainsFunc(lines[:limit], OpenCodeBusyLine)
}

// OpenCodeScreenBusy reports whether the live rendered OpenCode screen shows
// a spinner or interrupt hint in its bottom footer lines.
func OpenCodeScreenBusy(raw []byte, cols, rows int) bool {
	return OpenCodeBusyLines(renderedTailLines(raw, cols, rows))
}

// opencodeTurnCompleteRe matches OpenCode's end-of-turn completion line, such
// as "▣ Build · DeepSeek V4.1 Flash · 5m 59s · 189.2 tok/s" or
// "Build · Claude Sonnet 4.6 · 12.1s". The elapsed time marks the turn as
// settled: while a turn runs the same footer omits the duration.
var opencodeTurnCompleteRe = regexp.MustCompile(`(?i)^[^a-z0-9]*build\s*·.*·\s*(?:\d+h\s*)?(?:\d+m\s*)?\d+(?:\.\d+)?s(?:\s*·\s*[\d.]+\s*tok/s)?$`)

func isOpencodeTurnCompleteLine(line string) bool {
	return opencodeTurnCompleteRe.MatchString(strings.Join(strings.Fields(line), " "))
}

// opencodeReadyFooter reports whether the bottom rendered lines carry
// OpenCode's input footer hint. A narrow terminal can wrap "ctrl+p commands"
// onto two lines, so compare whitespace-normalized joined text.
func opencodeReadyFooter(lines []string) bool {
	limit := min(len(lines), 5)
	ordered := make([]string, 0, limit)
	for i := limit - 1; i >= 0; i-- {
		ordered = append(ordered, lines[i])
	}
	joined := strings.Join(strings.Fields(strings.Join(ordered, " ")), " ")
	return strings.Contains(strings.ToLower(joined), strings.ToLower(harness.OpencodeReadyMarker))
}

var agyTaskCountRe = regexp.MustCompile(`[1-9][0-9]*task\(s\)`)

// AgyBackgroundTasksRunning reports whether an agy screen's live rendered
// footer still shows a running background task: its "<N> task(s)" footer, a
// running task status line ("● [HH:MM:SS] ... running"), or the spinner glyph
// it animates with. A turn's Stop hook can fire while one is running. Rendering
// through vtscreen ensures partial redraws of a task line or the prompt don't
// hide the live footer, while stopping at the newest prompt line ignores old
// scrollback above it.
func AgyBackgroundTasksRunning(rawScreen []byte, cols, rows int) bool {
	return agyBackgroundTasksInLines(renderedTailLines(rawScreen, cols, rows))
}

func agyBackgroundTasksInLines(lines []string) bool {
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
	}
	if !anchored {
		end = min(end, renderedPromptLines)
	}
	// renderedTailLines returns newest-first lines. Reverse them, then strip
	// escapes/whitespace so a wrapped "2\ntask(s)" still matches.
	var b strings.Builder
	for i := end - 1; i >= 0; i-- {
		if agyTaskStatusLineRe.MatchString(lines[i]) {
			return true
		}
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

// renderedTailLines replays the raw PTY stream through the terminal emulator
// and returns the visible non-empty lines newest first, trimmed.
func renderedTailLines(raw []byte, cols, rows int) []string {
	if len(raw) == 0 {
		return nil
	}
	text := vtscreen.Render(raw, cols, rows)
	parts := strings.Split(text, "\n")
	blankClaudeSuggestion(parts, raw, cols, rows)
	lines := make([]string, 0, len(parts))
	for _, part := range slices.Backward(parts) {
		if line := strings.TrimSpace(part); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// claudeComposerPrefix starts Claude Code's input line. The space is a
// no-break one, unlike the one in a dialog's "❯ 1. Yes".
const claudeComposerPrefix = "❯\u00a0"

// blankClaudeSuggestion cuts the input line of an empty Claude Code composer
// back to "❯" when all it shows is Claude's own faint suggestion or
// placeholder, under the inverse cursor on its first letter. Every detector
// takes the bare glyph for the input box, so without this a suggested reply
// reads as a screen with no box, and a stored awaiting_perm (Claude's idle
// reminder sets it) as a dialog. Typed text isn't faint and is left alone.
//
// Don't require the box's rules around the line: Claude redraws only changed
// cells, so after a long turn the replay buffer no longer holds them, nor at
// times the no-break space. A plain space then needs the cursor too, which no
// dialog option has.
func blankClaudeSuggestion(lines []string, raw []byte, cols, rows int) {
	var styles []string
	for i, line := range lines {
		boxed := strings.HasPrefix(line, claudeComposerPrefix)
		if !boxed && !strings.HasPrefix(line, "❯ ") {
			continue
		}
		// A wrapped suggestion runs on to the lower rule, or the blank line
		// left where that was.
		end := i + 1
		for end < len(lines) && lines[end] != "" && !isRuleLine(lines[end]) {
			end++
		}
		if styles == nil {
			styles = strings.Split(vtscreen.RenderStyles(raw, cols, rows), "\n")
		}
		// The first field is the prompt glyph.
		text := strings.Join(strings.Fields(strings.Join(styles[i:end], " "))[1:], "")
		text, cursor := strings.CutPrefix(text, string(vtscreen.StyleInverse))
		if (boxed || cursor) && text != "" && strings.Trim(text, string(vtscreen.StyleFaint)) == "" {
			lines[i] = "❯"
		}
	}
}

// isRuleLine reports whether line is one of the composer's horizontal rules,
// which may carry a title.
func isRuleLine(line string) bool {
	return strings.HasPrefix(line, "───") && strings.HasSuffix(line, "─")
}

// renderedPromptOverridesWorking reports whether a harness has a complete
// positive screen busy signal, so a rendered ready prompt can override fresh
// output and a working hook. Claude has no screen busy detector and agy only
// detects background tasks/spinner, so both keep their idle-hook prompt gate.
func renderedPromptOverridesWorking(harnessID string) bool {
	return harnessID == "codex" || harnessID == "opencode"
}

// renderedIdlePromptIndex returns the newest rendered line index showing an
// explicit idle prompt, or -1. Only the bottom renderedPromptLines lines are
// checked so scrollback and old redraw frames can't revive a stale prompt,
// and arbitrary "> text" prefixes are not treated as prompts because an
// approval option (" > 1. Yes, run command") starts with the same glyph.
// OpenCode's post-turn screen has an empty composer without its home-screen
// "Ask anything" placeholder, but shows its input footer ("ctrl+p commands",
// which can wrap onto two lines joined oldest-first) and a completion line
// with elapsed time (e.g. "▣ Build · ... · 5m 59s · 189.2 tok/s"); recognize
// both as idle prompts only after checking the bottom five lines for a spinner
// or "esc [to] interrupt".
func renderedIdlePromptIndex(harnessID string, lines []string) int {
	limit := min(len(lines), renderedPromptLines)
	for i, line := range lines[:limit] {
		if line == ">" || line == "❯" || line == "›" {
			return i
		}
		lower := strings.ToLower(line)
		for _, pat := range readyPromptMarkers {
			if strings.Contains(lower, pat) {
				return i
			}
		}
		if harnessID == "opencode" && isOpencodeTurnCompleteLine(line) {
			return i
		}
	}
	if harnessID == "opencode" && opencodeReadyFooter(lines) {
		for i, line := range lines[:limit] {
			if strings.Contains(strings.ToLower(line), "ctrl+p") {
				return i
			}
		}
		return 0
	}
	return -1
}

// codexWorkingStatusRe matches Codex's live working status line, such as
// "• Working (12s • esc to interrupt)" or "◦ Working (4m 12s)", anchored at
// the start of the line so ordinary transcript text that merely says
// "working (tests pass)" doesn't keep an idle screen classified as working.
var codexWorkingStatusRe = regexp.MustCompile(`(?i)^(?:[•●◦○*·]\s*|[⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏⣾⣽⣻⢿⡿⣟⣯⣷]\s*)?working\s*\([^)]*(?:interrupt|\d+\s*[smh])[^)]*\)`)

// codexBulletStatusRe matches other bulleted or spinner-prefixed Codex live
// status lines of any length (including command arguments or parenthesized
// details like "• Running kanban job wait 962 --timeout 15m (4m 12s • esc to
// interrupt)" or "• Reviewing frames (f_00000.png) (18s • esc to interrupt)"),
// while an unbulleted transcript line like "Tip: Press Ctrl+C to interrupt"
// is left to the transcript.
var codexBulletStatusRe = regexp.MustCompile(`(?i)^(?:[•●◦○*·]|[⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏⣾⣽⣻⢿⡿⣟⣯⣷])\s*.*\((?:[^)]*[•·]\s*)?\b(?:esc|ctrl\+c|twice)\s+to\s+interrupt\b[^)]*\)`)

// codexElapsedStatusRe matches bulleted or spinner-prefixed Codex active
// status lines whose elapsed timer is visible even if "esc to interrupt"
// wrapped or was truncated, such as "• Waiting for background terminal (4m 12s)"
// or "• Running kanban job wait 962 (42s)".
var codexElapsedStatusRe = regexp.MustCompile(`(?i)^(?:[•●◦○*·]|[⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏⣾⣽⣻⢿⡿⣟⣯⣷])\s*(?:working|thinking|running|waiting(?:\s+for\b)?|planning|exploring|calling|executing|inspecting|reviewing|rendering|polling|building|testing)\b.*\(\s*(?:\d+\s*[hdms]\s*)*\d+\s*[smh](?:\s*[•·][^)]*)?\)`)

// codexInterruptFooterRe matches a standalone or wrapped interrupt footer
// fragment such as "esc to interrupt", "• esc to interrupt", or
// "(4m 12s • esc to interrupt)".
var codexInterruptFooterRe = regexp.MustCompile(`(?i)^(?:\(?\s*(?:\d+\s*[hdms]\s*)+[•·]\s*|[•·]\s*|\(\s*)?(?:esc|ctrl\+c|twice)\s+to\s+interrupt\b`)

// codexBackgroundRe matches Codex's live background-terminal count segment,
// such as "1 background terminal running" or "? for shortcuts · 2 background
// terminals running", anchored to line start or a status separator so
// transcript prose quoting the phrase does not match.
var codexBackgroundRe = regexp.MustCompile(`(?i)(?:^|[•●◦○*·│┃|])\s*[1-9][0-9]*\s+background\s+terminals?\s+running\b`)

// codexQueueHintRe matches Codex's active-turn composer hints ("tab to queue
// message" / "enter to steer"), anchored to line start or a status separator.
var codexQueueHintRe = regexp.MustCompile(`(?i)(?:^|[•·│┃|])\s*(?:tab\s+to\s+queue(?:\s+message)?|enter\s+to\s+steer)\b`)

func codexBusyLine(line string) bool {
	return codexWorkingStatusRe.MatchString(line) ||
		codexBulletStatusRe.MatchString(line) ||
		codexElapsedStatusRe.MatchString(line) ||
		codexInterruptFooterRe.MatchString(line) ||
		codexBackgroundRe.MatchString(line) ||
		codexQueueHintRe.MatchString(line)
}

func hasLeadingSpinner(line string) bool {
	for _, r := range line {
		return strings.ContainsRune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏⣾⣽⣻⢿⡿⣟⣯⣷", r)
	}
	return false
}

// CodexScreenBusy reports whether the live rendered Codex screen shows an
// active turn status, spinner, background terminal, or interrupt/queue footer.
func CodexScreenBusy(raw []byte, cols, rows int) bool {
	return codexBusy(renderedTailLines(raw, cols, rows))
}

// codexBusy reports whether Codex's live status/footer still shows a turn in
// progress, even if its input placeholder remains visible. Matches are
// anchored so ordinary transcript prose mentioning interrupt keys does not
// keep an idle screen classified as working.
func codexBusy(lines []string) bool {
	limit := min(len(lines), renderedPromptLines)
	for i, line := range lines[:limit] {
		if codexBusyLine(line) {
			return true
		}
		// A live spinner sits in the bottom status area (below or just above
		// the composer), not deep in finished scrollback.
		if (i < 5 && hasSpinner(line)) || hasLeadingSpinner(line) {
			return true
		}
	}
	return false
}

func looksWaitingForInput(_ string, tailLines []string) bool {
	limit := min(len(tailLines), 5)
	for _, line := range tailLines[:limit] {
		lower := strings.ToLower(line)
		if line == ">" || line == "❯" || line == "›" || strings.HasPrefix(line, "❯ ") || strings.HasPrefix(line, "> ") {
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
