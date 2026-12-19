# Codex

Kanban can run [OpenAI Codex CLI](https://learn.chatgpt.com/docs/codex/cli) as a worker or director harness (`codex`). Workers run with the user's own Codex login and model defaults.

## Setup

1. Install the Codex CLI on the machine running `kanban serve` (follow the [official install instructions](https://learn.chatgpt.com/docs/codex/cli#getting-started)), and make sure `codex` is on the server's `PATH`.
   - If you use `[agents].bin_dir` or `$KANBAN_AGENTS_BIN`, put a `codex` binary there too. A configured bin directory never falls back to `PATH` for a missing harness binary.
   - The flake's `.#agents` package pins `claude`, `agy`, `opencode` and `codex`.
2. Sign in once outside kanban with `codex login`. That writes `~/.codex/auth.json` (and your settings in `~/.codex/config.toml`). Kanban binds `~/.codex` read-write in the sandbox, so the login survives and Codex can write its session rollouts under `~/.codex/sessions/`.
3. Restart `kanban serve` if needed and run `kanban server version` to confirm the resolved `codex` binary and version. **Codex** then appears in the worker harness pickers and `kanban ticket create` / `kanban ticket attach` (`--harness codex`).

## How a session runs it

Kanban starts `codex --sandbox danger-full-access --ask-for-approval never` (plus `--model <model>` when configured):

- `--sandbox danger-full-access` turns off Codex's own Linux bwrap/seccomp sandbox. That inner sandbox doesn't nest inside kanban's bwrap, just like Antigravity's `sbox`; kanban's bwrap remains the filesystem boundary.
- `--ask-for-approval never` keeps Codex from stopping on approval prompts. The server still watches its screen for a permission prompt as a backstop and reports the worker as waiting.
- Codex's default `shell_environment_policy.inherit = "core"` drops the session's `KANBAN_API_URL`, `KANBAN_SESSION_ID` and `KANBAN_BOARD_ID` from the commands it runs, so `kanban files note --as worker` (and other `kanban` commands) can't find the server or board. Every launch passes `-c shell_environment_policy.inherit="all"` so shell commands inherit the session environment, as the other harnesses do. Codex's default `KEY`/`SECRET`/`TOKEN` exclusions still apply.
- The first prompt (a ticket brief or a message from the director) is passed as the positional argument, like Claude Code. Codex starts a fresh conversation for each worker start.
- The model comes from [`[harness].codex_worker_model`](/guide/configuration#agent-harness), falling back to the legacy `[harness].codex_model`, then to your `~/.codex/config.toml` default (no `--model` flag). You can override the model for one session with `kanban session run --ticket <slug> --harness codex --model <id>` (one word without whitespace, not starting with `-`): the choice is saved on the session, only Codex accepts `--model`, switching the session to another harness clears it, `--model default` clears it explicitly, and changing the model of a running agent stops and restarts it on the new model. `kanban session list` and the session APIs report the requested model.

Kanban watches the worker's rollout JSONL under `~/.codex/sessions/YYYY/MM/DD/` for its `event_msg` `task_started` and `task_complete` records and reports `working` / `finished` through the same activity path as the Claude Code and Antigravity hooks, so director notices, automatic peer review, and automatic column moves work for Codex workers too. The finished report carries the `task_complete` record's `last_agent_message` as its summary (falling back to the worker's screen if a release omits it). Because the rollout schema has changed between Codex releases, the worker activity watcher reads only those turn-lifecycle records; if no rollout file appears, the session still shows working/waiting-for-input from terminal output recency and the screen permission-prompt watcher.

Codex doesn't write AI commit messages for the **Commit** button, and kanban has no Codex plan-usage/spend reader yet. The insights report still lists `codex` with zeroed usage. The native header status rings remain the three harnesses with local plan readers and icons (`claude`, `agy`, `opencode`); Codex appears in the harness pickers, the usage popover's harness list, and running-worker groups.

## Worker turn usage evidence

`internal/harness/codex_rollout.go` provides the local evidence reader, and the Codex rollout watcher wires it into attributed worker sessions: each observed turn is upserted idempotently into the `worker_turns` table keyed by `(session_id, turn_id)`, with snapshots of the board, ticket slug, requested model, observed model(s), and task category label at dispatch. Re-reading a rollout after a restart, duplicate events in the JSONL, or a resumed rollout updates the same row rather than double-counting time or tokens. Turn rows have no cascading foreign keys, so evidence survives session deletion and worktree cleanup. Insights exposes this evidence in `model_efficiency` (see the [API reference](/reference/api#get-apiinsights-hours-24-board-id) and `kanban insights`): per-model landed-ticket samples and data coverage, first-pass approvals, changes requested, reviewer timeouts, median active time, separate waiting time, task-category breakdowns, and token use per landed ticket including retry turns. Missing usage stays unavailable rather than zero, mixed-model work (including mid-turn model switches), unfinished in-window work, and unreviewed landed tickets are reported separately, and attributable cost is shown only when turn-level cost evidence exists — machine-wide harness spend is never allocated to tickets. `harness.ReadCodexRollout(path)` reads one supplied rollout; `harness.NewCodexRolloutReader(path)` reads it incrementally with `Read()`, `Turns()` and `Offset()`, retaining only per-turn metadata. It returns `harness.CodexTurn` records in first-seen order with:

- `SessionID` from the rollout's first `session_meta`, and `TurnID` from the rollout's explicit `turn_id` (older rollouts without turn IDs get deterministic rollout-local fallbacks `turn-1`, `turn-2`, ...).
- The last observed `Model` and the ordered distinct `Models` seen for the turn, sourced from `turn_context`, `token_usage_record`, thread settings, or inherited from the preceding observed model. This is observed evidence, not the requested model.
- `Status` (`running`, `completed`, `aborted` or `unknown`), plus `StartedAt` and `EndedAt` when the rollout supplies timestamps. The payload epoch fields are preferred over the record envelope timestamp, so replayed or forked records keep the turn's original times.
- `Usage` (`CodexTokenUsage`): input, cached input, cache-write input, output, reasoning output and total tokens. Every field is a pointer, so `nil` means unavailable while a non-nil zero is a reported zero. Cached input is a subset of input, and in current releases reasoning is a subset of output (`Total = Input + Output`); the reader preserves the reported counts rather than recomputing them, so callers must not add those subsets again.

The reader never decodes or retains prompts, assistant responses, reasoning text or tool arguments, and neither does the persisted `worker_turns` table. It advances its offset only past complete newline-terminated records, leaving a partial trailing record for the next `Read`; if the file shrinks it starts over.

Attribution limits for persistence and Insights:

- Usage is aggregated per turn: replayed turns and duplicate response IDs update one turn; cumulative `token_count` snapshots are deduplicated at the reader level so the same total is never added twice, and an unchanged snapshot (including the stale `last_token_usage` Codex repeats on a queued turn with no model call) is ignored rather than attributed to the new turn. Mirrored `token_usage_record` and `token_count` events are not double counted (`token_usage_record` wins, with missing fields filled from `token_count`). An unseen cumulative total that moves backwards is treated as a genuine counter reset and starts a new dedupe epoch. A turn with no usage records has all-nil usage, not zero.
- Usage events without a turn ID attach to the currently open turn (or the most recent turn), and a turn seen only in usage records has status `unknown`. Cumulative-only `token_count` snapshots are differenced from the previous total, so a resumed rollout whose cumulative counter starts above zero cannot be attributed from the rollout alone without `last_token_usage`.
- A resumed session can produce several rollout files. Within one rollout, explicit turn IDs and response IDs prevent double counting; when combining multiple rollout files, callers must dedupe by explicit `TurnID`. Synthetic fallback IDs are local to a rollout and are not safe across files.
- The reader reads only local rollout JSONL. It reports no cost, plan quota or machine-wide spend, and does not infer which requested model or configuration produced a turn.

## Codex director

Choose **Codex** in the director's driver menu or **Settings → Director**. The director uses [`[harness].codex_director_model`](/guide/configuration#agent-harness) independently of the workers' `[harness].codex_worker_model`, falling back to the legacy `[harness].codex_model`, then to the Codex CLI default. Its model is applied on both fresh starts and `codex resume` launches. Leave the keys empty to use the Codex default. Staff agents keep their existing harness choices.

Model choice is opt-in: kanban ships no model IDs. The bundled director skills recommend matching model tiers to task risk when your setup offers them — Astra 6.3 for the director, difficult architecture and final review; Sol 6.2 for routine code; Terra 6.1 for visual QA; Luna 6 for small predictable tasks; and OpenCode DeepSeek only for trivial work — while respecting the board's limits, explicit user choices and review gates.

Kanban saves the session ID from a new rollout for the board's working directory. On restart it runs `codex resume <id>` if that rollout still exists. A missing rollout starts a fresh conversation.

At startup, Kanban compares the latest context token count with the board's `autocompact_tokens` limit. At or above the limit, it starts a fresh conversation with the director instructions and a handover from recent assistant messages. If Codex hasn't reported a count, Kanban resumes the existing conversation.
