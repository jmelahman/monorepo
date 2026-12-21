# Decision proposal: investigate review timeouts from Insights

**Recommendation:** add one opt-in exception drilldown and a read-only handoff to
Research; leave Insights KPIs/charts, CLI/API reporting, manual Research, and
director delivery unchanged. First validate the handoff on frozen evidence.
Do not ship or tune a priority model on this sample.

## What the prototype shows

[Open the offline prototype](./insights-to-research.html) ·
[Before: current native Insights](./insights-cleanup-after-native.png) ·
[After: exception, evidence and research](./insights-to-research-after.png).
The before view is an existing Insights fixture, not the same data. The after
view and its progress steps are a deterministic walkthrough, not a live run.

The ticket supplies **14 latest timeouts / 32 tickets** as an example, but no
frozen export, window or per-ticket sources. Do not publish 43.75% as an
observation or substitute another cohort. To validate it, freeze the board,
UTC start/end and snapshot ID; include the 32 distinct tickets with a terminal
review in `[start, end)`. For each, select the latest terminal round in that
interval, using completion timestamp then stable event ID to break ties.
Intermediate retry attempts do not count as rounds. Retain the exact slug,
outcome, timestamp, round, retry count if known, and source note/event link.
Reconcile headline, rows and denominator; mark missing evidence unknown and
report coverage. If the sample owner used another inclusion rule, document it
before computing the rate.

The runnable fallback uses the committed [timeout audit](./auto-review-failures.md):
**22 / 131 recorded review rounds (16.8%), across 17 exact tickets**, observed
Dec 17 19:46 through Dec 19 23:54 UTC, 2026, on agentic-kanban. It exposes the
audit's per-ticket counts and its cited examples, not raw note links or latest
outcomes. This is neither the requested 32-ticket cohort nor the existing
landed-ticket timeout KPI. The audit supports investigating reviewer scope;
it cannot show that a change improved outcomes.

## Handoff contract

1. **Inspect.** An additive card names the metric, board, UTC bounds, numerator
   and denominator; disclose exclusions and make every counted ticket and its
   source reachable. Freeze the evidence when the card opens; changing filters
   never silently changes an in-flight investigation. No new polling or board
   scans in Insights; use its cached snapshot and fetch selected evidence on
   demand. Missing baseline means no trend claim.
2. **Ask and track.** The user confirms a question tied to that snapshot and
   reviews the allowed evidence before starting. Track a request ID through
   queued → gathering → writing → complete, failed or cancelled. Staff
   delivery acknowledgement is not research completion. Surface partial
   evidence, retain the question on failure, and dedupe retries. Reuse the
   Research report viewer and board-scoped links; don't send private notes
   to the general-purpose web-enabled staff workflow by default. A first
   implementation can use a local read-only runner; no network, new hosted
   sharing, shell, or writes outside the report area.
3. **Decide.** Report facts separately from hypotheses, with links to exact
   snapshot sources and explicit gaps. Link a **draft**, not a created or
   dispatched ticket: “Measure whether bounded auto-review lowers timeout
   rate without increasing manual re-review.” Compare matched reviewer/config
   periods and diff-size bands; capture retry counts, round duration, timeouts
   and manual re-review. Require a separate user decision to file it.

## Evaluation plan (not measured yet)

**Decision time.** Run a paired, counterbalanced offline comparison with at
least six reviewers: current native Insights → ticket notes → Research vs.
exception drilldown → scoped Research. Use the same frozen evidence and local
research capability in both arms. Have each reviewer use both workflows on
matched, disjoint cases; rotate workflow/case assignments to limit recall
and case effects. Start at Insights; stop when the reviewer submits a
recommendation (including “insufficient evidence”), citing the correct cohort,
period, denominator, supporting notes, and uncertainty. Blind-grade against
a prewritten rubric. Count research waiting time and cap at 15 minutes; show
non-completions separately and count them at the cap for time summaries.
Report paired median time saved, individual times, defensible completion
counts, and missing/incorrect citations. Proposed pilot gate: ≥20% median time
saved with no decline in defensible completions. A small replay is a usability
signal, not a production effect estimate.

**Priority in shadow mode.** The 32 ticket outcomes alone cannot measure
interruptions or blockers. Replay an authorized local, timestamped stream of
notice arrivals, queue readiness, and director availability; keep arrival-time
features separate from later outcomes. Two reviewers label whether each notice
required interruption and the latest useful delivery time, blind to policy;
adjudicate disagreements and report unknowns. Freeze rules and model prompt
before held-out chronological replay. At the same delivery opportunities and
interruption budget, compare:

| Policy | Decision |
|---|---|
| FIFO | Oldest pending notice first. |
| Simple rules | Explicit unresolved blockers first, then age boost, then FIFO; batch the rest. |
| Local model | Rank actionable blockers from arrival-time evidence only; fixed deadline, FIFO fallback on error, invalid or late score. |

None changes the real queue or sends a notice. Replay duplicate/replaced
notices and periods with no ready director identically. Record missed blockers
(not surfaced before labeled deadline / labeled blockers), needless
interruptions (non-actionable interrupts / simulated interrupts, also count
per replay hour), and p50/p95 arrival-to-surface latency for blockers
(show unsurfaced separately), plus scorer runtime and fallback rate. Report
counts, paired differences and coverage alongside rates. Compare both baselines;
advance only to a larger shadow study if the model misses fewer blockers than
the best baseline, with no added needless interruptions and p95 blocker delay
no worse than that baseline by >5s. Sparse/ambiguous labels mean inconclusive,
not a pass.

## Choices for the user

1. **Evidence:** supply the frozen 32-ticket window/export and note links, or
   approve the audit fallback for usability only and defer the real replay?
2. **Pilot scope:** approve a native-first, local-only, read-only handoff and
   draft follow-up, or keep the current tabs and run the baseline alone?
3. **Gates:** accept the decision-time and shadow thresholds above, or set
   different limits for time saved, missed blockers, interruptions and delay
   before recruiting reviewers?
