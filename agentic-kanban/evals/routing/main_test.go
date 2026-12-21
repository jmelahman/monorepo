package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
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
		if len(task.Checks) == 0 {
			t.Errorf("task %s has no checks", task.ID)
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

func TestStubAttemptRecordsTokensChecksAndBlindBundle(t *testing.T) {
	outDir := t.TempDir()
	task := Task{
		ID:       "stub-task",
		Category: categoryTriv,
		Title:    "Stub task",
		Brief:    "make target.txt say hello\n",
		Checks:   []string{"accept"},
		ChecksFS: fstest.MapFS{"checks/accept.sh": &fstest.MapFile{Data: []byte("#!/usr/bin/env bash\nset -e\ngrep -q hello target.txt\n"), Mode: 0o755}},
	}
	attempt := PlannedAttempt{
		ID: "stub-task/sol", TaskID: "stub-task", Title: "Stub task", Category: categoryTriv,
		BaseCommit: strings.Repeat("a", 40), ReferenceCommit: strings.Repeat("b", 40),
		RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2", Checks: []string{"accept"},
	}
	plan := Plan{Schema: 1, Tasks: []Task{task}, Attempts: []PlannedAttempt{attempt}}
	opts := RunOptions{
		OutDir:       outDir,
		RepoRoot:     t.TempDir(),
		SkipWorktree: true,
		ConfirmPaid:  true,
		Timeout:      time.Minute,
		CheckTimeout: time.Minute,
		AgentCommand: func(pa PlannedAttempt, brief string) ([]string, string) {
			script := "printf 'hello\\n' > target.txt\n" +
				"printf 'sol-6.2 agy fixed\\n'\n" +
				"printf '{\"type\":\"result\",\"usage\":{\"input_tokens\":123,\"output_tokens\":45,\"total_tokens\":168}}\\n'"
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
	if res.State != "passed" || len(res.Checks) != 1 || !res.Checks[0].Passed {
		t.Fatalf("result = %+v", res)
	}
	if res.Tokens.InputTokens == nil || *res.Tokens.InputTokens != 123 || res.Tokens.OutputTokens == nil || *res.Tokens.OutputTokens != 45 {
		t.Fatalf("tokens = %+v", res.Tokens)
	}
	if res.BlindID == "" || res.BlindID == res.ID {
		t.Fatalf("blind id = %q", res.BlindID)
	}
	blindLog, err := os.ReadFile(filepath.Join(outDir, "blind", res.BlindID+".log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"sol-6.2", "agy", "Sol 6.2"} {
		if strings.Contains(string(blindLog), leaked) {
			t.Fatalf("blind log leaked %q: %s", leaked, blindLog)
		}
	}
	indexRaw, err := os.ReadFile(filepath.Join(outDir, "blind", "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"sol-6.2", "agy", "stub-task"} {
		if strings.Contains(string(indexRaw), leaked) {
			t.Fatalf("blind index leaked %q: %s", leaked, indexRaw)
		}
	}
	mapping, err := os.ReadFile(filepath.Join(outDir, "private-mapping.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mapping), "sol-6.2") {
		t.Fatalf("private mapping missing model: %s", mapping)
	}

	// The report renders a Wilson interval and route row from the recorded data.
	var report bytes.Buffer
	if err := run(context.Background(), []string{"report", "--results", filepath.Join(outDir, "results.json")}, &report, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"sol", "100.0% [20.7, 100.0] (1/1)", "1/1", "123/45"} {
		if !strings.Contains(report.String(), want) {
			t.Errorf("report missing %q\n%s", want, report.String())
		}
	}
}

func TestStubAttemptRetriesOnceOnAgentFailure(t *testing.T) {
	outDir := t.TempDir()
	task := Task{
		ID: "retry-task", Category: categoryImpl, Title: "Retry task",
		Brief:    "make it\n",
		Checks:   []string{"accept"},
		ChecksFS: fstest.MapFS{"checks/accept.sh": &fstest.MapFile{Data: []byte("#!/usr/bin/env bash\nset -e\ngrep -q ok target.txt\n"), Mode: 0o755}},
	}
	attempt := PlannedAttempt{
		ID: "retry-task/sol", TaskID: "retry-task", Title: "Retry task", Category: categoryImpl,
		BaseCommit: strings.Repeat("a", 40), ReferenceCommit: strings.Repeat("b", 40),
		RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2",
		Checks: []string{"accept"}, Retries: 1,
	}
	plan := Plan{Schema: 1, Tasks: []Task{task}, Attempts: []PlannedAttempt{attempt}}
	calls := 0
	opts := RunOptions{
		OutDir: outDir, RepoRoot: t.TempDir(), SkipWorktree: true, ConfirmPaid: true,
		Timeout: time.Minute, CheckTimeout: time.Minute,
		AgentCommand: func(pa PlannedAttempt, brief string) ([]string, string) {
			calls++
			if calls == 1 {
				return []string{"bash", "-c", "exit 7"}, ""
			}
			return []string{"bash", "-c", "printf 'ok\\n' > target.txt"}, ""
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
	if calls != 2 || res.Retries != 1 || res.State != "passed" {
		t.Fatalf("calls = %d result = %+v", calls, res)
	}
}

func TestExecuteRefusesWithoutConfirmPaid(t *testing.T) {
	err := executePlan(context.Background(), Plan{}, RunOptions{OutDir: t.TempDir()}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "paid") {
		t.Fatalf("error = %v, want paid confirmation refusal", err)
	}
}

func TestExtractTokens(t *testing.T) {
	got := extractTokens([]byte("{\"usage\":{\"input_tokens\":10,\"output_tokens\":5,\"cache_read_input_tokens\":7}}\n" +
		"{\"usage\":{\"input_tokens\":20,\"output_tokens\":2}}\n"))
	if got.InputTokens == nil || *got.InputTokens != 20 || got.OutputTokens == nil || *got.OutputTokens != 5 {
		t.Fatalf("tokens = %+v", got)
	}
	if got.CachedInput == nil || *got.CachedInput != 7 {
		t.Fatalf("cached = %+v", got)
	}
	if got.Source != "harness-output" {
		t.Fatalf("source = %q", got.Source)
	}
	if none := extractTokens([]byte("no usage here")); none.available() {
		t.Fatalf("unexpected tokens %+v", none)
	}
}

func TestSummarizeResultsUsesWilson(t *testing.T) {
	in := int64(100)
	res := Results{
		GeneratedAt: "2026-12-21T00:00:00Z",
		Attempts: []AttemptResult{
			{RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2", State: "passed", DurationMS: 1000,
				Checks: []CheckResult{{Name: "accept", Passed: true}}, Tokens: TokenUsage{InputTokens: &in}},
			{RouteID: "sol", RouteLabel: "Sol 6.2", Harness: "agy", Model: "sol-6.2", State: "check_failed", DurationMS: 3000,
				Checks: []CheckResult{{Name: "accept", Passed: false}}, Retries: 1},
			{RouteID: "astra", RouteLabel: "Astra 6.3", Harness: "agy", Model: "astra-6.3", State: "timeout"},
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
	if rep.Total.Attempts != 3 || rep.Total.Timeouts != 1 || rep.Total.Retries != 1 {
		t.Fatalf("total = %+v", rep.Total)
	}
	if rep.Total.InputTokens != 100 { // mean over the one attempt that reported usage
		t.Fatalf("mean input tokens = %d", rep.Total.InputTokens)
	}
	var out bytes.Buffer
	if err := renderReport(&out, res); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"astra", "0.0% [0.0, 79.3] (0/1)", "retries"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("report missing %q: %s", want, out.String())
		}
	}
}

// Keep fs imported: fstest.MapFS implements fs.FS and catches accidental
// changes to Task.ChecksFS's type.
var _ fs.FS = fstest.MapFS{}
