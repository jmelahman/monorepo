# Codex

Kanban can run [OpenAI Codex CLI](https://learn.chatgpt.com/docs/codex/cli) as a worker harness (`codex`). Workers run with the user's own Codex login and model defaults.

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
- The first prompt (a ticket brief or a message from the director) is passed as the positional argument, like Claude Code. Codex starts a fresh conversation for each worker start; kanban doesn't resume Codex sessions yet.
- The model comes from [`[harness].codex_model`](/guide/configuration#agent-harness). Leave it unset or empty and kanban passes no `--model` flag, so Codex uses your `~/.codex/config.toml` default.

Kanban watches the worker's rollout JSONL under `~/.codex/sessions/YYYY/MM/DD/` for its `event_msg` `task_started` and `task_complete` records and reports `working` / `finished` through the same activity path as the Claude Code and Antigravity hooks, so director notices, automatic peer review, and automatic column moves work for Codex workers too. The finished report carries the `task_complete` record's `last_agent_message` as its summary (falling back to the worker's screen if a release omits it). Because the rollout schema has changed between Codex releases, only those turn-lifecycle records are read; if no rollout file appears, the session still shows working/waiting-for-input from terminal output recency and the screen permission-prompt watcher.

Codex doesn't write AI commit messages for the **Commit** button, and kanban has no Codex conversation-log/resume reader or plan-usage/spend reader yet: the insights report still lists `codex` with zeroed usage. The native header status rings remain the three harnesses with local plan readers and icons (`claude`, `agy`, `opencode`); Codex appears in the harness pickers, the usage popover's harness list, and running-worker groups.
