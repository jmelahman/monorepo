package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
)

const (
	defaultTasksDir = "tasks"
	defaultOutDir   = "evals/results/routing"
)

//go:embed all:tasks
var tasksFS embed.FS

// Route is one harness/model candidate compared by the fixed task set.
type Route struct {
	ID           string  `json:"id"`
	Label        string  `json:"label"`
	Harness      string  `json:"harness"`
	Model        string  `json:"model"`
	InputTokens  int     `json:"estimated_input_tokens"`
	OutputTokens int     `json:"estimated_output_tokens"`
	EstCostUSD   float64 `json:"estimated_cost_usd"`
}

// Routes are the five model tiers in the director skill. The Codex/Antigravity
// model IDs are the names the director's configured setup offers; adjust the
// Model field if `agy models` names them differently before a paid run.
var routes = map[string]Route{
	"sol": {
		ID: "sol", Label: "Sol 6.2", Harness: "agy", Model: "sol-6.2",
		InputTokens: 45000, OutputTokens: 8000, EstCostUSD: 0.38,
	},
	"astra": {
		ID: "astra", Label: "Astra 6.3", Harness: "agy", Model: "astra-6.3",
		InputTokens: 55000, OutputTokens: 9000, EstCostUSD: 0.90,
	},
	"luna": {
		ID: "luna", Label: "Luna 6", Harness: "agy", Model: "luna-6",
		InputTokens: 9000, OutputTokens: 1500, EstCostUSD: 0.04,
	},
	"deepseek": {
		ID: "deepseek", Label: "OpenCode DeepSeek", Harness: "opencode", Model: "opencode-go/deepseek-v4.1-flash",
		InputTokens: 9000, OutputTokens: 1500, EstCostUSD: 0.01,
	},
	"terra": {
		ID: "terra", Label: "Terra 6.1", Harness: "agy", Model: "terra-6.1",
		InputTokens: 22000, OutputTokens: 3500, EstCostUSD: 0.25,
	},
}

type taskMeta struct {
	ID              string
	Category        string
	Title           string
	BaseCommit      string
	ReferenceCommit string
	RouteIDs        []string
	CheckKind       string
}

const (
	categoryImpl = "implementation-matched"
	categoryTriv = "trivial-matched"
	categoryVis  = "visual-qa"

	checksBehavior       = "behavior"
	checksSourceContract = "source-contract"
)

var taskMetas = []taskMeta{
	{
		ID: "auto-review-read-only", Category: categoryImpl,
		Title:           "Run auto-review as a bounded read-only reviewer",
		BaseCommit:      "6f4843d89d3ffd548d29843d694250b135d675f4",
		ReferenceCommit: "6aa302f2e766a1e9a3c1d73105fb01b59f26098a",
		RouteIDs:        []string{"sol", "astra"},
	},
	{
		ID: "harness-quality-fixes", Category: categoryImpl,
		Title:           "Tighten harness quality attribution and numstat fallback",
		BaseCommit:      "2230b5b003cdd1b8648bdec7da3d1322586b124e",
		ReferenceCommit: "4024ccfd5de75fbd245339be98a7a4c666f8ba85",
		RouteIDs:        []string{"sol", "astra"},
	},
	{
		ID: "harness-limit-notices", Category: categoryImpl,
		Title:           "Send harness limit notices only on limit changes and persist them",
		BaseCommit:      "29b437d57537d0131e82e30a39c5ae68e63af406",
		ReferenceCommit: "6f4843d89d3ffd548d29843d694250b135d675f4",
		RouteIDs:        []string{"sol", "astra"},
	},
	{
		ID: "job-wait-and-idle-notice", Category: categoryImpl,
		Title:           "Keep workers waiting on their jobs and notify only idle agents",
		BaseCommit:      "291f47d29c89580de6cf67f3f2ae5c9545e1b06c",
		ReferenceCommit: "941643a33e1d69f701a7c3de8f0215347c653607",
		RouteIDs:        []string{"sol", "astra"},
	},
	{
		ID: "numstat-idempotent", Category: categoryTriv,
		Title:           "Make numstat parsing idempotent per commit",
		BaseCommit:      "59db69db33d434934fd642289301427cde052a68",
		ReferenceCommit: "e71e6aaae00de932add1ea6f9a6e6139fd23940c",
		RouteIDs:        []string{"luna", "deepseek"},
	},
	{
		ID: "numstat-prefix-mapping", Category: categoryTriv,
		Title:           "Map numstat results to requested abbreviated SHAs and skip landed attempt rows",
		BaseCommit:      "4024ccfd5de75fbd245339be98a7a4c666f8ba85",
		ReferenceCommit: "aada5ae62055c6af1f74e0e523d28235e75aa8f6",
		RouteIDs:        []string{"luna", "deepseek"},
	},
	{
		ID: "worker-cli-permissions", Category: categoryTriv,
		Title:           "Clarify allowed and forbidden worker CLI commands in the standing instruction",
		BaseCommit:      "e9a3ae4dcec840cf062382ce9c6b0111749c9385",
		ReferenceCommit: "4dff22bd905888e07679e1cb15364181bc3c3139",
		RouteIDs:        []string{"luna", "deepseek"},
	},
	{
		ID: "terminal-zdotdir-wrapper", Category: categoryTriv,
		Title:           "Keep the board shell ZDOTDIR wrapper for nested and login zsh",
		BaseCommit:      "abd86c449589f40f3d21f9af44e5873da6e8b3fb",
		ReferenceCommit: "41578d7adf7a75af9548da2150775dada58d9b36",
		RouteIDs:        []string{"luna", "deepseek"},
	},
	{
		ID: "queue-chip-queued-count", Category: categoryVis, CheckKind: checksSourceContract,
		Title:           "Show the queue as QUEUED N in the web queue chip, popover and tooltip",
		BaseCommit:      "8d0a31039e44b7a85f173c0e407c81dfd0a53aeb",
		ReferenceCommit: "73999c7abd7e1dabea6c5bd9bfd3d40bf381f2df",
		RouteIDs:        []string{"terra"},
	},
	{
		ID: "phone-tabs-accent", Category: categoryVis, CheckKind: checksSourceContract,
		Title:           "Accent phone tabs and buttons and match director text to terminal colors",
		BaseCommit:      "58fdf4f645975464ed1b55f172cb84e9a4badb5b",
		ReferenceCommit: "4f78ba3cf447b834ee28fa878295196294871dfa",
		RouteIDs:        []string{"terra"},
	},
}

// Task is a fixed, checked-in evaluation task.
type Task struct {
	taskMeta
	Brief      string
	Checks     []string
	ChecksFS   fs.FS
	PromptPath string
}

func loadTasks(dir string) ([]Task, error) {
	var root fs.FS
	if dir == defaultTasksDir {
		sub, err := fs.Sub(tasksFS, defaultTasksDir)
		if err != nil {
			return nil, err
		}
		root = sub
	} else {
		root = os.DirFS(dir)
	}
	out := make([]Task, 0, len(taskMetas))
	for _, meta := range taskMetas {
		task, err := loadTask(root, meta)
		if err != nil {
			return nil, err
		}
		out = append(out, task)
	}
	return out, nil
}

func loadTask(root fs.FS, meta taskMeta) (Task, error) {
	taskRoot, err := fs.Sub(root, meta.ID)
	if err != nil {
		return Task{}, fmt.Errorf("task %s: %w", meta.ID, err)
	}
	brief, err := fs.ReadFile(taskRoot, "brief.md")
	if err != nil {
		return Task{}, fmt.Errorf("task %s brief: %w", meta.ID, err)
	}
	entries, err := fs.ReadDir(taskRoot, "checks")
	if err != nil {
		return Task{}, fmt.Errorf("task %s checks: %w", meta.ID, err)
	}
	var checks []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sh") {
			checks = append(checks, strings.TrimSuffix(e.Name(), ".sh"))
		}
	}
	slices.Sort(checks)
	if len(checks) == 0 {
		return Task{}, fmt.Errorf("task %s has no checks", meta.ID)
	}
	if meta.CheckKind == "" {
		meta.CheckKind = checksBehavior
	}
	return Task{
		taskMeta: meta,
		Brief:    strings.TrimSpace(string(brief)) + "\n",
		Checks:   checks,
		ChecksFS: taskRoot,
	}, nil
}

// Plan is the deterministic output of `plan` / `run --dry-run`.
type Plan struct {
	Schema        int              `json:"schema"`
	Kind          string           `json:"kind"`
	Tasks         []Task           `json:"-"`
	Attempts      []PlannedAttempt `json:"attempts"`
	CategoryCount map[string]int   `json:"category_counts"`
	TotalInput    int              `json:"estimated_input_tokens"`
	TotalOutput   int              `json:"estimated_output_tokens"`
	TotalCostUSD  float64          `json:"estimated_cost_usd"`
	RetryBudget   int              `json:"retry_budget"`
	MaxRetries    int              `json:"max_retries_per_attempt"`
	Assumptions   []string         `json:"assumptions"`
}

type PlannedAttempt struct {
	ID              string   `json:"id"`
	TaskID          string   `json:"task_id"`
	Title           string   `json:"title"`
	Category        string   `json:"category"`
	BaseCommit      string   `json:"base_commit"`
	ReferenceCommit string   `json:"reference_commit"`
	RouteID         string   `json:"route_id"`
	RouteLabel      string   `json:"route_label"`
	Harness         string   `json:"harness"`
	Model           string   `json:"model"`
	EstimatedInput  int      `json:"estimated_input_tokens"`
	EstimatedOutput int      `json:"estimated_output_tokens"`
	EstimatedCost   float64  `json:"estimated_cost_usd"`
	Checks          []string `json:"checks"`
	CheckKind       string   `json:"check_kind"`
	Retries         int      `json:"retry_budget"`
}

func buildPlan(tasks []Task) Plan {
	plan := Plan{
		Schema:        1,
		Kind:          "worker-routing-eval-plan",
		Tasks:         tasks,
		CategoryCount: map[string]int{},
		MaxRetries:    1,
		Assumptions: []string{
			"Estimated tokens/cost are planning placeholders, not measured usage; real runs record actual time, tokens and retries.",
			"At most one retry per attempt for transient harness failures only (timeouts, rate limits/5xx, exit 75); deterministic failures (missing binary, bad model, auth/permission/usage errors, generic non-zero exit) are recorded once without retry, and a failed acceptance check is never retried.",
			"Each attempt gets an independent git worktree at its task's base commit; checks are injected only when scoring.",
			"Sol/Astra/Luna/Terra use the agy harness and DeepSeek uses opencode; confirm the model IDs with `agy models` before a paid run.",
			"No command here touches 127.0.0.1:7474, kanban.service, ~/.local/bin or ~/.local/share/kanban.",
			"Paid attempts start only with `run --execute --confirm-paid`; `plan`, `run --dry-run` and tests never call a model.",
		},
	}
	for _, task := range tasks {
		plan.CategoryCount[task.Category]++
		for _, routeID := range task.RouteIDs {
			r, ok := routes[routeID]
			if !ok {
				panic("unknown route " + routeID)
			}
			plan.Attempts = append(plan.Attempts, PlannedAttempt{
				ID:              task.ID + "/" + r.ID,
				TaskID:          task.ID,
				Title:           task.Title,
				Category:        task.Category,
				BaseCommit:      task.BaseCommit,
				ReferenceCommit: task.ReferenceCommit,
				RouteID:         r.ID,
				RouteLabel:      r.Label,
				Harness:         r.Harness,
				Model:           r.Model,
				EstimatedInput:  r.InputTokens,
				EstimatedOutput: r.OutputTokens,
				EstimatedCost:   r.EstCostUSD,
				Checks:          append([]string(nil), task.Checks...),
				CheckKind:       task.CheckKind,
				Retries:         plan.MaxRetries,
			})
			plan.TotalInput += r.InputTokens
			plan.TotalOutput += r.OutputTokens
			plan.TotalCostUSD += r.EstCostUSD
		}
	}
	plan.RetryBudget = len(plan.Attempts) * plan.MaxRetries
	return plan
}

func (p *Plan) FilterRoute(routeID string) {
	var kept []PlannedAttempt
	keptTasks := map[string]bool{}
	p.TotalInput, p.TotalOutput, p.TotalCostUSD = 0, 0, 0
	p.CategoryCount = map[string]int{}
	for _, a := range p.Attempts {
		if a.RouteID != routeID {
			continue
		}
		kept = append(kept, a)
		keptTasks[a.TaskID] = true
		p.TotalInput += a.EstimatedInput
		p.TotalOutput += a.EstimatedOutput
		p.TotalCostUSD += a.EstimatedCost
		p.CategoryCount[a.Category]++
	}
	p.Attempts = kept
	var tasks []Task
	for _, t := range p.Tasks {
		if keptTasks[t.ID] {
			tasks = append(tasks, t)
		}
	}
	p.Tasks = tasks
	p.RetryBudget = len(p.Attempts) * p.MaxRetries
}

func planTaskCount(p Plan) int {
	if len(p.Attempts) == 0 {
		return len(p.Tasks)
	}
	seen := map[string]bool{}
	for _, a := range p.Attempts {
		seen[a.TaskID] = true
	}
	return len(seen)
}

func planHasRoute(p Plan, routeID string) bool {
	for _, a := range p.Attempts {
		if a.RouteID == routeID {
			return true
		}
	}
	return false
}

func renderPlan(out io.Writer, p Plan) error {
	fmt.Fprintln(out, "Worker routing evaluation — dry-run plan (no agents started)")
	fmt.Fprintln(out, strings.Repeat("=", 64))
	fmt.Fprintf(out, "Tasks: %d  Attempts: %d  Retry budget: %d\n", planTaskCount(p), len(p.Attempts), p.RetryBudget)
	fmt.Fprintf(out, "Categories: implementation-matched=%d trivial-matched=%d visual-qa=%d\n",
		p.CategoryCount[categoryImpl], p.CategoryCount[categoryTriv], p.CategoryCount[categoryVis])
	fmt.Fprintf(out, "Estimated usage: %d input + %d output tokens, ~$%.2f (planning estimate only)\n\n",
		p.TotalInput, p.TotalOutput, p.TotalCostUSD)
	for _, a := range p.Attempts {
		fmt.Fprintf(out, "- %s  [%s]\n", a.TaskID, a.Category)
		fmt.Fprintf(out, "    %s / %s  (route=%s)\n", a.Harness, a.Model, a.RouteLabel)
		fmt.Fprintf(out, "    base=%s  reference=%s\n", shortSHA(a.BaseCommit), shortSHA(a.ReferenceCommit))
		fmt.Fprintf(out, "    estimate=%s in / %s out, ~$%.2f; attempts=1 (+%d retry for harness failure)\n",
			formatTokenEstimate(a.EstimatedInput), formatTokenEstimate(a.EstimatedOutput), a.EstimatedCost, a.Retries)
		if a.CheckKind == checksSourceContract {
			fmt.Fprintf(out, "    checks=%s (source-contract only; not rendered visual evidence)\n", strings.Join(a.Checks, ", "))
		} else {
			fmt.Fprintf(out, "    checks=%s\n", strings.Join(a.Checks, ", "))
		}
	}
	fmt.Fprintln(out, "\nAssumptions:")
	for _, a := range p.Assumptions {
		fmt.Fprintf(out, "- %s\n", a)
	}
	return nil
}

func formatTokenEstimate(n int) string {
	if n%1000 == 0 {
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprintf("%.1fk", float64(n)/1000)
}

func shortSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
