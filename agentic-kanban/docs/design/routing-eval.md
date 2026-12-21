# Worker routing evaluation (phase 1)

Status: **design + runnable dry-run only; no model attempts have been run.**
Starting paid attempts is a separate explicit command the director runs
(`go run ./evals/routing run --execute --confirm-paid`). This document records
the committed evidence, the fixed task set, the runner contract, and the gaps
that prevent a per-model quality/cost ranking from today's data.

Implementation: [`evals/routing/`](../../evals/routing/) (10 tasks, 18 planned
attempts).

## 1. Evidence available without touching the live server

Live board queries were out of scope (the live server on `127.0.0.1:7474`, its
service, and `~/.local/share/kanban` must not be touched). Every number below
comes from committed artifacts in `out/`:

| Artifact | What it is |
| --- | --- |
| `out/insights-cleanup-before-web.png`, `out/insights-cleanup-before-native.png` | Real 7-day Insights snapshot through Dec 20, 2026 (web + native, same data). |
| `out/insights-proposal.md` | Write-up of the same window and what the views can support. |
| `out/auto-review-failures.md` | Read-only audit of auto-review timeout notes and reviewer sessions. |
| `out/insights-to-research.md` | Cohort/denominator caveats for the timeout audit. |

Explicitly **excluded** as synthetic/different-cohort evidence:
`out/insights-native.png` (seeded 28 Done fixture),
`out/insights-harness-quality-web.png`, and
`native/linux/tests/fixtures/insights-redesign.json`. Model-efficiency rows in
the UI fixtures do not describe real sessions.

### 1.1 Delivery and review quality (7d snapshot, through Dec 20)

Rates use 95% Wilson score intervals; medians have no interval here.

| Metric | Value | 95% CI / n |
| --- | --- | --- |
| Done tickets | 163 | — |
| Ready → Done median | 36m | n=141 |
| Ready → Doing median | 13s | n=135 |
| Doing → Review median | 10m | n=147 |
| Review → Done median | 5m | n=147 |
| First-pass LGTM | 42.1% | [34.5, 50.1] (64/152) |
| Landed tickets with a review timeout | 11.2% | [7.1, 17.2] (17/152) |
| Auto-review rounds: LGTM | 64.9% | [56.4, 72.5] (85/131) |
| Auto-review rounds: changes needed | 18.3% | [12.6, 25.8] (24/131) |
| Auto-review rounds: error | 16.8% | [11.4, 24.1] (22/131) |

All 22 error rounds in the audit were reviewer timeouts (16 at 5m, 6 at 10m)
across 17 distinct tickets, observed Dec 17 19:46–Dec 19 23:54 UTC. The audit
cites "17 of 138 landed" from an earlier snapshot; the cleanup screenshot shows
17/152 (11.2%, [7.1, 17.2]) vs 17/138 (12.3%, [7.8, 18.8]). The difference is a
window/cohort difference; neither is a controlled before/after.

### 1.2 Reviewer sessions (all one model)

All 171 reviewer sessions that started with the fresh-context reviewer prompt
ran on `opencode-go/deepseek-v4.1-flash` (implicit user default, not pinned by
board config).

| Outcome | Rate | 95% CI |
| --- | --- | --- |
| Succeeded | 79.5% | [72.9, 84.9] (136/171) |
| Ended at timeout boundary | 14.0% | [9.6, 20.0] (24/171) |
| Cancelled / other | 6.4% | [3.6, 11.2] (11/171) |

Median timed-out vs succeeded sessions: 51 vs 29 tool calls, 129.6s vs 56.9s
shell wall time, 64.6KB vs 50.5KB prompt, 1,568 vs 1,163 diff lines, longest
single shell call 44.3s vs 4.5s. The audit's main finding is that the reviewer
had shell/tests/search tools and was not bounded or read-only. That motivates
the first matched implementation task below.

### 1.3 Done-by-harness is workload share, not quality

| Harness | Share of 163 Done | 95% CI |
| --- | --- | --- |
| OpenCode | 10.4% | [6.6, 16.1] (17/163) |
| Claude | 4.3% | [2.1, 8.6] (7/163) |
| Codex | 4.3% | [2.1, 8.6] (7/163) |
| Mixed | 1.8% | [0.6, 5.3] (3/163) |
| Unknown | 79.1% | [72.3, 84.7] (129/163) |

Most Done tickets lack harness attribution; these counts cannot rank harnesses
or models.

### 1.4 What is missing

- **Per-harness/model quality rows are not checked in.** The quality code in
  `internal/api/insights_harness_quality.go` can compute them, but no real
  snapshot export with non-empty rows is committed.
- **Token/cost comparisons are unsupported.** `out/insights-proposal.md`
  records 6.5% model-efficiency coverage with zero reviewed entries per model.
- **Friction/session aggregates are not checked in.** No committed file
  aggregates `kanban friction report` data or per-worker token usage. The new
  runner records attempt duration, retries, harness-reported tokens (when
  emitted) and check outcomes per attempt; it does not fabricate missing
  fields. Future Insights/DB exports can be joined outside the live server.
- **No matched model comparison exists yet.** Runs differ by ticket, diff size,
  reviewer config and time window, so causal claims about Sol vs Astra or Luna
  vs DeepSeek need the fixed task set below.

## 2. Fixed task set

Ten real past tickets from this repository, each pinned to the commit before
its real fix (`BaseCommit`) and the real fix commit (`ReferenceCommit`).
Hidden acceptance checks live in `evals/routing/tasks/<id>/checks/`; each
`accept.sh` fails at the base commit and passes at the reference commit (verified
locally).

### Implementation — Sol 6.2 vs Astra 6.3 (4 tasks × 2 routes)

| Task | Base → Reference | Behaviour checked |
| --- | --- | --- |
| `auto-review-read-only` | `6f4843d89d3f` → `6aa302f2e766` | `autoReviewerArgv(reviewer, model)`; opencode `--agent auto-review` via `OpencodeReviewerAgent`; claude plan mode with `Read,Grep,Glob`; `OpencodeReviewerConfig` read-only permissions in both the config and the reviewer session environment; generated prompt policy and real ticket, note and diff content. |
| `harness-quality-fixes` | `2230b5b003cd` → `4024ccfd5de7` | Mixed model stays on harness row; untouched archives make no phantom row; abandoned worked tickets count for harness + observed model; missing SHA retry keeps other numstats. |
| `harness-limit-notices` | `29b437d57537` → `6f4843d89d3f` | New `HarnessLimitNotice` store round-trip; director does not resend unchanged limits across restart, notifies on new/changed/source/lift, and does not resend a lift. |
| `job-wait-and-idle-notice` | `291f47d29c89` → `941643a33e1d` | `job submit` wait hint and negative and expiring `job wait --timeout`, wrapped deadline and successful re-wait on the same job; real queue-to-PTY delivery to an idle but not a busy prompt; `jobCompletionText`; `idlePromptShown`/`idleAtPrompt`/`SendAgentIfIdle` safety; worker instruction. |

### Trivial — Luna 6 vs OpenCode DeepSeek (4 tasks × 2 routes)

| Task | Base → Reference | Behaviour checked |
| --- | --- | --- |
| `numstat-idempotent` | `59db69db33d4` → `e71e6aaae00d` | Duplicate numstat block does not double count; short+full SHA dedup in batch and fallback. |
| `numstat-prefix-mapping` | `4024ccfd5de7` → `aada5ae62055` | Short SHA lookups map to the commit stat; landed tickets skipped by attempted rows. |
| `worker-cli-permissions` | `e9a3ae4dcec8` → `4dff22bd9058` | Instruction and guide name CLI commands and prohibited targets; instruction stays under 6 lines. |
| `terminal-zdotdir-wrapper` | `abd86c449589` → `41578d7adf7a` | Real zsh sources user files and observes temporary user `ZDOTDIR` in rc/login; `.zshrc`/`.zlogin` pin HISTFILE and restore wrapper `ZDOTDIR` for nested/login zsh; `.zshenv`/`.zprofile` keep wrapper. |

### Visual QA source-contract — Terra 6.1 (2 tasks × 1 route)

| Task | Base → Reference | Source contract checked |
| --- | --- | --- |
| `queue-chip-queued-count` | `8d0a31039e44` → `73999c7abd7e` | Bun executes count precedence (including zero), fallback, labels and column-aware titles; popover source mentions `QUEUED` and `queuedCount`. |
| `phone-tabs-accent` | `58fdf4f64597` → `4f78ba3cf447` | Component files contain the accent classes named in the brief (`text-accent-500`, `bg-accent-500/10`, `border-accent-500`, any order); PhoneStudio mentions `useTerminalPrefs`/`terminalColors`. |

These two tasks are **source-contract checks, not rendered visual-QA
evidence**. The scripts need Bun (available through `nix develop`).
They do not verify TypeScript types, which element receives a class, or
what renders. Those details need blind review. The zsh task requires zsh;
missing tools are check failures, not evidence of a model regression.
Both generated prompt copy and the new worker instruction have explicit
text contracts in the briefs; the checks don't judge equivalent prose.

## 3. Runner and dry-run plan

`evals/routing` is a standalone Go command:

- `plan` (and `plan --json`, `run --dry-run`, and bare `run`) prints the full
  plan: 10 tasks, 18 attempts, route/harness/model, base/reference SHAs,
  estimates (exact decimal display, e.g. `1.5k`/`3.5k`), checks, check kind and
  retry budget; route-filtered plans show the filtered task and attempt counts.
  It starts nothing.
- `run --execute --confirm-paid --out <dir>` is the only path that starts
  agents. Without `--confirm-paid` it errors. It resolves `--out` to an absolute
  path before any git/worktree or artifact operation, so a relative `--out`
  works from any cwd (including a subdirectory). It validates every base commit,
  creates an independent detached git worktree per attempt, strips inherited
  `KANBAN_*` env vars, enforces per-attempt and per-check timeouts, and allows
  at most **one** retry per attempt.
- **Retry classification (transient only).** Timeouts, exit codes 75/429/502/
  503/504, and explicit transient output (rate limit, too many requests,
  overloaded, temporarily unavailable, connection reset, service unavailable)
  may retry once. Missing binaries, exit 2/126/127, auth/permission failures,
  invalid/unknown model IDs, usage/flag errors and generic non-zero exits are
  recorded once without retrying. A failed acceptance check is never retried,
  so placeholder model IDs cannot silently double paid cost.
- **Process isolation and hidden checks.** Agent and check commands each run in
  their own process group; timeout/cancellation kills the whole group (and
  remaining children are killed after return). The agent's patch is captured
  **before** checks inject hidden test files, and the runner also removes any
  `zz_routing_eval_*` / `*_routing_eval_test.go` files unconditionally before
  collecting a patch. A killed check therefore cannot leak hidden tests into
  the patch artifact.
- **Worktrees.** Each run gets a unique `worktrees/<run-id>/` directory and
  each attempt a route-neutral name `<blind-id>-tryN`. The runner runs
  `git worktree prune` / removes stale registrations before adding, so an
  interrupted `--keep-worktrees` run or deleted worktree directory cannot
  block the next attempt.
- **Tokens.** `extractTokens` parses harness output with per-harness semantics:
  JSON lines are scanned individually (including any JSON records after
  non-JSON warning/prose lines), falling back to a whole-stream decoder for
  pretty-printed JSON. Records carrying per-call usage are summed (including
  nested `part.tokens` and `cache.read`), while an authoritative cumulative
  snapshot (`total_token_usage`/`thread_token_usage`) replaces earlier sums.
  `total_tokens` is extracted and reported even when input/output are absent. Each paid
  try is recorded in `tries[]` with its own state, exit code, duration, tokens,
  log and patch, including failed tries that were retried. `tokens` is the
  all-tries aggregate; `first_try_tokens` is the first paid attempt only.
  Missing usage stays absent, never zero.
- **Metrics.** Each attempt records `first_pass` (passed on the first try with
  no retry), final `state`, `regression` (failed check named `regression*`),
  retries, active duration, and `review_duration_ms`. After hidden tests are removed,
  each task runs `regression.sh` independently, even on acceptance failure:
  affected Go packages (focused API tests for the relevant feature) or the existing Studio shell unit suite for web tasks.
  The regression rate counts attempts failing that suite among attempts that
  ran it. This includes build failures, timeouts and newly added failing tests;
  it is not a baseline-subtracted estimate of new bugs. Blind-review elapsed time is recorded with
  `go run ./evals/routing review --results <results.json> --blind-id <id>
  --duration 5m`; the report adds it to mean time and shows the review column.
- **Blind bundle.** Blind IDs (`b-<16 random hex>`) and task refs
  (`t-<8 random hex>`) are generated with `crypto/rand` per run, not derived
  from public attempt/task IDs, so they cannot be enumerated from the task
  list. `private-mapping.json` (mode 0600) holds the mapping and a random run
  salt; `blind/` strips route/model/harness/task identifiers as whole,
  case-insensitive tokens (so `Sol`, `Astra`, `OpenCode`, `DeepSeek`, `Agy`
  are redacted, while code such as `console` and `resolve` is untouched) and
  replaces only actual runtime worktree/check temp paths — including the real
  `worktrees/<runID>/<blindID>-tryN` layout, not ordinary patch text mentioning
  `worktrees/` — in patches, logs, per-try artifacts and the
  entire `blind/index.json` including every `CheckResult.Output`. Missing
  attempt or per-try artifacts (patch/log) fail bundle creation instead of
  emitting blank entries; the index
  omits `category` and assigns a fresh opaque task ref to every attempt (the
  runner also generates per-attempt refs), so neither shared pairs nor singleton
  visual-QA refs can map items to Terra. `blind/index.json` items are shuffled
  with `crypto/rand` before writing, so position cannot reveal fixed pair order
  (Sol/Astra, Luna/DeepSeek) or unpaired Terra tasks.
- **Report.** `report --results <results.json> [--blind-out <dir>]` prints
  per-route first-pass and final pass rates with 95% Wilson intervals,
  regressions, retries, mean active/review/total time, check pass rate/interval,
  and token means over attempts that reported each field (separate input/output
  denominators, all-tries and first-try), plus an `all` row. Total tokens are
  aggregated and shown alongside input/output; each token and review mean shows
  `mean (seen/attempts) [min-max]` plus sums, so sample sizes and spread stay
  visible and missing fields render as `—`, never zero.

### Planned routes and estimates

Model IDs for `agy` (`sol-6.2`, `astra-6.3`, `luna-6`, `terra-6.1`) are
placeholders for the tiers in the director skill; confirm the real IDs with
`agy models` and edit `routes` in `tasks.go` before a paid run. DeepSeek is the
observed `opencode-go/deepseek-v4.1-flash`.

| Route | Harness | Model | Input/attempt | Output/attempt | Cost/attempt | Attempts | Subtotals |
| --- | --- | --- | ---: | ---: | ---: | ---: | --- |
| Astra 6.3 | agy | `astra-6.3` | 55k | 9k | $0.90 | 4 | 220k / 36k / $3.60 |
| Sol 6.2 | agy | `sol-6.2` | 45k | 8k | $0.38 | 4 | 180k / 32k / $1.52 |
| Terra 6.1 | agy | `terra-6.1` | 22k | 3.5k | $0.25 | 2 | 44k / 7k / $0.50 |
| Luna 6 | agy | `luna-6` | 9k | 1.5k | $0.04 | 4 | 36k / 6k / $0.16 |
| OpenCode DeepSeek | opencode | `opencode-go/deepseek-v4.1-flash` | 9k | 1.5k | $0.01 | 4 | 36k / 6k / $0.04 |
| **Total** | | | | | | **18** | **516k / 87k / ~$5.82** |

Estimates are planning placeholders, not measured usage; the runner records
actual time/retries/tokens when paid runs happen. Retry budget is 18 attempts
(one transient-failure retry each), not 18 paid retries expected.

Sample size warning: 4 tasks per matched pair (2 for Terra) produces wide
Wilson intervals. One pass/fail per route cannot rank near-equal tiers (for
example 4/4 vs 3/4 have overlapping intervals). Treat phase-1 runs as a smoke
test; add repetitions or more matched tickets before making a routing change,
and always report numerator/denominator + interval, never a bare percentage.

## 4. How to run phase 2 (director only)

Before any paid run:

1. Confirm model IDs with `agy models`; update `routes` if needed.
2. Confirm the base/reference commits exist in this checkout (the runner
   validates bases; checks were verified fail-at-base/pass-at-reference).
3. Run `go run ./evals/routing plan` and review the 18 attempts/cost.
4. Director explicitly runs:
   `go run ./evals/routing run --execute --confirm-paid --out evals/results/routing`
5. Score with `report`, review `blind/` without opening `private-mapping.json`,
   record each review with `review --duration`, then combine first-pass/final
   pass/regression/check/time/retry/token results with Wilson intervals. Treat
   the two Terra tasks as source-contract checks unless rendered checks are
   added first.
6. Freeze the results and window; do not compare against the single
   pre-existing Insights window as if it were a controlled baseline.

No phase-1 code calls a model or touches the live server, service, binary
directory or data directory. Do not run `--execute` from tests or CI; the Go
tests use a scripted stub and `gittest.IsolateEnv`.
