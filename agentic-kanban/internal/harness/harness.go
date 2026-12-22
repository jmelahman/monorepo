// Package harness describes the AI agent CLIs the kanban server can attach to.
// Each Harness names a command to spawn for the interactive PTY and an optional
// shell template for non-interactive commit-message generation.
package harness

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"text/template"
)

type Harness struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// PTYCommand is the argv run in the session's sandbox for the interactive
	// terminal session.
	PTYCommand []string `json:"pty_command"`
	// CommitMsgTemplate is a sh(1) script template for one-shot commit-message
	// generation. The placeholder {{.Prompt}} is replaced with a shell-quoted
	// prompt and {{.WorkDir}} with the session's container working directory
	// before execution. An empty value disables AI commit messages for this
	// harness, falling back to the ticket title.
	CommitMsgTemplate string `json:"-"`
	// PromptPositional and PromptFlag say how the harness takes its first
	// message on the command line: as a trailing argument, or as the value
	// of PromptFlag. A harness with neither has its first message typed in
	// once ReadyMarker shows. See CommandWithPrompt.
	PromptPositional bool   `json:"-"`
	PromptFlag       string `json:"-"`
	// ModelFlag is the command-line flag the harness takes a configured model
	// on, when it has one. ModelInConfig says the harness accepts per-session
	// model overrides through its config overlay instead of a CLI flag.
	// A harness with neither ignores [harness] model keys and rejects --model.
	ModelFlag     string `json:"-"`
	ModelInConfig bool   `json:"-"`
	// ReadyMarker is text the harness's TUI shows once it reads typed input,
	// such as a footer hint. Text typed into its terminal before then is
	// lost, so typing into a freshly started agent waits for it (whitespace
	// and terminal escapes ignored). Empty means no wait: leave it empty
	// unless the text shows on every start, whatever the mode.
	ReadyMarker string `json:"-"`
	// WatchPermissionPrompt says the harness fires no hook when it stops to
	// ask permission, such as before running a command, so the server
	// watches its screen for the prompt and reports the worker as waiting.
	WatchPermissionPrompt bool `json:"-"`
	// Interrupt is the keystrokes that end the harness's running turn, each
	// written on its own, a moment apart. Empty means the harness has no
	// interrupt that is safe to send unattended.
	Interrupt []string `json:"-"`
}

// escKey is the Escape key as a terminal sends it.
const escKey = "\x1b"

// Registry is the ordered list of supported harnesses. The first entry is the
// default. Add a new harness by appending to this slice.
var Registry = []Harness{
	{
		ID:         "claude",
		Label:      "Claude Code",
		PTYCommand: []string{"claude"},
		// The cd is load-bearing: ExecRun takes no working directory. The
		// diff stays repo-wide even from a subproject — `git diff --staged`
		// with no pathspec ignores cwd — and -c diff.relative=false keeps it
		// that way against a user gitconfig that would scope it.
		CommitMsgTemplate: `cd {{.WorkDir}} && git -c diff.relative=false diff --staged --no-color | claude --model haiku -p {{.Prompt}}`,
		PromptPositional:  true,
		ModelFlag:         "--model",
		// "esc to interrupt".
		Interrupt: []string{escKey},
		// No ReadyMarker: Claude Code's footer hint changes with its
		// permission mode ("? for shortcuts", "bypass permissions on", ...),
		// and its first message goes on the command line anyway.
	},
	{
		ID:    "agy",
		Label: "Antigravity CLI",
		// Kanban already runs sessions inside its own bwrap sandbox.
		// Antigravity's nested terminal sandbox (sbox) breaks inside kanban's
		// bwrap and cuts off localhost access; agy v1.5.7+ defaults agentMode
		// to "auto" (which forces the sandbox on), so override both for the
		// session without modifying the user's saved settings.json. Pass
		// --dangerously-skip-permissions so agy does not stall on shell
		// command approval prompts while running in accept-edits mode.
		// See REGRESSIONS.md: "Antigravity's nested terminal sandbox breaks inside kanban bwrap"
		PTYCommand:        []string{"agy", "--settings", `{"agentMode":"accept-edits","enableTerminalSandbox":false}`, "--dangerously-skip-permissions"},
		CommitMsgTemplate: ``,
		// Typing the first message raced agy's start-up: about half of new
		// workers sat at an empty prompt. Pass it on the command line, and
		// make anything typed later wait for the footer.
		// See REGRESSIONS.md: "Text typed into a starting agent is lost"
		PromptFlag:  "--prompt-interactive",
		ModelFlag:   "--model",
		ReadyMarker: "? for shortcuts",
		// --dangerously-skip-permissions should keep "Run this command?"
		// away, but a worker that shows it (or any approval dialog) must
		// still wake the director: agy's hooks don't fire for it.
		WatchPermissionPrompt: true,
		// No Interrupt: Escape does stop a generation, but agy labels both a
		// running turn and its dialogs "esc to cancel", so a dialog the
		// server doesn't recognize could be answered by it.
	},
	{
		ID:    "opencode",
		Label: "OpenCode",
		// --standalone runs OpenCode's server inside this process, so in the
		// session's sandbox: by default the TUI attaches to a background
		// service shared with the host, which would run the worker's tools
		// outside kanban's bwrap. --auto approves every permission the
		// config doesn't deny, the way agy's --dangerously-skip-permissions
		// does. The model and the activity plugin come from
		// OPENCODE_CONFIG_CONTENT (see OpencodeConfig), set on every session.
		// See REGRESSIONS.md: "OpenCode workers must run --standalone".
		PTYCommand:        []string{"opencode", "--standalone", "--auto"},
		CommitMsgTemplate: ``,
		// OpenCode 2.5.0 submits --prompt before OPENCODE_CONFIG_CONTENT has
		// loaded, falling back to model.json's most recent pick (or big-pickle).
		// Leave PromptFlag empty so SendAgent waits for ReadyMarker and the
		// activity plugin's model-ready report before typing the first prompt.
		// See REGRESSIONS.md: "OpenCode --prompt races config loading".
		// OpenCode's default TUI has no --model flag; per-session overrides go
		// through OPENCODE_CONFIG_CONTENT and a per-session model.json.
		ModelInConfig: true,
		// The footer's agent switch hint shows on the home screen and in a
		// session, whatever the mode.
		ReadyMarker: OpencodeReadyMarker,
		// The first Escape only arms it ("again to interrupt").
		Interrupt: []string{escKey, escKey},
		// --auto should keep "Permission required" away, and the activity
		// plugin reports one that shows anyway; watch the screen too in case
		// the plugin didn't load.
		WatchPermissionPrompt: true,
	},
	{
		ID:    "codex",
		Label: "Codex",
		// Codex CLI on Linux runs commands in its own bwrap + seccomp sandbox
		// by default, which breaks nested inside kanban's bwrap the same way
		// Antigravity's sbox does. --sandbox danger-full-access makes kanban's
		// bwrap the only filesystem boundary; --ask-for-approval never keeps
		// Codex from stopping on approval prompts. Its first prompt goes on the
		// command line, so no ReadyMarker is needed (same as Claude Code).
		// See REGRESSIONS.md: "Codex's own Linux sandbox nests inside kanban bwrap"
		PTYCommand:        []string{"codex", "--sandbox", "danger-full-access", "--ask-for-approval", "never"},
		CommitMsgTemplate: ``,
		PromptPositional:  true,
		ModelFlag:         "--model",
		// "esc to interrupt".
		Interrupt: []string{escKey},
		// Codex has no hook kanban wires yet; watch the screen for a permission
		// prompt as the backstop if one still shows.
		WatchPermissionPrompt: true,
	},
}

// SupportsModel reports whether the harness accepts an explicit model override
// (either via ModelFlag or via its config overlay).
func (h Harness) SupportsModel() bool { return h.ModelFlag != "" || h.ModelInConfig }

// CommandWithModel returns cmd with model added via the harness's ModelFlag
// when both are non-empty. Harnesses without a ModelFlag, or with an empty
// model, come back unchanged (a copy is made only when appending).
func (h Harness) CommandWithModel(cmd []string, model string) []string {
	if h.ModelFlag == "" || strings.TrimSpace(model) == "" {
		return cmd
	}
	return append(slices.Clone(cmd), h.ModelFlag, strings.TrimSpace(model))
}

// CommandWithPrompt returns cmd with prompt added as the harness's first
// message, and whether the harness takes one on its command line. When it
// doesn't, cmd comes back unchanged and the caller types prompt in.
func (h Harness) CommandWithPrompt(cmd []string, prompt string) ([]string, bool) {
	switch {
	case prompt == "":
		return cmd, true
	case h.PromptFlag != "":
		return append(slices.Clone(cmd), h.PromptFlag, prompt), true
	case h.PromptPositional:
		return append(slices.Clone(cmd), prompt), true
	}
	return cmd, false
}

func Default() Harness { return Registry[0] }

func Get(id string) Harness {
	for _, h := range Registry {
		if h.ID == id {
			return h
		}
	}
	return Default()
}

func IsKnown(id string) bool {
	for _, h := range Registry {
		if h.ID == id {
			return true
		}
	}
	return false
}

// RenderCommitScript returns the shell script to execute for commit-message
// generation, with prompt shell-quoted into the {{.Prompt}} placeholder and
// workDir — the session's container working directory — into {{.WorkDir}}.
// Returns "" when this harness has no template (caller should fall back).
func (h Harness) RenderCommitScript(prompt, workDir string) (string, error) {
	if h.CommitMsgTemplate == "" {
		return "", nil
	}
	if workDir == "" {
		// Mirrors db.DefaultWorkspaceFolder; importing internal/db here would
		// pull the storage layer into the harness registry.
		workDir = "/workspace"
	}
	t, err := template.New("commit").Parse(h.CommitMsgTemplate)
	if err != nil {
		return "", fmt.Errorf("parse commit template: %w", err)
	}
	var b bytes.Buffer
	data := struct{ Prompt, WorkDir string }{Prompt: ShellQuote(prompt), WorkDir: ShellQuote(workDir)}
	if err := t.Execute(&b, data); err != nil {
		return "", fmt.Errorf("render commit template: %w", err)
	}
	return b.String(), nil
}

func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
