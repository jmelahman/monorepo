package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jmelahman/kanban/internal/gittest"
)

func TestMain(m *testing.M) {
	gittest.IsolateEnv()
	os.Exit(m.Run())
}

func TestWilsonInterval(t *testing.T) {
	for _, tc := range []struct {
		k, n         int
		p, low, high float64
	}{
		{64, 152, 0.42105, 0.345, 0.501},
		{0, 10, 0, 0, 0.2775},
		{10, 10, 1, 0.7225, 1},
		{0, 0, 0, 0, 0},
	} {
		got := wilson(tc.k, tc.n)
		if tc.n == 0 {
			if got.N != 0 || got.P != 0 {
				t.Fatalf("wilson(%d,%d) = %+v, want zero", tc.k, tc.n, got)
			}
			continue
		}
		if math.Abs(got.P-tc.p) > 0.0005 || math.Abs(got.Low-tc.low) > 0.003 || math.Abs(got.High-tc.high) > 0.003 {
			t.Fatalf("wilson(%d,%d) = %+v, want %.4f [%.3f, %.3f]", tc.k, tc.n, got, tc.p, tc.low, tc.high)
		}
	}
}

func TestEmbeddedTaskSetAndPlan(t *testing.T) {
	tasks, err := loadTasks(defaultTasksDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 10 {
		t.Fatalf("tasks = %d, want 10", len(tasks))
	}
	cat := map[string]int{}
	seen := map[string]bool{}
	for _, task := range tasks {
		if seen[task.ID] {
			t.Fatalf("duplicate task %s", task.ID)
		}
		seen[task.ID] = true
		cat[task.Category]++
		if len(task.BaseCommit) != 40 || len(task.ReferenceCommit) != 40 {
			t.Errorf("task %s commits are not pinned full SHAs: %q %q", task.ID, task.BaseCommit, task.ReferenceCommit)
		}
		if len(task.RouteIDs) == 0 {
			t.Errorf("task %s has no routes", task.ID)
		}
		if !slices.Contains(task.Checks, "accept") || !slices.Contains(task.Checks, "regression") {
			t.Errorf("task %s missing acceptance or regression coverage: %v", task.ID, task.Checks)
		}
		if task.Category == categoryVis && task.CheckKind != checksSourceContract {
			t.Errorf("visual task %s check kind = %q, want source-contract", task.ID, task.CheckKind)
		}
		for _, routeID := range task.RouteIDs {
			if _, ok := routes[routeID]; !ok {
				t.Errorf("task %s unknown route %q", task.ID, routeID)
			}
		}
	}
	if cat[categoryImpl] != 4 || cat[categoryTriv] != 4 || cat[categoryVis] != 2 {
		t.Fatalf("category counts = %v, want 4 implementation, 4 trivial, 2 visual", cat)
	}
	plan := buildPlan(tasks)
	if len(plan.Attempts) != 18 {
		t.Fatalf("attempts = %d, want 18", len(plan.Attempts))
	}
	if plan.TotalInput != 516000 || plan.TotalOutput != 87000 {
		t.Fatalf("token estimate = %d/%d, want 516000/87000", plan.TotalInput, plan.TotalOutput)
	}
	if math.Abs(plan.TotalCostUSD-5.82) > 0.001 {
		t.Fatalf("cost estimate = %.2f, want 5.82", plan.TotalCostUSD)
	}
	if plan.RetryBudget != 18 || plan.MaxRetries != 1 {
		t.Fatalf("retry budget = %d max %d", plan.RetryBudget, plan.MaxRetries)
	}
	ids := map[string]bool{}
	for _, a := range plan.Attempts {
		if ids[a.ID] {
			t.Fatalf("duplicate attempt id %s", a.ID)
		}
		ids[a.ID] = true
		if a.Harness == "" || a.Model == "" || a.BaseCommit == "" || len(a.Checks) == 0 {
			t.Errorf("incomplete attempt: %+v", a)
		}
	}
	filtered := plan
	filtered.FilterRoute("terra")
	if len(filtered.Attempts) != 2 || filtered.CategoryCount[categoryVis] != 2 {
		t.Fatalf("terra filter attempts = %d cats = %v", len(filtered.Attempts), filtered.CategoryCount)
	}
}

func TestDryRunPlanStartsNothing(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"plan"}, &out, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"dry-run plan (no agents started)",
		"Tasks: 10  Attempts: 18",
		"implementation-matched=4 trivial-matched=4 visual-qa=2",
		"agy / sol-6.2",
		"opencode / opencode-go/deepseek-v4.1-flash",
		"agy / terra-6.1",
		"base=6f4843d89d3f",
		"~$5.82",
		"--execute --confirm-paid",
		"source-contract only; not rendered visual evidence",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("plan output missing %q\n%s", want, text)
		}
	}

	var jsonOut bytes.Buffer
	if err := run(context.Background(), []string{"plan", "--json"}, &jsonOut, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	var plan Plan
	if err := json.Unmarshal(jsonOut.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.Attempts) != 18 {
		t.Fatalf("JSON plan attempts = %d", len(plan.Attempts))
	}

	var runOut bytes.Buffer
	if err := run(context.Background(), []string{"run"}, &runOut, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(runOut.String(), "dry-run plan (no agents started)") {
		t.Fatal("run without --execute did not render the dry-run plan")
	}
	var runDry bytes.Buffer
	if err := run(context.Background(), []string{"run", "--dry-run"}, &runDry, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(runDry.String(), "Attempts: 18") {
		t.Fatal("run --dry-run did not render the plan")
	}

	err := run(context.Background(), []string{"run", "--execute", "--task", "numstat-idempotent"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--confirm-paid") {
		t.Fatalf("execute without --confirm-paid error = %v", err)
	}
}

func stubTask(id, category string) Task {
	return Task{
		ID:       id,
		Category: category,
		Title:    "Stub task title",
		Brief:    "make target.txt say hello\n",
		Checks:   []string{"accept"},
		ChecksFS: fstest.MapFS{"checks/accept.sh": &fstest.MapFile{
			Data: []byte("#!/usr/bin/env bash\nset -e\ngrep -q hello target.txt\necho 'checked sol-6.2 agy " + id + " in /tmp/x/worktrees/20261221T000000-abcd/b-1234567890abc-try1'\n"),
			Mode: 0o755,
		}},
	}
}

func stubAttempt(id, category string) PlannedAttempt {
	return PlannedAttempt{
		ID: id + "/sol", TaskID: id, Title: "Stub task title", Category: category,
		BaseCommit: strings.Repeat("a", 40), ReferenceCommit: strings.Repeat("b", 40),
		RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2", Checks: []string{"accept"},
	}
}

func TestStubAttemptRecordsTokensChecksAndBlindBundle(t *testing.T) {
	outDir := t.TempDir()
	task := stubTask("stub-task", categoryTriv)
	attempt := stubAttempt("stub-task", categoryTriv)
	plan := Plan{Schema: 1, Tasks: []Task{task}, Attempts: []PlannedAttempt{attempt}}
	script := "printf 'hello\\n' > target.txt\n" +
		"printf 'sol-6.2 agy fixed at /tmp/run/worktrees/20261221T000000-abcd/b-1234567890abc-try1\\n'\n" +
		"printf '{\"type\":\"result\",\"usage\":{\"input_tokens\":123,\"output_tokens\":45,\"total_tokens\":168}}\\n'"
	opts := RunOptions{
		OutDir:       outDir,
		RepoRoot:     t.TempDir(),
		SkipWorktree: true,
		ConfirmPaid:  true,
		Timeout:      time.Minute,
		CheckTimeout: time.Minute,
		AgentCommand: func(pa PlannedAttempt, brief string) ([]string, string) {
			return []string{"bash", "-c", script}, ""
		},
	}
	var out bytes.Buffer
	if err := executePlan(context.Background(), plan, opts, &out); err != nil {
		t.Fatal(err)
	}
	results, err := loadResults(filepath.Join(outDir, "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(results.Attempts) != 1 {
		t.Fatalf("attempts = %d, want 1", len(results.Attempts))
	}
	res := results.Attempts[0]
	if res.State != "passed" || !res.FirstPass || res.Retries != 0 || len(res.Checks) != 1 || !res.Checks[0].Passed {
		t.Fatalf("result = %+v", res)
	}
	if res.Tokens.InputTokens == nil || *res.Tokens.InputTokens != 123 || res.Tokens.OutputTokens == nil || *res.Tokens.OutputTokens != 45 {
		t.Fatalf("tokens = %+v", res.Tokens)
	}
	if res.FirstTryTokens.InputTokens == nil || *res.FirstTryTokens.InputTokens != 123 {
		t.Fatalf("first try tokens = %+v", res.FirstTryTokens)
	}
	if len(res.Tries) != 1 || res.Tries[0].Tokens.InputTokens == nil {
		t.Fatalf("tries = %+v", res.Tries)
	}
	if res.BlindID == "" || res.BlindID == res.ID || res.TaskRef == "" {
		t.Fatalf("blind id = %q task ref = %q", res.BlindID, res.TaskRef)
	}
	blindLog, err := os.ReadFile(filepath.Join(outDir, "blind", res.BlindID+".log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"sol-6.2", "agy", "Sol 6.2", "stub-task", "/tmp/run/worktrees"} {
		if strings.Contains(string(blindLog), leaked) {
			t.Fatalf("blind log leaked %q: %s", leaked, blindLog)
		}
	}
	indexRaw, err := os.ReadFile(filepath.Join(outDir, "blind", "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	indexText := string(indexRaw)
	for _, leaked := range []string{"sol-6.2", "agy", "stub-task", "Stub task title", "trivial-matched", "checked sol-6.2", "/tmp/x/worktrees"} {
		if strings.Contains(indexText, leaked) {
			t.Fatalf("blind index leaked %q: %s", leaked, indexRaw)
		}
	}
	if strings.Contains(indexText, `"category"`) {
		t.Fatalf("blind index still includes category: %s", indexRaw)
	}
	mapping, err := os.ReadFile(filepath.Join(outDir, "private-mapping.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mapping), "sol-6.2") || !strings.Contains(string(mapping), "run_salt") {
		t.Fatalf("private mapping missing model/salt: %s", mapping)
	}
	info, err := os.Stat(filepath.Join(outDir, "private-mapping.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("private mapping mode = %o, want 600", info.Mode().Perm())
	}

	// The report renders a Wilson interval and route row from the recorded data.
	var report bytes.Buffer
	if err := run(context.Background(), []string{"report", "--results", filepath.Join(outDir, "results.json")}, &report, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"sol", "100.0% [20.7, 100.0] (1/1)", "1/1", "in 123 (1/1) [123-123]", "out 45 (1/1) [45-45]", "total 168 (1/1) [168-168]", "first-pass"} {
		if !strings.Contains(report.String(), want) {
			t.Errorf("report missing %q\n%s", want, report.String())
		}
	}
}

func TestBlindIDsAreRandomPerRun(t *testing.T) {
	// Two runs with identical inputs must not share blind ids or task refs.
	ids := map[string]bool{}
	refs := map[string]bool{}
	for range 2 {
		outDir := t.TempDir()
		task := stubTask("stub-task", categoryTriv)
		attempt := stubAttempt("stub-task", categoryTriv)
		plan := Plan{Schema: 1, Tasks: []Task{task}, Attempts: []PlannedAttempt{attempt}}
		opts := RunOptions{
			OutDir: outDir, RepoRoot: t.TempDir(), SkipWorktree: true, ConfirmPaid: true,
			Timeout: time.Minute, CheckTimeout: time.Minute,
			AgentCommand: func(pa PlannedAttempt, brief string) ([]string, string) {
				return []string{"bash", "-c", "printf 'hello\\n' > target.txt"}, ""
			},
		}
		if err := executePlan(context.Background(), plan, opts, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		results, err := loadResults(filepath.Join(outDir, "results.json"))
		if err != nil {
			t.Fatal(err)
		}
		res := results.Attempts[0]
		if !strings.HasPrefix(res.BlindID, "b-") || len(res.BlindID) != 18 {
			t.Fatalf("blind id %q not random b-<16 hex>", res.BlindID)
		}
		if ids[res.BlindID] {
			t.Fatalf("blind id %q repeated across runs", res.BlindID)
		}
		if refs[res.TaskRef] {
			t.Fatalf("task ref %q repeated across runs", res.TaskRef)
		}
		ids[res.BlindID] = true
		refs[res.TaskRef] = true
	}
}

func TestStubAttemptRetriesTransientAndKeepsAllTryUsage(t *testing.T) {
	outDir := t.TempDir()
	repo, base := initTestRepo(t)
	task := stubTask("retry-task", categoryImpl)
	attempt := stubAttempt("retry-task", categoryImpl)
	attempt.BaseCommit = base
	attempt.ReferenceCommit = base
	attempt.Retries = 1
	plan := Plan{Schema: 1, Tasks: []Task{task}, Attempts: []PlannedAttempt{attempt}}
	calls := 0
	opts := RunOptions{
		OutDir: outDir, RepoRoot: repo, ConfirmPaid: true,
		Timeout: time.Minute, CheckTimeout: time.Minute,
		AgentCommand: func(pa PlannedAttempt, brief string) ([]string, string) {
			calls++
			if calls == 1 {
				script := "printf 'rate limit exceeded\\n' >&2\n" +
					"printf '{\"usage\":{\"input_tokens\":10,\"output_tokens\":5}}\\n'\n" +
					"printf 'partial work\\n' > partial.txt\n" +
					"exit 75"
				return []string{"bash", "-c", script}, ""
			}
			script := "printf 'hello\\n' > target.txt\n" +
				"printf '{\"usage\":{\"input_tokens\":20,\"output_tokens\":2}}\\n'"
			return []string{"bash", "-c", script}, ""
		},
	}
	if err := executePlan(context.Background(), plan, opts, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	results, err := loadResults(filepath.Join(outDir, "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(results.Attempts) != 1 {
		t.Fatalf("attempts = %d", len(results.Attempts))
	}
	res := results.Attempts[0]
	if calls != 2 || res.Retries != 1 || res.State != "passed" || res.FirstPass {
		t.Fatalf("calls = %d result = %+v", calls, res)
	}
	if len(res.Tries) != 2 || !res.Tries[0].Retryable || res.Tries[0].Tokens.InputTokens == nil || *res.Tries[0].Tokens.InputTokens != 10 {
		t.Fatalf("tries = %+v", res.Tries)
	}
	if res.FirstTryTokens.InputTokens == nil || *res.FirstTryTokens.InputTokens != 10 || res.FirstTryTokens.OutputTokens == nil || *res.FirstTryTokens.OutputTokens != 5 {
		t.Fatalf("first try tokens = %+v", res.FirstTryTokens)
	}
	if res.Tokens.InputTokens == nil || *res.Tokens.InputTokens != 30 || res.Tokens.OutputTokens == nil || *res.Tokens.OutputTokens != 7 {
		t.Fatalf("all-tries tokens = %+v", res.Tokens)
	}
	// Failed-try log and patch are preserved as artifacts and blind files.
	if res.Tries[0].ArtifactLog == "" || res.Tries[0].ArtifactPatch == "" {
		t.Fatalf("failed try artifacts missing: %+v", res.Tries[0])
	}
	tryLog, err := os.ReadFile(filepath.Join(outDir, res.Tries[0].ArtifactLog))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(tryLog), "rate limit exceeded") {
		t.Fatalf("failed try log lost: %s", tryLog)
	}
	combined, _ := os.ReadFile(filepath.Join(outDir, "blind", res.BlindID+".log"))
	if !strings.Contains(string(combined), "rate limit exceeded") || !strings.Contains(string(combined), "--- try 2") {
		t.Fatalf("combined blind log missing tries: %s", combined)
	}
	if _, err := os.Stat(filepath.Join(outDir, "blind", res.BlindID+".try1.patch")); err != nil {
		t.Fatalf("failed try patch not in blind bundle: %v", err)
	}
}

func TestDeterministicFailuresAreNotRetried(t *testing.T) {
	for _, tc := range []struct {
		name   string
		argv   []string
		output string
	}{
		{name: "invalid model", argv: []string{"bash", "-c", "printf 'invalid model: nope\\n' >&2\nexit 1\n"}},
		{name: "auth error", argv: []string{"bash", "-c", "printf 'unauthorized: 401\\n' >&2\nexit 1\n"}},
		{name: "generic failure", argv: []string{"bash", "-c", "printf 'boom\\n' >&2\nexit 1\n"}},
		{name: "missing binary", argv: []string{"definitely-missing-eval-agent-binary"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outDir := t.TempDir()
			task := stubTask("deterministic-task", categoryImpl)
			attempt := stubAttempt("deterministic-task", categoryImpl)
			attempt.Retries = 1
			plan := Plan{Schema: 1, Tasks: []Task{task}, Attempts: []PlannedAttempt{attempt}}
			calls := 0
			opts := RunOptions{
				OutDir: outDir, RepoRoot: t.TempDir(), SkipWorktree: true, ConfirmPaid: true,
				Timeout: time.Minute, CheckTimeout: time.Minute,
				AgentCommand: func(pa PlannedAttempt, brief string) ([]string, string) {
					calls++
					return tc.argv, ""
				},
			}
			if err := executePlan(context.Background(), plan, opts, &bytes.Buffer{}); err != nil {
				t.Fatal(err)
			}
			results, err := loadResults(filepath.Join(outDir, "results.json"))
			if err != nil {
				t.Fatal(err)
			}
			res := results.Attempts[0]
			if calls != 1 || res.Retries != 0 || res.State != "agent_failed" || len(res.Tries) != 1 {
				t.Fatalf("calls = %d result = %+v", calls, res)
			}
			if res.Tries[0].Retryable {
				t.Fatalf("deterministic failure marked retryable: %+v", res.Tries[0])
			}
		})
	}
}

func TestFailedAttemptTokensPreserved(t *testing.T) {
	outDir := t.TempDir()
	task := stubTask("tokens-fail", categoryImpl)
	attempt := stubAttempt("tokens-fail", categoryImpl)
	plan := Plan{Schema: 1, Tasks: []Task{task}, Attempts: []PlannedAttempt{attempt}}
	opts := RunOptions{
		OutDir: outDir, RepoRoot: t.TempDir(), SkipWorktree: true, ConfirmPaid: true,
		Timeout: time.Minute, CheckTimeout: time.Minute,
		AgentCommand: func(pa PlannedAttempt, brief string) ([]string, string) {
			return []string{"bash", "-c", "printf '{\"usage\":{\"input_tokens\":77,\"output_tokens\":11}}\\n'\nprintf 'invalid model\\n' >&2\nexit 1\n"}, ""
		},
	}
	if err := executePlan(context.Background(), plan, opts, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	results, err := loadResults(filepath.Join(outDir, "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	res := results.Attempts[0]
	if res.Tokens.InputTokens == nil || *res.Tokens.InputTokens != 77 || res.Tokens.OutputTokens == nil || *res.Tokens.OutputTokens != 11 {
		t.Fatalf("failed attempt tokens lost: %+v", res.Tokens)
	}
}

func TestExecuteRefusesWithoutConfirmPaid(t *testing.T) {
	err := executePlan(context.Background(), Plan{}, RunOptions{OutDir: t.TempDir()}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "paid") {
		t.Fatalf("error = %v, want paid confirmation refusal", err)
	}
}

func TestExtractTokens(t *testing.T) {
	// JSONL per-call usage records are summed.
	got := extractTokens("opencode", []byte("{\"usage\":{\"input_tokens\":10,\"output_tokens\":5,\"cache_read_input_tokens\":7}}\n"+
		"{\"usage\":{\"input_tokens\":20,\"output_tokens\":2}}\n"))
	if got.InputTokens == nil || *got.InputTokens != 30 || got.OutputTokens == nil || *got.OutputTokens != 7 {
		t.Fatalf("summed tokens = %+v", got)
	}
	if got.CachedInput == nil || *got.CachedInput != 7 {
		t.Fatalf("cached = %+v", got)
	}
	if got.Source != "harness-output:opencode" {
		t.Fatalf("source = %q", got.Source)
	}

	// An authoritative cumulative total replaces per-call records.
	cum := extractTokens("codex", []byte(
		"{\"usage\":{\"input_tokens\":10,\"output_tokens\":5}}\n"+
			"{\"info\":{\"last_token_usage\":{\"input_tokens\":2,\"output_tokens\":1},\"total_token_usage\":{\"input_tokens\":12,\"output_tokens\":6,\"total_tokens\":18}}}\n"+
			"{\"info\":{\"total_token_usage\":{\"input_tokens\":15,\"output_tokens\":8,\"total_tokens\":23}}}\n"))
	if cum.InputTokens == nil || *cum.InputTokens != 15 || cum.OutputTokens == nil || *cum.OutputTokens != 8 || cum.TotalTokens == nil || *cum.TotalTokens != 23 {
		t.Fatalf("cumulative tokens = %+v", cum)
	}

	// OpenCode-style nested part tokens with nested cache read.
	nested := extractTokens("opencode", []byte("{\"part\":{\"tokens\":{\"input\":9,\"output\":4,\"reasoning\":2,\"cache\":{\"read\":3}}}}\n"))
	if nested.InputTokens == nil || *nested.InputTokens != 9 || nested.OutputTokens == nil || *nested.OutputTokens != 4 ||
		nested.ReasoningTokens == nil || *nested.ReasoningTokens != 2 || nested.CachedInput == nil || *nested.CachedInput != 3 {
		t.Fatalf("nested tokens = %+v", nested)
	}

	// Output-only usage is known and input stays absent.
	onlyOut := extractTokens("claude", []byte("{\"usage\":{\"output_tokens\":12}}"))
	if onlyOut.InputTokens != nil || onlyOut.OutputTokens == nil || *onlyOut.OutputTokens != 12 {
		t.Fatalf("output-only tokens = %+v", onlyOut)
	}
	if none := extractTokens("agy", []byte("no usage here")); none.available() {
		t.Fatalf("unexpected tokens %+v", none)
	}

	// JSON records after a non-JSON warning line must still be counted.
	mixed := extractTokens("opencode", []byte("{\"type\":\"start\"}\nwarning: retrying\n{\"usage\":{\"input_tokens\":21,\"output_tokens\":8,\"total_tokens\":29}}\n"))
	if mixed.InputTokens == nil || *mixed.InputTokens != 21 || mixed.OutputTokens == nil || *mixed.OutputTokens != 8 || mixed.TotalTokens == nil || *mixed.TotalTokens != 29 {
		t.Fatalf("mixed-output tokens = %+v", mixed)
	}
}

func TestExtractTokensTotalOnlyAndReportTotalTokenSample(t *testing.T) {
	total := int64(900)
	res := Results{
		GeneratedAt: "2026-12-21T00:00:00Z",
		Attempts: []AttemptResult{
			{ID: "t/sol", TaskID: "t", RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2", State: "passed",
				Checks: []CheckResult{{Name: "accept", Passed: true}}, DurationMS: 1000, ReviewDurationMS: 1000,
				Tokens: TokenUsage{TotalTokens: &total}},
			{ID: "t/sol-2", TaskID: "t", RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2", State: "passed",
				Checks: []CheckResult{{Name: "accept", Passed: true}}, DurationMS: 3000,
				Tokens: TokenUsage{TotalTokens: &total}},
		},
	}
	rep := summarizeResults(res)
	sol := rep.Routes[0]
	if sol.TotalTokensSeen != 2 || sol.TotalTokens != 900 {
		t.Fatalf("sol total = %d seen=%d, want 900/2", sol.TotalTokens, sol.TotalTokensSeen)
	}
	if sol.InputTokensSeen != 0 || sol.OutputTokensSeen != 0 {
		t.Fatalf("absent input/output counted: %+v", sol)
	}
	if sol.ReviewSeen != 1 || sol.ReviewMS != 1000 {
		t.Fatalf("review = %d seen=%d", sol.ReviewMS, sol.ReviewSeen)
	}
	var out bytes.Buffer
	if err := renderReport(&out, res); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"in — (0/2)", "out — (0/2)", "total 900 (2/2) [900-900]", "1.0s (1/2) [1.0s-1.0s]", "sums: in=0 out=0 total=1800"} {
		if !strings.Contains(text, want) {
			t.Fatalf("report missing %q:\n%s", want, text)
		}
	}
}

func TestSanitizeForBlindPreservesCodeAndRedactsIdentifiers(t *testing.T) {
	patch := "console.log(resolve('worktrees/foo'));\n" +
		"const Sol = 'Astra'; const OpenCode = 'DeepSeek'; // agy\n" +
		"+ safe Sol 6.2 and sol-6.2 and AGY at /tmp/out/worktrees/b-abc-try1\n"
	got := sanitizeForBlind(patch, []string{"Sol", "Astra", "OpenCode", "DeepSeek", "Agy", "Sol 6.2", "sol-6.2", "agy"}, []string{"/tmp/out/worktrees/b-abc-try1"})
	for _, preserve := range []string{"console", "resolve", "worktrees/foo"} {
		if !strings.Contains(got, preserve) {
			t.Fatalf("sanitize corrupted code %q: %s", preserve, got)
		}
	}
	for _, leaked := range []string{"Sol", "Astra", "OpenCode", "DeepSeek", "agy", "AGY", "sol-6.2", "/tmp/out/worktrees/b-abc-try1"} {
		if strings.Contains(got, leaked) {
			t.Fatalf("sanitize leaked %q: %s", leaked, got)
		}
	}
	if !strings.Contains(got, "redacted") || !strings.Contains(got, "[path]") {
		t.Fatalf("sanitize did not redact: %s", got)
	}
}

func TestFilteredPlanRendersFilteredTaskCountAndExactEstimates(t *testing.T) {
	tasks, err := loadTasks(defaultTasksDir)
	if err != nil {
		t.Fatal(err)
	}
	plan := buildPlan(tasks)
	plan.FilterRoute("terra")
	if len(plan.Tasks) != 2 {
		t.Fatalf("filtered tasks = %d, want 2", len(plan.Tasks))
	}
	var out bytes.Buffer
	if err := renderPlan(&out, plan); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.Contains(text, "Tasks: 2  Attempts: 2") {
		t.Fatalf("filtered plan count wrong:\n%s", text)
	}
	plan2 := buildPlan(tasks)
	plan2.Attempts[0].EstimatedInput = 2500
	plan2.Attempts[0].EstimatedOutput = 1500
	out.Reset()
	if err := renderPlan(&out, plan2); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "estimate=2.5k in / 1.5k out") {
		t.Fatalf("per-attempt estimate truncated:\n%s", out.String())
	}
}

func TestSummarizeResultsPerRouteMeansAndMetrics(t *testing.T) {
	in := int64(100)
	outTok := int64(40)
	firstOut := int64(10)
	firstIn := int64(60)
	res := Results{
		GeneratedAt: "2026-12-21T00:00:00Z",
		Attempts: []AttemptResult{
			{RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2", State: "passed", FirstPass: true, DurationMS: 1000,
				ReviewDurationMS: 1000, Checks: []CheckResult{{Name: "accept", Passed: true}},
				Tokens: TokenUsage{InputTokens: &in}, FirstTryTokens: TokenUsage{InputTokens: &firstIn}},
			{RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2", State: "check_failed", DurationMS: 3000,
				Retries: 1, Regression: true, Checks: []CheckResult{{Name: "accept", Passed: false}, {Name: "regression", Passed: false}},
				Tokens: TokenUsage{OutputTokens: &outTok}, FirstTryTokens: TokenUsage{OutputTokens: &firstOut}},
			{RouteID: "astra", RouteLabel: "Astra 6.3", Harness: "agy", Model: "astra-6.3", State: "timeout", DurationMS: 5000,
				Checks: []CheckResult{{Name: "accept", Passed: false}}},
		},
	}
	rep := summarizeResults(res)
	if len(rep.Routes) != 2 || rep.Routes[0].RouteID != "astra" || rep.Routes[1].RouteID != "sol" {
		t.Fatalf("routes = %+v", rep.Routes)
	}
	sol := rep.Routes[1]
	if sol.Pass.K != 1 || sol.Pass.N != 2 || sol.Pass.Low <= 0 || sol.Pass.High >= 1 {
		t.Fatalf("sol pass interval = %+v", sol.Pass)
	}
	if sol.FirstPass != 1 || sol.FirstPassWilson.K != 1 || sol.FirstPassWilson.N != 2 {
		t.Fatalf("sol first-pass = %d %+v", sol.FirstPass, sol.FirstPassWilson)
	}
	if sol.Regression != 1 || sol.RegressionSeen != 1 || rep.Total.RegressionSeen != 1 || rep.Total.Attempts != 3 {
		t.Fatalf("sol regression = %d total = %+v", sol.Regression, rep.Total)
	}
	// Per-route means use separate seen denominators; input-only and
	// output-only attempts must not inflate the other field's denominator.
	if sol.InputTokensSeen != 1 || sol.InputTokens != 100 {
		t.Fatalf("sol input mean = %d seen=%d, want 100/1", sol.InputTokens, sol.InputTokensSeen)
	}
	if sol.OutputTokensSeen != 1 || sol.OutputTokens != 40 {
		t.Fatalf("sol output mean = %d seen=%d, want 40/1", sol.OutputTokens, sol.OutputTokensSeen)
	}
	if sol.FirstInputTokens != 60 || sol.FirstOutputTokens != 10 {
		t.Fatalf("sol first-try means = %d/%d", sol.FirstInputTokens, sol.FirstOutputTokens)
	}
	// Active 4000 + review 1000 = 5000 mean 2500ms.
	if sol.TotalMS != 5000 || sol.ReviewMS != 1000 {
		t.Fatalf("sol timing = total %d review %d", sol.TotalMS, sol.ReviewMS)
	}
	if rep.Total.Attempts != 3 || rep.Total.Timeouts != 1 || rep.Total.Retries != 1 {
		t.Fatalf("total = %+v", rep.Total)
	}
	if rep.Total.InputTokens != 100 || rep.Total.OutputTokens != 40 {
		t.Fatalf("total token means = %d/%d, want 100/40", rep.Total.InputTokens, rep.Total.OutputTokens)
	}
	var out bytes.Buffer
	if err := renderReport(&out, res); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"astra", "0.0% [0.0, 79.3] (0/1)", "retries", "first-pass", "regr", "review", "in 100 (1/2) [100-100]", "out 40 (1/2) [40-40]", "in 60 (1/2) [60-60]", "out 10 (1/2) [10-10]"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("report missing %q: %s", want, out.String())
		}
	}
}

func TestFailedRegressionAfterPassingAcceptance(t *testing.T) {
	task := Task{Checks: []string{"accept", "regression"}, ChecksFS: fstest.MapFS{
		"checks/accept.sh":     {Data: []byte("exit 0")},
		"checks/regression.sh": {Data: []byte("exit 1")},
	}}
	checks := runChecks(t.Context(), task, t.TempDir(), 5*time.Second)
	state, regression := evaluateChecks(checks)
	if len(checks) != 2 || !checks[0].Passed || state != "check_failed" || !regression {
		t.Fatalf("checks=%+v state=%s regression=%v", checks, state, regression)
	}
}

func TestReviewSubcommandRecordsDuration(t *testing.T) {
	dir := t.TempDir()
	resultsPath := filepath.Join(dir, "results.json")
	res := Results{
		Schema:      1,
		GeneratedAt: "2026-12-21T00:00:00Z",
		Attempts: []AttemptResult{{
			ID: "stub-task/sol", TaskID: "stub-task", TaskRef: "t-12345678", RouteID: "sol", RouteLabel: "Sol 6.2",
			Harness: "agy", Model: "sol-6.2", State: "passed", FirstPass: true, DurationMS: 30000,
			BlindID: "b-0123456789abcdef", Checks: []CheckResult{{Name: "accept", Passed: true}},
		}},
	}
	if err := saveResults(resultsPath, res); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"review", "--results", resultsPath, "--blind-id", "b-0123456789abcdef", "--duration", "90s"}, &out, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadResults(resultsPath)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Attempts[0].ReviewDurationMS != 90000 {
		t.Fatalf("review ms = %d", loaded.Attempts[0].ReviewDurationMS)
	}
	var report bytes.Buffer
	if err := run(context.Background(), []string{"report", "--results", resultsPath}, &report, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report.String(), "120.0s") || !strings.Contains(report.String(), "90.0s") {
		t.Fatalf("report missing total/review time: %s", report.String())
	}
	if err := run(context.Background(), []string{"review", "--results", resultsPath, "--blind-id", "b-missing", "--duration", "1m"}, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatal("review accepted unknown blind id")
	}
}

func initTestRepo(t *testing.T) (string, string) {
	t.Helper()
	repo := t.TempDir()
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.com"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGit("init", "-q")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-q", "-m", "base")
	return repo, runGit("rev-parse", "HEAD")
}

func TestCheckTimeoutCleansInjectedAndKillsProcessGroup(t *testing.T) {
	repo, base := initTestRepo(t)
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	script := "#!/usr/bin/env bash\n" +
		"set -euo pipefail\n" +
		"printf 'SECRET_HIDDEN\\n' > \"$WORKTREE/zz_routing_eval_test.go\"\n" +
		"sleep 30 &\n" +
		"echo $! > " + strconv.Quote(pidFile) + "\n" +
		"wait\n"
	task := Task{
		ID: "timeout-task", Category: categoryImpl, Title: "Timeout task", Brief: "make it\n",
		Checks:   []string{"accept"},
		ChecksFS: fstest.MapFS{"checks/accept.sh": &fstest.MapFile{Data: []byte(script), Mode: 0o755}},
	}
	attempt := PlannedAttempt{
		ID: "timeout-task/sol", TaskID: "timeout-task", Title: "Timeout task", Category: categoryImpl,
		BaseCommit: base, ReferenceCommit: base, RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2",
		Checks: []string{"accept"},
	}
	plan := Plan{Schema: 1, Tasks: []Task{task}, Attempts: []PlannedAttempt{attempt}}
	outDir := t.TempDir()
	opts := RunOptions{
		OutDir: outDir, RepoRoot: repo, ConfirmPaid: true,
		Timeout: time.Minute, CheckTimeout: 300 * time.Millisecond,
		AgentCommand: func(pa PlannedAttempt, brief string) ([]string, string) {
			return []string{"bash", "-c", "printf 'agent change\\n' > CHANGE.txt"}, ""
		},
	}
	if err := executePlan(context.Background(), plan, opts, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	results, err := loadResults(filepath.Join(outDir, "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	res := results.Attempts[0]
	if res.State != "check_failed" || len(res.Checks) != 1 || res.Checks[0].Passed {
		t.Fatalf("result = %+v", res)
	}
	patchRaw, err := os.ReadFile(filepath.Join(outDir, res.ArtifactPatch))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(patchRaw), "zz_routing_eval") || strings.Contains(string(patchRaw), "SECRET_HIDDEN") {
		t.Fatalf("hidden test leaked into patch:\n%s", patchRaw)
	}
	if !strings.Contains(string(patchRaw), "CHANGE.txt") {
		t.Fatalf("agent patch missing:\n%s", patchRaw)
	}
	// The check's sleep child must be dead.
	pidRaw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidRaw)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if err := syscall.Kill(pid, 0); err != nil {
			break
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("check child process %d survived timeout", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
	// No worktree registration or directory is left behind.
	list, _ := exec.Command("git", "-C", repo, "worktree", "list", "--porcelain").Output()
	if strings.Count(string(list), "worktree ") != 1 {
		t.Fatalf("worktree left registered:\n%s", list)
	}
}

func TestExecutePlanCleansStaleWorktreeAndUniqueDirs(t *testing.T) {
	repo, base := initTestRepo(t)
	// Register a worktree at a path, delete its directory without
	// unregistering it, then prepare the same path again: it must succeed.
	dir := filepath.Join(t.TempDir(), "stale")
	if err := prepareWorktree(context.Background(), repo, dir, base); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := prepareWorktree(context.Background(), repo, dir, base); err != nil {
		t.Fatalf("prepareWorktree after stale removal: %v", err)
	}
	if err := removeWorktree(context.Background(), repo, dir); err != nil {
		t.Fatal(err)
	}

	// Two runs into the same OutDir with keep-worktrees must use unique paths
	// and both succeed.
	outDir := t.TempDir()
	task := Task{
		ID: "worktree-task", Category: categoryImpl, Title: "Worktree task", Brief: "make it\n",
		Checks:   []string{"accept"},
		ChecksFS: fstest.MapFS{"checks/accept.sh": &fstest.MapFile{Data: []byte("#!/usr/bin/env bash\nset -e\ngrep -q changed README.md\n"), Mode: 0o755}},
	}
	attempt := PlannedAttempt{
		ID: "worktree-task/sol", TaskID: "worktree-task", Title: "Worktree task", Category: categoryImpl,
		BaseCommit: base, ReferenceCommit: base, RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2",
		Checks: []string{"accept"},
	}
	plan := Plan{Schema: 1, Tasks: []Task{task}, Attempts: []PlannedAttempt{attempt}}
	for run := range 2 {
		opts := RunOptions{
			OutDir: outDir, RepoRoot: repo, ConfirmPaid: true, KeepWorktrees: true,
			Timeout: time.Minute, CheckTimeout: time.Minute,
			AgentCommand: func(pa PlannedAttempt, brief string) ([]string, string) {
				return []string{"bash", "-c", "printf 'changed\\n' > README.md"}, ""
			},
		}
		if err := executePlan(context.Background(), plan, opts, &bytes.Buffer{}); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		results, err := loadResults(filepath.Join(outDir, "results.json"))
		if err != nil {
			t.Fatal(err)
		}
		res := results.Attempts[0]
		if res.State != "passed" || len(res.WorktreeDirs) != 1 {
			t.Fatalf("run %d result = %+v", run, res)
		}
		if filepath.Base(res.WorktreeDirs[0]) == "" || !strings.Contains(res.WorktreeDirs[0], res.BlindID) {
			t.Fatalf("worktree name not blind-id based: %s", res.WorktreeDirs[0])
		}
	}
	// Clean up kept worktrees.
	entries, _ := os.ReadDir(filepath.Join(outDir, "worktrees"))
	for _, e := range entries {
		sub, _ := os.ReadDir(filepath.Join(outDir, "worktrees", e.Name()))
		for _, s := range sub {
			_ = removeWorktree(context.Background(), repo, filepath.Join(outDir, "worktrees", e.Name(), s.Name()))
		}
	}
}

func TestReportTokenMeansNotDoubleDivided(t *testing.T) {
	in1, out1 := int64(100), int64(40)
	in2, out2 := int64(300), int64(20)
	res := Results{
		GeneratedAt: "2026-12-21T00:00:00Z",
		Attempts: []AttemptResult{
			{RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2", State: "passed", FirstPass: true,
				Checks:         []CheckResult{{Name: "accept", Passed: true}},
				Tokens:         TokenUsage{InputTokens: &in1, OutputTokens: &out1},
				FirstTryTokens: TokenUsage{InputTokens: &in1, OutputTokens: &out1}},
			{RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2", State: "passed", FirstPass: true,
				Checks:         []CheckResult{{Name: "accept", Passed: true}},
				Tokens:         TokenUsage{InputTokens: &in2, OutputTokens: &out2},
				FirstTryTokens: TokenUsage{InputTokens: &in2, OutputTokens: &out2}},
		},
	}
	rep := summarizeResults(res)
	if len(rep.Routes) != 1 {
		t.Fatalf("routes = %+v", rep.Routes)
	}
	if rep.Routes[0].InputTokens != 200 || rep.Routes[0].OutputTokens != 30 {
		t.Fatalf("sol means = %d/%d, want 200/30", rep.Routes[0].InputTokens, rep.Routes[0].OutputTokens)
	}
	var out bytes.Buffer
	if err := renderReport(&out, res); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if strings.Contains(text, "100/15") {
		t.Fatalf("report double-divided token means:\n%s", text)
	}
	wantIn := "in 200 (2/2) [100-300]"
	wantOut := "out 30 (2/2) [20-40]"
	// Route row + all row, all-tries + first-try columns.
	if strings.Count(text, wantIn) != 4 || strings.Count(text, wantOut) != 4 {
		t.Fatalf("expected stored means directly in four places, got in=%d out=%d:\n%s", strings.Count(text, wantIn), strings.Count(text, wantOut), text)
	}
}

func TestExecutePlanResolvesRelativeOutFromSubdirectory(t *testing.T) {
	repo, base := initTestRepo(t)
	cwd := filepath.Join(repo, "nested", "subdir")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	task := Task{
		ID: "relative-out-task", Category: categoryImpl, Title: "Relative out task", Brief: "make it\n",
		Checks:   []string{"accept"},
		ChecksFS: fstest.MapFS{"checks/accept.sh": &fstest.MapFile{Data: []byte("#!/usr/bin/env bash\nset -e\ngrep -q changed README.md\n"), Mode: 0o755}},
	}
	attempt := PlannedAttempt{
		ID: "relative-out-task/sol", TaskID: "relative-out-task", Title: "Relative out task", Category: categoryImpl,
		BaseCommit: base, ReferenceCommit: base, RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2",
		Checks: []string{"accept"},
	}
	plan := Plan{Schema: 1, Tasks: []Task{task}, Attempts: []PlannedAttempt{attempt}}
	opts := RunOptions{
		OutDir: "out-results", RepoRoot: repo, ConfirmPaid: true,
		Timeout: time.Minute, CheckTimeout: time.Minute,
		AgentCommand: func(pa PlannedAttempt, brief string) ([]string, string) {
			return []string{"bash", "-c", "printf 'changed\n' > README.md"}, ""
		},
	}
	if err := executePlan(context.Background(), plan, opts, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(cwd, "out-results")
	results, err := loadResults(filepath.Join(outDir, "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	res := results.Attempts[0]
	if res.State != "passed" || !res.FirstPass {
		t.Fatalf("result = %+v", res)
	}
	if len(res.WorktreeDirs) != 1 || !filepath.IsAbs(res.WorktreeDirs[0]) || !strings.HasPrefix(res.WorktreeDirs[0], outDir) {
		t.Fatalf("worktree dirs = %v, want absolute under %s", res.WorktreeDirs, outDir)
	}
	if _, err := os.Stat(filepath.Join(outDir, res.ArtifactPatch)); err != nil {
		t.Fatalf("artifact not written under cwd-relative out: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "out-results")); !os.IsNotExist(err) {
		t.Fatalf("relative out was resolved against repo root instead of cwd: %v", err)
	}
}

func TestBlindIndexOrderIsRandomizedNotPlanOrder(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "artifacts"), 0o755); err != nil {
		t.Fatal(err)
	}
	attempts := make([]AttemptResult, 10)
	planOrder := make([]string, len(attempts))
	for i := range attempts {
		id := "b-" + strconv.FormatInt(int64(i+1), 16) + "000000000000000"
		attempts[i] = AttemptResult{
			ID: "task/" + strconv.Itoa(i), BlindID: id, TaskRef: "t-" + strconv.Itoa(i), State: "passed",
			RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2",
		}
		if err := os.WriteFile(filepath.Join(base, "artifacts", id+".patch"), []byte("patch "+id+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, "artifacts", id+".log"), []byte("log "+id+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		planOrder[i] = id
	}
	wantPlan := strings.Join(planOrder, ",")
	sawDifferent := false
	for trial := range 16 {
		blindDir := filepath.Join(base, strconv.Itoa(trial), "blind")
		if err := writeBlindBundle(blindDir, Results{SourceDir: base, Attempts: attempts}); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(blindDir, "index.json"))
		if err != nil {
			t.Fatal(err)
		}
		var idx struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		}
		if err := json.Unmarshal(raw, &idx); err != nil {
			t.Fatal(err)
		}
		if len(idx.Items) != len(attempts) {
			t.Fatalf("trial %d items = %d, want %d", trial, len(idx.Items), len(attempts))
		}
		got := make([]string, len(idx.Items))
		seen := map[string]bool{}
		for i, it := range idx.Items {
			got[i] = it.ID
			if seen[it.ID] {
				t.Fatalf("duplicate blind id %q in index", it.ID)
			}
			seen[it.ID] = true
		}
		if len(seen) != len(attempts) {
			t.Fatalf("index lost items: %v", got)
		}
		if strings.Join(got, ",") != wantPlan {
			sawDifferent = true
		}
	}
	if !sawDifferent {
		t.Fatal("blind index order always matched plan order; shuffle did not take effect")
	}
}

func TestBlindBundleUsesPerAttemptTaskRefsForSharedResultRefs(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "artifacts"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := AttemptResult{ID: "task/sol", BlindID: "b-1111111111111111", TaskRef: "t-shared", State: "passed",
		RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2"}
	b := AttemptResult{ID: "task/astra", BlindID: "b-2222222222222222", TaskRef: "t-shared", State: "passed",
		RouteID: "astra", RouteLabel: "Astra 6.3", Harness: "agy", Model: "astra-6.3"}
	for _, id := range []string{a.BlindID, b.BlindID} {
		if err := os.WriteFile(filepath.Join(src, "artifacts", id+".patch"), []byte("diff\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "artifacts", id+".log"), []byte("log\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	blindDir := filepath.Join(src, "blind")
	if err := writeBlindBundle(blindDir, Results{SourceDir: src, Attempts: []AttemptResult{a, b}}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(blindDir, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var idx struct {
		Items []struct {
			ID      string `json:"id"`
			TaskRef string `json:"task_ref"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &idx); err != nil {
		t.Fatal(err)
	}
	if len(idx.Items) != 2 {
		t.Fatalf("items = %+v", idx.Items)
	}
	if idx.Items[0].TaskRef == "" || idx.Items[1].TaskRef == "" {
		t.Fatalf("empty task ref: %+v", idx.Items)
	}
	if idx.Items[0].TaskRef == idx.Items[1].TaskRef || idx.Items[0].TaskRef == "t-shared" || idx.Items[1].TaskRef == "t-shared" {
		t.Fatalf("shared/result task ref leaked into blind index: %+v", idx.Items)
	}
}

func TestBlindBundleFailsOnMissingArtifacts(t *testing.T) {
	attempt := AttemptResult{ID: "task/sol", BlindID: "b-3333333333333333", TaskRef: "t-1", State: "passed",
		RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2",
		Tries: []TryResult{{Try: 1, State: "passed"}}}
	attempt.Tries[0].ArtifactPatch = "artifacts/" + attempt.BlindID + ".try1.patch"
	suffixes := []string{".patch", ".log", ".try1.log", ".try1.patch"}
	for _, missing := range suffixes {
		t.Run(missing, func(t *testing.T) {
			src := t.TempDir()
			if err := os.Mkdir(filepath.Join(src, "artifacts"), 0755); err != nil {
				t.Fatal(err)
			}
			for _, suffix := range suffixes {
				if suffix == missing {
					continue
				}
				if err := os.WriteFile(filepath.Join(src, "artifacts", attempt.BlindID+suffix), []byte("x\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			err := writeBlindBundle(filepath.Join(src, "blind"), Results{SourceDir: src, Attempts: []AttemptResult{attempt}})
			if err == nil || !strings.Contains(err.Error(), attempt.BlindID+missing) {
				t.Fatalf("missing %s: got %v", missing, err)
			}
		})
	}
}

func TestRuntimeWorktreePathSanitizerMatchesRunAttemptLayout(t *testing.T) {
	repo, base := initTestRepo(t)
	outDir := t.TempDir()
	res, err := runAttempt(context.Background(), repo, Task{
		ID: "layout-task", Category: categoryImpl, Title: "Layout task", Brief: "make it\n",
		Checks: []string{"accept"},
		ChecksFS: fstest.MapFS{"checks/accept.sh": &fstest.MapFile{
			Data: []byte("#!/usr/bin/env bash\nset -e\ngrep -q changed README.md\n"), Mode: 0o755,
		}},
	}, PlannedAttempt{
		ID: "layout-task/sol", TaskID: "layout-task", Title: "Layout task", Category: categoryImpl,
		BaseCommit: base, ReferenceCommit: base, RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2",
		Checks: []string{"accept"},
	}, RunOptions{
		OutDir: outDir, RepoRoot: repo, ConfirmPaid: true, KeepWorktrees: true,
		Timeout: time.Minute, CheckTimeout: time.Minute,
		AgentCommand: func(pa PlannedAttempt, brief string) ([]string, string) {
			return []string{"bash", "-c", "printf 'changed\n' > README.md"}, ""
		},
	}, "b-0123456789abcdef", "t-12345678")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.WorktreeDirs) != 1 {
		t.Fatalf("worktree dirs = %v", res.WorktreeDirs)
	}
	worktree := res.WorktreeDirs[0]
	parts := strings.Split(filepath.ToSlash(worktree), "/")
	if len(parts) < 2 || parts[len(parts)-2] != "worktrees" {
		// Real layout is .../worktrees/<runID>/<blindID>-tryN.
		if len(parts) < 3 || parts[len(parts)-3] != "worktrees" || parts[len(parts)-2] == "" {
			t.Fatalf("unexpected real worktree path layout: %s", worktree)
		}
	}
	if !runtimeWorktreePath.MatchString(worktree) {
		t.Fatalf("runtimeWorktreePath does not match real worktree path %q", worktree)
	}
	if !runtimeWorktreePath.MatchString(worktree + "/agentic-kanban/file.go") {
		t.Fatalf("runtimeWorktreePath does not match real nested worktree path %q", worktree+"/agentic-kanban/file.go")
	}
	if runtimeWorktreePath.MatchString("web/features/worktrees/foo/bar.go") {
		t.Fatal("runtimeWorktreePath matched ordinary source path")
	}
	// With no explicit path list, the regex must still scrub a real path.
	input := "changed " + worktree + "/agentic-kanban/file.go while keeping resolve() and worktrees/foo"
	got := sanitizeForBlind(input, nil, nil)
	if strings.Contains(got, worktree) || strings.Contains(got, res.BlindID) {
		t.Fatalf("real worktree path leaked: %s", got)
	}
	if !strings.Contains(got, "resolve()") || !strings.Contains(got, "worktrees/foo") {
		t.Fatalf("sanitizer corrupted ordinary text: %s", got)
	}
	if err := removeWorktree(context.Background(), repo, worktree); err != nil {
		t.Fatal(err)
	}
}

// Keep fs imported: fstest.MapFS implements fs.FS and catches accidental
// changes to Task.ChecksFS's type.
var _ fs.FS = fstest.MapFS{}
