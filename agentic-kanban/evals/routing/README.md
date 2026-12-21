# Worker routing evaluation

A fixed, small task set for comparing the director's worker model tiers
(Astra/Sol implementation, Terra visual QA, Luna/OpenCode DeepSeek trivial
work) under the same hidden acceptance checks, with no live-board dependency.

The design, committed evidence, and limitations are in
[`docs/design/routing-eval.md`](../../docs/design/routing-eval.md).

## Commands

```sh
# Print the full plan (10 tasks, 18 attempts, tokens/cost estimates). Starts nothing.
go run ./evals/routing plan

# Same plan as JSON.
go run ./evals/routing plan --json

# Dry-run alias; also starts nothing.
go run ./evals/routing run --dry-run

# Start paid attempts only when the director explicitly approves:
go run ./evals/routing run --execute --confirm-paid --out evals/results/routing
# Narrow with --task <id> and/or --route <id>.

# Summarise results and write an anonymised blind-review bundle.
go run ./evals/routing report --results evals/results/routing/results.json \
  --blind-out evals/results/routing/blind

# Record elapsed blind-review time against one blind item (keeps review blind).
go run ./evals/routing review --results evals/results/routing/results.json \
  --blind-id b-0123456789abcdef --duration 5m
```

`run` without `--execute --confirm-paid` prints the plan and exits; tests
replace the agent with a scripted stub and never call a model.

## Layout

- `tasks/<id>/brief.md` — the worker prompt; pinned `BaseCommit` and
  `ReferenceCommit` live in `tasks.go`.
- `tasks/<id>/checks/accept.sh` — the scripted acceptance check. It copies
  hidden Go tests (stored as `*.go.txt` so `go test ./...` does not treat the
  task fixtures as packages) or runs web checks from `$CHECKS/checks/`,
  then removes anything it injected; the runner also strips injected files
  before collecting patches and kills the check's process group on timeout.
  Every acceptance check fails at the base commit and passes at the reference commit.
  Each separate `regression.sh` runs existing package tests after hidden
  fixtures are removed (Studio shell unit tests for web tasks). Regression
  rates use only attempts that reached those checks. Inspect failures for
  infrastructure errors before attributing them to a route.
  Use `nix develop` for Bun and ensure zsh is on PATH for the shell task.
  The two visual-QA tasks are marked `source-contract` (not rendered visual
  evidence) until bun/Playwright rendered checks are available.
- `plan`/`run`/`report`/`review` — embedded runner (`tasks.go`, `runner.go`,
  `report.go`, `main.go`).
- `private-mapping.json` and `results.json` are written under `--out`;
  `blind/` contains route/harness/model/task-redacted patches, logs, per-try
  artifacts and an index for blind review. Blind IDs and task refs are random
  per run; only `private-mapping.json` (mode 0600) maps them back. Keep it out
  of review bundles.
- The report separates first-pass and final pass, includes regressions,
  retries, mean active/review/total time, checks and per-field token means and
  sums including total tokens (all tries vs first try), all with Wilson
  intervals for rates. Token/review means show `(seen/attempts)` and `[min-max]`
  ranges so small or partial samples are explicit. Blind sanitization redacts
  whole case-insensitive identifiers and actual runtime paths (including
  `worktrees/<runID>/<blindID>-tryN`) without rewriting ordinary code words or
  literal `worktrees/` text; blind index items get fresh opaque per-attempt task
  refs and are shuffled with `crypto/rand` so neither refs nor order encode route
  pairing or identify Terra, and missing attempt/per-try artifacts fail bundle
  creation instead of emitting blank files.
- Bun runs the queue helper, label and title against new and legacy counts.
  Popover identifiers and phone classes are source checks only; no ordering
  of CSS classes is required. Component rendering needs separate review.
- Results under `--out` (default `evals/results/routing`) are local artifacts,
  not source; do not commit them. Share the redacted bundle or a written
  summary, not a private mapping.

## Safety

No command here binds or contacts `127.0.0.1:7474`, starts or touches
`kanban.service`, reads or writes `~/.local/share/kanban` or `~/.local/bin`.
Each attempt gets its own detached git worktree at the task's base commit and
an environment stripped of inherited `KANBAN_*` variables. The runner refuses
to execute without `--confirm-paid` and budgets at most one retry per attempt
for transient harness failures only (timeouts, rate-limit/5xx or exit 75);
deterministic failures (missing binary, bad model, auth/permission/usage
errors, generic non-zero exits) and failed checks are recorded without retry.
Every try's log and token usage is preserved, including failed tries.
