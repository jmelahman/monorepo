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

A future reviewer can resolve selected references locally, redact and bound
excerpts, then submit `{session_id, score, signals, events:[{ref, at, kind,
exit_code, excerpt}]}` as untrusted data. Require a JSON verdict such as
`{"verdict":"actionable","category":"tests","confidence":0.85,"refs":["r:42"],"recommendation":"Document the test dependency"}`.
Validate the verdict (actionable, expected or uncertain), confidence (0–1)
and cited refs against the input. Keep it separate from deterministic scores.
