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
- The first prompt (a ticket brief or a message from the director) is passed as the positional argument, like Claude Code. Codex starts a fresh conversation for each worker start.
- The model comes from [`[harness].codex_worker_model`](/guide/configuration#agent-harness), falling back to the legacy `[harness].codex_model`, then to your `~/.codex/config.toml` default (no `--model` flag). You can override the model for one session with `kanban session run --ticket <slug> --harness codex --model <id>`: the choice is saved on the session, only Codex accepts `--model`, switching the session to another harness clears it, and changing the model of a running agent stops and restarts it on the new model. `kanban session list` and the session APIs report the requested model.

Kanban watches the worker's rollout JSONL under `~/.codex/sessions/YYYY/MM/DD/` for its `event_msg` `task_started` and `task_complete` records and reports `working` / `finished` through the same activity path as the Claude Code and Antigravity hooks, so director notices, automatic peer review, and automatic column moves work for Codex workers too. The finished report carries the `task_complete` record's `last_agent_message` as its summary (falling back to the worker's screen if a release omits it). Because the rollout schema has changed between Codex releases, the worker activity watcher reads only those turn-lifecycle records; if no rollout file appears, the session still shows working/waiting-for-input from terminal output recency and the screen permission-prompt watcher.

Codex doesn't write AI commit messages for the **Commit** button, and kanban has no Codex plan-usage/spend reader yet. The insights report still lists `codex` with zeroed usage. The native header status rings remain the three harnesses with local plan readers and icons (`claude`, `agy`, `opencode`); Codex appears in the harness pickers, the usage popover's harness list, and running-worker groups.

## Codex director

Choose **Codex** in the director's driver menu or **Settings → Director**. The director uses [`[harness].codex_director_model`](/guide/configuration#agent-harness) independently of the workers' `[harness].codex_worker_model`, falling back to the legacy `[harness].codex_model`, then to the Codex CLI default. Its model is applied on both fresh starts and `codex resume` launches. Leave the keys empty to use the Codex default. Staff agents keep their existing harness choices.

Model choice is opt-in: kanban ships no model IDs. The bundled director skills recommend matching model tiers to task risk when your setup offers them — Astra 6.3 for the director, difficult architecture and final review; Sol 6.2 for routine code; Terra 6.1 for visual QA; Luna 6 for small predictable tasks; and OpenCode DeepSeek only for trivial work — while respecting the board's limits, explicit user choices and review gates.

Kanban saves the session ID from a new rollout for the board's working directory. On restart it runs `codex resume <id>` if that rollout still exists. A missing rollout starts a fresh conversation.

At startup, Kanban compares the latest context token count with the board's `autocompact_tokens` limit. At or above the limit, it starts a fresh conversation with the director instructions and a handover from recent assistant messages. If Codex hasn't reported a count, Kanban resumes the existing conversation.
