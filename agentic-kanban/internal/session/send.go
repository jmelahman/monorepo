package session

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
)

// What became of a message typed into an agent.
const (
	DeliveryDelivered = "delivered" // the agent was at its prompt
	DeliveryQueued    = "queued"    // behind a running turn, not read yet
	DeliveryUnknown   = "unknown"   // the server can't tell
)

// SendReport says what became of a message sent to an agent.
type SendReport struct {
	Delivery string `json:"delivery"`
	Detail   string `json:"detail"`
	// Interrupted says a running turn was ended to deliver the message.
	Interrupted bool `json:"interrupted"`
}

// Why a message was refused. Nothing was typed into the agent.
// ErrPermissionPrompt is every send's; the others are InterruptAndSend's.
var (
	ErrNoInterrupt      = errors.New("harness has no safe interrupt")
	ErrPermissionPrompt = errors.New("a permission prompt or dialog is showing, and a keystroke would answer it; nothing was sent")
	ErrTurnUnknown      = errors.New("can't tell whether a turn is running or a prompt is waiting; nothing was sent (check the screen)")
)

const (
	// interruptKeyGap keeps one interrupt keystroke from being read together
	// with the next one.
	interruptKeyGap = 250 * time.Millisecond
	// interruptTimeout bounds the wait for an interrupted turn to end.
	interruptTimeout = 10 * time.Second
	// interruptQuiet is how long the terminal must be quiet, with no busy
	// marker, for an interrupted turn to count as over: a running turn keeps
	// animating a spinner.
	interruptQuiet = 500 * time.Millisecond
	// dialogRetry is how often a held message looks for its dialog to close.
	dialogRetry = 500 * time.Millisecond
)

// turnState is what an agent's terminal and hook status say it is doing.
type turnState int

const (
	turnUnknown turnState = iota
	turnIdle              // at its input prompt
	turnBusy              // running a turn
	turnDialog            // showing a permission prompt or other dialog
)

var (
	// claudeBusyRe matches Claude Code's live footer or spinner hint, not
	// prose that merely mentions the key.
	claudeBusyRe = regexp.MustCompile(`(?i)(^|[·(]\s*)esc to interrupt\b`)
	// cancelFooterRe and dismissFooterRe match the footers under dialogs that
	// Escape answers: Claude Code's and Codex's approvals and questions, and
	// OpenCode's question box.
	cancelFooterRe  = regexp.MustCompile(`(?i)\besc to cancel\b`)
	dismissFooterRe = regexp.MustCompile(`(?i)\besc dismiss\b`)
)

// screenView is one look at an agent's terminal.
type screenView struct {
	raw        []byte
	cols, rows int
	lines      []string // rendered, non-empty, newest first
	lastOutput time.Time
	lastInput  time.Time
}

func (b *sessionPTY) view() screenView {
	b.mu.Lock()
	v := screenView{
		raw: b.buf.Snapshot(), cols: int(b.cols), rows: int(b.rows),
		lastOutput: b.lastOutput, lastInput: b.lastInput,
	}
	b.mu.Unlock()
	if v.cols == 0 || v.rows == 0 {
		v.cols, v.rows = 120, 40
	}
	v.lines = renderedTailLines(v.raw, v.cols, v.rows)
	return v
}

// bareInputIndex returns the line of an empty composer input box (Claude Code's
// "❯" or agy's ">"), or -1. A dialog replaces the box, and its options
// ("❯ 1. Yes", "> 1. Yes") are not bare.
func bareInputIndex(lines []string) int {
	return slices.IndexFunc(lines[:min(len(lines), renderedPromptLines)], func(l string) bool {
		return l == "❯" || l == ">"
	})
}

// dialogShown reports whether the rendered screen ends on a dialog that a
// keystroke would answer. It errs towards yes: a false yes only holds a
// message back. What sits above a later input box or completed turn is the
// transcript quoting a prompt, which would otherwise hold messages for good.
// See REGRESSIONS.md: "Typed text must not answer a dialog".
func dialogShown(harnessID string, lines []string) bool {
	if harnessID == "codex" {
		return codexPromptBlocked(lines[:min(len(lines), promptTailLines)])
	}
	full := lines
	ready := -1
	switch harnessID {
	case "claude", "agy":
		ready = bareInputIndex(lines)
	case "opencode":
		ready = slices.IndexFunc(lines[:min(len(lines), renderedPromptLines)], isOpencodeTurnCompleteLine)
	}
	if ready >= 0 {
		lines = lines[:ready]
	}
	if looksPromptBlocked(lines[:min(len(lines), promptTailLines)]) {
		return true
	}
	footer := cancelFooterRe
	switch {
	case harnessID == "opencode":
		footer = dismissFooterRe
	case harnessID == "agy" && agyTurnSpinnerShown(full):
		// agy shows "esc to cancel" over a running turn too, with its spinner
		// above the composer box (and any background-task box below it).
		return false
	}
	return slices.ContainsFunc(lines[:min(len(lines), renderedPromptLines)], footer.MatchString)
}

// agyTurnSpinnerShown reports whether an agy screen has a live turn spinner
// immediately above its composer box (and any background-task box between the
// composer and the "esc to cancel" footer). It scans the un-truncated screen so
// a bare ">" composer does not hide the spinner, and stops at the first line
// that is not agy bottom chrome so a spinner in scrollback or a dialog cannot
// mask a real prompt.
func agyTurnSpinnerShown(lines []string) bool {
	if len(lines) == 0 || !cancelFooterRe.MatchString(lines[0]) {
		return false
	}
	sawRule := false
	for _, l := range lines[1:] {
		if isPureBoxDrawingLine(l) {
			sawRule = true
			continue
		}
		if agyTaskStatusLineRe.MatchString(l) {
			if sawRule {
				continue
			}
			return false
		}
		if sawRule && isAgyEmptyOrPlaceholderLine(l) {
			continue
		}
		return hasSpinner(l)
	}
	return false
}

// isAgyEmptyOrPlaceholderLine reports whether line is agy's empty composer
// prompt or an idle/mode placeholder, never a dialog option such as
// "> 1. Yes, run command".
func isAgyEmptyOrPlaceholderLine(line string) bool {
	if line == ">" || line == "❯" {
		return true
	}
	after, ok := strings.CutPrefix(line, "> ")
	if !ok {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(after))
	if lower == "" || strings.HasSuffix(lower, "(shift+tab to cycle)") {
		return true
	}
	for _, pat := range readyPromptMarkers {
		if strings.HasPrefix(lower, pat) {
			return true
		}
	}
	return false
}

func hasSpinner(line string) bool {
	return strings.ContainsAny(line, "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏⣾⣽⣻⢿⡿⣟⣯⣷")
}

// busyShown reports whether the rendered screen says a turn is running.
func busyShown(harnessID string, lines []string) bool {
	switch harnessID {
	case "claude":
		return slices.ContainsFunc(lines[:min(len(lines), renderedPromptLines)], claudeBusyRe.MatchString)
	case "codex":
		return codexBusy(lines)
	case "opencode":
		return OpenCodeBusyLines(lines)
	case "agy":
		// Matches ClassifyActivitySize: running background tasks or a spinner
		// outrank a stale awaiting_perm once no dialog is on screen.
		return agyBackgroundTasksInLines(lines) || agyTurnSpinnerShown(lines)
	}
	return false
}

// classifyTurn combines the hook status with the screen. Anything short of
// positive evidence is turnUnknown.
func classifyTurn(now time.Time, harnessID, status string, v screenView) turnState {
	switch {
	case len(v.lines) == 0:
		return turnUnknown
	case dialogShown(harnessID, v.lines):
		return turnDialog
	case busyShown(harnessID, v.lines):
		// Over a stored awaiting_perm: it lasts until the approved tool ends.
		return turnBusy
	case status == db.SessionStatusAwaitingPerm && (harnessID != "claude" || bareInputIndex(v.lines) < 0):
		// Claude Code fires no hook when a prompt is dismissed, so its input
		// box outranks the stored status.
		return turnDialog
	case now.Sub(v.lastInput) < time.Second:
		// Something was just submitted, and no hook or redraw has said so yet.
		return turnUnknown
	case renderedPromptOverridesWorking(harnessID) && renderedIdlePromptIndex(harnessID, v.lines) >= 0:
		return turnIdle
	case status == db.SessionStatusWorking && now.Sub(v.lastOutput) <= WorkingWindow:
		return turnBusy
	case status == db.SessionStatusIdle && idlePromptShown(harnessID, v.raw, v.cols, v.rows):
		return turnIdle
	}
	return turnUnknown
}

// hookStatus is the stored hook status of session id, or "" for a standalone
// agent (a director or staff agent), which has none.
func (m *Manager) hookStatus(id int64) string {
	if m.store == nil || id <= 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sess, err := m.store.GetSession(ctx, id)
	if err != nil {
		return ""
	}
	return sess.Status
}

// SendAgentWhenClear is SendAgent, waiting out a permission prompt or dialog
// for as long as the agent that shows it runs.
func (m *Manager) SendAgentWhenClear(id int64, text string) error {
	first := m.brokers.get(id, "agent")
	for {
		if first == nil || m.brokers.get(id, "agent") != first {
			return ErrAgentNotRunning
		}
		if err := m.SendAgent(id, text); !errors.Is(err, ErrPermissionPrompt) {
			return err
		}
		time.Sleep(dialogRetry)
	}
}

// SendAgentReport is SendAgent, reporting whether the agent was at its prompt
// to take the message. status is the session's stored hook status. answer says
// the text is meant for the dialog on screen, so a dialog doesn't refuse it.
func (m *Manager) SendAgentReport(id int64, status, text string, answer bool) (SendReport, error) {
	b := m.brokers.get(id, "agent")
	if b == nil {
		return SendReport{}, ErrAgentNotRunning
	}
	b.waitReady()
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	var report SendReport
	switch classifyTurn(time.Now(), b.harness, status, b.view()) {
	case turnIdle:
		report = SendReport{Delivery: DeliveryDelivered, Detail: "the agent was at its prompt"}
	case turnBusy:
		report = SendReport{Delivery: DeliveryQueued, Detail: "a turn is running; the agent has not read it yet"}
	case turnDialog:
		if !answer {
			return SendReport{}, ErrPermissionPrompt
		}
		report = SendReport{Delivery: DeliveryUnknown, Detail: "a permission prompt or dialog is showing; the keys went to it"}
	case turnUnknown:
		report = SendReport{Delivery: DeliveryUnknown, Detail: "can't tell whether the agent was at its prompt; check its screen"}
	}
	return report, b.sendPrompt(text)
}

// InterruptAndSend ends the agent's running turn the way its harness
// supports, then sends text. An agent already at its prompt is just sent it.
// It never presses a key while a dialog shows.
func (m *Manager) InterruptAndSend(id int64, status, text string) (SendReport, error) {
	b := m.brokers.get(id, "agent")
	if b == nil {
		return SendReport{}, ErrAgentNotRunning
	}
	if !harness.IsKnown(b.harness) || len(harness.Get(b.harness).Interrupt) == 0 {
		return SendReport{}, fmt.Errorf("%q: %w; nothing was sent (send without interrupting, or stop the session)", b.harness, ErrNoInterrupt)
	}
	b.waitReady()
	b.sendMu.Lock()
	defer b.sendMu.Unlock()

	switch classifyTurn(time.Now(), b.harness, status, b.view()) {
	case turnDialog:
		return SendReport{}, ErrPermissionPrompt
	case turnUnknown:
		return SendReport{}, ErrTurnUnknown
	case turnIdle:
		report := SendReport{Delivery: DeliveryDelivered, Detail: "the agent was already at its prompt; nothing to interrupt"}
		return report, b.sendPrompt(text)
	case turnBusy:
	}

	for i, key := range harness.Get(b.harness).Interrupt {
		if i > 0 {
			time.Sleep(interruptKeyGap)
			if dialogShown(b.harness, b.view().lines) {
				return SendReport{}, ErrPermissionPrompt
			}
		}
		if _, err := b.currentProc().Write([]byte(key)); err != nil {
			return SendReport{}, err
		}
	}

	// The harness may fire no hook for an interrupted turn, so only the
	// screen says whether it ended.
	var v screenView
	for start := time.Now(); ; {
		time.Sleep(readyPoll)
		v = b.view()
		settled := !busyShown(b.harness, v.lines) && time.Since(v.lastOutput) >= interruptQuiet &&
			time.Since(start) >= interruptQuiet
		if settled || time.Since(start) >= interruptTimeout {
			break
		}
	}
	// A turn can end straight into a prompt, such as one a queued message
	// started.
	if dialogShown(b.harness, v.lines) {
		return SendReport{}, errors.New("sent the interrupt, but a permission prompt or dialog is showing now; the message was not sent")
	}
	report := SendReport{Delivery: DeliveryUnknown, Detail: "sent the interrupt, but can't tell whether the turn ended; check the screen", Interrupted: true}
	switch {
	case busyShown(b.harness, v.lines):
		report = SendReport{Delivery: DeliveryQueued, Detail: "sent the interrupt, but a turn is still running; the agent has not read it yet"}
	case time.Since(v.lastOutput) >= interruptQuiet && idlePromptShown(b.harness, v.raw, v.cols, v.rows):
		report = SendReport{Delivery: DeliveryDelivered, Detail: "interrupted the turn; the agent was at its prompt", Interrupted: true}
	}
	return report, b.sendPrompt(text)
}
