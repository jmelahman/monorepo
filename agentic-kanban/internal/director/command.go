package director

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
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

	operatorStartPrompt  = "You are this board's director in operator mode. Read " + Brief + " (if present) and the current board state, and fill open worker slots from the queue: the top of Backlog that isn't waiting on a question (or Ready, on a board that still has one). The server will notify you here as workers finish or wait for input."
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
	return d.commandPlanResume(h, st, fb, projects, root, stateHome, stateEnv, "")
}

// commandPlanResume is commandPlan with an optional restart resumed-state
// summary appended to the operator resume prompt.
func (d *Director) commandPlanResume(h harness.Harness, st *State, fb *board.Board, projects []db.Board, root, stateHome string, stateEnv map[string]string, restartSummary string) (commandPlan, error) {
	limits := fb.Limits()
	skillName := "director"
	start, resume := startPrompt, ""
	if limits.Mode == board.ModeOperator {
		skillName = "director-operator"
		start, resume = operatorStartPrompt, operatorResumePrompt
		if s := strings.TrimSpace(restartSummary); s != "" {
			resume += "\n\n" + s
		}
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
