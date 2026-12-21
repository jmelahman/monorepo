package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// RunOptions controls a real run. The zero value is not executable:
// ConfirmPaid must be true and run requires --execute on the command line.
type RunOptions struct {
	OutDir        string
	KeepWorktrees bool
	Timeout       time.Duration
	CheckTimeout  time.Duration
	ConfirmPaid   bool
	RouteFilter   string
	TasksDir      string
	RepoRoot      string
	AgentCommand  func(PlannedAttempt, string) (argv []string, stdin string)
	SkipWorktree  bool // tests only
	RunID         string
}

type TokenUsage struct {
	InputTokens     *int64 `json:"input_tokens,omitempty"`
	OutputTokens    *int64 `json:"output_tokens,omitempty"`
	TotalTokens     *int64 `json:"total_tokens,omitempty"`
	CachedInput     *int64 `json:"cached_input_tokens,omitempty"`
	ReasoningTokens *int64 `json:"reasoning_tokens,omitempty"`
	Source          string `json:"source,omitempty"`
}

func (t TokenUsage) available() bool {
	return t.InputTokens != nil || t.OutputTokens != nil || t.TotalTokens != nil || t.CachedInput != nil || t.ReasoningTokens != nil
}

// addUsage sums each token field independently; missing fields stay missing
// rather than becoming zero.
func addUsage(dst *TokenUsage, src TokenUsage) {
	add := func(d **int64, v *int64) {
		if v == nil {
			return
		}
		if *d == nil {
			n := *v
			*d = &n
			return
		}
		**d += *v
	}
	add(&dst.InputTokens, src.InputTokens)
	add(&dst.OutputTokens, src.OutputTokens)
	add(&dst.TotalTokens, src.TotalTokens)
	add(&dst.CachedInput, src.CachedInput)
	add(&dst.ReasoningTokens, src.ReasoningTokens)
	if src.Source != "" {
		dst.Source = src.Source
	}
}

type CheckResult struct {
	Name       string `json:"name"`
	Passed     bool   `json:"passed"`
	DurationMS int64  `json:"duration_ms"`
	Output     string `json:"output,omitempty"`
}

// TryResult records one paid agent invocation, including failed tries that
// were retried, so their logs and token usage are not lost.
type TryResult struct {
	Try           int        `json:"try"`
	State         string     `json:"state"`
	ExitCode      int        `json:"exit_code"`
	DurationMS    int64      `json:"duration_ms"`
	Retryable     bool       `json:"retryable,omitempty"`
	Tokens        TokenUsage `json:"tokens"`
	ArtifactLog   string     `json:"artifact_log,omitempty"`
	ArtifactPatch string     `json:"artifact_patch,omitempty"`
	Log           string     `json:"-"`
	Patch         string     `json:"-"`
}

type AttemptResult struct {
	ID               string        `json:"id"`
	TaskID           string        `json:"task_id"`
	TaskRef          string        `json:"task_ref"`
	TaskTitle        string        `json:"task_title"`
	Category         string        `json:"category"`
	RouteID          string        `json:"route_id"`
	RouteLabel       string        `json:"route_label"`
	Harness          string        `json:"harness"`
	Model            string        `json:"model"`
	BaseCommit       string        `json:"base_commit"`
	ReferenceCommit  string        `json:"reference_commit"`
	State            string        `json:"state"`
	ExitCode         int           `json:"exit_code"`
	Retries          int           `json:"retries"`
	FirstPass        bool          `json:"first_pass"`
	Regression       bool          `json:"regression"`
	StartedAt        string        `json:"started_at"`
	FinishedAt       string        `json:"finished_at"`
	DurationMS       int64         `json:"duration_ms"`
	ReviewDurationMS int64         `json:"review_duration_ms,omitempty"`
	Tokens           TokenUsage    `json:"tokens"`           // all tries aggregated
	FirstTryTokens   TokenUsage    `json:"first_try_tokens"` // first paid attempt only
	Tries            []TryResult   `json:"tries,omitempty"`
	Checks           []CheckResult `json:"checks"`
	Brief            string        `json:"brief,omitempty"`
	Patch            string        `json:"-"` // stored as an artifact; never embedded in results.json
	Log              string        `json:"-"`
	BlindID          string        `json:"blind_id"`
	ArtifactPatch    string        `json:"artifact_patch,omitempty"`
	ArtifactLog      string        `json:"artifact_log,omitempty"`
	WorktreeDirs     []string      `json:"worktree_dirs,omitempty"`
}

type Results struct {
	Schema      int             `json:"schema"`
	GeneratedAt string          `json:"generated_at"`
	Attempts    []AttemptResult `json:"attempts"`
	SourceDir   string          `json:"-"`
}

type PrivateMapping struct {
	Schema   int              `json:"schema"`
	RunSalt  string           `json:"run_salt"`
	Attempts []map[string]any `json:"attempts"`
}

func executePlan(ctx context.Context, plan Plan, opts RunOptions, out io.Writer) error {
	if !opts.ConfirmPaid {
		return errors.New("refusing to start real attempts without explicit paid confirmation")
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 30 * time.Minute
	}
	if opts.CheckTimeout <= 0 {
		opts.CheckTimeout = 10 * time.Minute
	}
	if opts.OutDir == "" {
		return errors.New("output directory is required")
	}
	absOut, err := filepath.Abs(opts.OutDir)
	if err != nil {
		return fmt.Errorf("resolve output directory %q: %w", opts.OutDir, err)
	}
	opts.OutDir = absOut
	if opts.RunID == "" {
		opts.RunID = time.Now().UTC().Format("20060102T150405") + "-" + randomHex(4)
	}
	repoRoot := opts.RepoRoot
	if opts.RepoRoot == "" {
		repoRoot, err = gitTopLevel(ctx, ".")
		if err != nil {
			return fmt.Errorf("find git repository: %w", err)
		}
	}
	if !opts.SkipWorktree {
		if err := gitValidateBase(ctx, repoRoot, plan); err != nil {
			return err
		}
		// Clear worktree metadata left by an interrupted run. Attempt paths
		// are unique per run, so pruning cannot disturb active worktrees.
		_ = exec.CommandContext(ctx, "git", "-C", repoRoot, "worktree", "prune").Run()
	}
	if err := os.MkdirAll(opts.OutDir, 0o755); err != nil {
		return err
	}
	results := Results{
		Schema:      1,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Attempts:    []AttemptResult{},
		SourceDir:   opts.OutDir,
	}
	taskByID := map[string]Task{}
	for _, t := range plan.Tasks {
		taskByID[t.ID] = t
	}
	var mapping []map[string]any
	for _, pa := range plan.Attempts {
		if opts.RouteFilter != "" && pa.RouteID != opts.RouteFilter {
			continue
		}
		task, ok := taskByID[pa.TaskID]
		if !ok {
			return fmt.Errorf("plan attempt %s references unknown task", pa.ID)
		}
		// Task refs are opaque per-attempt identifiers. Shared refs would make
		// unpaired visual-QA attempts identifiable as Terra in the blind bundle.
		taskRef := newTaskRef()
		res, err := runAttempt(ctx, repoRoot, task, pa, opts, newBlindID(), taskRef)
		if err != nil {
			return err
		}
		results.Attempts = append(results.Attempts, res)
		mapping = append(mapping, map[string]any{
			"blind_id":   res.BlindID,
			"task_ref":   res.TaskRef,
			"id":         res.ID,
			"task_id":    res.TaskID,
			"route_id":   res.RouteID,
			"label":      res.RouteLabel,
			"harness":    res.Harness,
			"model":      res.Model,
			"state":      res.State,
			"retries":    res.Retries,
			"first_pass": res.FirstPass,
		})
		if err := saveResults(filepath.Join(opts.OutDir, "results.json"), results); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Join(opts.OutDir, "artifacts"), 0o755); err != nil {
		return err
	}
	if err := writePrivateMapping(filepath.Join(opts.OutDir, "private-mapping.json"), PrivateMapping{
		Schema:   1,
		RunSalt:  randomHex(16),
		Attempts: mapping,
	}); err != nil {
		return err
	}
	if err := writeBlindBundle(filepath.Join(opts.OutDir, "blind"), results); err != nil {
		return err
	}
	fmt.Fprintf(out, "completed %d attempt(s); results: %s; blind bundle: %s\n",
		len(results.Attempts), filepath.Join(opts.OutDir, "results.json"), filepath.Join(opts.OutDir, "blind"))
	return nil
}

func gitTopLevel(ctx context.Context, dir string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel")
	raw, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func gitValidateBase(ctx context.Context, repoRoot string, plan Plan) error {
	seen := map[string]bool{}
	for _, a := range plan.Attempts {
		if seen[a.BaseCommit] {
			continue
		}
		seen[a.BaseCommit] = true
		cmd := exec.CommandContext(ctx, "git", "-C", repoRoot, "rev-parse", "--verify", a.BaseCommit+"^{commit}")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("base commit %s for %s: %w: %s", a.BaseCommit, a.TaskID, err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

func runAttempt(ctx context.Context, repoRoot string, task Task, pa PlannedAttempt, opts RunOptions, blindID, taskRef string) (AttemptResult, error) {
	started := time.Now().UTC()
	if blindID == "" {
		blindID = newBlindID()
	}
	if taskRef == "" {
		taskRef = newTaskRef()
	}
	if opts.RunID == "" {
		opts.RunID = time.Now().UTC().Format("20060102T150405") + "-" + randomHex(4)
	}
	res := AttemptResult{
		ID:              pa.ID,
		TaskID:          pa.TaskID,
		TaskRef:         taskRef,
		TaskTitle:       pa.Title,
		Category:        pa.Category,
		RouteID:         pa.RouteID,
		RouteLabel:      pa.RouteLabel,
		Harness:         pa.Harness,
		Model:           pa.Model,
		BaseCommit:      pa.BaseCommit,
		ReferenceCommit: pa.ReferenceCommit,
		Brief:           task.Brief,
		BlindID:         blindID,
		StartedAt:       started.Format(time.RFC3339),
		Checks:          []CheckResult{},
		Tries:           []TryResult{},
	}
	var combinedLog bytes.Buffer
	var finalPatch string
	maxTries := 1 + pa.Retries
	for try := 1; try <= maxTries; try++ {
		if try > 1 {
			res.Retries++
		}
		tryStart := time.Now()
		worktreeRoot := filepath.Join(opts.OutDir, "worktrees", opts.RunID)
		// Route-neutral worktree name: the random blind id never encodes the
		// task or route.
		worktreeDir := filepath.Join(worktreeRoot, fmt.Sprintf("%s-try%d", blindID, try))
		var taskDir string
		if !opts.SkipWorktree {
			if err := prepareWorktree(ctx, repoRoot, worktreeDir, pa.BaseCommit); err != nil {
				return res, err
			}
			res.WorktreeDirs = append(res.WorktreeDirs, worktreeDir)
			taskDir = filepath.Join(worktreeDir, "agentic-kanban")
			if st, err := os.Stat(filepath.Join(taskDir, "go.mod")); err != nil || st.IsDir() {
				taskDir = worktreeDir
			}
		} else {
			taskDir = repoRoot
		}
		cleanup := func() {
			if opts.SkipWorktree || opts.KeepWorktrees {
				return
			}
			_ = removeWorktree(context.Background(), repoRoot, worktreeDir)
		}

		attemptCtx, cancel := context.WithTimeout(ctx, opts.Timeout)
		argv, stdin := agentInvocation(pa, task.Brief)
		if opts.AgentCommand != nil {
			argv, stdin = opts.AgentCommand(pa, task.Brief)
		}
		stdout, stderr, runErr := runCommand(attemptCtx, argv, taskDir, sanitizedEnv(os.Environ()), stdin)
		timedOut := errors.Is(attemptCtx.Err(), context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded)
		cancel()
		elapsedMS := time.Since(tryStart).Milliseconds()
		state, exitCode := agentOutcome(runErr, timedOut)
		tryLog := combineOutput(stdout.String(), stderr.String())
		if state != "" {
			tokens := attemptTokens(pa.Harness, stdout.Bytes(), tryLog)
			patch := capturePatch(ctx, opts.SkipWorktree, taskDir, worktreeDir, pa.BaseCommit)
			retryable := shouldRetry(state, exitCode, tryLog, runErr)
			tryRes := TryResult{
				Try:        try,
				State:      state,
				ExitCode:   exitCode,
				DurationMS: elapsedMS,
				Retryable:  retryable,
				Tokens:     tokens,
				Log:        tryLog,
				Patch:      patch,
			}
			res.Tries = append(res.Tries, tryRes)
			appendTryLog(&combinedLog, tryRes)
			if retryable && try < maxTries {
				cleanup()
				continue
			}
			res.State = state
			res.ExitCode = exitCode
			finalPatch = patch
			cleanup()
			break
		}

		// Capture the agent's patch before checks inject hidden test files,
		// so a timeout or crash inside a check cannot leak them into the
		// artifact patch.
		patch := capturePatch(ctx, opts.SkipWorktree, taskDir, worktreeDir, pa.BaseCommit)
		checks := runChecks(ctx, task, taskDir, opts.CheckTimeout)
		tokens := attemptTokens(pa.Harness, stdout.Bytes(), tryLog)
		res.State, res.Regression = evaluateChecks(checks)
		res.ExitCode = exitCode
		res.Checks = checks
		res.Tries = append(res.Tries, TryResult{
			Try:        try,
			State:      res.State,
			ExitCode:   exitCode,
			DurationMS: elapsedMS,
			Tokens:     tokens,
			Log:        tryLog,
			Patch:      patch,
		})
		appendTryLog(&combinedLog, res.Tries[len(res.Tries)-1])
		finalPatch = patch
		cleanup()
		break
	}
	finished := time.Now().UTC()
	res.FinishedAt = finished.Format(time.RFC3339)
	res.DurationMS = finished.Sub(started).Milliseconds()
	res.Log = combinedLog.String()
	res.Patch = finalPatch
	res.FirstPass = res.State == "passed" && res.Retries == 0
	if len(res.Tries) > 0 {
		res.FirstTryTokens = res.Tries[0].Tokens
		for _, tr := range res.Tries {
			addUsage(&res.Tokens, tr.Tokens)
		}
	}
	if res.State == "" {
		res.State = "agent_failed"
	}
	if err := writeAttemptArtifacts(opts.OutDir, blindID, finalPatch, res.Log, res.Tries); err != nil {
		return res, err
	}
	res.ArtifactPatch = filepath.ToSlash(filepath.Join("artifacts", blindID+".patch"))
	res.ArtifactLog = filepath.ToSlash(filepath.Join("artifacts", blindID+".log"))
	for i := range res.Tries {
		res.Tries[i].ArtifactLog = filepath.ToSlash(filepath.Join("artifacts", fmt.Sprintf("%s.try%d.log", blindID, res.Tries[i].Try)))
		if res.Tries[i].Patch != "" {
			res.Tries[i].ArtifactPatch = filepath.ToSlash(filepath.Join("artifacts", fmt.Sprintf("%s.try%d.patch", blindID, res.Tries[i].Try)))
		}
	}
	if res.Brief == "" {
		res.Brief = task.Brief
	}
	return res, nil
}

func agentOutcome(runErr error, timedOut bool) (string, int) {
	if runErr == nil {
		return "", 0
	}
	exitCode := -1
	if ee, ok := errors.AsType[*exec.ExitError](runErr); ok {
		exitCode = ee.ExitCode()
	}
	if timedOut {
		return "timeout", exitCode
	}
	return "agent_failed", exitCode
}

func attemptTokens(harness string, stdout []byte, log string) TokenUsage {
	tokens := extractTokens(harness, stdout)
	if !tokens.available() {
		tokens = extractTokens(harness, []byte(log))
	}
	return tokens
}

func capturePatch(ctx context.Context, skipWorktree bool, taskDir, worktreeDir, base string) string {
	if skipWorktree {
		return ""
	}
	cleanInjected(taskDir)
	return collectPatch(ctx, worktreeDir, base)
}

func evaluateChecks(checks []CheckResult) (string, bool) {
	allPassed := len(checks) > 0
	regression := false
	for _, c := range checks {
		if !c.Passed {
			allPassed = false
		}
		if strings.HasPrefix(c.Name, "regression") && !c.Passed {
			regression = true
		}
	}
	if allPassed {
		return "passed", regression
	}
	return "check_failed", regression
}

func combineOutput(stdout, stderr string) string {
	if stderr == "" {
		return stdout
	}
	if stdout == "" {
		return stderr
	}
	return stdout + "\n--- stderr ---\n" + stderr
}

func appendTryLog(dst *bytes.Buffer, tr TryResult) {
	if dst.Len() > 0 {
		dst.WriteString("\n")
	}
	fmt.Fprintf(dst, "--- try %d (%s, exit %d) ---\n", tr.Try, tr.State, tr.ExitCode)
	dst.WriteString(tr.Log)
	if !strings.HasSuffix(tr.Log, "\n") {
		dst.WriteString("\n")
	}
}

// runCommand runs argv in its own process group and kills the whole group on
// timeout/cancellation and after return, so child processes cannot survive a
// killed shell.
func runCommand(ctx context.Context, argv []string, dir string, env []string, stdin string) (bytes.Buffer, bytes.Buffer, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = env
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	return stdout, stderr, err
}

// shouldRetry classifies transient harness/agent failures. Deterministic
// failures (missing binary, bad model id, auth/permission errors, usage
// errors, generic non-zero exits) are recorded once and never retried.
func shouldRetry(state string, exitCode int, output string, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return false
	}
	if exitCode == 126 || exitCode == 127 || exitCode == 2 {
		return false
	}
	lower := strings.ToLower(output)
	deterministic := []string{
		"invalid api key", "unauthorized", "authentication failed", "not authenticated",
		"not logged in", "permission denied", "invalid model", "model not found",
		"unknown model", "no such model", "executable file not found", "command not found",
		"missing binary", "usage:", "unknown flag", "invalid argument",
	}
	for _, marker := range deterministic {
		if strings.Contains(lower, marker) {
			return false
		}
	}
	if state == "timeout" {
		return true
	}
	if exitCode == 429 || exitCode == 502 || exitCode == 503 || exitCode == 504 || exitCode == 75 {
		return true
	}
	transient := []string{
		"rate limit", "rate_limit", "too many requests", "overloaded",
		"temporarily unavailable", "temporary failure", "try again",
		"connection reset", "econnreset", "service unavailable", "gateway timeout",
	}
	for _, marker := range transient {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func agentInvocation(pa PlannedAttempt, brief string) ([]string, string) {
	switch pa.Harness {
	case "opencode":
		argv := []string{"opencode", "run", "--standalone", "--format", "json"}
		if pa.Model != "" {
			argv = append(argv, "--model", pa.Model)
		}
		return argv, brief
	case "claude":
		argv := []string{"claude", "-p", "--output-format", "json"}
		if pa.Model != "" {
			argv = append(argv, "--model", pa.Model)
		}
		return argv, brief
	case "codex":
		argv := []string{"codex", "exec", "--sandbox", "danger-full-access", "--ask-for-approval", "never"}
		if pa.Model != "" {
			argv = append(argv, "--model", pa.Model)
		}
		return append(argv, brief), ""
	case "agy":
		argv := []string{"agy", "--settings", `{"agentMode":"accept-edits","enableTerminalSandbox":false}`, "--dangerously-skip-permissions"}
		if pa.Model != "" {
			argv = append(argv, "--model", pa.Model)
		}
		return append(argv, "--prompt-interactive", brief), ""
	default:
		return []string{pa.Harness, brief}, ""
	}
}

func sanitizedEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, "KANBAN_") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "GIT_TERMINAL_PROMPT=0")
}

// prepareWorktree prunes stale registrations and removes any previous
// registration at dir before adding a fresh detached worktree. Unique
// run/attempt paths mean an interrupted --keep-worktrees run cannot collide
// with the next run.
func prepareWorktree(ctx context.Context, repoRoot, dir, base string) error {
	_ = exec.CommandContext(ctx, "git", "-C", repoRoot, "worktree", "prune").Run()
	_ = removeWorktree(ctx, repoRoot, dir)
	_ = os.RemoveAll(dir)
	if err := addWorktree(ctx, repoRoot, dir, base); err != nil {
		_ = exec.CommandContext(ctx, "git", "-C", repoRoot, "worktree", "prune").Run()
		_ = os.RemoveAll(dir)
		return addWorktree(ctx, repoRoot, dir, base)
	}
	return nil
}

func addWorktree(ctx context.Context, repoRoot, dir, base string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "git", "-C", repoRoot, "worktree", "add", "--detach", dir, base)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git worktree add %s: %w: %s", dir, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func removeWorktree(ctx context.Context, repoRoot, dir string) error {
	cmd := exec.CommandContext(ctx, "git", "-C", repoRoot, "worktree", "remove", "--force", dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		_ = os.RemoveAll(dir)
		_ = exec.CommandContext(ctx, "git", "-C", repoRoot, "worktree", "prune").Run()
		return fmt.Errorf("git worktree remove %s: %w: %s", dir, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// cleanInjected removes hidden check files (reserved zz_routing_eval_ prefix)
// from a worktree so they can never end up in a collected patch, even if a
// killed check script missed its EXIT trap.
func cleanInjected(taskDir string) {
	_ = filepath.WalkDir(taskDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, "zz_routing_eval_") || strings.HasSuffix(name, "_routing_eval_test.go") {
			_ = os.Remove(path)
		}
		return nil
	})
}

func collectPatch(ctx context.Context, worktreeDir, base string) string {
	// Stage untracked files so the blind patch contains everything the agent
	// produced, whether or not it committed.
	_ = exec.CommandContext(ctx, "git", "-C", worktreeDir, "add", "-A").Run()
	cmd := exec.CommandContext(ctx, "git", "-C", worktreeDir, "diff", "--cached", "--binary", base)
	raw, err := cmd.Output()
	if err != nil {
		return ""
	}
	return string(raw)
}

func runChecks(ctx context.Context, task Task, taskDir string, timeout time.Duration) []CheckResult {
	checkRoot, err := os.MkdirTemp("", "eval-routing-checks-*")
	if err != nil {
		return []CheckResult{{Name: "extract-checks", Output: err.Error()}}
	}
	defer os.RemoveAll(checkRoot)
	if err := copyFS(task.ChecksFS, checkRoot); err != nil {
		return []CheckResult{{Name: "extract-checks", Output: err.Error()}}
	}
	out := make([]CheckResult, 0, len(task.Checks))
	for _, name := range task.Checks {
		start := time.Now()
		script := filepath.Join(checkRoot, "checks", name+".sh")
		cctx, cancel := context.WithTimeout(ctx, timeout)
		stdout, stderr, err := runCommand(cctx, []string{"bash", script}, taskDir, append(sanitizedEnv(os.Environ()),
			"WORKTREE="+taskDir,
			"CHECKS="+checkRoot,
		), "")
		timedOut := errors.Is(cctx.Err(), context.DeadlineExceeded)
		cancel()
		cleanInjected(taskDir)
		output := combineOutput(stdout.String(), stderr.String())
		if timedOut {
			output += "\ncheck timed out"
		}
		out = append(out, CheckResult{
			Name:       name,
			Passed:     err == nil && !timedOut,
			DurationMS: time.Since(start).Milliseconds(),
			Output:     truncate(output, 8000),
		})
	}
	return out
}

func copyFS(src fs.FS, dst string) error {
	return fs.WalkDir(src, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dst, filepath.FromSlash(path))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		raw, err := fs.ReadFile(src, path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if strings.HasPrefix(path, "checks/") {
			mode = 0o755
		}
		return os.WriteFile(target, raw, mode)
	})
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n… truncated"
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		panic(fmt.Sprintf("crypto/rand: %v", err))
	}
	return hex.EncodeToString(buf)
}

func newBlindID() string {
	return "b-" + randomHex(8)
}

func newTaskRef() string {
	return "t-" + randomHex(4)
}

// extractTokens parses harness token usage with per-harness semantics:
// JSON/JSONL records carrying per-call usage are summed; a record carrying an
// authoritative cumulative total replaces earlier per-call sums. Missing
// fields stay absent rather than zero.
func extractTokens(harness string, raw []byte) TokenUsage {
	var records []any
	text := strings.TrimSpace(string(raw))
	// Harness streams can mix JSON lines with warning/prose lines, which stop
	// a streaming decoder. Scan each JSON line first, then fall back to a
	// whole-stream decoder for pretty-printed or concatenated JSON.
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") && !strings.HasPrefix(line, "[") {
			continue
		}
		var v any
		if json.Unmarshal([]byte(line), &v) == nil {
			records = append(records, v)
		}
	}
	if len(records) == 0 {
		dec := json.NewDecoder(strings.NewReader(text))
		for {
			var v any
			if err := dec.Decode(&v); err != nil {
				break
			}
			records = append(records, v)
		}
	}
	var summed, cumulative TokenUsage
	hasCumulative := false
	for _, rec := range records {
		u, cum, ok := usageFromRecord(rec)
		if !ok {
			continue
		}
		if cum {
			cumulative = u
			hasCumulative = true
		} else {
			addUsage(&summed, u)
		}
	}
	usage := summed
	if hasCumulative {
		usage = cumulative
	}
	if usage.available() {
		usage.Source = "harness-output"
		if harness != "" {
			usage.Source += ":" + harness
		}
	}
	return usage
}

// usageFromRecord finds one usage object in a record, avoiding double counting
// nested duplicates. A total_token_usage/thread_token_usage snapshot is
// treated as an authoritative cumulative total.
func usageFromRecord(v any) (TokenUsage, bool, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return TokenUsage{}, false, false
	}
	for _, key := range []string{"total_token_usage", "thread_token_usage"} {
		if sub, ok := m[key].(map[string]any); ok {
			return parseUsageMap(sub), true, true
		}
	}
	for _, key := range []string{"usage", "tokens", "token_usage"} {
		if sub, ok := m[key].(map[string]any); ok {
			u, ok := parseUsageMapStrict(sub)
			if ok {
				return u, false, true
			}
		}
	}
	if u, ok := parseUsageMapStrict(m); ok {
		return u, false, true
	}
	for _, key := range []string{"part", "payload", "info", "message", "data", "result"} {
		if sub, ok := m[key]; ok {
			if u, cum, ok := usageFromRecord(sub); ok {
				return u, cum, true
			}
		}
	}
	return TokenUsage{}, false, false
}

func parseUsageMap(m map[string]any) TokenUsage {
	u, _ := parseUsageMapStrict(m)
	return u
}

func parseUsageMapStrict(m map[string]any) (TokenUsage, bool) {
	var u TokenUsage
	seen := false
	set := func(dst **int64, v any) {
		n, ok := numberOf(v)
		if !ok {
			return
		}
		val := n
		*dst = &val
		seen = true
	}
	for k, val := range m {
		key := strings.ToLower(k)
		switch key {
		case "input_tokens", "prompt_tokens", "inputtokens", "prompttokens", "input":
			set(&u.InputTokens, val)
		case "output_tokens", "completion_tokens", "outputtokens", "completiontokens", "output":
			set(&u.OutputTokens, val)
		case "total_tokens", "totaltokens", "total":
			set(&u.TotalTokens, val)
		case "cache_read_input_tokens", "cached_input_tokens", "cachedinputtokens", "cache_read_tokens":
			set(&u.CachedInput, val)
		case "reasoning_output_tokens", "reasoning_tokens", "reasoningtokens", "reasoning":
			set(&u.ReasoningTokens, val)
		case "cache":
			if cache, ok := val.(map[string]any); ok {
				if n, ok := numberOf(cache["read"]); ok {
					v := n
					u.CachedInput = &v
					seen = true
				}
			}
		}
	}
	return u, seen
}

func numberOf(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		if n < 0 || n != float64(int64(n)) {
			return 0, false
		}
		return int64(n), true
	case json.Number:
		i, err := strconv.ParseInt(string(n), 10, 64)
		return i, err == nil
	}
	return 0, false
}

func writeAttemptArtifacts(outDir, blindID, patch, log string, tries []TryResult) error {
	dir := filepath.Join(outDir, "artifacts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, blindID+".patch"), []byte(patch), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, blindID+".log"), []byte(log), 0o644); err != nil {
		return err
	}
	for _, tr := range tries {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s.try%d.log", blindID, tr.Try)), []byte(tr.Log), 0o644); err != nil {
			return err
		}
		if tr.Patch != "" {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s.try%d.patch", blindID, tr.Try)), []byte(tr.Patch), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

func saveResults(path string, results Results) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}

func loadResults(path string) (Results, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Results{}, err
	}
	var r Results
	if err := json.Unmarshal(raw, &r); err != nil {
		return Results{}, err
	}
	abs, err := filepath.Abs(path)
	if err == nil {
		r.SourceDir = filepath.Dir(abs)
	}
	return r, nil
}

// sanitizeForBlind removes route/model/harness/task identifiers as whole,
// case-insensitive tokens and replaces only actual runtime worktree/check temp
// paths. It deliberately does not substring-replace short names in patches;
// ordinary code such as "console", "resolve" or a literal "worktrees/" stays
// intact.
var (
	checkTempDirPattern = regexp.MustCompile(`(?:/tmp/)?eval-routing-checks-[A-Za-z0-9_-]+`)
	runtimeWorktreePath = regexp.MustCompile(`(?:/[A-Za-z0-9._+-]+)+/worktrees/[A-Za-z0-9._+-]+/b-[0-9a-f]+-try[0-9]+`)
)

func sanitizeForBlind(text string, identifiers, paths []string) string {
	sortedPaths := append([]string(nil), paths...)
	slices.SortFunc(sortedPaths, func(a, b string) int { return len(b) - len(a) })
	for _, p := range sortedPaths {
		p = strings.TrimSpace(p)
		if len(p) < 3 {
			continue
		}
		text = strings.ReplaceAll(text, p, "[path]")
	}
	text = checkTempDirPattern.ReplaceAllString(text, "[checks]")
	text = runtimeWorktreePath.ReplaceAllString(text, "[worktree]")

	ids := append([]string(nil), identifiers...)
	slices.SortFunc(ids, func(a, b string) int { return len(b) - len(a) })
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if len(id) < 3 {
			continue
		}
		// All identifiers start and end with an alphanumeric character, so
		// word boundaries match whole tokens without consuming separators.
		pattern := `(?i)\b` + regexp.QuoteMeta(id) + `\b`
		re, err := regexp.Compile(pattern)
		if err != nil {
			continue
		}
		text = re.ReplaceAllString(text, "[redacted]")
	}
	return text
}

func identifierParts(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9')
	})
}

func blindIdentifiers(a AttemptResult) []string {
	ids := make([]string, 0, 16)
	ids = append(ids,
		a.RouteLabel, a.Model, a.Harness, a.RouteID, a.TaskID, a.TaskTitle, a.Category, a.ID,
	)
	// Standalone tier/vendor names (Sol, Astra, OpenCode, DeepSeek, Agy) must
	// be redacted even when only a compound label or model id contains them.
	for _, source := range []string{a.RouteLabel, a.Model} {
		for _, part := range identifierParts(source) {
			if len(part) >= 3 {
				ids = append(ids, part)
			}
		}
	}
	return uniqueStrings(ids)
}

func blindPaths(a AttemptResult) []string {
	paths := make([]string, 0, 2*len(a.WorktreeDirs))
	for _, dir := range a.WorktreeDirs {
		paths = append(paths, dir, filepath.Dir(dir))
	}
	return uniqueStrings(paths)
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func writeBlindBundle(blindDir string, results Results) error {
	if err := os.MkdirAll(blindDir, 0o755); err != nil {
		return err
	}
	type blindTry struct {
		Try        int        `json:"try"`
		State      string     `json:"state"`
		ExitCode   int        `json:"exit_code"`
		DurationMS int64      `json:"duration_ms"`
		Tokens     TokenUsage `json:"tokens"`
		Log        string     `json:"log,omitempty"`
		Patch      string     `json:"patch,omitempty"`
	}
	type blindItem struct {
		ID         string        `json:"id"`
		TaskRef    string        `json:"task_ref"`
		Patch      string        `json:"patch"`
		Log        string        `json:"log"`
		Checks     []CheckResult `json:"checks"`
		Tries      []blindTry    `json:"tries,omitempty"`
		CheckState string        `json:"state"`
	}
	items := []blindItem{}
	artifactsDir := filepath.Join(results.SourceDir, "artifacts")
	// Keep existing task refs only when every attempt already has a unique
	// opaque ref (current runs). Otherwise assign fresh per-attempt refs so
	// shared pair refs or singleton visual-QA refs cannot reveal routes.
	useExistingRefs := len(results.Attempts) > 0
	seenRefs := map[string]bool{}
	for _, a := range results.Attempts {
		if a.TaskRef == "" || seenRefs[a.TaskRef] {
			useExistingRefs = false
			break
		}
		seenRefs[a.TaskRef] = true
	}
	for _, a := range results.Attempts {
		patch, err := readBlindArtifact(filepath.Join(artifactsDir, a.BlindID+".patch"))
		if err != nil {
			return err
		}
		log, err := readBlindArtifact(filepath.Join(artifactsDir, a.BlindID+".log"))
		if err != nil {
			return err
		}
		repl := blindIdentifiers(a)
		paths := blindPaths(a)
		safeLog := sanitizeForBlind(string(log), repl, paths)
		safePatch := sanitizeForBlind(string(patch), repl, paths)
		patchName := a.BlindID + ".patch"
		logName := a.BlindID + ".log"
		if err := os.WriteFile(filepath.Join(blindDir, patchName), []byte(safePatch), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(blindDir, logName), []byte(safeLog), 0o644); err != nil {
			return err
		}
		safeChecks := make([]CheckResult, len(a.Checks))
		for i, c := range a.Checks {
			c.Output = sanitizeForBlind(c.Output, repl, paths)
			safeChecks[i] = c
		}
		var tries []blindTry
		for _, tr := range a.Tries {
			btTokens := tr.Tokens
			btTokens.Source = strings.SplitN(btTokens.Source, ":", 2)[0]
			bt := blindTry{
				Try: tr.Try, State: tr.State, ExitCode: tr.ExitCode,
				DurationMS: tr.DurationMS, Tokens: btTokens,
			}
			tryLogName := fmt.Sprintf("%s.try%d.log", a.BlindID, tr.Try)
			tryLog, err := readBlindArtifact(filepath.Join(artifactsDir, tryLogName))
			if err != nil {
				return err
			}
			safeTryLog := sanitizeForBlind(string(tryLog), repl, paths)
			if err := os.WriteFile(filepath.Join(blindDir, tryLogName), []byte(safeTryLog), 0o644); err != nil {
				return err
			}
			bt.Log = tryLogName
			tryPatchName := fmt.Sprintf("%s.try%d.patch", a.BlindID, tr.Try)
			tryPatch, err := os.ReadFile(filepath.Join(artifactsDir, tryPatchName))
			if err != nil && (tr.ArtifactPatch != "" || !os.IsNotExist(err)) {
				return fmt.Errorf("read blind artifact %s: %w", tryPatchName, err)
			}
			if err == nil {
				safeTryPatch := sanitizeForBlind(string(tryPatch), repl, paths)
				if err := os.WriteFile(filepath.Join(blindDir, tryPatchName), []byte(safeTryPatch), 0o644); err != nil {
					return err
				}
				bt.Patch = tryPatchName
			}
			tries = append(tries, bt)
		}
		taskRef := a.TaskRef
		if !useExistingRefs || taskRef == "" {
			taskRef = newTaskRef()
		}
		items = append(items, blindItem{
			ID:         a.BlindID,
			TaskRef:    taskRef,
			Patch:      patchName,
			Log:        logName,
			Checks:     safeChecks,
			Tries:      tries,
			CheckState: a.State,
		})
	}
	// Shuffle with crypto/rand so item order cannot reveal route/tier pairing
	// (implementation pairs were emitted Sol then Astra, trivial pairs Luna
	// then DeepSeek, visual tasks only Terra).
	if err := shuffleBlindItems(items); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(map[string]any{
		"schema": 1,
		"note":   "Blind bundle: route/model/harness/task labels and paths removed; mapping kept in private-mapping.json.",
		"items":  items,
	}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(blindDir, "index.json"), append(raw, '\n'), 0o644)
}

func readBlindArtifact(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read blind artifact %s: %w", path, err)
	}
	return raw, nil
}

func shuffleBlindItems[T any](items []T) error {
	for i := len(items) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return fmt.Errorf("shuffle blind items: %w", err)
		}
		j := int(n.Int64())
		items[i], items[j] = items[j], items[i]
	}
	return nil
}

func writePrivateMapping(path string, mapping PrivateMapping) error {
	raw, err := json.MarshalIndent(mapping, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o600)
}
