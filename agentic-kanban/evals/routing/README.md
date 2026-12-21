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
```

`run` without `--execute --confirm-paid` prints the plan and exits; tests
replace the agent with a scripted stub and never call a model.

## Layout

- `tasks/<id>/brief.md` — the worker prompt; pinned `BaseCommit` and
  `ReferenceCommit` live in `tasks.go`.
- `tasks/<id>/checks/accept.sh` — the scripted acceptance check. It copies
  hidden Go tests (stored as `*.go.txt` so `go test ./...` does not treat the
  task fixtures as packages) or runs source assertions from `$CHECKS/checks/`,
  then removes anything it injected. Every check fails at the base commit and passes
  at the reference commit.
- `plan`/`run`/`report` — embedded runner (`tasks.go`, `runner.go`, `report.go`).
- `private-mapping.json` and `results.json` are written under `--out`;
  `blind/` contains route/harness/model-redacted patches, logs and an index for
  blind review. Keep `private-mapping.json` out of review bundles.
- Results under `--out` (default `evals/results/routing`) are local artifacts,
  not source; do not commit them. Share the redacted bundle or a written
  summary, not a private mapping.

## Safety

No command here binds or contacts `127.0.0.1:7474`, starts or touches
`kanban.service`, reads or writes `~/.local/share/kanban` or `~/.local/bin`.
Each attempt gets its own detached git worktree at the task's base commit and
an environment stripped of inherited `KANBAN_*` variables. The runner refuses
to execute without `--confirm-paid` and budgets at most one retry per attempt
for transient harness failures (a failed check is recorded, not retried).
