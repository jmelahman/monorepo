# Director

A board's director is an AI agent (Claude Code, Antigravity CLI, Codex or OpenCode) that runs the board for you. You give it the direction, and it does the rest:

- turns the direction into tickets, splits them to a size a worker can finish, and keeps each column in order;
- gives queued tickets to worker agents, each in its own session and worktree;
- queues builds and other long work as [jobs](/reference/cli#job);
- reviews what comes back and moves the tickets on;
- asks you only what's yours to decide, in the board's **Needs you** inbox, and carries on with other work until you answer.

The director doesn't edit code. It runs at the board's checkout in a sandbox where the checkout is read-only. It can write:

- `.board/`, which it changes through `kanban files`. Every change is committed to git under its own name, `director`. If something on your machine deletes and recreates `.board/` while the director runs, such as a `git checkout` or `git stash` in the checkout, its sandbox loses write access to the folder until it restarts. `kanban files` then makes its edits through the server instead;
- the agents' config folders in your home (`~/.claude`, `~/.gemini` and the like), as any session can;
- the extra binds in the project's `.kanban.toml` `[sandbox]`, which its jobs need, such as a game's build output.

Its own shell runs only `kanban`, read-only `git` and file reads without asking. The jobs it queues run any command in that sandbox, so the jobs-per-hour budget and the drawer's **Running** list are how you keep an eye on them.

## Modes

Each board chooses how much its director acts on its own via `director.mode` in `.board/board.json`:

- **`interactive`** (default) — runs under the bundled `director` skill. On start it reads the board and waits for your instructions; on restart it resumes its previous conversation with no extra prompt. It helps plan work, inspect the repo, and manage tickets, and only starts worker sessions, submits jobs, or runs a `kanban wait` loop when you ask.
- **`operator`** — runs under the bundled `director-operator` skill. It owns day-to-day operations within the board's limits:
  - keeps a constant queue by starting the top queued ticket with a full brief whenever a worker slot is free (see [The queue](#the-queue));
  - receives immediate one-line notices from the server (`director.notify` defaults to `true` in operator mode) the moment a worker finishes a turn or waits for input, or you answer a ticket's question, removing the need for a background `kanban wait` loop;
  - on server restart, resumes its conversation with one compact resumed-state summary (running commit and `.prev`, active harness limits, and per board its active workers, free harness slots, and top queued ticket), then refills open slots from that summary;
  - resends a brief if a worker sits at an empty prompt;
  - reviews finished diffs, reruns checks, decides when a ticket is `Done`, and lands it on `master` with linear history (`kanban ticket land` once available);
  - brokers worker permission prompts with `kanban session send --answer` (approving only commands within the worker's task, never anything touching the live server, pushing, or rewriting history);
  - turns your QA feedback into tickets and runs them;
  - reports briefly and brings you only real decisions — deploys, pushes, removing features, and UI taste between options.

## The brief

Write the project's direction in `.board/director.md`: what the project is for, what good looks like, and what you want to decide yourself. Keep it short. The director reads it each time it starts.

How the director works comes from kanban's bundled `director` or `director-operator` skill (selected by `director.mode`), so the brief only needs what's special about your project.

## The queue

The work queue is the top of `Backlog` that isn't waiting on a question. Every Backlog ticket counts as approved, so the director starts them in board order, skipping any ticket with an unanswered question (`kanban files ask`) until the user answers it. A board without a `Backlog` column queues from its first column other than `Untriaged`. A board that still has a `Ready` column keeps queueing from `Ready`, and there open questions aren't consulted. `kanban queue` (`Queued N`), the Studio queue chip (`QUEUED N`) and the check-in's capacity notices all count the same queue.

Hover the Studio queue chip in the web or Linux app to see the total queued and any active harness limits. Reset times are countdowns, such as `resets in 29h 3m (manual)`, and disappear once the limit expires.

If a question no longer needs an answer, press **Dismiss** beside it. It leaves the inbox and the director is told that no answer is needed. When you settle a question by talking to a worker, the worker or the director withdraws it with `kanban files ask <slug> --withdraw`.

## Staff agents

A board can also run long-lived specialist **staff** agents beside the director, configured in `board.json`'s `director.staff`. They start, stop and resume with the director, keep their own conversations across server restarts, and are messaged with `kanban staff send <name> --board <id> --prompt "..."`. The worked examples are a **scout** that scopes queued tickets into precise worker briefs and an **SRE** that triages errors from the Errors board. See [Staff agents](/guide/staff-agents).

## Start and stop

```sh
kanban director start --board 3     # start it, or resume its conversation
kanban director status
kanban director send "Make the coast moodier this week."
kanban director log -n 5            # its last messages
kanban director stop                # stop it and turn it off
```

To stop all work at once, flip the server-wide **pause everything** switch:

```sh
kanban pause    # stop all directors; block new workers and auto-review
kanban resume   # restart the directors and lift the blocks
```

### Autostart on server launch

When the server launches, it resumes directors by itself, so a board keeps running after a restart or `kanban server deploy` without anyone attaching:

- A director that was on when the server stopped is **resumed**: the same conversation, plus, in operator mode, one compact resumed-state prompt starting `The kanban server restarted; carry on.` and followed by the resumed-state summary. The summary names the running commit and `.prev` backup, active harness limits, and for each board its active workers (session id, slug, harness and activity), free slots per harness (used/limit and any limited-until time), and the top queued ticket. It fits in a single read so the director can refill open slots without querying every board first. `kanban director status --all-boards` prints the same summary on demand. Your terminal and the web UI aren't interrupted; reattach whenever you like.
- Only directors that were running come back. Nothing new is spawned: a board whose director never ran, in either mode, waits for `kanban director start`. A director you stopped with `kanban director stop` stays stopped, and nothing starts while everything is paused.

It's idempotent: a director already running is left alone. Directors start in the background after the server is listening, so launch isn't slowed; a director that fails to start is logged and the server keeps running. Worker caps (`max_sessions`, `harness_limits`) still apply to what an autostarted director spawns. To opt a board out, set `director.autostart` to `false` in `.board/board.json`:

```json
{ "director": { "mode": "operator", "autostart": false } }
```

While paused, every board's director is stopped (those that were on stay enabled and restart on resume), new worker starts are refused, and automatic peer review doesn't start. The switch is stored in the server's data directory, so it survives server restarts. Workers already running keep working. In the web and native clients, the same switch is in **Settings → director** as **Pause everything** / **Resume everything**.

Inside a session or the director itself, `--board` defaults to `$KANBAN_BOARD_ID`. In the director pane's driver chip, or **Settings → director**, pick the agent it runs on: Claude Code, Antigravity, [Codex](/guide/codex#codex-director) or OpenCode. Switching keeps the conversation of the outgoing agent saved, and the new one picks up from the board's files.

## In the web UI

The Studio dock sits along the bottom of the view. Its header has the driver chip (which switches the board's director harness and starts or stops it), the director's state, and window-style **Fullscreen** (maximize) and **Hide** (minimize) icon buttons. The ticket pane's **Expand** and **Close** use the same maximize and close icons. To copy the terminal attach command, open **Settings → director**.

- **Waiting on you** sits to the right of the terminal and lists the director's open questions. A recommended answer comes first and is highlighted. Click an answer or type your own. A question stays until it is answered. Answering saves the answer on the ticket and pushes a notice to the director.
- **The terminal** is the director's own agent session, live. Click it and type to direct it. New output and arriving questions never take focus away from what you're typing. OpenCode directors run with `--standalone --auto`, resume their session on restart, and use the same `[harness].opencode_model` and config as OpenCode workers.

**Director | Terminal.** The dock header switches between the **Director** agent terminal and a plain **Terminal** shell at the board's checkout: the repo root, or `project_dir` for a project board. It uses the ticket terminal's PTY plumbing, fonts, colours and accent, and matches the ticket shell's permissions. It runs in the board's `[sandbox]` (bwrap with the checkout and the repo's `.git` writable, the usual home binds, and `[sandbox]` binds, env and `nix_develop`; with `enabled = false` it runs on the host). The shell has its own PTY broker per board, separate from the director agent: it gets `KANBAN_BOARD_ID` and `KANBAN_API_URL` but no `KANBAN_SESSION_ID`, and starting or stopping the director never closes it. Switching tabs or clients only detaches the WebSocket; the shell stays alive per board and replays recent output when reattached, until you type `exit` or the server stops, just as a ticket's shell stays alive while its session runs.

**Terminal font and colours.** **Settings → terminal** sets the font family, size, text colour and (with **Use the terminal's background**) background of every terminal in this browser. The font family is the UI font too, as on native. Each browser keeps its own.

**Fullscreen.** Maximize, or press **Ctrl+Shift+F** (rebindable under Settings → shortcuts), to give the director the whole studio; press it again, click **Restore**, or press **Esc** to go back. Esc typed inside the terminal goes to the director (its agent uses it to interrupt), so click outside the terminal first. Each browser remembers whether the pane was fullscreen.

**On a phone** the studio shows the director's latest message with a box to reply. The box grows with what you type, up to about half the screen, then scrolls. Enter sends; Shift+Enter starts a new line. When the browser supports the Web Speech API, a mic button beside the box lets you dictate a note into the draft for review before you send it; otherwise the button is hidden. The composer notes that browser speech recognition may send audio to a cloud service — see [Dictating a director note](/guide/mobile#dictating-a-director-note). **Tickets** opens the ticket list and the full-screen ticket pane; **Settings** has the director and app settings.

`kanban director screen` prints its terminal, and `/ws/boards/{id}/director` serves it, for when you need to see exactly what it shows.

## Budgets

The director's mode and limits live in `board.json`:

```json
{
  "director": {
    "mode": "operator",
    "notify": true,
    "checkin_minutes": 60,
    "checkin_after_minutes": 30,
    "max_sessions": 4,
    "harness_limits": { "claude": 2, "agy": 2 },
    "max_jobs_per_hour": 6,
    "autocompact_tokens": 200000,
    "lean_context": true,
    "allowed_tools": ["Bash(scripts/gemini_review.sh:*)"],
    "worker_harness": "claude",
    "review_required_for": ["opencode"],
    "auto_review": {
      "enabled": true,
      "for": ["opencode"],
      "reviewer": "opencode",
      "max_rounds": 2,
      "timeout": "10m"
    },
    "meta_review": {
      "enabled": true,
      "harness": "claude",
      "model": "small",
      "max_per_day": 5
    },
    "forbid": ["land"]
  }
}
```

- `mode` (default `"interactive"`) sets `"interactive"` or `"operator"`.
- `notify` (default `true` in `"operator"` mode, `false` in `"interactive"` mode) pushes one-line notices into the running director's terminal when a worker finishes a turn or waits for input, or when the user answers a ticket's question.
- `checkin_minutes` (default `60`, `0` turns it off) is how often the running director gets a [check-in](#check-ins) while `notify` is on.
- `checkin_after_minutes` (default `30`) is how long a worker must have been working, or a Review/Doing ticket idle, before a check-in lists it.
- `max_sessions` (default 2) caps how many worker agents run at once on the board. Starting one more fails with 429. Set it with `kanban board update <id> --max-sessions N`.
- `harness_limits` caps how many of those run each harness, keyed by harness ID (values must be `>= 0`). Starting a worker on a harness whose cap is full fails with 429 naming the harness. A harness left out is bounded only by `max_sessions`, and `0` allows none (for example `{"claude": 0, "agy": 2, "opencode": 4}`). Sessions whose agent has exited don't count toward either cap. `GET /api/boards/{id}/queue` and `kanban queue` report per-harness usage (`harness_slots`), and `kanban board update <id> --harness-limit HARNESS=N` (repeatable) sets one or more caps while keeping the others; `PATCH /api/boards/{id}/director/limits` updates `harness_limits` (an empty object clears all per-harness caps). Only the user may change worker limits. A worker session or the director that tries is refused with a message saying this is a worker session or the director's session, naming the exact command, and asking the user to run it in their own terminal, not with `!` in the agent's terminal (which runs inside that agent's session). When the user changes `max_sessions` or a harness limit — from the command, the settings UI, or an edit of `board.json` — the server queues one line for the director that manages the board, such as `[kanban] worker limits changed on opencycle: max 5 -> 7, claude 2 -> 4`. Quick successive changes coalesce into one cumulative line, unchanged limits send nothing, and `director.notify: false` is respected. A project board's notice goes to the repo-root director when the project director isn't taking notices.
- Limits across all boards add to a board's `max_sessions` and `harness_limits`, which is how to say "4 Claude workers at most in total". Set them under **Settings → Workers** or with [`kanban worker-limits set --total 8 --harness claude=4`](/reference/cli#worker-limits). A worker starts only when its board and these limits all have room; the refusal is a 429 such as `claude is at its global limit (4/4 across all boards)`. Unset means no limit, `0` allows none, and lowering one stops nothing that runs. Directors, staff agents and automatic reviews don't count. While one is set, `kanban queue`, `kanban director status` and the director's notices show both counts (`claude 1/2 here, 4/4 overall`) and never report a slot that another board has taken. Only the user may change them.
- `max_jobs_per_hour` (default 6) caps the jobs the director queues itself.
- `autocompact_tokens` (default `200000`, minimum `100000`) is shared by the board's director, staff, and workers. The value applies at the next agent launch.
  - Claude Code uses `--autocompact`. Codex uses `model_auto_compact_token_limit`.
  - OpenCode enables automatic compaction and sets a 16,000-token buffer. Kanban's activity plugin limits the model's input window to the board threshold plus that buffer. Models with smaller windows retain their lower limits.
  - Antigravity CLI 1.5.6 has no documented live threshold through `--settings`. Its directors and staff still check the threshold on resume and start a fresh conversation with a short handover when needed. Codex and OpenCode retain their existing resume checks.
- `lean_context` (default `true`) applies independently of the compaction threshold.
  - Claude Code directors and staff use `--strict-mcp-config`, the `Bash`, `Read`, `Grep`, `Glob` and `REPL` tools, and inline settings to turn off bundled skills and configured plugins.
  - Codex directors and workers disable plugins, apps, and MCP servers from local configuration. Kanban supplies short base instructions through `instructions`. An explicit Codex `model_instructions_file` takes precedence.
  - OpenCode directors, staff, and workers deny MCP servers and external plugins through session policy, with an exception for Kanban's activity plugin. OpenCode still honors higher-priority policy from earlier configuration sources.
  - Antigravity keeps its existing launch settings. Set `lean_context` to `false` to use the harness's normal prompt and extensions.
- `allowed_tools` adds tools the director may use without asking, on top of `kanban`, read-only `git`, and reading files.
- `worker_harness` (default unset: the director picks per ticket) makes every worker run that harness. A run naming another fails with 400; one naming none takes it.
- `review_required_for` (default unset) lists harness IDs whose work must be reviewed before it lands. Landing a ticket whose worker ran one of them fails with 409 until the director signs off on the current ticket commit with `kanban ticket verdict <slug> approve "diff correct, tests pass"`, or with a director note starting `Review:` (case-insensitive). `kanban ticket verdict <slug> changes --reason <reason> "..."` withdraws the approval of that commit. Legacy notes without a commit stay visible but cannot authorize landing. Review again after a new commit or rebase. `--dry-run` still works. See [OpenCode workers](/guide/opencode).
- `auto_review` runs a first-pass peer review before the director is woken about a finished worker:
  - `enabled` (default `false`) turns the automatic review loop on.
  - `for` lists the worker harnesses to auto-review, such as `["opencode", "agy"]`.
  - `reviewer` (default `"opencode"`) is the harness run as a fresh-context headless reviewer (`"opencode"` or `"claude"`). `opencode` runs `opencode run --archived --standalone --format json --agent auto-review` with a server-supplied read-only agent that allows only `read`, `grep`, and `glob`; `claude` runs `claude -p --output-format json --permission-mode plan --tools Read,Grep,Glob`. Both get the ticket body, notes, and `git diff <base>...<branch>` on stdin and are told to review only that input, without running tests, builds, shell commands, or repository-wide searches.
  - `model` (unset by default) pins the reviewer model by passing `--model <model>` in the reviewer harness's syntax, such as `"opencode-go/gpt-6-luna#xhigh"` (with explicit effort `#variant` so OpenCode's remembered variant cannot drift). For OpenCode reviewers, kanban also writes that model into `OPENCODE_CONFIG_CONTENT` and an isolated per-reviewer `XDG_STATE_HOME/opencode/model.json`.
  - `fallback_reviewer` and `fallback_model` (optional) configure the fallback harness (`"opencode"` or `"claude"`; defaults to `reviewer` when `fallback_model` is set) and model used when the primary reviewer runs the same model or model family as the worker (using the worker's latest observed model from `worker_turns` when available, then per-session override, then configured default). When `reviewer` is `"opencode"` and no explicit fallback is configured, kanban automatically falls back to `opencode-go/gpt-6-luna#xhigh` (or `opencode-go/deepseek-v4.1-flash` when the worker already runs an OpenAI/GPT model), recording `[fallback: <reviewer>/<model>]` on the ticket note. If the resolved reviewer still runs the same model or model family as the worker (for example, `claude` reviewing `claude` without `fallback_reviewer`, or an explicit fallback that also collides), kanban logs a warning, appends `[warning: ...]` to the ticket note, and queues a deduplicated `[kanban] session N (slug) auto-review warning: ...` notice for the director.
  - `max_rounds` (default `2`) caps review rounds, counting the first review.
  - `timeout` (default `"10m"`, maximum `"60m"`) bounds one reviewer run as a Go duration string such as `"10m"` or `"2m30s"`.

  Each completed round adds one ticket note with the verdict or error and the reviewed commit SHA. Insights counts these notes, including rounds sent back to the worker. The verdict is also stored in the database with the reviewer, its model and, for changes requested, the reason the reviewer gave. For changes requested, the note skips reviewer output before the verdict and keeps up to 1,000 characters of findings.

  When a matching worker reports `finished` and its branch has commits ahead of the base branch, the ticket stays in Doing and the session shows as `reviewing` in the queue, usage dropdown, and session activity while a fresh-context reviewer runs in a read-only sandbox. The intermediate `session.finished` event and director notice are suppressed while the reviewer runs. `LGTM` records an `Auto-review (round N): LGTM ...` note on the ticket, moves it to Review (respecting `auto_columns`), and then emits `session.finished` and the director notice `[kanban] session N (slug) finished (auto-review LGTM): ... (reviewed <sha>)`. `CHANGES NEEDED` feeds the findings back into the worker session for another round without waking the director, keeping the ticket in Doing. Once `max_rounds` is reached, or if the reviewer errors or times out, the findings or error are recorded and the director is notified with `finished (auto-review needs attention after N rounds): ... (reviewed <sha>)`. Stopping, restarting, deleting, switching the session's harness, sending a new turn via `kanban session run`, or a new `working` report cancels an in-flight review and drops any queued auto-review notice for that session. Duplicate `finished` hooks while awaiting a fix or after a settled outcome for the same commit are ignored. Review state is kept in memory: a server restart during a review drops it, so the director gets no notice for that finish (the ticket stays in Review, or in Doing if the review had not settled yet). Reviewer output has terminal escapes, C0/C1 control characters and opencode's leading `> <agent> · <model>` header stripped before parsing, notes, notices, and worker feedback. Only the reviewer's answer counts: the text of its JSON output, or its stdout, never stderr. The reviewer is asked to end with its verdict block, and the last `LGTM` or `CHANGES NEEDED` line wins; `$ cmd` transcript lines are dropped from the findings. Findings sent back to the worker are capped at 4 KB, keeping the tail. A reviewer timeout is retried once without using a round. `auto_review` does not replace `review_required_for`: final director sign-off still needs a `Review:` note before landing.
- `meta_review` opts into a decision-model review of flagged worker session traces (off by default): `enabled` turns it on, `harness` is `"opencode"` (default) or `"claude"`, `model` optionally pins the model in that harness's syntax, and `max_per_day` (default `5`) caps model attempts per board per UTC day; attempts are reserved atomically before each call, so invalid output, repeated sessions and concurrent reviews count against it. When enabled, each flagged session analyzed on stop or by `kanban friction analyze` builds a bounded, redacted condensed trace (signals plus selected event excerpts) and sends it read-only to the reviewer with the fixed friction rubric. The returned JSON verdict (`category`, `root_cause`, `evidence`, `cause: agent|environment|spec`, `suggested_fix`, `confidence`) has terminal control sequences stripped, is validated, deduplicated against open friction tickets, friction reports and earlier verdicts, and stored. The next check-in lists new verdicts with their `#session`, category/cause, confidence and duplicate marker; `kanban friction sessions` shows them and prints each root cause, suggested fix and evidence, so the director can file a ticket from the verdict. `kanban friction meta-review --session N --dry-run` inspects the condensed trace without calling a model.
- `forbid` lists what the director may not do on its own: `"workers"` (start, stop or restart worker sessions), `"jobs"` (submit jobs), `"land"` (land tickets). Its calls get 403 naming the setting; yours aren't affected.
- `check` sets the command (a string) or ordered list of commands (an array of strings) run by `kanban ticket check <slug>` on a rebased temporary copy of a ticket branch. Unset causes `ticket check` to fail with a clear error naming `director.check`.

In the web UI, **Settings → director** edits them as you change each control, like the native client's Settings sheet: who the director and its workers run on (`worker_harness`), the **The director may** checkboxes (`forbid`), **Run the board on its own** (`mode: "operator"`, applied when it next starts), the brief, the limits, and the `kanban director attach --board N` command to copy. Both edit these through [`PATCH /api/boards/{id}/director/limits`](/reference/api#patch-api-boards-id-director-limits), and the brief, `.board/director.md`, through [`/director/brief`](/reference/api#get-api-boards-id-director-brief-put-api-boards-id-director-brief).

The rest of `.board/`, and how the web UI shows stills and pinned notes, is in [Board files](/guide/board-files).

## Choosing the worker's harness

Each worker runs the board's default harness unless told otherwise. Pass `--harness` to pick one for a ticket's session before its agent starts:

```sh
kanban session run --ticket fix-guardrail --harness claude --prompt "Read the ticket and do it."
kanban session ensure --ticket fix-guardrail --harness agy   # set it without starting the agent
kanban session run --ticket fix-typo --harness opencode --prompt "Read the ticket and do it."
```

The pick is saved on the session and holds for later runs. If the session's agent is already running a different harness, it's stopped and the new one starts. `kanban session list` shows each session's harness and model.

For Claude, Codex and Antigravity (`agy`) workers, `--model <id>` on `kanban session run` sets a persisted per-session override. Use `--model default` to clear it; Claude then uses the model from your `settings.json`. Set worker defaults with `[harness].agy_worker_model` or `[harness].codex_worker_model`; the Codex director has its own `[harness].codex_director_model` (both Codex keys fall back to legacy `codex_model`). Claude accepts aliases such as `opus` or `sonnet` and full model IDs; run `agy models` for Antigravity model IDs. Model choice never bypasses the board's worker limits or review gates. See [Codex](/guide/codex).

## Worker notifications and waiting

Worker sessions install lifecycle hooks in their worktrees — `.claude/settings.local.json` (`Stop`, `Notification`, `UserPromptSubmit`, `PostToolUse`) for Claude Code and `.agents/hooks.json` (`PreInvocation`, `Stop`, `PreToolUse`/`PostToolUse` for `ask_question`) for Antigravity, plus a plugin for OpenCode that reports its turns and permission prompts — that call `POST /api/sessions/{id}/activity` with `{ "state": "working" | "finished" | "waiting" }`. `Stop` hooks forward their raw stdin JSON with `state=finished` and `pty_id` in the query string, so the server sees Claude's `background_tasks`/`last_assistant_message` and Antigravity's `fullyIdle`/`conversationId`.

When a worker ends a turn with background shells or tasks still running, the server keeps the session `working`, sends no `finished` notice, and leaves the ticket in Doing. For structured signals (non-empty `background_tasks` or `fullyIdle: false`) and Claude's `"N shell(s) still running"` footer fallback, it waits until the background work ends and the next turn finishes. If a worker waits past 15 minutes, the director receives one `waiting on background work` notice.

Finish notices take their text from the first meaningful line of the worker's newest closing note written during that turn (`--as worker`), else from the agent's last message (hook payload or transcript — Claude JSONL or Antigravity conversation DB — using the drawn screen only as a fallback when no structured message or transcript is available), never from prompt, box-drawing, spinner, or status lines. When the worker did not write a closing note during the turn, the notice explicitly says `no closing note`.

Antigravity fires no hook when it stops to ask before running a command, so the server also watches an Antigravity or OpenCode worker's screen: once a permission prompt such as `Run this command?` (or any other approval dialog) has sat there for 5 seconds, it reports the worker as `waiting` and the session as `awaiting_perm`, and reports `working` again once the prompt is gone.

The server also reads the rendered screen (at the PTY's current size) for an idle prompt, such as OpenCode's input box or Codex's `› Ask Codex to do anything` prompt, which can appear while a hook still says `working`. For those two harnesses a ready prompt makes the session show `waiting-for-input` even if status-line repaints (for example a usage-limit banner) kept output recent, and even while the agent stays running, unless a positive busy status is shown. Claude Code and Antigravity keep their hook-driven status: their prompt is trusted as `waiting-for-input` when the idle hook reports idle, while fresh output and a working hook stay `working` until the turn settles.

When the server starts after a restart, and when a client reconnects to a running agent, it re-derives each live worker's activity from the rendered screen. A worker whose turn finished, stopped at a permission prompt, or resumed working while the server or director was unavailable gets one `finished`, `waiting`, or `working` report at that point, so the director receives the missed notice once the director is running again. The session status changes as the report is applied, so repeated restarts and reconnects don't resend a notice already sent. Recovered PTYs also get their permission-prompt watchers again.

When a worker reports `finished` or `waiting`:

- The server emits a `session.finished` or `session.waiting` event on the board's event stream and activity feed.
- When `director.notify` is enabled (the default in `operator` mode; opt-in via `"notify": true` in `interactive` mode), the server queues a one-line notice for the running director:

  ```text
  [kanban] session 17 (fix-bug) finished: all tests pass
  ```

  Notices wait until the director's PTY output has settled at its prompt and no user is mid-typing, so they never interrupt an in-progress response or keystroke. A notice held for 10 minutes by output or input that never settles is typed anyway; one held by a user mid-typing is not, and neither is one held by a permission prompt or dialog, which waits for as long as that shows. The server logs each notice it holds for long, forces through, drops or has no director for, with the reason.

  In a monorepo, a subproject worker's notice goes to the subproject's own director when that director is running with notify on. Otherwise it goes to the repo-root director. This includes a subproject director in `interactive` mode with `notify` unset. Set `"notify": false` on the subproject board to keep its notices from the repo-root director too.

When the user answers a ticket's question, and the answer wasn't recorded by the director itself, the server queues one line for the running director when `director.notify` is enabled:

```text
[kanban] answer on pick-a-colour: "Red" (question: Red or blue?)
```

The answer is saved on the ticket and shown on its Info tab. The notice uses the same queue and routing as worker notices: it waits until the director's prompt is settled, and in a monorepo a project board's answer goes to the repo-root director when the project board's own director isn't taking notices. The queue lives in memory, so a server restart drops a notice that was still pending; the saved answer remains on the ticket.

Recognized permission dialogs may carry a `[permission advisory: …]` tag
when the server uses [local kev](/guide/configuration#decision-models-advisory-scoring).
It estimates the command class, not whether it may be run. Read the current
worker screen and check the command against the task and permission rules
before brokering it; the notice can outlive the prompt.

### Check-ins

While `director.notify` is on, the server also types a check-in line into the running director every `checkin_minutes` (default 60). It lists the workers that have been working for more than `checkin_after_minutes` (default 30) without a break, and the tickets in Review or Doing that have had no working worker for that long, longest first:

```text
[kanban] check-in: 1 running over 30m: fix-bug #947 (1h22m, opencode) — likely waiting for input 0.82 · 1 idle in Review/Doing: docs-pass #9 (Review, waiting 1h10m)
```

An idle ticket's state is `waiting` (its worker sits at its prompt), `blocked` (at a permission prompt), `stopped` (its agent exited) or `no worker`. Tickets whose auto-review is running aren't listed. Each list shows at most 8 tickets, then `+N more`. A long-running worker or idle ticket already reported is suppressed until its state changes (session, column, state, or a newly scored non-progressing verdict) or 4 hours pass; entries that leave the list are forgotten so a later occurrence reports right away. Active harness limits are announced once when they start, change, or lift, and appear in a check-in only beside an actionable `queue stalled` warning. Nothing is sent when nothing remains to report. A check-in waits for the director's prompt like other notices. While a check-in is still waiting for that director, later ticks leave its boards due rather than overwriting it, and the next tick after delivery builds a fresh check-in; if a waiting check-in or idle-capacity notice is dropped undelivered (for example when the director stops or restarts), its entries, idle-capacity flag, and friction watermark roll back so it is reported again when the director returns. The first comes one interval after the director starts taking notices. Working time is sampled once a minute and kept in memory, so a server restart starts the clocks again. In a monorepo, a subproject's check-in goes to the repo-root director, with the subproject's board slug after `check-in`; boards run by the same director align to its check-in clock and combine due boards into one line (`[kanban] check-in: (root) ... | (sub) ...`).

**Overrunning jobs.** When a job has run 1.5 times its `--expect` while others wait for its resource, the director gets one line, `[kanban] job 318 (moor-fix2) on unreal has run 45m0s, expected 30m0s; 6 jobs wait for it. It was not stopped.`, and so does the job's worker. See [`kanban job`](/reference/cli#job).

**Jumping the queue.** When the user is waiting on a queued job, the director, or the user, can run `kanban job first <id>` to make it the next one on its resource. The running job is not stopped, and workers can't do this.

**Friction.** Check-ins name newly flagged worker sessions and their [trace scores](/design/agent-friction). Inspect evidence with `kanban friction sessions --flagged --json`. When the board opts into `director.meta_review`, flagged sessions also get a decision-model verdict, and the next check-in lists new verdicts as `N meta-reviews: #42 tests/agent 0.85, ... (kanban friction sessions)` with a duplicate marker when one matches an open ticket, report or earlier verdict. Each verdict names a category, root cause, evidence refs, `agent`/`environment`/`spec` cause, suggested fix and confidence; `kanban friction sessions` prints them below its table, and `kanban friction meta-review --session N --dry-run` shows the bounded, redacted trace without calling a model. File a ticket from the suggested fix when it is new and recurring. When workers filed [friction reports](/reference/cli#friction) on the board since the last check-in, the check-in ends with a count and the top three categories by number of reports, with the minutes reported: `· 3 friction reports: tooling 2 (25m), tests 1 (kanban friction list)`. Every worker the director starts gets a short standing instruction, whatever its harness (Claude Code as an appended system prompt, the others ahead of the brief): run `kanban friction report` as soon as something costs it more than a few minutes or forces a workaround, and end its closing note with a `Friction:` line (`none` is fine). Codex workers are also told to pass `tty: true` to `exec_command` for anything that may run over 10 seconds: Codex can send SIGTERM to the shell of a non-TTY command while it runs (exit 143), leaving its programs running. Kanban CLI commands workers are told to run, including `kanban files note`, `kanban friction report`, and `kanban job submit`, are allowed and expected; direct HTTP to `127.0.0.1:7474`, touching `kanban.service` or `~/.local/bin`, and `kanban server deploy` are forbidden. Turn recurring friction into tickets.

**Weekly KPIs.** Once a week the director reads the [Insights KPIs](/guide/insights-kpis) and reports each one that got worse, with its likely cause. It can't change their targets.

**Idle worker capacity.** When the queue is empty and another worker can fit, the check-in reports the usable free slots and the usage of each harness that has room (for example `1/1 usable slots free (codex 0/1 used)`), counting only harnesses with a cap above `0` (or uncapped) that are not usage-limited. It is sent only when idle capacity newly becomes true, and resets once the queue has tickets or no usable slots remain. The same check runs on worker finish, at most once every 30 minutes per board. These notices use the same prompt-safe delivery as other worker notices and don't require a decision model. No capacity warnings are sent on boards that forbid worker starts. A finished turn doesn't itself free a slot if the worker's agent is still running.

If the queue has tickets and usable slots stay open without a worker starting for more than 10 minutes, the check-in instead reports `queue stalled`, such as `queue stalled: 2 queued in Backlog, no worker started for 11m`, together with any active harness limits. Check what blocked dispatch and start the top queued ticket if possible. Both durations are [server settings](/guide/configuration#director-check-ins).

**Disk space.** When the filesystem holding the data directory has less free space than the smaller of 20 GB or 5% of the filesystem (configurable under [`[disk]`](/guide/configuration#director-check-ins)), the server types one warning into the running director, such as `[kanban] disk space low: 13 GB free of 907 GB (warn below 20 GB); kanban-owned: Done worktrees 1.2 GB, job logs 350 MB, caches 4.0 GB`. The warning fires once per downward crossing, not on every check-in, and re-arms after free space recovers. It reports the largest things kanban itself owns (worktrees of Done tickets, job logs, and its caches) and deletes nothing; the sizes are measured in the background at the crossing and refreshed at check-ins. `kanban director status` shows the same line while the filesystem is low, sampling free space fresh and reusing the last stored breakdown with its timestamp so polling status never walks directories.

**Stuck-worker hints.** When the server has a decision model configured (`[decision]`, the same one that ranks notices; see [Decision models](/guide/configuration#decision-models-advisory-scoring)), it asks one typed question about each long-running worker, over the last 40 lines of its screen (secrets redacted) and how long it has worked and gone without output: is it progressing, waiting for input, holding unsent text at its prompt, looping or stuck, or finished without reporting? The most likely answer and its probability annotate the entry, such as `— likely looping or stuck 0.71`. When every worker in the check-in scores as `progressing` at or above `[decision].checkin_progressing_threshold` (server config, default `0.8`), the line drops the harness and hints: `[kanban] check-in: 2 running over 30m, all progressing: fix-bug #947 (1h22m); docs #12 (45m)`. The hint only annotates: it never changes which tickets are listed, and the server takes no action on it. It fails open: with no decision model, or when a call errors, times out (3 seconds) or answers off the list, the entry goes out without a hint.

For other board events (jobs, ticket moves) or when `director.notify` is off, [`kanban wait`](/reference/cli#wait) blocks until something happens on the board without polling. Its own edits don't wake it.

## Landing branches

Once a worker's branch is reviewed, the director (or the user) can land it linearly onto `master` without leaving its read-only sandbox:

```sh
kanban ticket land <slug> --dry-run   # rebase in a temp worktree and preview commits
kanban ticket land <slug> --done      # land onto master and move the ticket to Done
```

On the host, the server locates the ticket's branch (`kanban/<project>/<slug>`), rebases its commits onto current `master` in a temporary worktree outside the checkout, and fast-forwards `master` with no merge commits:

- If rebasing conflicts, the server aborts, cleans up the temporary worktree, leaves `master` and the checkout untouched, and reports the conflicting files.
- If the main checkout has `master` checked out, the server uses `git merge --ff-only`, which refuses rather than overwriting uncommitted changes in touched files; otherwise it updates the ref with `git update-ref` guarded by the previous SHA.
- The server never pushes, force-updates, or rewrites `master`.
- With `--done`, a successful land also stops the ticket's session, removes its worktree, and deletes its branch, printing `removed worktree <path>`. The session row stays as history and is shown as cleaned up; you can't start or restart it, since its worktree is gone. Removal is skipped with a warning when the worktree has uncommitted changes, untracked files or [ignored files that would be lost](/reference/cli#ignored-files), or its branch has commits not patch-equivalent in `master`. A removal failure still leaves the land successful and reports a warning.
- For worktrees left by earlier lands, `kanban worktree report [--board <id>] [--idle-days N]` lists what cleanup would consider and how much it would free without removing anything, and `kanban worktree prune [--board <id>] [--dry-run] [--idle-days N]` removes merged worktrees/branches for `Done` and archived tickets (checking the worktree's checked-out HEAD branch, so a merged `<branch>-land` works even if the original ticket branch still holds stale commits) plus stopped/error worktrees idle for at least `--idle-days` days, and safe orphan paths under the worktree root: only this repo's registered worktrees and empty leftover directories, never unrelated repos, non-empty dirs, branches of tickets not in `Done`/archived (unless idle with `--idle-days`), branches with unmerged commits, or paths modified in the last 10 minutes. `--dry-run`/`report` list each path with its size and why it would be kept or removed.
- A `Done` ticket whose branch has unlanded commits gives back its disk space too: prune removes the folder and keeps the branch, and opening or starting the session recreates it.
- Archiving a ticket also stops its session and removes its worktree by the same rules; uncommitted changes or untracked files keep it. Each removal is noted on the ticket with the branch and head commit.
- Only the board's director or the user may land, report or prune; worker sessions receive `403`.

## Deploying the live server

The director's sandbox cannot write to `~/.local/bin`, so self-deployment runs inside the server process against a server-owned binary path (`$KANBAN_DATA_DIR/bin/kanban-server`):

1. **One-time host setup:** run `scripts/migrate-server-bin.sh` once. It copies `kanban-server` into `$KANBAN_DATA_DIR/bin/kanban-server`, writes a systemd drop-in (`~/.config/systemd/user/kanban.service.d/server-bin.conf`) setting `Environment=KANBAN_SERVER_BIN=...` (which the `~/.local/bin/kanban` dispatcher honors), and reloads/restarts `kanban.service`. `~/.local/bin` stays read-only.
2. **Deploy or verify:**

```sh
kanban server version            # check what commit is live
kanban server deploy --dry-run   # build and smoke-test master without swapping
kanban server deploy             # build, smoke-test, swap (.prev saved), and restart
kanban server rollback           # swap .prev back and restart
```

**Why exit non-zero instead of `exec`:** After flushing the deploy/rollback HTTP response, the server shuts down cleanly and exits with code `75` (`EX_TEMPFAIL`). Because `kanban.service` sets `Restart=on-failure` and `KillMode=control-group`, systemd tears down the old cgroup cleanly and starts the unit fresh through `ExecStart=%h/.local/bin/kanban serve ...`, which execs the newly swapped `$KANBAN_SERVER_BIN`.

If a newly deployed binary ever fails to start, `kanban server rollback` restores `<kanban-server>.prev` and restarts `kanban.service`; if the server cannot start at all, restore `<kanban-server>.prev` over the binary by hand on the host and restart `kanban.service`.
