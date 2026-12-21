# Why auto-review rounds error or time out

Read-only investigation, 2026-12-20. No code changes; no live-server calls.

## Scope and evidence

The ticket's `/tmp/claude-1000/s/483501949930/scratchpad/insights-168h.json` snapshot no longer exists, so I reconstructed the window from the durable sources:

- Ticket notes in `.board/tickets/*.json` under `agentic-kanban`, `veloverse`, `monorepo` root, and `agilecbt`. Only `agentic-kanban` has `auto-review` notes; its `.board/board.json` is the only one with `director.auto_review.enabled = true` (veloverse, monorepo root, and agilecbt have no enabled auto-review block). There are 131 auto-review notes from 2026-12-17T19:46Z to 2026-12-19T23:54Z: 85 LGTM, 24 CHANGES NEEDED, and 22 error.
- The 22 error notes are identical to the snapshot's 22 errors, and span 17 distinct tickets, matching the snapshot's "17 of 138 landed tickets with a timeout".
- Reviewer sessions in `~/.local/share/opencode/opencode.db`: 171 sessions whose initial prompt is `You are a fresh-context peer reviewer...` (136 succeeded, 24 ended at a timeout-duration boundary, 11 were cancelled/other).
- `journalctl --user -u kanban.service` lines containing `auto-review:` and `internal/api/auto_review*.go` at branch HEAD `610967d4c`.

## Headline result

**All 22 auto-review error notes are reviewer timeouts. There are zero parse failures, harness crashes, quota errors, or other error types in the notes or logs.**

| Timeout shown in note | Error notes | When |
|---|---:|---|
| `reviewer timed out after 5m0s` | 16 | 2026-12-17 19:46Z – 22:54Z |
| `reviewer timed out after 10m0s` | 6 | 2026-12-18 00:36Z – 22:29Z |
| Total | **22** | 17 tickets |

Error counts by ticket:

| Errors | Ticket | Note timeout(s) |
|---:|---|---|
| 3 | `untriaged-column-reporter-and-labels-let-the-user-triage-agent-filed-tickets` | 10m, 10m, 10m |
| 2 | `add-staff-sessions-long-running-specialist-agents-beside-the-director` | 5m, 5m |
| 2 | `sre-staff-agent-route-application-errors-to-a-long-running-responder` | 5m, 5m |
| 2 | `triage-finished-work-decision-model-score-sets-review-depth-and-urgency` | 5m, 5m |
| 1 each | `block-path-traversal-in-board-ticket-slugs-and-symlinked-hook-dirs`, `cap-agy-and-opencode-director-contexts-like-claude-s-100-200k`, `ceo-insights-throughput-spend-and-quality-metrics-report`, `design-a-cheap-prompt-eval-suite-with-a-local-model-canary-run`, `fix-agy-and-opencode-usage-tracking`, `fix-docs-drift-sse-event-list-board-id-slug-contract-config-layer-scope`, `fix-session-lifecycle-races-filesync-delete-archive-teardown-late-status-resurre`, `keep-tickets-safe-when-board-is-deleted-the-database-is-the-durable-store`, `native-ui-flush-nav-tab-underlines-and-os-style-fullscreen-hide-icon-buttons`, `rank-pending-director-notices-with-a-decision-model-attention-score`, `replace-per-board-director-pause-with-one-global-pause`, `sre-pre-triage-score-errors-with-a-local-kev-decision-model`, `staff-agent-panes-director-dock-tabs-for-scout-sre-with-live-terminals` | 5m (9), 10m (3) |

## Root causes, ranked by frequency and impact

### 1. The reviewer is an open-ended, tool-using coding agent, not a bounded diff reviewer (all 22 failures)

`internal/api/auto_review_prompt.go:108-116` launches:

- `opencode run --archived --standalone --format json`
- `claude -p --output-format json`

with no `--agent`, no model pin, and no tool restriction. The prompt (`buildAutoReviewPrompt`, lines 100-105) includes the ticket body, notes, and diff, and only says "Read the ticket body, notes, and git diff below. Do not modify any files." The reviewer still has the full default agent toolset. Every reviewer session in the DB used `opencode`'s `build` agent with `shell`, `read`, `grep`, and `webfetch` tools (parts table has 0 edit/write calls, but thousands of shell commands).

The timed-out sessions are not stuck on one hung process. They make *many* sequential agent turns:

| Measure (median) | Timed-out sessions (24) | Succeeded (136) |
|---|---:|---:|
| Tool calls | 51 | 29 |
| `shell` calls | 41 | 22 |
| Shell wall time | 129.6s | 56.9s |
| Prompt size | 64.6KB | 50.5KB |
| Diff lines | 1,568 | 1,163 |
| Longest single shell call | 44.3s | 4.5s |

Across the 24 timeout-duration sessions there were **1,427 tool calls: 1,309 `shell`, 83 `read`, 31 `grep`, 4 `webfetch`**. Commands included 41 `go test`, 12 `go vet`, 12 `nix ...`, and 8 `bun ...`, plus 561 `sed`, 437 `grep`, 277 `rg`, and 197 `git` invocations. Each tool call adds another model turn, so a 30–100-turn review routinely exceeds a 5–10 minute wall clock even when shell time is only part of the total.

Concrete examples:

- `native-ui-flush-nav-tab-underlines-and-os-style-fullscreen-hide-icon-buttons` — session `ses_d7a7a25f1ffesCRWu5G4gcqzSM` timed out at 5m with only **163 diff lines / 8.8KB prompt**, because it made 35 tool calls and 12 test/build commands; shell time was 257s of the 300s budget. Longest calls included `nix build ./native/linux --no-link --print-out-paths ...` (110.6s) and a `cargo fmt`/nix-develop command (77.1s).
- `fix-docs-drift-sse-event-list-board-id-slug-contract-config-layer-scope` — session `ses_d7a0d8d4cffeUs1RWG1bG3xjsO` timed out at 5m with a 217-line diff, 62 tool calls, and 207s shell time (69% of budget).
- `untriaged-column-reporter-and-labels...` — sessions `ses_d751099feffe2S1g79L7nNXuok`, `ses_d74e86e34ffetJJ73qvz3W8qIP`, and `ses_d74c2eef2ffe608dzOLUPu7MuK` timed out at 10m each, with 59–109 tool calls (107–109 for the two 3,977/4,584-line runs), 216–255s of shell time, and 3–9 test/build commands. The ticket burned 3 rounds on timeouts and the director manually reviewed it (`Sun 2026-12-18T22:30:44Z` director note).
- `avoid duplicate/repeated review` example: `ses_d6f42f0b9ffeOWUQy84HQsVlPv` (`audit-list-web-studio-features...`) made **161 tool calls and 459s of shell time in a 600s attempt** (0 test commands, mostly `sed`/`grep`/`git` exploration), then hit the 10m timeout.

**Proposed fix (highest impact):** constrain the reviewer to a read-only, no-shell review path.

- For opencode, pass a dedicated read-only agent (for example `opencode run --agent plan ...` or an `auto-review` agent in opencode config that denies `shell`, edit, and write) and pin the model explicitly with `--model`.
- For claude, use a restricted plan/read-only mode (`--permission-mode plan`, and/or `--tools ""`/allow only `Read,Grep,Glob`), and pin the model explicitly.
- Strengthen the prompt: "Review only the supplied diff, ticket body, and notes. Do not run tests, builds, or repository-wide searches." Keep shell/timeout limits as a safety net, not the primary budget.
- This also fixes prompt/parse contamination risk: reviewer tool output is currently what `autoReviewChangesOutcome` and `autoReviewSendBack` have to clean up, and several notes still contain transcript fragments (`$ pwd && git status...`, `$ cd native/linux...`).

### 2. Timeout defaults and flat limits were too short for the agentic reviewer (all 22 failures; 16 at 5m, 6 at 10m)

The 16 `5m0s` failures on Dec 17 all ended at exactly ~299.5s (e.g. `ses_d7a4f9c3dffevtRvhDkYPQwMh0` for `add-staff-sessions...`, `ses_d7a6bfc49ffenu1G9a2Z2x1Wqa` for `fix-agy-and-opencode-usage-tracking`, `ses_d7a41d096ffeUb8Rkrcmsl9ZqD` for `sre-staff-agent...`). That was the old `5m` default before commit `bf092d966` ("make auto-review timeout configurable and raise default to 10m", committed Dec 17 14:15 -0600). The board's `.board/board.json` still does not set `director.auto_review.timeout`, so the default is the only limit.

The 6 `10m0s` failures on Dec 18 ended at ~599.5s before the diff-size scaling and retry from commit `3de9b8b8c` (Dec 18 14:47 -0600) were live. They hit diffs that would have been scaled today:

- `untriaged-column...` sessions at 599.3–599.5s with 3,656 / 3,977 / 4,584 diff lines (188KB prompt) — current `autoReviewTimeout` would grant 25–30m.
- `replace-per-board-director-pause-with-one-global-pause` session `ses_d7592fbb6ffeUN73M5zvW2eQ2J` at 599.6s with 2,508 diff lines / 116KB prompt.
- `keep-tickets-safe-when-board-is-deleted...` session `ses_d758d3d96ffeoCcujEQLZZQXtm` at 599.5s with 1,432 diff lines / 55KB prompt.
- `staff-agent-panes-director-dock-tabs...` session `ses_d7974fd03ffeGSWHBQ4R3t7VG7` at 599.5s with 1,600 diff lines / 64KB prompt.

After the new timeout/retry code became active, the next `journalctl` auto-review lines show scaled limits (`timeout 14m58s`, `11m0s`, `30m0s`, etc.) and **no new timeout error notes**. The only post-change timeout in the journal was recovered by the retry (see cause 4). That confirms the old limits were a direct cause and the scaling direction works, but the defaults still leave little headroom for normal agent work.

**Proposed fix:** keep the new default but set an explicit board setting, e.g. `"auto_review": {"timeout": "15m"}` in `.board/board.json` (and document it in `docs/guide/configuration.md`), while keeping diff scaling. Consider basing scaling on 500 lines instead of 1,000 so 1,000–2,000-line diffs get more than the base; observed successful reviews took up to 10m54s for 1,399–2,571-line diffs even with tool use. Also ensure timeout config changes are visibly deployed/restarted; the 5m/10m mismatch between committed config and the running server lasted for hours on Dec 17–18.

### 3. Large prompts/diffs amplify runtime, but are not the primary cause (contributing, especially the 10m failures)

Timeout sessions have larger prompts and diffs than successful sessions (median 64.6KB / 1,568 lines vs 50.5KB / 1,163 lines). Timeout rate by diff bucket in the reviewer-session data:

- 0–499 lines: 3/37 timeouts (8%)
- 500–999: 5/33 (15%)
- 1,000–1,999: 10/48 (21%)
- 2,000–3,999: 5/43 (12%)
- 4,000+: 1/10 (10%)

The 4,000+ bucket is smaller and also had longer scaled timeouts. Large diffs still drive the worst tickets: `untriaged-column...` (three timeouts, up to 188KB prompt / 4,584 lines), `replace-per-board...` (116KB / 2,508 lines), and `keep-tickets-safe...` (55KB / 1,432 lines). But small diffs also time out (the 163-line `native-ui-flush...` case above), so removing tool use is more important than shrinking prompts.

**Proposed fix (after cause 1):** cap the embedded diff lower than the current 500KB (`buildAutoReviewPrompt` truncates only above 500,000 bytes), or split large reviews by file/chunk; truncate old ticket notes to the ticket body plus the latest few notes; and make the prompt explicitly say not to restate the diff. This reduces per-turn token generation and model latency.

### 4. Timeout retry doubles wall time for a round and can consume the whole budget (medium impact, fewer events)

`internal/api/auto_review.go:323-335` (current branch) retries a timed-out reviewer up to `autoReviewTimeoutAttempts = 2` with the same timeout. That saves some rounds: journal line

`Dec 19 17:43:52 ... session 218 round 2: reviewer timed out after 10m0s (attempt 1/2, prompt 107075 bytes, diff 692 lines)`
then
`Dec 19 17:52:52 ... session 218 round 2: reviewer opencode finished in 18m59.944s after 2 attempt(s), timeout 10m0s ... err=<nil>`

Session 218 is `audit-list-web-studio-features-the-native-app-does-not-have-read-only-report`; the retry eventually returned `CHANGES NEEDED` and avoided an error note. But a round can now block for ~2×timeout (up to 60m with scaled 30m timeouts), delaying the director and holding worker slots/review state. On the older notes, timeout messages lacked attempt counts (`reviewer timed out after 10m0s`), making this invisible from tickets; current code includes `(%d attempts)` in the note only when it reaches `runAutoReviewErrorOutcome`.

**Proposed fix:** budget the whole round (e.g., total deadline = scaled timeout, not 2×), or retry only when the first attempt produced no progress/output and bound the second attempt to a short grace period. Once the reviewer is restricted to the supplied diff (cause 1), retries should rarely be needed; keep 2 attempts but log attempt counts and durations in every timeout note.

### 5. Reviewer model/agent is implicit (latent risk, no failure attributable in this window)

All 171 reviewer sessions ran through `opencode-go/deepseek-v4.1-flash` (one session recorded a `low` variant). That came from the user's opencode default/recent model, not from board config; `.board/board.json` only sets `"reviewer": "opencode"`, and `autoReviewerArgv` passes no `--model`/`--agent`. A future default-model change (or a slower/rate-limited model) would silently change auto-review latency and behavior, possibly reintroducing timeouts or transcript/parse issues. No quota/rate-limit errors appear in the notes or reviewer output for this window.

**Proposed fix:** add optional `auto_review.model` (and read-only agent/permission mode) to `board.AutoReview`, pass `--model <provider/model>` to opencode/claude, and record the model in the review note stats alongside duration/prompt/diff. Keep a fast, deterministic reviewer model as the default.

## Other observations

- No failure is attributable to harness crashes, provider quota, context-length rejection, or verdict parsing in this window. Error notes contain only the timeout text; the opencode `session_v2.idle_outcome` is `succeeded` for completed reviewers, and timed-out sessions simply stop at ~300s/~600s with no verdict.
- Three tickets absorbed repeated timeouts: `untriaged-column...` (3), `add-staff-sessions...` (2), `sre-staff-agent...` (2), and `triage-finished-work...` (2). Duplicate/repeated round-1 errors on `untriaged-column...` happened while the worker branch got new commits/another review cycle; the underlying per-round reviewer duration was already above the 10m limit.
- Confirmed later retries can succeed (`session 218 round 2` above), so the current retry mechanism is useful as a safety net; the primary fix remains reducing reviewer work per round.
