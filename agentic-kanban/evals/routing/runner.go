package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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

type CheckResult struct {
	Name       string `json:"name"`
	Passed     bool   `json:"passed"`
	DurationMS int64  `json:"duration_ms"`
	Output     string `json:"output,omitempty"`
}

type AttemptResult struct {
	ID              string        `json:"id"`
	TaskID          string        `json:"task_id"`
	TaskTitle       string        `json:"task_title"`
	Category        string        `json:"category"`
	RouteID         string        `json:"route_id"`
	RouteLabel      string        `json:"route_label"`
	Harness         string        `json:"harness"`
	Model           string        `json:"model"`
	BaseCommit      string        `json:"base_commit"`
	ReferenceCommit string        `json:"reference_commit"`
	State           string        `json:"state"`
	ExitCode        int           `json:"exit_code"`
	Retries         int           `json:"retries"`
	StartedAt       string        `json:"started_at"`
	FinishedAt      string        `json:"finished_at"`
	DurationMS      int64         `json:"duration_ms"`
	Tokens          TokenUsage    `json:"tokens"`
	Checks          []CheckResult `json:"checks"`
	Brief           string        `json:"brief,omitempty"`
	Patch           string        `json:"-"` // stored as an artifact; never embedded in results.json
	Log             string        `json:"-"`
	BlindID         string        `json:"blind_id"`
	ArtifactPatch   string        `json:"artifact_patch,omitempty"`
	ArtifactLog     string        `json:"artifact_log,omitempty"`
}

type Results struct {
	Schema      int             `json:"schema"`
	GeneratedAt string          `json:"generated_at"`
	Attempts    []AttemptResult `json:"attempts"`
	SourceDir   string          `json:"-"`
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
	repoRoot := opts.RepoRoot
	if opts.RepoRoot == "" {
		var err error
		repoRoot, err = gitTopLevel(ctx, ".")
		if err != nil {
			return fmt.Errorf("find git repository: %w", err)
		}
	}
	if !opts.SkipWorktree {
		if err := gitValidateBase(ctx, repoRoot, plan); err != nil {
			return err
		}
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
		res, err := runAttempt(ctx, repoRoot, task, pa, opts)
		if err != nil {
			return err
		}
		results.Attempts = append(results.Attempts, res)
		mapping = append(mapping, map[string]any{
			"blind_id": res.BlindID,
			"id":       res.ID,
			"task_id":  res.TaskID,
			"route_id": res.RouteID,
			"label":    res.RouteLabel,
			"harness":  res.Harness,
			"model":    res.Model,
			"state":    res.State,
		})
		if err := saveResults(filepath.Join(opts.OutDir, "results.json"), results); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Join(opts.OutDir, "artifacts"), 0o755); err != nil {
		return err
	}
	if err := writePrivateMapping(filepath.Join(opts.OutDir, "private-mapping.json"), mapping); err != nil {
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

func runAttempt(ctx context.Context, repoRoot string, task Task, pa PlannedAttempt, opts RunOptions) (AttemptResult, error) {
	started := time.Now().UTC()
	blindID := blindIDFor(pa.ID)
	res := AttemptResult{
		ID:              pa.ID,
		TaskID:          pa.TaskID,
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
	}
	var lastLog bytes.Buffer
	var lastPatch string
	maxTries := 1 + pa.Retries
	var finalErr error
	for try := 1; try <= maxTries; try++ {
		if try > 1 {
			res.Retries++
		}
		worktreeDir := filepath.Join(opts.OutDir, "worktrees", safeName(pa.ID)+fmt.Sprintf("-try%d", try))
		var taskDir string
		cleanup := func() {}
		if !opts.SkipWorktree {
			_ = os.RemoveAll(worktreeDir)
			if err := addWorktree(ctx, repoRoot, worktreeDir, pa.BaseCommit); err != nil {
				return res, err
			}
			taskDir = filepath.Join(worktreeDir, "agentic-kanban")
			if st, err := os.Stat(filepath.Join(taskDir, "go.mod")); err != nil || st.IsDir() {
				taskDir = worktreeDir
			}
			cleanup = func() {
				if opts.KeepWorktrees {
					return
				}
				_ = removeWorktree(context.Background(), repoRoot, worktreeDir)
			}
		} else {
			taskDir = repoRoot
		}

		attemptCtx, cancel := context.WithTimeout(ctx, opts.Timeout)
		argv, stdin := agentInvocation(pa, task.Brief)
		if opts.AgentCommand != nil {
			argv, stdin = opts.AgentCommand(pa, task.Brief)
		}
		cmd := exec.CommandContext(attemptCtx, argv[0], argv[1:]...)
		cmd.Dir = taskDir
		cmd.Env = sanitizedEnv(os.Environ())
		if stdin != "" {
			cmd.Stdin = strings.NewReader(stdin)
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		runErr := cmd.Run()
		cancel()
		exitCode := 0
		state := ""
		if runErr != nil {
			if ee, ok := errors.AsType[*exec.ExitError](runErr); ok {
				exitCode = ee.ExitCode()
			} else {
				exitCode = -1
			}
			if errors.Is(attemptCtx.Err(), context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				state = "timeout"
			} else {
				state = "agent_failed"
			}
		}
		if state != "" {
			lastLog.Reset()
			lastLog.WriteString(stdout.String())
			if stderr.Len() > 0 {
				if lastLog.Len() > 0 {
					lastLog.WriteString("\n--- stderr ---\n")
				}
				lastLog.WriteString(stderr.String())
			}
			if try < maxTries {
				cleanup()
				continue
			}
			res.State = state
			res.ExitCode = exitCode
			finalErr = runErr
			if !opts.SkipWorktree {
				lastPatch = collectPatch(ctx, worktreeDir, pa.BaseCommit)
			}
			cleanup()
			break
		}
		lastLog.Reset()
		lastLog.WriteString(stdout.String())
		if stderr.Len() > 0 {
			if lastLog.Len() > 0 {
				lastLog.WriteString("\n--- stderr ---\n")
			}
			lastLog.WriteString(stderr.String())
		}
		res.Tokens = extractTokens(stdout.Bytes())
		if !res.Tokens.available() {
			res.Tokens = extractTokens(lastLog.Bytes())
		}
		res.Checks = runChecks(ctx, task, taskDir, opts.CheckTimeout)
		allPassed := len(res.Checks) > 0
		for _, c := range res.Checks {
			if !c.Passed {
				allPassed = false
			}
		}
		if allPassed {
			res.State = "passed"
		} else {
			res.State = "check_failed"
		}
		res.ExitCode = exitCode
		if !opts.SkipWorktree {
			lastPatch = collectPatch(ctx, worktreeDir, pa.BaseCommit)
		}
		cleanup()
		break
	}
	finished := time.Now().UTC()
	res.FinishedAt = finished.Format(time.RFC3339)
	res.DurationMS = finished.Sub(started).Milliseconds()
	res.Log = lastLog.String()
	res.Patch = lastPatch
	if finalErr != nil && res.State == "" {
		res.State = "agent_failed"
	}
	if err := writeArtifacts(opts.OutDir, blindID, lastPatch, res.Log); err != nil {
		return res, err
	}
	res.ArtifactPatch = filepath.ToSlash(filepath.Join("artifacts", blindID+".patch"))
	res.ArtifactLog = filepath.ToSlash(filepath.Join("artifacts", blindID+".log"))
	if res.Brief == "" {
		res.Brief = task.Brief
	}
	return res, nil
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
		return fmt.Errorf("git worktree remove %s: %w: %s", dir, err, strings.TrimSpace(string(out)))
	}
	return nil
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
		cmd := exec.CommandContext(cctx, "bash", script)
		cmd.Dir = taskDir
		cmd.Env = append(sanitizedEnv(os.Environ()),
			"WORKTREE="+taskDir,
			"CHECKS="+checkRoot,
		)
		raw, err := cmd.CombinedOutput()
		cancel()
		out = append(out, CheckResult{
			Name:       name,
			Passed:     err == nil,
			DurationMS: time.Since(start).Milliseconds(),
			Output:     truncate(string(raw), 8000),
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

func blindIDFor(attemptID string) string {
	h := sha256.Sum256([]byte("routing-eval-blind-v1:" + attemptID))
	return "b-" + hex.EncodeToString(h[:6])
}

func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

func extractTokens(raw []byte) TokenUsage {
	var usage TokenUsage
	text := string(raw)
	dec := json.NewDecoder(strings.NewReader(text))
	for {
		var v any
		if err := dec.Decode(&v); err != nil {
			break
		}
		collectUsage(v, &usage)
	}
	if !usage.available() {
		// Harness output is often JSONL with prose mixed in; scan each line.
		for line := range strings.SplitSeq(text, "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "{") {
				continue
			}
			var v any
			if json.Unmarshal([]byte(line), &v) == nil {
				collectUsage(v, &usage)
			}
		}
	}
	if usage.available() {
		usage.Source = "harness-output"
	}
	return usage
}

func collectUsage(v any, usage *TokenUsage) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			key := strings.ToLower(k)
			if n, ok := numberOf(val); ok {
				switch key {
				case "input_tokens", "prompt_tokens", "inputtokens", "prompttokens":
					setMax(&usage.InputTokens, n)
				case "output_tokens", "completion_tokens", "outputtokens", "completiontokens":
					setMax(&usage.OutputTokens, n)
				case "total_tokens", "totaltokens":
					setMax(&usage.TotalTokens, n)
				case "cache_read_input_tokens", "cached_input_tokens", "cachedinputtokens", "cache_read_tokens":
					setMax(&usage.CachedInput, n)
				case "reasoning_output_tokens", "reasoning_tokens", "reasoningtokens":
					setMax(&usage.ReasoningTokens, n)
				}
			}
			collectUsage(val, usage)
		}
	case []any:
		for _, item := range x {
			collectUsage(item, usage)
		}
	}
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

func setMax(dst **int64, n int64) {
	if *dst == nil || n > **dst {
		v := n
		*dst = &v
	}
}

func writeArtifacts(outDir, blindID, patch, log string) error {
	dir := filepath.Join(outDir, "artifacts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, blindID+".patch"), []byte(patch), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, blindID+".log"), []byte(log), 0o644)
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

// sanitizeForBlind removes route labels, model IDs, harness IDs and task IDs
// from free-form logs before a blind reviewer sees them.
func sanitizeForBlind(text string, replacements []string) string {
	for _, needle := range replacements {
		needle = strings.TrimSpace(needle)
		if len(needle) < 3 {
			continue
		}
		text = strings.ReplaceAll(text, needle, "[redacted]")
	}
	return text
}

func routeReplacements(a AttemptResult) []string {
	return []string{a.RouteLabel, a.Model, a.Harness, a.RouteID, a.TaskID}
}

func writeBlindBundle(blindDir string, results Results) error {
	if err := os.MkdirAll(blindDir, 0o755); err != nil {
		return err
	}
	type blindItem struct {
		ID         string        `json:"id"`
		TaskRef    string        `json:"task_ref"`
		Category   string        `json:"category"`
		Patch      string        `json:"patch"`
		Log        string        `json:"log"`
		Checks     []CheckResult `json:"checks"`
		CheckState string        `json:"state"`
	}
	items := []blindItem{}
	for _, a := range results.Attempts {
		artifactsDir := filepath.Join(results.SourceDir, "artifacts")
		patch, _ := os.ReadFile(filepath.Join(artifactsDir, a.BlindID+".patch"))
		log, _ := os.ReadFile(filepath.Join(artifactsDir, a.BlindID+".log"))
		repl := routeReplacements(a)
		safeLog := sanitizeForBlind(string(log), repl)
		safePatch := sanitizeForBlind(string(patch), []string{a.RouteLabel, a.Model, a.Harness})
		patchName := a.BlindID + ".patch"
		logName := a.BlindID + ".log"
		if err := os.WriteFile(filepath.Join(blindDir, patchName), []byte(safePatch), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(blindDir, logName), []byte(safeLog), 0o644); err != nil {
			return err
		}
		items = append(items, blindItem{
			ID:         a.BlindID,
			TaskRef:    taskRef(a.TaskID),
			Category:   a.Category,
			Patch:      patchName,
			Log:        logName,
			Checks:     a.Checks,
			CheckState: a.State,
		})
	}
	raw, err := json.MarshalIndent(map[string]any{
		"schema": 1,
		"note":   "Blind bundle: route/model/harness labels removed; mapping kept in private-mapping.json.",
		"items":  items,
	}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(blindDir, "index.json"), append(raw, '\n'), 0o644)
}

func taskRef(taskID string) string {
	h := sha256.Sum256([]byte("routing-eval-task-v1:" + taskID))
	return "t-" + hex.EncodeToString(h[:4])
}

func writePrivateMapping(path string, mapping []map[string]any) error {
	raw, err := json.MarshalIndent(mapping, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o600)
}
