package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

func sessionBranchHead(ctx context.Context, b *db.Board, sess *db.Session) string {
	paths := session.ResolvePaths(b, nil)
	branch := strings.TrimSpace(sess.BranchName)
	if !paths.HasRepo || branch == "" || strings.HasPrefix(branch, "-") {
		return ""
	}
	out, err := exec.CommandContext(ctx, "git", "-C", paths.RepoPath, "rev-parse", "--verify", branch+"^{commit}").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// buildAutoReviewPrompt gathers the ticket context and branch diff for the
// fresh-context reviewer, and returns the prompt and the diff's line count.
func (h *handlers) buildAutoReviewPrompt(ctx context.Context, b *db.Board, t *db.Ticket, run *autoReviewRun) (string, int, error) {
	paths := session.ResolvePaths(b, nil)
	if !paths.HasRepo {
		return "", 0, errors.New("board has no repository for auto-review diff")
	}
	base := strings.TrimSpace(b.BaseBranch)
	if base == "" {
		base, _ = git.DefaultBranch(paths.RepoPath)
	}
	if base == "" {
		return "", 0, errors.New("board has no base branch for auto-review diff")
	}
	head := run.head
	if head == "" || strings.HasPrefix(head, "-") || strings.HasPrefix(base, "-") {
		return "", 0, fmt.Errorf("invalid review refs %q...%q", base, head)
	}
	cmd := exec.CommandContext(ctx, "git", "-C", paths.RepoPath, "diff", base+"..."+head, "--")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", 0, fmt.Errorf("git diff %s...%s: %w: %s", base, head, err, msg)
		}
		return "", 0, fmt.Errorf("git diff %s...%s: %w", base, head, err)
	}
	diff := stdout.String()
	if strings.TrimSpace(diff) == "" {
		return "", 0, fmt.Errorf("empty diff between %s and %s", base, head)
	}
	if len(diff) > 500_000 {
		diff = diff[:500_000] + "\n... (diff truncated)\n"
	}
	diffLines := strings.Count(diff, "\n")

	title, body := t.Title, t.Body
	var notes []string
	if root := filesync.Root(b); root != "" {
		if fs, err := board.Open(root); err == nil {
			if ft, err := fs.Get(t.Slug); err == nil {
				if ft.Title != "" {
					title = ft.Title
				}
				if ft.Body != "" {
					body = ft.Body
				}
				for _, n := range ft.Notes {
					notes = append(notes, fmt.Sprintf("- %s: %s", n.Author, n.Text))
				}
			}
		}
	}
	body = strings.TrimSpace(body)
	if body == "" {
		body = "(no ticket body)"
	}
	notesText := strings.Join(notes, "\n")
	if notesText == "" {
		notesText = "(no notes)"
	}
	var p strings.Builder
	fmt.Fprintf(&p, "You are a fresh-context peer reviewer. Review the worker's branch for ticket %q (%s).\n", title, t.Slug)
	fmt.Fprintf(&p, "Review only the ticket body, notes, and git diff supplied below. Do not modify files, run tests or builds, run shell commands, or search the repository; reason from the supplied diff alone.\n\n")
	fmt.Fprintf(&p, "Ticket body:\n%s\n\nTicket notes:\n%s\n\n", body, notesText)
	fmt.Fprintf(&p, "End your response with the verdict block and put nothing after it: a line with exactly `LGTM` if the changes are correct and ready, or a line with exactly `CHANGES NEEDED`, then a line `Reason: ` with the main one of %s, then concrete, actionable findings. Do not repeat commands or tool output in the verdict block.\n\n", strings.Join(db.VerdictReasons, ", "))
	fmt.Fprintf(&p, "Diff (git diff %s...%s):\n%s\n", base, head, diff)
	return p.String(), diffLines, nil
}

// autoReviewerArgv returns the command for a fresh-context headless reviewer.
// Without tool limits, reviewers spend 30–160 tool calls running tests,
// builds, and repo-wide searches. Both harnesses run a bounded, read-only
// review: opencode uses a server-supplied agent that allows only
// read/grep/glob, and claude runs in plan mode with only Read, Grep and Glob
// available. Model is passed only when configured, in the harness's own syntax.
func autoReviewerArgv(reviewer, model string) ([]string, error) {
	model = strings.TrimSpace(model)
	var argv []string
	switch strings.TrimSpace(reviewer) {
	case "opencode":
		argv = []string{"opencode", "run", "--archived", "--standalone", "--format", "json", "--agent", harness.OpencodeReviewerAgent}
	case "claude":
		argv = []string{"claude", "-p", "--output-format", "json", "--permission-mode", "plan", "--tools", "Read,Grep,Glob"}
	default:
		return nil, fmt.Errorf("auto-review reviewer harness %q is not supported (use opencode or claude)", reviewer)
	}
	if model != "" {
		argv = append(argv, "--model", model)
	}
	return argv, nil
}

// runAutoReviewer executes the reviewer with prompt on stdin and returns the
// reviewer's answer: the text of its structured JSON output, or its plain
// stdout. Stderr (logs, progress) only goes into the error. The child gets its
// own process group so cancellation and timeout end any helper processes it
// started too.
func runAutoReviewer(ctx context.Context, reviewer, model, prompt string, sb *sandbox.Sandbox, workDir string) (string, error) {
	argv, err := autoReviewerArgv(reviewer, model)
	if err != nil {
		return "", err
	}
	bin, err := harness.ResolveBinary(argv[0])
	if err != nil {
		return "", err
	}
	argv = append([]string{bin}, argv[1:]...)
	cmd, err := sb.Command(ctx, argv, workDir, nil)
	if err != nil {
		return "", err
	}
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return sandbox.SignalGroup(cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		cleaned := cleanReviewerOutput(stderr.String() + "\n" + reviewerAnswer(stdout.String()))
		trimmed := compactOneLine(cleaned, 300)
		if trimmed != "" {
			return cleaned, fmt.Errorf("%s: %w: %s", strings.Join(argv, " "), err, trimmed)
		}
		return cleaned, fmt.Errorf("%s: %w", strings.Join(argv, " "), err)
	}
	return reviewerAnswer(stdout.String()), nil
}

// reviewerAnswer extracts the reviewer's final text from its stdout: the
// "result" of claude's --output-format json object, or the text parts of
// opencode's --format json event lines (tool calls and their output dropped).
// Anything else is returned unchanged, as plain text output.
func reviewerAnswer(stdout string) string {
	trimmed := strings.TrimSpace(stdout)
	if !strings.HasPrefix(trimmed, "{") {
		return stdout
	}
	var result struct {
		Result *string `json:"result"`
	}
	if json.Unmarshal([]byte(trimmed), &result) == nil && result.Result != nil {
		return *result.Result
	}
	var texts []string
	for line := range strings.SplitSeq(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev struct {
			Type string `json:"type"`
			Part struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"part"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		if ev.Type == "text" && ev.Part.Text != "" {
			texts = append(texts, ev.Part.Text)
		}
	}
	if len(texts) == 0 {
		return stdout
	}
	return strings.Join(texts, "\n")
}
