# OpenCode

Kanban can run [OpenCode](https://opencode.ai) as a worker harness (`opencode`) and as the board's director. By default it runs DeepSeek through the OpenCode Go subscription. That costs far less than Claude Code, so the director can hand OpenCode the trivial tickets, such as a typo, a one-line config change or a rename, and keep Claude or Antigravity for the rest.

## Setup

1. Provide `opencode` to `kanban serve`:
   - **Recommended (Nix flake):** `opencode` is pinned alongside `claude` and `agy` in `agentic-kanban`'s `flake.lock` (`.#agents`). The home-manager module wires `KANBAN_AGENTS_BIN` automatically; for a standalone systemd service, run `./scripts/update-agents.sh` (bump pins with `nix flake update`).
   - **Without Nix / `KANBAN_AGENTS_BIN` unset:** install `opencode` on the `PATH` of the machine running `kanban serve`.
2. Sign in once outside kanban, for example with `opencode auth login`, and pick the OpenCode Go provider. That creates `~/.local/share/opencode` and `~/.local/state/opencode`. Sessions bind both read-write, since OpenCode writes its database, credentials and logs there. Your config in `~/.config/opencode` stays read-only inside the sandbox.
3. Restart `kanban serve` (if you didn't use `scripts/update-agents.sh`) and run `kanban server version` to confirm the resolved `opencode` binary and version. **OpenCode** then appears in the harness pickers.

## How a session runs it

Kanban starts `opencode --standalone --auto` and types the first brief once both the ready footer and the activity plugin confirm the configured model has loaded:

- `--standalone` runs OpenCode's server privately inside the session's sandbox. Without it, OpenCode would attach to a background server shared across the host, and the worker's tools would run outside the sandbox.
- `--auto` approves tool calls that your config doesn't deny, as Claude Code workers run without asking. Rules you set in `permission` in your OpenCode config still apply, and a prompt they raise shows the session as waiting.
- The model comes from [`[harness].opencode_model`](/guide/configuration#agent-harness) (default `opencode-go/deepseek-v4.1-flash`), or a per-session override set with `kanban session run --harness opencode --model provider/model` (optionally `#variant`; `--model default` clears it). Kanban sets it in `OPENCODE_CONFIG_CONTENT` and gives each OpenCode agent its own `XDG_STATE_HOME` under `~/.cache/kanban/opencode-state/<session>` whose `opencode/model.json` contains only that model, so your own `~/.local/state/opencode/model.json` is never read or modified by workers.
- Waiting for the configured model before typing the brief avoids OpenCode 2.5.0's `--prompt` startup race, where submitting before config loads could fall back to your last manually picked model or `opencode/big-pickle`.

A small plugin, written to `~/.cache/kanban/opencode-plugin`, reports the worker's turns and permission prompts to `POST /api/sessions/{id}/activity` and its model readiness and observed model/variant per step to `POST /api/sessions/{id}/opencode-model`. The director therefore hears `finished` and `waiting` from an OpenCode worker just as it does from the other harnesses, the session shows its requested and observed model, and if the runtime model ever differs from the requested one, kanban queues a one-line mismatch notice for the board's director (respecting `director.notify`).

The server also renders the OpenCode screen at the PTY's size to recognize its idle prompt (`Ask anything…`, the input footer `ctrl+p commands`, or a completed-turn line such as `Build · DeepSeek V4.1 Flash · 5m 59s · 189.2 tok/s`) and a spinner/`esc interrupt` in the bottom busy footer. An idle OpenCode screen therefore shows `waiting-for-input` even if a stale hook left the session `working`; a `waiting` report whose live screen settles at its idle prompt with no permission dialog is re-applied as `finished`, so auto-review, the Review move, and the director's finished notice aren't skipped. After a server restart a recovered session that finished while the server was down reports its missed finish notice once.

OpenCode workers don't write commit messages for the **Commit** button, and they don't resume a previous conversation: each start is fresh. An OpenCode director does resume: Kanban gives it a `ses_` session ID with `--session` and reuses it across restarts. Pick OpenCode for the director with the driver chip in the director pane or **Settings → director**.

## Review before landing

Cheap models make more mistakes, so the director-operator skill requires that a Claude or Antigravity session review an OpenCode worker's diff before `kanban ticket land`. The director signs off on the current ticket commit with `kanban ticket verdict`, which writes a note starting `Review:`.

To have the server enforce this, list the harness in `board.json`:

```json
{ "director": { "review_required_for": ["opencode"] } }
```

Landing a ticket whose worker ran a listed harness then fails with 409 until the ticket has such a note:

```sh
kanban ticket verdict fix-typo approve "diff correct, go test passes"
kanban ticket land fix-typo --done
```

To route OpenCode work without the director choosing it, cap it with `director.harness_limits`, such as `{"opencode": 2}`, or make every worker run it with `director.worker_harness: "opencode"`.
