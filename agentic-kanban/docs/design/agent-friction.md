# Agent friction

The score ranks sessions for investigation, not workers for performance.
No model runs during analysis. A high score is a reason to read the evidence,
not a verdict: a failing test may be deliberate.

## Trace and evidence

On stop or explicit backfill, resolve sandbox state and read Claude JSONL,
Codex rollouts or OpenCode SQLite (read-only). Read at most the last 16 MiB
per JSONL file, skipping records over 8 MiB; cap discovery at 20 files and
400 Codex headers. OpenCode has a 16 MiB data budget and row caps. A trace
orders calls with results, exit codes, edits, prompt/reply boundaries,
approvals, errors and compactions by time. Evidence points to a JSONL line
(relative to the tail on truncation), OpenCode message/part, worker turn,
ticket note or session row. Missing logs are **not** evidence of success:
check sources and truncation before comparing scores.

## Score

Sum the following points, cap at 100 and flag at **40**. Store the breakdown.

| Signal | Points (cap) |
| --- | --- |
| Failed tools including nonzero exits | 60 × failure fraction at ≥10 calls (20); consecutive runs of ≥3 failures add their length (12) |
| Same whitespace-normalized command ≥3 times | 5 per command with ≥2 failures (15); otherwise 1 at ≥6 runs (4) |
| Edit → failing test/check ≥3 times on one file | 6 per file (18); a test consumes the preceding edits |
| Approval and idle gaps | 3 per denial (9), 1 per 2 min permission wait (8), 1 per 10 min idle (6) |
| Compactions and provider errors | 4 per compaction (12), 2 per error (6) |
| Integration and review | 3 × larger of log and note conflict counts (6), 6 per director/auto-review send-back (18) |
| Tokens / landed line | 4 at 40k, 8 at 100k; sum additions and deletions in ≤20 commits from landing notes |
| Wall time / median | 4 at 2×, 8 at 3×; ≥3 earlier completed sessions on the same board and category in the preceding 30 days |

Waits are estimates: denial latency or approval to next event; idle means a
reply followed by a prompt at least two minutes later. Unknown ratios add
nothing. Use Codex worker-turn totals if rollout usage is absent. Re-run
after landing to include late notes.

## Storage and later review

Upsert one `session_friction` row per session, removed with its session.
Keep counts, source names, sampled references and score components, not
transcripts, command arguments or tool output. Preserve the first flag time
while flagged so check-ins announce new flags only.

Decision-model meta-review is opt-in per board through
`director.meta_review` (`enabled`, `harness`, `model`, `max_per_day`; off by
default). When enabled, after the analyzer flags a session on stop or during
`POST /api/friction/analyze`, the server builds a condensed trace from the
same `Analyze` result and event stream: deterministic signals and score plus at
most 80 selected events (signal-cited events first, then failures, errors,
compactions, approvals and the trace boundaries) in original order. Commands,
files and excerpts are bounded and redacted with the analyzer's secret/home
patterns before anything leaves the server; if events are omitted to fit the
cap, the condensed trace is marked `truncated` with an `omitted_events` count,
and the trace is labeled untrusted data in the prompt.

The prompt is a fixed checked-in rubric (`internal/friction/meta_rubric.md`).
The reviewer runs headlessly in a read-only sandbox, reusing the auto-review
harness arguments, and must return one JSON verdict:
`{category, root_cause, evidence, cause, suggested_fix, confidence}` where
`cause` is `agent`, `environment` or `spec`, `category` is a friction
category, `confidence` is 0–1, and every `evidence` ref must appear in the
condensed trace or its signals (for example `r:42` or `session:7`). Invalid or
out-of-range answers are refused rather than stored. Terminal escape sequences
and C0/C1 control characters are stripped from model output and every verdict
field before storing or displaying it.

Verdicts live in their own `session_meta_reviews` table keyed by session
(removed with the session, replacing an earlier verdict on re-review) and
attach to session-friction responses as `meta_review`. Each stores a
deterministic `dedupe_key` and checks for duplicates among open friction
tickets (Done or the last column is closed), friction reports on the board and
earlier verdicts; a match records `duplicate_of` (`ticket:<slug>`,
`report:<id>` or `verdict:#<session>`). A per-board UTC daily cap
(`max_per_day`, default 5) bounds spend: each attempt is atomically reserved
in a database ledger before the model is called, so invalid output, repeated
reviews of one session and concurrent requests all consume the day's budget.
`kanban friction meta-review --session N [--dry-run]` inspects the condensed
trace (dry-run never calls a model or requires opt-in) or runs a review
directly; stored verdicts are shown in `kanban friction sessions` and
summarized in the director's check-in so the director can file a ticket from
the suggested fix.

Sampling a small random share of clean sessions is a possible calibration
extension for false negatives; it is deliberately off: the implementation
reviews only flagged sessions.
