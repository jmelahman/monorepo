# REST API

The server exposes a JSON API on port 7474. This page covers the endpoints that are useful for scripting. The complete route list is in [`internal/api/api.go`](https://github.com/jmelahman/agentic-kanban/blob/master/internal/api/api.go).

::: warning No authentication
The API has no authentication. `kanban serve` binds `127.0.0.1:7474` by default. A non-loopback `--addr` logs a warning: anyone who can reach it can run commands in session sandboxes.
:::

## Conventions

- Request and response bodies are JSON.
- `{id}` in a board path is the numeric board ID; a board slug returns `404`. `POST /api/boards/{id}/tickets` also accepts a board slug, as do the `board` field of `/api/config` and `/api/worktrees/prune`. Other `{id}` path parameters identify numeric database IDs.
- Errors return `{ "error": "<message>" }` with a 4xx or 5xx status.
- Responses of 1 KB or more are gzipped when the client sends `Accept-Encoding: gzip`.
- Every response carries `X-Kanban-Api-Version: <n>`, the [API version](/guide/api-versions) the server speaks.

### Host, origin, and body checks

The unauthenticated HTTP surface rejects browser cross-site requests and DNS rebinding:

- Every `/api/*` and `/ws/*` request must send an allowed `Host`: loopback names (`localhost`, `127.0.0.1`, `[::1]`) or a host configured in `[server].allowed_hosts` / `$KANBAN_ALLOWED_HOSTS`. Other hosts get `403`. Add the public hostname when putting kanban behind tailscale serve, nginx, or `kanban web`.
- Mutations (`POST`, `PATCH`, `PUT`, `DELETE`) with an `Origin` header must be same-origin (matching scheme and host); mismatched origins get `403`. Requests without `Origin` are allowed for CLI, hooks, and native clients.
- Mutating requests with a body must use `Content-Type: application/json` (parameters such as `charset=utf-8` are fine); other content types get `415`. Bodyless mutations don't need the header.
- JSON request bodies are capped at 1 MiB; larger bodies get `413`.
- WebSocket upgrades (`/ws/...`) require an `Origin` matching the request scheme and an allowed `Host`; cross-origin or missing origins get `403`.

## Tickets

### `POST /api/boards/{id}/tickets`

Creates a ticket. Returns `201` with the ticket.

| Field       | Type     | Required | Notes                                                                                                      |
| ----------- | -------- | -------- | ---------------------------------------------------------------------------------------------------------- |
| `title`     | string   | yes      |                                                                                                            |
| `body`      | string   | no       | Markdown description.                                                                                      |
| `column_id` | integer  | no       | Takes priority over `column`.                                                                              |
| `column`    | string   | no       | Column name (case-insensitive) or ID. Defaults by actor: agent tickets use `Untriaged` when present; user tickets use the first non-`Untriaged` column (or the leftmost column). |
| `labels`    | string[] | no       | Labels, trimmed and de-duplicated.                                                                         |
| `as`        | string   | no       | Actor recorded as reporter/history actor. Defaults to the `X-Kanban-Actor` header, else a worker session actor, else `user`. |

The response includes `labels` and `reporter`.

```sh
curl -fsS -X POST http://localhost:7474/api/boards/playground/tickets \
  -H 'Content-Type: application/json' \
  -d '{"title":"Investigate flaky test","body":"Fails on CI but not locally."}'
```

### `GET /api/tickets/{id}`

Returns one ticket, including its `board_id`, `column_id`, `labels`, `reporter`, and `active_session_id` when one of its sessions' agents hasn't exited. It may also carry read-only `progress` (see [`GET /api/boards/{id}/state`](#get-api-boards-id-state)); see [Ticket progress fields](#ticket-progress-fields). The ticket `id` is the number session listings show as `ticket_id` and `kanban ticket` commands accept.

### `GET /api/tickets/{id}/usage`

Returns the tokens a ticket took and what they would cost at the providers' public API prices.

| Field | Meaning |
|-------|---------|
| `known` | `full`; `partial` when an attempt or automatic review has no tokens on record, so the real figures are higher; or `unknown`. |
| `note` | What is missing, in words. Empty when `full`. |
| `attempts` | How many times a worker was started on the ticket. |
| `running` | An attempt still runs. Its tokens are added when a turn ends, which sends `ticket_updated`. |
| `backfilled` | Some of it was read from logs of before the server recorded tokens. |
| `work`, `reviews` | The workers' tokens over all attempts, and the automatic reviewers', each with `models`: the same totals per `model` (`""` when the harness didn't say). |
| `total` | Both together. |
| `prices_checked` | The day the prices were read, `YYYY-MM-DD`. |

Totals are `input_tokens` (new input only), `cache_read_tokens`, `cache_write_tokens`, `output_tokens` (which includes `reasoning_tokens`), `cost_usd` and `unpriced_tokens`. `cost_usd` is an estimate at list prices, not what a subscription costs, and `null` when none of the models has a known price. `unpriced_tokens` are in no cost.

### `PATCH /api/tickets/{id}`

Updates `title` and/or `body`.

### `PATCH /api/tickets/{id}/move`

Moves a ticket. Body: `{"column_id": <id>, "position": <int>}`. Moving a ticket out of `Untriaged` as an agent actor returns `403`; the user may move it, and the director may after the user has answered the ticket's question.

### `POST /api/tickets/{id}/archive`, `POST /api/tickets/{id}/unarchive`

Archives or restores a ticket.

### `POST /api/tickets/{id}/done`

Closes a ticket into the board's last column. An agent actor moving a ticket out of `Untriaged` this way returns `403`; the user may, and the director may after the user has answered the ticket's question.

### `DELETE /api/tickets/{id}`

Deletes a ticket along with its session and worktree.

### `GET /api/boards/{id}/archived`

Lists a board's archived tickets.

## Boards

### `GET /api/boards`

Lists boards in display order. Each board has a `kind`: `""` for an ordinary board, `"errors"` for the board error reports are filed on, and `"buildcop"` for a board the removed Build Cop made. The server sets it; it can't be changed through the API. Each board also carries `staff`, the list of names from its `.board/board.json` `director.staff` configuration (empty when none are configured).

### `GET /api/boards/{id}`

Returns one board, including its `staff` names.

### `GET /api/boards/{id}/state`

Returns the board with all its columns, tickets, and sessions in one response. Each ticket carries its `labels` and `reporter` (the actor of its creation history entry), plus read-only `progress` fields when there is something to show (see [Ticket progress fields](#ticket-progress-fields)). `board.staff` lists the board's configured staff agent names. While an automatic peer review is running, its session reports `status` and `activity` as `"reviewing"`. A `Done` column's tickets are ordered by their last move into the column, newest first, with tickets that have no move event after them preserving their rank order; other columns keep rank order. Setting `column_sort` for a column to `"newest-first"` in `.board/board.json` applies the same ordering to that column, and an explicit entry wins. The response's `position` values in a newest-first column follow this sorted order for clients, while the stored database positions and ticket files' `rank` values are unchanged.

### Ticket progress fields

Ticket responses (`/state` and single-ticket reads) may include a `progress` object derived at read time from the ticket file's history and notes and the ticket's active session. API-published `ticket_created`/`ticket_updated`/`ticket_moved` event payloads carry the same field, including file-sync events and a `ticket_updated` published when a file edit changes a ticket's notes or history. Clients still refetch board state if a progress-less `ticket_updated` arrives. It is never persisted, and is absent when a ticket has no Doing time, review round, live worker, or Doing/Review waiting state.

| Field | Type | Notes |
| ----- | ---- | ----- |
| `doing_since` | integer | Unix seconds when the ticket last moved into a Doing/In Progress/Active column (or was created there). Present only while the ticket is currently in such a column. |
| `review_round` | integer | Latest automatic peer-review round for the ticket: the latest `Auto-review (round N): ...` note, or the live review round while a review is in progress. |
| `worker` | object | The ticket's active session while its worker hasn't exited. |
| `worker.session_id` | integer | Session ID. |
| `worker.status` | string | Display status, with automatic review showing `"reviewing"`. |
| `worker.activity` | string | Current worker activity, e.g. `"working"`, `"reviewing"`, `"prompt-blocked"`, or `"waiting-for-input"`. |
| `worker.harness` | string | Harness ID (e.g. `"claude"`, `"codex"`). |
| `worker.model` | string | Model in use, from the session or the board's harness model configuration. |
| `worker.started_at` | integer | Unix seconds when the session started. |
| `worker.last_output_at` | integer | Unix seconds of the worker's most recent output. |
| `worker.idle_seconds` | integer | Seconds since the last observed activity when no output timestamp is available. |
| `worker.limited_until` | integer | Unix seconds when the harness's current usage limit resets; present only while the harness is capped. |
| `wait` | object | What the ticket is waiting on while it sits in Doing or Review, derived from server state. |
| `wait.kind` | string | One of `worker-running`, `worker-idle`, `limited`, `auto-review`, `worker-fixing`, `waiting-input`, `waiting-permission`, `landing-blocked`, `waiting-director`, `stale`. |
| `wait.since` | integer | Unix seconds when the current wait began, when known (open question, worker start). |
| `wait.until` | integer | Unix seconds when a usage limit resets when `wait.kind` is `limited`. |
| `wait.round` | integer | Live auto-review round when `wait.kind` is `auto-review`. |
| `wait.reason` | string | Short refusal detail when `wait.kind` is `landing-blocked`, such as `needs director review` or `branch missing`. |

These fields drive the compact progress chip on web and native board cards and ticket headers. The chip shows one waiting phrase from `wait` (for example `worker running 12 min`, `worker idle`, `limited until 22:05`, `auto-review round 2 running`, `worker fixing review findings`, `waiting for input`, `waiting for director review`, `landing blocked: needs director review`, or `no session — stale` only when no live worker session exists) and puts Doing time, review round, worker state, harness/model, start and last-activity times, and rate-limit reset in its tooltip. Timestamps are epoch seconds and clients format elapsed and local clock times locally.

### `POST /api/boards`

Creates a board with the default columns.

| Field              | Type   | Notes                                                                                                   |
| ------------------ | ------ | ------------------------------------------------------------------------------------------------------- |
| `name`             | string | Required. The slug is derived from it.                                                                  |
| `repo_path`        | string | Path to the git repo. Either this or `mount_path` is required.                                          |
| `mount_path`       | string | Directory to mount into sessions when there's no repo.                                                  |
| `project_dir`      | string | Subdirectory the agent works from. Requires `repo_path` and no `mount_path`. See [Monorepos](/guide/monorepos). |
| `worktree_root`    | string | Where to create worktrees. Defaults to `<data-dir>/worktrees/<slug>`.                                   |
| `base_branch`      | string | Branch that tickets start from. Detected from the repo if omitted, falling back to `main`.              |
| `branch_prefix`    | string | Prefix for ticket branch names.                                                                         |
| `git_author_name`  | string | Name for kanban's merge commits.                                                                        |
| `git_author_email` | string | Email for kanban's merge commits. Only used when both author fields are set.                            |

Before creating a worktree, kanban fetches `origin/<base_branch>` and starts from it if it's ahead of the local branch.

### `PATCH /api/boards/{id}`

Updates any of the fields above. Omitted fields are unchanged. An empty string clears a field.

It also accepts `max_sessions` and `harness_limits` to change the worker limits in `.board/board.json`'s `director` section: `max_sessions` sets `director.max_sessions`, and `harness_limits` merges the listed `{ "<harness>": <cap> }` entries into `director.harness_limits` (other harness caps and all other keys are kept). Known harness names, `max_sessions >= 1` and harness caps `>= 0` are required; bad values return 400 without writing. Only the user may change worker limits: a worker session or the director gets 403 saying this is a worker session or the director's session and naming the `kanban board update <id> --max-sessions N` / `--harness-limit HARNESS=N` command for the user to run in their own terminal, not with `!` in the agent's terminal.

It also accepts `resource_min_memory_gb`, a `{ "<resource>": <GiB> }` map merged into `.board/board.json`; `0` removes a resource. The user and the director may change it; worker sessions and staff agents get 403. A blank resource name, a negative value, or a `board.json` that doesn't load returns 400. Only that key is rewritten, and the change applies without a restart. A request that also changes something the caller may not is refused without writing anything.

### `PATCH /api/boards/{id}/move`

Reorders boards. Body: `{"position": <int>}`, the board's new zero-based index.

### `GET /api/boards/{id}/env`

Returns the board's environment variable names as `{"keys": [...]}`. Values are never returned.

### `PATCH /api/boards/{id}/env`

Sets and removes board environment variables. Body: `{"set": {"KEY": "value"}, "unset": ["OTHER_KEY"]}`. Returns the updated key list. Keys must match `[A-Za-z_][A-Za-z0-9_]*` and can't start with `KANBAN_`. Changes apply the next time a session starts. See [Board environment variables](/guide/configuration#board-environment-variables).

## Live updates

### `GET /api/events?boards=<id>,<id>`

A Server-Sent Events stream of changes on one or more boards. Each event includes the `board_id` it belongs to:

```
event: ticket_updated
data: {"type":"ticket_updated","data":{...},"board_id":42}
```

Each stream opens with `event: ready` and `data: {}`. Board events are:

| Event | Data |
| ----- | ---- |
| `ticket_created`, `ticket_updated`, `ticket_moved`, `ticket_archived`, `ticket_unarchived`, `ticket_deleted` | The ticket. |
| `session_updated` | The session. |
| `session.finished`, `session.waiting` | `{ "session_id", "ticket_id", "slug", "state", "summary" }` from a worker activity report. |
| `board_updated` | `{ "id": <board id> }` when `.board/board.json` changes the board's columns or their order. |
| `job_updated` | The job. |
| `director_updated` | The director's status. |
| `activity` | An activity feed entry `{ "seq", "at", "kind", "slug", "ticket_id", "session_id", "job_id", "actor", "text", "state" }`. |

### `GET /api/boards/{id}/events`

The same stream for a single board, without `board_id`. When watching several boards, use `/api/events` instead. Browsers allow only six connections per host, so one stream per board can block other requests.

## Sessions

### `POST /api/tickets/{id}/session`

Returns the ticket's session, creating it if needed. If the session's container has stopped since it started (after a reboot, for example), the session is marked `stopped`. An optional body `{ "harness": "<id>" }` sets the session's agent as `PUT /api/sessions/{id}/harness` does.

### `POST /api/boards/{id}/session`

The same for a ticket on the board `{id}`. Body: `{ "ticket": "<slug or id>", "harness": "<id>" }`, where `harness` is optional. Returns 404 for an unknown ticket.

### `POST /api/sessions/{id}/start`, `stop`, `restart`

Starts, stops, or restarts a session. Starting a running session does nothing. An agent starting or restarting a session on a ticket in `Untriaged` returns `403`; the user may, and the ticket stays in `Untriaged` until moved. Unless the board sets `auto_columns: false`, start and restart move a ticket left of Doing to Doing, and stopping a working session whose branch has commits moves it from Doing to Review. See [Automatic column moves](/guide/board-files#automatic-column-moves).

A session object carries `agent_exit_code` once its agent has exited on its own: `0` for a normal exit, the process's code for a failure, `-1` when a signal killed it. It is omitted while an agent runs and when the server closed it. Clients show a non-zero code as a crash.

### `GET /api/sessions/summary`

Counts active sessions across all boards: `{ "running", "working", "awaiting_perm", "idle", "starting" }`. `running` is the total of the other four.

### `PUT /api/sessions/{id}/harness`

Sets the session's agent. Body: `{ "harness": "<id>" }`, using an ID from `/api/harnesses`. An empty string goes back to the default. If a different agent is running, it's stopped, and the new one starts the next time someone attaches. Switching to a harness without model support clears the session's `model` override. The container and shell keep running. Because this never starts an agent, it cannot push a harness past `director.harness_limits`; caps are enforced when `POST /api/boards/{id}/run` starts a worker.

### `GET /ws/sessions/{id}/pty?attach=existing`, `GET /ws/sessions/{id}/shell`

The session's agent terminal and a plain shell in its worktree, as WebSockets: binary frames carry terminal bytes, and a text frame `{ "type": "resize", "cols", "rows" }` resizes. Both need the session's sandbox running. Attaching to `/pty` starts the agent if it isn't running; with `attach=existing` it answers `409` instead, so a client that only shows the ticket never launches an agent. An agent attaching a session whose ticket is in `Untriaged` gets `403`. `/shell` starts a shell, never an agent.

### `GET /api/harnesses?board=<id>`

Lists available agents as `[{ "id", "label", "binary", "version", "error" }]`. Built-in harness IDs are `claude`, `agy`, `opencode` and `codex`. `binary`, `version` and `error` report the resolved CLI executable and its `--version` output (or why it couldn't be probed). With `board`, the board's default is marked `"default": true`.

### `PATCH /api/sessions/{id}/branch`

Changes which branch the session tracks. Body: `{ "branch_name": "<branch>" }`. Use it when the agent moves to a different branch. This only updates kanban's record: it doesn't rename anything in git. The ticket's linked pull request is cleared and found again for the new branch.

### `GET /api/sessions/{id}/diff`

Returns `{ "base", "patch" }`: a unified diff from where the branch left its base to the current working tree. It includes commits, uncommitted edits, and new files, and respects `.gitignore`. An empty `patch` means no changes.

### `GET /api/sessions/{id}/file?path=<path>`

Returns `{ "path", "contents" }` for a file in the worktree. Paths outside the worktree return `404`.

### `GET /api/sessions/{id}/file-diff?path=<path>&old_path=<path>`

Returns both versions of a changed file: `{ "path", "old_contents", "new_contents" }`. The old version comes from the same base as `/diff`. Pass `old_path` for renamed files. An empty side means the file was added or deleted.

### `GET /api/sessions/{id}/pr-detail`

Returns the linked pull request's diff size, review status, and check results, fetched live from GitHub. Returns `404` if there's no pull request and `502` if GitHub can't be reached.

### `GET /api/sessions/{id}/ports`

Lists the session's forwarded ports.

### `GET /api/boards/{id}/sessions`

Lists the board's sessions, each with `agent_running` and `agent_harness`: the harness its running agent was started with, or else the one its agent would start with. Each session row also carries `model` (the persisted per-session override, when set) and `agent_model` (the requested override or configured model default its agent would run). A session whose automatic peer review is running reports `status` and `activity` as `"reviewing"`.

### `GET /api/sessions/{id}/worker-models`

Returns `{ "harness", "requested_model", "observed_models" }`. The harness is the running agent's harness, or the one it would start with. `requested_model` is the current Kanban override or configured request when known, not a claim about the runtime model. `observed_models` is a sorted, deduplicated list of persisted Codex and OpenCode observations for that session and ticket identity, including prior turns or attempts in the same session. It is empty before evidence arrives or when no model was observed. Returns 404 if the session no longer exists.

### `POST /api/sessions/{id}/opencode-model`

Called by the `kanban-activity` OpenCode plugin to report when the configured model has finished loading and which model each session/step actually runs. Body: `{ "phase": "ready" | "session.created" | "session.step.started" | "session.step.ended", "pty_id", "opencode_session_id", "turn_id", "model", "variant", "finish", "tokens" }`. When `pty_id` (`$KANBAN_PTY_ID`) is present and does not match the running agent's marker, the report is ignored (204) so late reports from a stopped or replaced run cannot unblock `SendAgent` or record stale models. `phase: "ready"` unblocks typing the worker's first prompt. `session.created` and `session.step.started` record the observed model (as `provider/model`, or `provider/model#variant` for non-default variants) in `worker_turns` and queue a single `[kanban] session <id> (<slug>) model mismatch: ...` director notice (respecting `director.notify`) if it differs from the requested model. `session.step.ended` completes the matching turn row with its end time and token totals. Returns 204, 400 for an invalid body/phase, or 404 if the session no longer exists.

### `POST /api/boards/{id}/run`

Gives a ticket to a worker agent. A missing, empty or whitespace-only `prompt` returns 400 before any session changes. Body: `{ "ticket": "<slug or id>", "prompt": "<text>", "harness": "<id>", "model": "<id>" }`. It creates and starts the ticket's session if needed, sets its harness when `harness` is given (stopping an agent running a different one) and its persisted `model` override when `model` is given (Claude, Codex, Antigravity and OpenCode; changing a running agent's model stops it so the replacement starts on the requested model; OpenCode values must be `provider/model` or `provider/model#variant`), then starts its agent with the prompt, or types the prompt into the agent that's already running (409, with nothing typed, while that agent shows a permission prompt or dialog). A `model` of `"default"` clears the override so the session uses the configured worker model (for Claude, the model in `settings.json`); any other `model` must be a single word without whitespace that does not start with `-`. Returns `{ "session", "started" }`, where `started` says whether it started the agent. Returns 400 for an unknown harness, one other than the board's `director.worker_harness` (a run that names none takes that one), a `model` on a harness without model support, or a `model` that starts with `-` or contains whitespace, 403 when the director or another agent calls it on a ticket in `Untriaged`, 403 when the director calls it and `director.forbid` lists `"workers"`, and 429 when the board already runs `director.max_sessions` agents or `director.harness_limits` allows no more on the chosen harness; the message names the limit. A detected or manual quota also returns 429, naming the window and reset time. Antigravity checks the selected model’s quota pool before starting or switching a model and names that pool when it returns a provider limit. Agents that have exited don't count. Unless the board sets `auto_columns: false`, it moves the ticket to Doing from any column left of Done; an `Untriaged` ticket stays put until the user moves it. See [Automatic column moves](/guide/board-files#automatic-column-moves).

The response has a `warning` when the ticket has no difficulty estimate. The worker is started all the same.

### `POST /api/sessions/{id}/send`

Types a message into the session's running agent and presses Enter. Body: `{ "text": "...", "interrupt": false, "answer": false }`. Returns what became of it:

```json
{ "delivery": "delivered", "detail": "the agent was at its prompt", "interrupted": false }
```

While a permission prompt or dialog is showing, it answers 409 and types nothing, so a message can't approve anything by accident. With `"answer": true` the text is your answer to that dialog and is typed; `answer` with `interrupt` is 400.

`delivery` is `delivered` (the agent was at its prompt), `queued` (behind a running turn, not read yet) or `unknown`; `detail` says why. With `"interrupt": true` the server first ends the running turn (Escape for Claude Code and Codex, twice for OpenCode) and `interrupted` reports that it did. It answers 409 with nothing sent when a permission prompt or dialog is showing, when it can't tell whether a turn is running, or for a harness with no safe interrupt (`agy`). A dialog appearing after the interrupt is also a 409: the turn was interrupted but the message was not typed. Also 409 when no agent is running.

### `GET /api/sessions/{id}/log?n=<count>`

Returns the last `n` (default 10) messages of the session's Claude Code conversation as `[{ "role", "text" }]`.

### `GET /api/sessions/{id}/screen?lines=<count>`

Returns the bottom `lines` (default 40) of the agent's terminal as plain text, rendered through terminal state at the PTY's size as a terminal would show it (full-screen TUIs included).

### Used by agent hooks

- `POST /api/sessions/{id}/activity` reports worker turn activity. Body: `{ "state": "working" | "finished" | "waiting", "summary"?: "<last line>", "pty_id"?: "<$KANBAN_PTY_ID>", "question"?: true }`. `Stop` hooks may also pass `state` and `pty_id` in the query string (`?state=finished&pty_id=<id>`) with the harness's raw hook stdin JSON as the body (empty body allowed), including Claude Code's `background_tasks` / `last_assistant_message` / `session_id` and Antigravity's `fullyIdle` / `conversationId`. When a worker reports `finished` while background shells or tasks are still running — preferring structured `background_tasks` (non-empty) for Claude and `fullyIdle: false` for Antigravity, and falling back to the rendered screen (Claude's `"N shell(s) still running"` footer, Antigravity's task count/spinner, or OpenCode's spinner/interrupt hint) only when the structured field is absent — the server keeps the session `working`, emits no `session.finished`, and does not move the ticket to Review. For structured signals and Claude's background-shell footer, it waits for the next turn's `Stop` hook rather than finishing as soon as the screen clears; for legacy screen-only Antigravity/OpenCode deferrals, it re-applies `finished` once the screen settles. If a deferred worker stays waiting past 15 minutes, the director receives one `waiting on background work` notice (the session stays `working` and the ticket stays in Doing). `finished` summaries take the first meaningful line of the worker's newest closing note written during the turn (`author: "worker"`), else the explicit summary, hook last assistant message, or conversation transcript (Claude JSONL or Antigravity DB by `conversationId`), and only then the drawn screen — skipping spinner, status-bar, prompt, and box-drawing lines. When no closing note was written during the turn, the summary says `no closing note` (or appends `(no closing note)`). `question` marks a `waiting` report sent as a question to the user is shown (Claude's `AskUserQuestion` and `ExitPlanMode` hooks). A `waiting` report without `question` for an idle Claude worker that sits quiet at its input box, empty or showing only Claude's suggested reply, is Claude's idle reminder: it is accepted (204) and changes nothing. For Claude and agy workers these reports also record worker turns for [insights](#get-api-insights) working time: `working` opens one and `finished` ends it; a turn whose finish never arrives (stop, exit, interrupt, server restart) ends at its last report or stays open and uncounted. Time at a question, or at an agy permission prompt, counts as waiting. When `pty_id` is present it must match the session's currently running agent run; reports from a stopped or replaced run are ignored (204). Updates the session's status, emits `session.finished` or `session.waiting` on the board's event stream and activity feed, and queues a one-line notice for the running director when `director.notify` is enabled. Notices carry their agent run ID and are dropped if that run is stopped or replaced while queued; a real finish emitted just before an unrequested exit is still delivered. Unless the board sets `auto_columns: false`, `working` moves a ticket left of Doing to Doing, and `finished` after a turn moves it from Doing to Review when its branch has commits ahead of the base branch. When `director.auto_review` matches the worker's harness and its branch has commits ahead of base, `finished` starts a review round instead: the ticket stays in Doing, the session reports `reviewing`, the intermediate notice is suppressed, and `session.finished`, the move to Review (respecting `auto_columns`), and the director notice (including `(reviewed <sha>)`) happen only after the reviewer returns `LGTM`, hits `max_rounds`, or errors. A new `working` report or a new prompt via `POST /api/boards/{id}/run` cancels an in-flight review and drops queued auto-review notices for that session; duplicate `finished` hooks while awaiting a fix or after a settled outcome at the same commit are suppressed.
- `POST /api/sessions/{id}/opencode-limits` accepts the JSON response of OpenCode 2.5.0's `/api/experimental/usage/limits` (`UsageLimits.Info`: `workspace`, optional `go` with `rolling`/`weekly`/`monthly` meters, `budgets`), forwarded by kanban's OpenCode worker plugin. It updates `<data-dir>/usage-opencode-limits.json` and returns 204; a response with no `go` meters is accepted as a no-op, malformed JSON is 400, and an unknown session is 404. Kanban makes no provider request itself; OpenCode's authenticated client did.
- `PATCH /api/sessions/{id}/status` reports the agent's status (`working`, `idle`, `awaiting_perm`).
- `PATCH /api/sessions/{id}/claude-session` saves the Claude Code conversation ID so it can resume. Body: `{ "claude_session_id": "<uuid>" }`.

## Jobs

See [`kanban job`](/reference/cli#job). Every change to a job is published on its board's event stream as `job_updated`, with the job as its data.

### `POST /api/jobs`

Queues a job in a running session's sandbox. Returns 201 with the job, or 409 if the session isn't running. With `board_id` instead of `session_id`, it runs at the board's checkout in its director's sandbox, and returns 429 past the board's `max_jobs_per_hour`.

```json
{
  "session_id": 3,
  "command": "scripts/build.sh",
  "name": "build",
  "resource": "unreal",
  "dir": "game",
  "env": ["LEVEL=coast"],
  "timeout_sec": 2400,
  "stall_sec": 480,
  "expect_sec": 300,
  "artifacts": ["out/stills/*.png"]
}
```

Only `session_id` and `command` are required. `dir` is relative to the session's workspace, which is the default. If `dir` is inside the workspace and does not exist or is not a directory, `POST /api/jobs` returns 400 without queuing anything.

A job's `state` is `queued`, `running`, `succeeded`, `failed`, `timed_out` or `canceled`. A queued job's `position` is how many jobs are ahead of it on its resource in real start order. Setting `expect_sec` (CLI `--expect`) declares the expected runtime: among queued jobs for the same resource, a job may start ahead of earlier ones that expect at least 3 times as long, and a job expecting at most `600` seconds (10 minutes) may also start ahead of any expecting longer than that or stating nothing. Each queued job records `passed_count` and is passed at most twice, and never once it has waited 60 minutes; equal jobs keep submission order, nothing running is interrupted, and counters survive server restarts. If a job runs past twice its `expect_sec`, `overran_estimate` is set to `true`. If it also ran longer than 10 minutes, matching later jobs (same resource and either same session or same board/command) count as long and pass none — decided by the most recent finished or running job with a stated expectation in that session or with that command, so one accurate run restores its priority. When a board sets `resource_min_memory_gb` for a job's resource and Linux `MemAvailable` is below that threshold, the job stays at the head of its resource queue with `wait_reason` (e.g. `"waiting for memory: 9 of 12 GB free"`) and `memory_wait_since` set, re-checks every 5 seconds, starts once there is room, and sends the board's director one notice after 10 minutes. `stalled` is true while a running job's log hasn't grown for `stall_sec`. `oom_killed` is true (with `error` set to `"killed by the kernel (out of memory)"`) when systemd reports `Result=oom-kill` or the unit's cgroup records an `oom_kill` event. `outputs` lists the files the `artifacts` globs matched when it ended. While a resource is [held](#post-api-holds), its queued jobs have `wait_reason` `"waiting: you are playing"` and a running one is frozen: `frozen_at` is set, with the same `wait_reason`. `frozen_ms` adds up earlier frozen stretches. Frozen time counts toward neither `timeout_sec`, `stall_sec` nor `expect_sec`.

### `POST /api/holds`

Holds a resource while one of the user's processes runs (see [`kanban job hold`](/reference/cli#job-hold-resource-and-job-release-resource)). Body: `{ "resource": "unreal", "pid": 4242, "pid_start": 123456 }`. `pid_start` (field 22 of `/proc/<pid>/stat`) is optional; if it differs from what the server sees, the request is refused. Returns 201 with the hold, 400 when no such process runs, and 403 for a worker session, the director, or a process that a session or job started.

### `DELETE /api/holds/{resource}`

Ends every hold on the resource and returns `{ "released": 1 }`. Refused (403) for worker sessions and the director.

### `GET /api/jobs`

Lists jobs: running first, queued next in their real start order, then finished newest first. Filter with `board_id`, `ticket_id`, `resource`, `active=true` (queued and running only) and `limit`.

### `GET /api/jobs/{id}`

Returns the job.

### `GET /api/jobs/{id}/log?offset=<bytes>`

Returns the job's output from `offset` on, as text. `X-Log-Offset` is the offset to ask for next, and `X-Job-State` is the job's state, so a client can follow the log until the job ends.

### `GET /api/jobs/{id}/wait?timeout=<seconds>`

Returns the job once it ends, or after `timeout` seconds (at most 300), whichever comes first. Call it again if the job is still running.

### `POST /api/jobs/{id}/cancel`

Stops a queued or running job and returns it. Canceling a finished job changes nothing.

### `POST /api/jobs/{id}/first`

Moves a queued job to the front of its resource's queue and returns it, with `moved_by` (`director` or `user`) and `moved_at` set. It starts when the running job ends, or at once if the resource is free; the running job is not stopped. No job passes a moved job, and of two moved jobs the later move goes first. The move survives a server restart.

Only the board's director (`X-Kanban-Actor: director`) or the user may call it: a request with a worker session header, or from any other actor, returns 403. Returns 404 for an unknown job, and 409 for one that is already running or finished.

## Activity and the director

### `GET /api/boards/{id}/wait?consumer=<name>`

Returns the board's activity since this consumer's last wait, as soon as there is any, or `[]` after `timeout` (a duration, at most `5m`). A consumer's first wait starts from now. `kinds` (comma-separated) picks the kinds to wait for, and `skip_actor` drops that actor's edits. See [`kanban wait`](/reference/cli#wait) for the kinds. Each entry is `{ "seq", "at", "kind", "slug", "ticket_id", "session_id", "job_id", "actor", "text", "state" }`, with empty fields left out. `also` (comma-separated board ids) waits on those boards too; each entry then carries its `board_id`. The entries a reply carries count as seen as soon as it is sent, so a second wait by the same consumer running alongside doesn't return them too; a reply that never reaches the client hands them to the next wait. Starting a board's director places the consumer `director@<board id>`.

### `GET /api/boards/{id}/activity?after=<seq>`

Returns the board's recent activity after `seq`, without waiting. The server keeps the last 1000 entries per board, in memory.

### `GET /api/pause`, `PUT /api/pause`

Reads or flips the server-wide **pause everything** switch. `GET` and `PUT` return `{ "paused": true|false }`; `PUT` takes `{ "paused": true|false }` (`PATCH` and `POST` accept the same body; `POST` with no body pauses, `DELETE /api/pause` and `POST /api/resume` resume). Pausing stops every board's director while keeping the enabled ones ready to restart, refuses new worker starts (`POST /api/boards/{id}/run`, `POST /api/sessions/{id}/start`, `POST /api/sessions/{id}/restart`, and opening a worker terminal when no agent is running) with 409, and blocks new automatic peer review across all boards. Resuming restarts the enabled directors and lifts the blocks. The switch is persisted in the server's data directory across restarts.

### `GET /api/boards/{id}/director`

Returns the director's status: `{ "board_id", "enabled", "running", "agent", "claude_session_id", "codex_session_id", "root", "brief", "limits", "last_active", "pending_notices", "oldest_notice_age_seconds", "disk", "workers", "jobs" }`. When the data filesystem is below its [`[disk]`](/guide/configuration#director-check-ins) limit, `disk` is `{ "path", "free_bytes", "total_bytes", "limit_bytes", "below_limit", "done_worktrees_bytes", "job_logs_bytes", "caches_bytes", "breakdown_at" }`; otherwise it is omitted. `free_bytes` is sampled on each request, while the kanban-owned breakdown sizes and `breakdown_at` (RFC 3339) come from the last background calculation at a warning crossing or check-in; status requests never walk directories.

- `codex_session_id` appears once the director finds its Codex rollout.
- `brief` is whether `.board/director.md` exists.
- `last_active` is when its conversation last changed.
- `pending_notices` counts worker notices queued for the director and not yet typed into it; `oldest_notice_age_seconds` (present while any wait) is how long the oldest has waited. Notices wait while the director's output or input is active, or while the user is typing at its prompt, for at most two minutes after their last keystroke.
- `workers` are the board's running worker sessions, each `{ "session_id", "slug", "title", "status" }`.
- `jobs` are the board's queued and running jobs.
- `enabled` without `running` means it exited on its own.

### `GET /api/director/resumed`

Returns the compact all-boards resumed-state summary sent to operator directors after a server restart and printed by `kanban director status --all-boards`: `{ "version", "harness_limits", "boards" }`. `version` carries the running build's `version`, `commit`, `short`, and, when a `.prev` backup exists, `previous_commit`, `previous_short` and `has_prev`. `harness_limits` lists active global limits as `{ "harness", "until", "status" }`. Each board has `"board_id"`, `"name"`, `"slug"`, `"slots"`, `"used_slots"`, `"harnesses"` (per-harness `used`, optional `limit`, `limited_until`, `usage_status`, `global_used` and `global_limit`), optional `"global_used"` and `"global_limit"` (the total across all boards), `"workers"` (`session_id`, `slug`, `harness`, `activity`), `"queued"`, and optional `"top_queued"` (`id`, `slug`, `title`).

### `POST /api/boards/{id}/director/start`, `POST /api/boards/{id}/director/stop`

Starts the director, or stops it and turns it off. Both return the status. Starting fails with 400 while everything is paused.

### `POST /api/boards/{id}/director/agent`

Switches the harness the director runs on. Body: `{ "agent": "claude" | "agy" | "opencode" | "codex" }`. A running director restarts on the new one. Returns the status.

### `PATCH /api/boards/{id}/director/limits`

Changes the director settings in `.board/board.json`. Body, every field optional (left out keeps its value): `{ "mode", "max_sessions", "harness_limits", "max_jobs_per_hour", "autocompact_tokens", "worker_harness", "forbid", "meta_review" }`. `mode` is `"interactive"` or `"operator"` and applies at the director's next start. `harness_limits` replaces the per-harness worker caps (known harness IDs mapped to integers `>= 0`; `{}` clears all per-harness caps). `worker_harness` is a harness ID, or `""` to let the director pick. `forbid` replaces the list of what the director may not do: any of `"workers"`, `"jobs"`, `"land"`. `meta_review` replaces the opt-in friction meta-review settings: `{ "enabled", "harness", "model", "max_per_day" }` (`enabled` defaults to `false`, `harness` to `"opencode"` or `"claude"`, `model` is unset by default, and `max_per_day` defaults to `5`; negative values and other harnesses are rejected). Returns the status, or 400 for a bad value without writing anything. Returns 403 from a worker session or the director: only the user changes these, and the refusal says this is a worker session or the director's session and names the `kanban board update <id> --max-sessions N` / `--harness-limit HARNESS=N` command for the user to run in their own terminal, not with `!` in the agent's terminal. The same limits can be set from the CLI with `kanban board update <id> --max-sessions N --harness-limit HARNESS=N`. When `max_sessions` or a harness limit actually changes, the server queues one line through the notice queue for the director that manages the board, such as `[kanban] worker limits changed on opencycle: max 5 -> 7, claude 2 -> 4`; quick successive changes coalesce into one line, nothing is sent when nothing changed, and `director.notify: false` is respected. See [Budgets](/guide/director#budgets).

`autocompact_tokens` defaults to 200,000 and accepts values of at least 100,000. Claude Code, Codex, and OpenCode use it for live compaction from the next agent launch, including workers and supported staff. Antigravity uses it for the director and staff resume check. The board file's separate `lean_context` setting controls prompt and extension trimming. See [Budgets](/guide/director#budgets).

### `GET /api/boards/{id}/queue`

Summarizes whether the board's work queue is `"running"`, `"stalled"`, or `"idle"`. It is stalled only when tickets are queued, a slot is free and no agent is working or reviewing; `reason` then names (by title) a worker stuck at a prompt for 2 minutes or an exited `Doing` agent, else why nothing was dispatched, and `stalled_session` is that worker. A finished worker waiting in `Review` or `Done` is never the reason. Response: `{ "board_id", "state", "reason", "running_workers", "waiting_workers", "reviewing_workers", "active_workers", "slots", "harness_slots", "queued_count", "queue_column", "ready_count", "doing_count", "director_running", "paused", "director_waiting", "stalled_session", "workers" }`. Each worker includes its `"harness"` and its ticket's `"column"`, and, while a [limit across all boards](#get-or-patch-api-worker-limits) is set, `slots` leaves out slots that limit forbids, `global_used` and `global_limit` give the total across all boards, and an entry of `harness_slots` for a limited harness has its own `global_used` and `global_limit`. `harness_slots` maps configured, running or limited harnesses to `{ "used", "limit", "limited_until", "usage_status" }` (with `limit` omitted when uncapped beyond `max_sessions`). While limited, `limit` is zero and `limited_until` is the UTC reset timestamp. Optional `usage_status` describes the window or flags stale/unknown readings. For Antigravity, the configured worker model’s quota pool controls the slots; a limit in the other pool can appear as advisory text without setting `limited_until`. A worker whose automatic peer review is running has `"activity": "reviewing"` and counts in `reviewing_workers`. `queued_count` counts the board's queue and `queue_column` names the column it's read from: the board's `Ready` column when it still has one, otherwise `Backlog` (or the first column other than `Untriaged`) minus tickets with an unanswered question (see [The queue](/guide/director#the-queue)). `ready_count` is the same number under its old name, kept for older clients.

### `GET` or `PATCH /api/worker-limits`

The worker limits counted across all boards, on top of each board's `director.max_sessions` and `director.harness_limits`. Both return `{ "total": { "used", "limit" }, "harnesses": { "claude": { "used", "limit" }, … } }` with every registered harness; `limit` is `null` when unset and `used` counts the workers running on all boards. `PATCH` takes `{ "total": 8, "harnesses": { "claude": 4, "agy": null } }`: a number `>= 0` sets a limit, `null` removes it, and a limit left out is kept. Unknown harnesses and negative numbers return 400. Only the user may change them; a worker session or the director gets 403 naming the `kanban worker-limits set` command for the user to run. While a limit is full, `POST /api/boards/{id}/run` and opening a worker terminal that would start an agent return 429, such as `claude is at its global limit (4/4 across all boards)`. With no limit set nothing changes.

### `GET /api/sessions/{id}/agent-start`

Returns 204 when the limits across all boards have room for the session's agent and its Antigravity model has no active quota block (or the agent is already running), otherwise the 429 its terminal socket would get. Browsers can't read why a socket was refused, so the web asks first.

### `GET /api/harness-limits`, `PUT` or `DELETE /api/harness-limits/{harness}`

GET lists active manual overrides as an object keyed by harness ID, with
RFC 3339 deadline values. PUT accepts `{ "until": "2026-12-21T22:08:00Z" }`
and replaces the harness's manual deadline across all boards. DELETE clears
it. Both return 204, 400 for unknown harnesses or invalid/non-future
deadlines, or 403 from a worker session. Overrides persist in SQLite.

### `GET /api/usage`

Returns per-harness running workers vs caps plus local plan usage:
`{ "generated_at", "harnesses": [{ "id", "label", "used", "limit", "plan" }], "workers": [{ "session_id", "board_id", "project", "ticket_id", "slug", "title", "harness", "activity", "column", "idle_seconds", "running_seconds", "last_output_at" }] }`. `used` counts running worker agents across all boards and `limit` is the sum of `director.harness_limits` values for that harness across boards, or its limit across all boards when that is lower or the only one (omitted when neither is set), overridden to zero during a detected or manual limit. Every registered harness appears. `plan` is present when kanban can read local usage: Claude Code's cached weekly/session percentages and resets (or a last-seen value parsed from worker screens and cached under the data dir), OpenCode's 7-day cost and tokens from its local SQLite database (or from `opencode stats --days 7 --json` when that database is unreadable) plus session/weekly/monthly percentages from the worker plugin's cached `/api/experimental/usage/limits` report (falling back to the `1h`/`7d`/`30d` screen footer and reached-limit messages), Antigravity's 7-day conversation tokens plus its account quota from `agy usage --json` (used percent and resets for enabled weekly/5h buckets, tracked independently for Gemini and Claude/GPT and cached for a minute; the widget favors a measured pool that still has quota) and any 100% weekly limit parsed from a worker screen banner and cached under the data dir (limits reported by `agy usage` are held there too; lifted early only when a later complete reading shows sufficient quota left in the affected pool, see [Header usage](/guide/usage)) (the conversation context gauge is not reported as a percentage), or Codex's session (5-hour) and weekly percentages and resets from the newest `rate_limits` snapshot in its recent rollout files, plus a 100% session limit re-detected from the usage-limit banner on running worker screens and cached under the data dir. Each plan carries `source` and `last_seen_at`. See [Header usage](/guide/usage).

For all harnesses, each reported window (`session`, `weekly`, `monthly`)
has `*_percent` and `*_source`, with optional `*_resets_at`, `*_reset_text`
and `*_as_of`. At or after a known reset the entire window is omitted.
`*_stale: true` means the observation time is unknown, or it is more than
30 minutes before `generated_at` and a worker of this harness has been active
since then. Running or reviewing workers count when they have real activity
(last PTY output, else start); stopping an idle worker is not activity.
`plan.stale` is true if any window is stale; use the individual flags for the
dials. False flags are omitted. Rolling cost and token totals are independent
of these flags.

For Claude Code, `weekly_as_of` and `session_as_of` are optional RFC 3339 timestamps
for each limit's reading; compare them with `generated_at` to get its age.
`last_seen_at` is the newest timestamp among the returned Claude limits.
The source is `claude-cache`, `claude-screen`, or `claude-mixed` when the
limits come from both. Newer screen readings can supplement the JSON cache
per limit regardless of the snapshot's age, unless the screen reading comes
from an older reset window.

For OpenCode, `session_as_of`, `weekly_as_of` and `monthly_as_of` time each
window's reading. The worker plugin's forwarded OpenCode 2.5.0 limits report
(rolling/weekly/monthly Go meters, with the meter's `resetsAt` in Unix
milliseconds) is cached in `<data-dir>/usage-opencode-limits.json` and uses
source `opencode-limits`; each successful report refreshes the window's as-of
time even when the percentage is unchanged. A window OpenCode reported as
reached — either a `limited` meter or "usage limit reached (weekly, resets in
…)" read from worker screens or OpenCode's log — is `100` with
`*_resets_at` and optionally `*_reset_text` (for example `"in 23h 34m"`)
until that reset passes. Footer observations use `opencode-screen`;
timestamped reached messages use `opencode-log`. Per window, the latest
observation wins, so a fresh limits report replaces an old footer while a
newer reached-limit log line still wins.

For Codex, the source is `codex-rollout`, `codex-screen`, or `codex-mixed`
when both supply windows. A worker screen showing `You've hit your usage
limit ... try again at 3:32 PM` re-detects the 5-hour session window as `100`
with its reset parsed in the server's local timezone (or from a full date when
printed); the banner is cached in `<data-dir>/usage-codex-screen.json`. A clock
time is only accepted within Codex's 5-hour window, and each observed
screen/banner occurrence is remembered independently in the cache by screen
digest and original observation time so an unchanged idle screen left after
its reset cannot roll forward or overwrite a newer banner, while a changed
screen showing the same clock time on a later day is still accepted and a
re-parsed banner is not restamped as new. A fresh, non-stale available rollout
reading supersedes and persists over an older screen-detected 100% limit so it
cannot resurrect or re-block dispatch if rollout data later goes missing or
unrelated screen text changes.

#### Freshness source investigation

These are passive readings, not a live balance check. The following alternatives
were assessed from local readers and packaged CLI code, without trying provider
requests or inspecting credentials:

- **Claude Code (2.1.345):** `cachedUsageUtilization.fetchedAtMs` dates the
  snapshot, not the last model call. Transcript token counts cannot determine
  account-wide quota. The CLI contains unified rate-limit response header
  handling and `rate_limit_event`, but no reliable persisted header feed was
  established. An opt-in status-line recorder could capture reported window
  percentages and resets when available without Kanban handling credentials;
  it would need CLI configuration and would not force a refresh. The CLI's
  usage menu references `/api/oauth/usage`: a fresh fetch needs an
  authenticated provider request. No offline refresh command was verified.
- **OpenCode (2.5.0):** local session totals and `stats` are not subscription
  allowances, and the old `1h · 7d · 30d` footer is no longer rendered by
  default. The CLI's experimental `/api/experimental/usage/limits` route
  exposes Go rolling, weekly and monthly meters (percent, limited, resetsAt in
  Unix milliseconds). Its implementation resolves the active account and
  fetches remote data, including `/zen/go/v1/usage`, so it is not a passive DB
  lookup. Kanban's OpenCode worker TUI plugin calls the same API through
  `context.client.experimental.usage.limits()` using OpenCode's own
  authenticated client, then posts the JSON to
  `POST /api/sessions/{id}/opencode-limits`; kanban only reads its local cache
  and never handles credentials or makes the provider request.
- **Codex:** timestamped rollout `token_count.rate_limits` events already
  carry provider snapshots from model calls, and a worker screen's usage-limit
  banner re-detects an active 5-hour limit with its printed reset. No
  additional access is needed; an idle rollout cannot confirm a new balance
  after reset.
- **Antigravity:** the local generation context pair measures conversation
  occupancy, not subscription allowance. Its timestamp is the modification
  time of the selected conversation DB, not the newest unrelated DB. The
  installed `agy usage --json` command reports account quota groups/buckets
  (remaining fraction, weekly/5h window, reset time); kanban runs it as a
  cached local CLI query and also reads quota-limit banners from worker
  screens, so neither is a passive file read.

### `POST /api/friction/analyze`

Send exactly one selector: `{"session_id":42}` or `{"since":"2026-12-01T00:00:00Z"}` (RFC 3339, at most 90 days ago). Recomputes one session or all sessions stopped since that time. Returns `200` with `{"sessions":[...],"errors":["session 7: ..."]}`; errors are omitted on complete success. Invalid selectors return `400`, a missing session `404`, and a concurrent backfill `409`.

### `POST /api/friction/meta-review`

Runs or dry-runs the opt-in decision-model review of one session's condensed trace. Body: `{"session_id": 42, "dry_run": false}`. `dry_run` prints only the `condensed_trace` and never calls a model or requires the board to opt in. Otherwise the board's `director.meta_review` must have `enabled: true` and the session must be flagged (score 40 or more) with a per-board UTC daily cap that atomically reserves one attempt before calling the model (counting invalid output, repeated sessions and concurrent calls); disabled boards, clean sessions and capped reviews return `409`. The condensed trace holds deterministic signals plus bounded, redacted excerpts, with `truncated` and `omitted_events` set when events are omitted to fit the cap; the configured harness runs read-only with the fixed rubric and its JSON verdict has ANSI/C0/C1 control characters stripped, is validated, deduplicated against open friction tickets, friction reports and earlier verdicts, and stored. Returns `200` with `{ "session_id", "dry_run"?, "condensed_trace"?, "verdict"? }`; invalid bodies return `400`, a missing session `404`, and model or verdict failures `502` (`504` on timeout). Stored verdicts attach to session-friction rows as `meta_review` and are surfaced by [`GET /api/friction/sessions`](#get-api-friction-sessionsboard_ididflaggedtruesincerfc-3339). A verdict has `category`, `root_cause`, `evidence` (event refs from the condensed trace), `cause` (`agent`, `environment` or `spec`), `suggested_fix`, `confidence` (0–1), `dedupe_key`, optional `duplicate_of` (`ticket:<slug>`, `report:<id>` or `verdict:#<session>`), harness, model and creation time.

### `GET /api/friction/sessions?board_id=<id>&flagged=true&since=<RFC 3339>`

Returns up to 500 stored analyses by descending score, then descending session ID. All filters are optional. With `flagged=true`, `since` filters first flag time; otherwise it filters analysis time. Each record includes `session_id`, board and ticket identifiers, harness, `score`, `flagged`, optional `flagged_at`, `analyzed_at`, `sources`, `signals` (the [analysis result](/design/agent-friction): `score`, `flagged`, `components` and signal counts with evidence) and, when stored, `meta_review` with the decision-model verdict. Token, diff-line and wall-second totals are included when available.

### `POST /api/friction`

Records a friction report from a worker: `{"category": "tooling", "minutes": 10, "text": "what happened; what would have helped"}`. `category` is one of `tooling`, `environment`, `permissions`, `spec`, `tests`, `flaky`, `review`, `other`; `text` is required (at most 4000 bytes); `minutes` is optional (0–1440). When the request carries `X-Kanban-Session-ID` (the CLI sends `$KANBAN_SESSION_ID`), the server fills `session_id`, `board_id`, `ticket`, `harness` and `model` from that session; otherwise the body's `session_id`, `board_id` and `ticket` are used. Returns `201` with the stored report:

```json
{"id": 3, "board_id": 7, "session_id": 42, "ticket": "fix-bug", "harness": "codex", "model": "gpt-5.5",
 "category": "tooling", "minutes": 10, "text": "...", "created_at": "2026-12-19T22:00:00Z"}
```

### `GET /api/friction?board_id=<id>&since=<RFC 3339>`

Lists friction reports, newest first. `board_id` limits them to one board; `since` (default: 7 days ago) to those made at or after that time. Bad values return `400`.

### `POST /api/friction/link`

Links one or more friction reports to the ticket meant to fix their cause, or clears the link: `{"ids": [3, 4], "ticket": "fix-bug", "board_id": 7}` or `{"ids": [3], "unlink": true}`. `board_id` is optional and disambiguates a slug that exists on multiple boards (when omitted and all selected reports share a board that has the slug, that board is used; otherwise `409`). Missing report IDs or tickets return `404`; invalid bodies return `400`. Returns `200` with the updated reports, including `fix_board_id` and `fix_ticket` when linked.

### `GET /api/insights?hours=24&board_id=<id>`

Returns a read-only business-insights report from existing local data: board files, database ticket/session rows, local harness usage, and the Errors board. `hours` defaults to `24` and must be an integer from `1` to `2160` (90 days); out-of-range values return `400`. Optional `board_id` limits board-derived metrics (throughput, time, quality, efficiency, workforce) to one board, and `board_ids` takes a comma-separated list to scope them to several boards. With neither filter the report is server-wide across all boards. Spend stays global (machine-wide) and reliability always reads the server-wide Errors board, regardless of the board filter.

`{ "generated_at", "window": { "hours", "since", "until", "board_id", "board_ids", "scope" }, "kpis", "throughput", "spend", "quality", "efficiency", "workforce", "reliability", "decision", "trends", "time", "friction", "cost" }`. `window.scope` is `"server"` for an unfiltered server-wide report or `"boards"` when scoped; a single board also sets `board_id`, while multiple boards set `board_ids`.

**`kpis`** is the five numbers to steer by, ready to draw. [Insights KPIs](/guide/insights-kpis) defines each one and the rules for a verdict.

- `headline`, `lines` and `note` are the sentences at the top. They claim only what the cards' verdicts say. `note` tells since when there are records while the earlier period is incomplete, and is otherwise empty.
- `period` has `since`, `until`, `previous_since`, `compared` (whether the records cover the whole earlier period), `records_since`, `ready_at` (when they will, else `null`), `done_tickets`, `previous_done_tickets`, and the least sample for a verdict (`minimum_per_period`) and a trend point (`minimum_per_point`).
- `cards` are always `cost`, `speed`, `first_pass`, `follow_up` and `friction`, in that order. Each has `id`, `title`, `unit`, `kind` (`usd`, `seconds`, `rate`, `minutes_per_hour`, or `minutes` for a plain sum while work hours are not fully recorded), `lower_is_better`, `value`, `previous`, `target`, `target_met`, `verdict` (`better`, `worse`, `steady` or `too_early`), `direction` (`up`, `down`, `flat`, empty when too early), `change`, `reason`, `ready_at`, `sample`, `previous_sample`, `sample_needed`, `hits` (what a rate counted), `coverage` and `points`.
- `change` compares tickets of the same size and is `null` when too early, so it can differ from `value` against `previous`. It is a fraction of the earlier value; for a rate it is the difference.
- `coverage` is `{ "known", "total", "previous_known", "previous_total", "note" }`: how much of the period the value rests on, and what is missing.
- `points` are `{ "start", "value", "sample" }` per UTC day, or per 7 days for longer windows. `value` is `null` where there is too little to go on.

- `throughput`: `{ "done_tickets", "done_per_hour", "done_tickets_per_day", "landed_commits", "landed_commits_per_day", "done_breakdown" }`. Counts distinct tickets with a ticket history `moved` event into `Done` in the window from the boards' `.board/` files; a ticket moved to `Done` more than once counts once and is bucketed by its first in-window `Done` event. `done_per_hour` is `done_tickets / hours`. Landed commits are parsed from ticket notes recording a landing (`Landed ... onto ...`), counting the bulleted commit SHAs (or the parenthesized tip SHA) current in the window, bucketed by UTC day. Both per-day maps are zero-filled over every UTC day from the window's start day through its end day. `done_breakdown` is an array (never null) of `{ "day_utc", "harness", "observed_model", "count" }` rows splitting the same counted `Done` events by UTC day, worker harness and observed model, sorted by day, harness, then model. `harness` comes from the ticket's `dispatched` history events up to the counted `Done` move, else from the harness recorded on the ticket's session row; a ticket with neither is left out, so the counts can sum to less than `done_tickets`. `observed_model` comes from its persisted worker turns up to the counted `Done` move (never reviewers, requested models or later work). Each dimension is `"Mixed"` when more than one known identity applies; `observed_model` is `"Unknown"` when there are no turns.
- `spend`: `{ "scope", "window_days", "harnesses": [{ "id", "label", "source", "window_days", "tokens", "cost_usd", "percent_only", "weekly_percent", "weekly_resets_at", "session_percent", "session_resets_at", "monthly_percent", "last_seen_at" }] }`. Reuses `internal/usage`: OpenCode's local database/fallback cost and tokens plus cached screen-scraped percentages, Antigravity's local conversation tokens only (its context gauge is not plan quota), Claude Code's cached percentages, and Codex's session (5-hour) and weekly percentages and resets from the newest `rate_limits` snapshot in its recent rollout files (rollout reading only; `/api/usage` also merges the worker screen banner and Antigravity's `agy usage --json` quota). Usage readers take a whole-day window, so `window_days` is `ceil(hours / 24)`. Claude Code and Codex expose no local token counts or cost: their entries have `"percent_only": true` and percentage/reset fields only. Spend is global: `scope` is always `"machine-wide"` and `board_id`/`board_ids` do not scope it. Percent fields are provider quota percentages, distinct from relative token/cost totals.
- `quality`: `{ "director_reviews_since", "landed_tickets", "reviewed_tickets", "not_reviewed_tickets", "first_pass_tickets", "first_pass_rate", "send_backs", "follow_up_tickets", "follow_up_fixed_tickets", "follow_up_rate", "follow_up_open_tickets", "follow_up_open_fixed_tickets", "follow_up_unknown_tickets", "reviewers": [{ "reviewer", "reviews", "send_backs" }], "models": [{ "model", "attribution", "harnesses", ...same counts... }] }`. Covers the tickets that landed in the window; `models` splits them by the model that did the work and its rows add up to the totals.
  - **Review.** A ticket is reviewed when the auto-review or the director recorded a verdict on it before it landed. A review that failed gives no verdict. `first_pass_tickets` were reviewed and never sent back, `first_pass_rate` is their share of `reviewed_tickets` and is omitted when none were reviewed, and `send_backs` counts the verdicts that asked for changes. Director notes are not verdicts: director reviews count from `director_reviews_since`. `reviewers` has the reviewing model, `"director"`, or `""` when the model wasn't recorded.
  - **Follow-up fix.** One later `fix:` commit from another ticket changed at least 5 lines that this ticket's commits had added, within 7 days of its landing. Blank and moved lines, re-indenting, lockfiles, generated files and docs don't count. `follow_up_rate` is `follow_up_fixed_tickets / follow_up_tickets`, over tickets that landed at least 7 days ago. Newer ones are in the `follow_up_open_*` counts, which can still grow. Tickets git can't answer for are in `follow_up_unknown_tickets`.
  - **Model.** `attribution` is `"observed"`, `"requested"` (asked for, never seen answering), `"mixed"` (several models worked on the ticket) or `"unknown"`; `model` is empty for the last two. Unknown models get one row per harness.
- `efficiency`: `{ "landed_tickets", "timeout_tickets", "timeout_rate", "exceptions" }`. Covers tickets with a landing note in the window, one per landed ticket; the count fields are the denominators behind each rate. `timeout_rate` counts landed tickets with an auto-review `error` note saying the reviewer timed out. `exceptions` compares the current 7 days against the previous 28 days regardless of the report window: each entry is `{ "metric", "current", "baseline", "delta", "current_n", "baseline_n", "ticket_slugs" }`, with only metrics whose samples both have at least 10 tickets (a 10 percentage-point change) and `ticket_slugs` naming the current-window tickets behind the measurement (`timeout_rate`: timed-out tickets, `first_pass_rate`: reviewed tickets that were sent back).
- `workforce`: `{ "worker_seconds", "worker_seconds_per_day", "worker_hours", "sessions_started", "sessions_stopped", "harnesses": [{ "id", "label", "used", "limit" }] }`. `worker_seconds` sums the time each session's ticket spent in `Doing` while the session ran, inside the window. The session runs from `started_at` to `stopped_at` (or now while its agent is actually running; stale rows without a stopped stamp contribute nothing). Sessions often stay open, idle, for days after their ticket leaves `Doing`, so that idle time is not counted. A ticket whose history has no `Doing` entry counts nothing; a session whose ticket has no board file counts its whole span; `worker_seconds_per_day` buckets that same overlap by the UTC day it occurred and is zero-filled over every UTC day from the window's start day through its end day, matching `landed_commits_per_day`. Started/stopped count lifecycle timestamps in the window. `harnesses` reports current running workers vs summed `director.harness_limits` caps, before temporary usage limits.
- `reliability`: `{ "scope", "error_board_id", "error_tickets_filed", "error_tickets_closed_as_noise", "error_tickets_noise_total" }`. Reads the server-wide Errors board by identity (the `kind: "errors"` board first, then an ordinary board with slug or name `errors`; no board ID is hard-coded), even when the rest of the report is board-scoped, so `scope` is always `"server-wide"`. `error_tickets_filed` counts tickets created in the window; tickets with a `Noise:` line in their body or board-file notes count as closed as noise (and in `error_tickets_noise_total`). DB-only error tickets record no update timestamp, so a body-only `Noise:` closure is placed in the window by the ticket's filing time.
- `decision`: `{ "scope", "configured_model", "min_reviewed", "calls", "answered", "timeouts", "errors", "applied", "hit_rate", "answered_rate", "latency_p95_ms", "sites": [{ "call_site", "model", "calls", "answered", "timeouts", "errors", "applied", "hit_rate", "answered_rate", "latency_p95_ms", "reviewed", "correct", "wrong", "unsure", "accuracy", "questions": [{ "question_id", "reviewed", "correct", "wrong", "unsure", "accuracy" }] }], "other_models": [...same site shape...], "queue_depth": { "samples", "mean", "max" }, "outcomes": { "skim_calls", "skim_changes_needed", "skim_changes_needed_rate", "wake_calls", "wake_noise", "wake_noise_rate" } }`. Decision-model calls recorded in the window (see [decision calls](/guide/configuration#decision-calls)); `scope` is always `"server-wide"`. `answered` counts calls that answered in time (`Calls - Errors`), `answered_rate` is `answered / calls`, and `timeouts` counts timed-out calls (a subset of `errors`). `applied` counts calls whose answer the call site acted on, and `hit_rate` is `applied / calls`. `latency_p95_ms` is the nearest-rank 95th percentile. Models are never mixed: `sites` holds each call site (`finished_triage`, `error_pretriage`, `notice_attention`, `permission_classification`, `checkin_worker_state`) for `configured_model` (or the latest model per site when none is configured), and `other_models` keeps earlier or non-configured models separate by `(call_site, model)`. `reviewed` is `correct + wrong` from director/user reviews (excluding `unsure`, timeouts, and errors); `accuracy` is `correct / reviewed`, and `min_reviewed` is `10`. `queue_depth` is the director's notice-queue depth when each notice was scored. `outcomes` joins applied answers to what happened next: `skim_calls` are triage answers that chose "skim the diff", and `skim_changes_needed` of them were followed by an `Auto-review (round N): CHANGES NEEDED` note on the same ticket; `wake_calls` are error pre-triage answers that woke the SRE agent, and `wake_noise` of those Errors-board tickets carry a `Noise:` line. Rates and `latency_p95_ms` are omitted when their denominator is zero. Newly recorded calls can lag by the cache window below.
- `trends`: `{ "bucket", "buckets": [{ "start", "days", "landed_tickets", "reviewed_tickets", "first_pass_tickets", "done_tickets", "landed_commits", "worker_seconds" }], "current", "previous" }`. The window's main metrics as a series: `bucket` is `"day"` for windows up to 31 days and `"week"` for longer ones. `buckets` run from the window's start UTC day through its end day; `start` is a bucket's first UTC day and `days` how many days of the window it covers (the last week can be short). `done_tickets`, `landed_commits` and `worker_seconds` re-bucket the matching per-day maps above. Landed tickets follow the `efficiency` rules (bucketed by the latest landing note) and first pass the `quality` ones. `current` and `previous` are `{ "landed_tickets", "reviewed_tickets", "first_pass_tickets" }` for this window and the equal-length window just before it, for period-over-period deltas.
- `time`: `{ "min_group_tickets", "all", "previous", "groups", "hidden_tickets", "unsized_tickets", "unknown_model_tickets", "mixed_model_tickets", "recorded_since": [{ "harness", "since" }] }`. Where Doing → Done time went, over distinct tickets moved to `Done` in the window, so that a slower model, bigger tickets and queueing can be told apart. A ticket's time runs from its first entry into `Doing` (since any earlier `Done`) to its first in-window move to `Done`; tickets that never entered `Doing` are left out.
  - **`all` and `previous`** cover this window and the equal one just before it: `{ "tickets", "median_seconds", "working_tickets", "median_working_seconds", "total_seconds", "parts", "mix": [{ "model", "tickets" }], "sizes": [{ "size", "tickets" }] }`. `mix` and `sizes` say what the overall figures are made of; `model` can be `"several models"` or `"unknown"` and `size` can be `"unsized"`. Medians are `null` with no sample.
  - **`parts`**: `{ "working_seconds", "queued_seconds", "job_seconds", "waiting_seconds", "review_seconds", "unknown_seconds" }`, which add up to `total_seconds`. Every second is in one part. Where records overlap, the first of these takes it: a [job](/guide/job-queue) running, a job queued, a worker turn, waiting for the user's answer or a harness limit, the `Review` column. The rest is `unknown_seconds`; nothing is estimated.
  - **Working time** comes from recorded worker turns, which Codex and OpenCode record themselves and which the [activity reports](#used-by-agent-hooks) give for Claude and Antigravity. `recorded_since` says from when each harness has been recorded; earlier turns are not rebuilt, and a ticket with a Claude or Antigravity work attempt from before then is not in `working_tickets`. A turn at a question or an agy permission prompt counts as `waiting`. `median_working_seconds` covers only the `working_tickets`, those whose every work attempt in the span recorded turns, and is `null` for fewer than `min_group_tickets` of them. Unfinished turns are not counted.
  - **Old tickets.** The server keeps the newest 500 finished jobs. Turns from before the oldest of those can't be told from job waits, so they count as `unknown` and their tickets are not in `working_tickets`.
  - **`groups`** (never null) compares like with like: `{ "board_id", "board", "model", "size", ...the same figures without mix and sizes..., "previous" }`, one per board, model and size (`S`, `M` or `L`, the latest estimate) with at least `min_group_tickets` (5) tickets. `previous` is the same group in the window before, or `null` under 5 tickets. `hidden_tickets` are in smaller groups; unsized tickets and those without a single known model are in none.
- `cost`: `{ "min_group_tickets", "prices_checked", "all", "previous", "groups", "weeks", "agents" }`. What the tickets moved to `Done` in the window, and still there, took over all their attempts and automatic reviews, at public API list prices read on `prices_checked`. The [guide](/guide/model-insights#tokens-and-cost) explains the figures.
  - **`all` and `previous`** cover this window and the equal one just before it: `{ "tickets", "priced_tickets", "unpriced_tickets", "partial_tickets", "unknown_tickets", "median_usd", "total_usd", "reviews_usd", "median_new_tokens" }`. The four kinds of ticket add up to `tickets`. Only `priced_tickets` are in the dollar figures: all their tokens are on record and every model has a price. `partial_tickets` have tokens missing, `unknown_tickets` have none on record, and `unpriced_tickets` ran on a model without a confirmed price. `reviews_usd` is the automatic reviews' part of `total_usd`. `median_new_tokens` leaves out cache reads and covers the unpriced tickets too. Medians are `null` with no sample.
  - **`groups`** (never null): `{ "model", "size", ...the same figures..., "previous" }`. `model` did at least 90% of the work's new tokens, else it is `"several models"`, or `"unknown"`. `size` is `S`, `M`, `L` or `"unsized"`. `previous` is `null` when the window before had fewer than `min_group_tickets` (5) priced tickets in the group.
  - **`weeks`** (never null): `{ "since", ...the same figures..., "sizes": [{ "size", "priced_tickets", "median_usd" }] }`, whole 7-day spans counted back from now over this window and the one before, oldest first, without leading empty weeks.
  - **`agents`**: the totals of [`GET /api/tickets/{id}/usage`](#get-api-tickets-id-usage) for directors and staff agents, who are on no ticket, with `previous` for the window before, or `null` when it began before `recorded_since`.
- `friction`: `{ "min_worker_hours", "recorded_since", "days": [{ "day", "worker_seconds", "worker_hours", "recording", "reports", "minutes", "unestimated_reports", "reports_per_hour", "minutes_per_hour", "categories": [{ "category", ...counts... }] }], "fixes": [{ "board_id", "board", "ticket", "title", "landed_at", "status", "before", "after" }] }`. Worker-hours come strictly from completed recorded worker turns (open turns with unknown end and waiting turns stay uncounted). `recorded_since` is the latest `turn_recording.since` across all harnesses. `recording` is `"before"`, `"partial"`, or `"complete"`; rates are `null` whenever `recording` is not `"complete"` or `worker_seconds` is 0. Reports without minutes are counted in `unestimated_reports`, never as zero. The `days` table follows the requested board scope. Each landed fix includes linked reports from every board and counts worker-hours from all boards regardless of the board scope, so a fix's figures match between scoped and server-wide reports. It compares linked reports created at/before landing (`before`) with recurrences created after landing (`after`). `status` is `"before_recording"` when either period starts before recording, `"too_early"` until both periods have at least `min_worker_hours` (10), `"recurred"` when `after.reports > 0`, or `"no_recurrence"` (displayed as `none linked since`).

Reports are kept by board scope and window length, and built in the background, once for all callers. A report goes stale after about 30 seconds, or when a board file, ticket, or persisted worker turn changes (non-terminal turn progress marks it stale at most once per 30 seconds; a terminal turn does so immediately). A stale report is still returned at once while a new one is built, so an edit shows up in a later request; `generated_at` shows when the returned report was collected.

When there is no report yet, the request waits up to 3 seconds and then returns `503` with `Retry-After: 2` and `{ "error", "status": "preparing" }`. The build carries on if the caller leaves, so ask again until the report is ready.

The endpoint writes nothing. See `kanban insights` in the [CLI reference](/reference/cli#insights).

### `GET` or `PATCH /api/insights/targets`

The targets of the Insights KPIs, for all boards. Both return `{ "targets": { "cost", "speed", "first_pass", "follow_up", "friction" } }`, `null` where none is set. `cost` is in dollars, `speed` in seconds, `first_pass` and `follow_up` are fractions from `0` to `1`, and `friction` is minutes per hour worked. `PATCH` takes the same shape: a number sets a target, `null` removes it, and one left out is kept. Unknown names and values out of range return 400. Only the user may change them; a worker session or the director gets 403.

### Decision call review

Director and user only: requests carrying a worker session ID or any actor other than `user` or `director` return `403`.

- **`GET /api/decisions?site=<site>&model=<model>&unreviewed=true&since=<rfc3339>&limit=<N>`** lists recorded decision-model calls (newest first, up to 500; default `limit` 50), each with `id`, `call_site`, `board_id`, `subject`, `backend`, `model`, `status` (`ok`, `timeout`, or `error`), `latency_ms`, `answer`, `applied`, `applied_action`, `error`, `created_at`, and attached `reviews`. `state` is omitted in list responses.
- **`GET /api/decisions/{id}`** returns one decision call in full, including its bounded redacted `state` text, full answer probabilities, and all recorded `reviews`. Returns `404` if not found.
- **`POST /api/decisions/{id}/review`** records or updates a review for one question in a call. Body: `{ "verdict": "correct" | "wrong" | "unsure", "question"?: "<id>", "expected"?: "<answer>", "note"?: "<text>" }`. When a call has one question, `question` is optional and defaults to that question; multi-question calls require `question`. Reviewing a `timeout` or `error` call returns `409`. Invalid verdicts or unknown questions return `400`, missing calls `404`. Returns `200` with the saved review row.

### `GET /api/boards/{id}/director/brief`, `PUT /api/boards/{id}/director/brief`

Reads or replaces the director's brief, `.board/director.md`. `GET` returns `{ "path", "text", "exists" }`. `PUT` takes `{ "text" }`, writes it with a trailing newline, and returns the same shape. A running director isn't restarted; it reads the brief again when it next looks. `PUT` returns 403 from a worker session or the director.

### `POST /api/boards/{id}/director/send`, `GET /api/boards/{id}/director/log?n=<count>`, `GET /api/boards/{id}/director/screen?lines=<count>`

Like the session routes of the same names, for the director. For Codex, `/log` returns recent assistant messages from the rollout.

### `POST /api/boards/{id}/staff/{name}/send`

Types `{ "text": "..." }` into the named [staff agent](/guide/staff-agents)'s running terminal, as one bracketed paste plus Enter, and returns `204`. Returns `404` when the board has no staff agent with that name, `409` when it isn't running or is showing a permission prompt or dialog (nothing is typed; the director's send does the same), and `400` for empty text.

### `GET /api/boards/{id}/staff/{name}/screen?lines=<count>`, `GET /api/boards/{id}/staff/{name}/log?n=<count>`

Like the session and director routes of the same names, for the named staff agent: `/screen` returns the bottom `lines` (default 60) of its terminal as plain text, rendered through terminal state at the PTY's size, and `/log` returns the last `n` (default 10) conversation turns from its transcript. Both return `404` for an unknown staff name; `/screen` returns `409` when the agent isn't running, while `/log` returns `[]` when there is no transcript yet.

### `GET /ws/boards/{id}/staff/{name}`

Streams the named staff agent's terminal, like `/ws/boards/{id}/director`: text frames carry PTY input and `{"type":"resize","cols":N,"rows":M}` controls resize, binary frames carry output, and recent output is replayed on attach. Returns `404` for an unknown staff name and `409` when the agent isn't running.

### `GET /ws/boards/{id}/director`, `GET /ws/boards/{id}/shell`

`/director` is the director agent's terminal, like a session's PTY socket, and needs the director running. `/shell` is a plain shell at the board's checkout (its repo root, or `project_dir` for a project board), with its own sandbox built from the board's `[sandbox]` config like a ticket session's shell: the checkout and the repo's `.git` are writable, the usual home binds and `[sandbox]` binds/env/`nix_develop` apply, and `[sandbox] enabled = false` runs it on the host. It sets `KANBAN_BOARD_ID` and `KANBAN_API_URL` but not `KANBAN_SESSION_ID`. The shell is brokered per board independently of the director agent (starting, pausing or stopping the director doesn't close it), and stays alive across WebSocket reconnects with recent output replayed until it exits or the server stops.

### `GET /api/inbox`

Lists the unanswered questions of every board, oldest first: `[{ "board_id", "project_label", "slug", "title", "column", "question", "options", "recommended", "asked" }]`. `project_label` is the board's project name, extended with as many parent folder names as two boards need to stay distinct (for example `work/api` and `home/api`); unique names stay as they are. A slug is only unique within a board, so identify a question by `board_id` and `slug`, and answer it on that board. Boards that keep no `.board/` files, or whose files can't be read, are left out; boards sharing one directory are listed once.

### `GET /api/boards/{id}/inbox`

The same, for one board. It answers 404 for a board that keeps no `.board/` files.

### `POST /api/boards/{id}/files/{slug}/answer`, `POST /api/boards/{id}/files/{slug}/note`, `POST /api/boards/{id}/files/{slug}/ask`

Answering as the user also returns `"director_notified"`: `false` means the answer was saved but no director is running (or none takes notices) to be told. `true` means the notice was queued, not that the director has read it.

Answers a ticket's open question, adds a note, or asks the user a question, in the board's `.board/` files: `{ "text", "as" }`, where `as` names the writer for the history (default `user`). A note may add `"on"` (one of the ticket's attachment paths) with `"x"` and `"y"` between 0 and 1 to pin it. A question may add `"options": ["..."]`. Each returns the ticket with its `slug`.

For a `Review:` note from `director` without a worker session header, the server records the ticket branch’s full commit ID as `reviewed_sha` when it can resolve the branch. Legacy notes without this field remain visible but cannot authorize landing.

### `POST /api/boards/{id}/files/{slug}/dismiss`, `POST /api/boards/{id}/files/{slug}/withdraw`

Both close a ticket's open question without answering it: `{ "reason", "as" }`, both optional. `needs_user` is removed, and the history gets a `dismissed` or `withdrawn` event with the question in `from` and the reason in `to`. Each returns the ticket, and fails when there's no open question. Neither touches an agent's own permission prompt.

`/dismiss` is the user's: requests from a worker session, a director or staff agent, or an agent actor return `403`. The director is sent `[kanban] question dismissed on <slug> (question: ...)`, followed by `reason: ...` when one was given, and `"director_notified"` reports it as for `answer`.

`/withdraw` is for a question settled some other way. A request from a worker session may only withdraw its own ticket's question (otherwise `403`) and is recorded as `worker`. It sends no notice.

### `POST /api/boards/{id}/files/{slug}/attach`

Attaches a file to the ticket: `{ "path", "kind", "caption", "group", "as" }`. `path` must be absolute and name a regular file beneath the board's repo, its `worktree_root`, the server's worktrees directory, or its attachment store. Files are opened through `os.OpenRoot` (with `O_NONBLOCK` so FIFOs never block) to prevent check-then-open gaps; escaping symlinks, secret locations (`.ssh`, `.gnupg`, `.aws`, `.kube`, `.netrc`, `secrets.key`, `.env`), and any path outside those roots (including elsewhere in `<data dir>`) return `403` naming the allowed folders. Non-regular files and missing paths return `400`. An image or video clip (`.mp4`, `.webm`) up to 25 MiB is copied into `<data dir>/attachments/<board id>/<slug>/`; the attachment's `path` is the copy and `source` the original. Video clips over 25 MiB return `413` with the size limit. Attaching the same `path` or `source` again replaces its entry. Returns the ticket with response-only `attached` (`{ "index", "path", "size" }`) and `attachment_status` (`[{ "exists", "size" }]`).

### `POST /api/boards/{id}/files/{slug}/attach/upload`

Uploads raw image or video bytes directly into `<data dir>/attachments/<board id>/<slug>/` and attaches the stored copy to the ticket, without the server opening any client-supplied host path. Used by the CLI inside sandboxed worker sessions whose private `--tmpfs /tmp`, agent scratch folders, or ticket shared scratch folders (`~/.cache/<project>/scratch/<slug>/` and `~/.cache/<project>/scratch/<ticket-id>/`) are uploaded directly. When `X-Kanban-Session-ID` is sent, the session must own the ticket on this board (otherwise `403`). Accepts `Content-Type` `image/png`, `image/jpeg`, `image/webp`, `image/gif`, `video/mp4`, `video/webm` or `application/octet-stream` (CORS-simple and JSON types return `415`) up to 25 MiB (larger bodies return `413`). Query parameters: required `name` (bare image or video filename, no separators or `..`), optional `source` (informational original path, at most 4096 bytes), `kind`, `caption`, `group`, `as`. Empty bodies, unsupported names and invalid filenames return `400`. Returns the ticket with response-only `attached` (`{ "index", "path", "size" }`) and `attachment_status` (`[{ "exists", "size" }]`).

### `POST /api/boards/{id}/files/{slug}/detach`

Removes the attachment at `{ "index": <n>, "as" }` and records a `detached` history event with the removed path in `from`. The file itself is kept. A missing or out-of-range `index` returns `400`. Returns the ticket.

### `POST /api/boards/{id}/files/{slug}/move`

Moves a ticket to a column, at the bottom or just above another ticket: `{ "column", "before", "as" }`. Returns the ticket. Moving a ticket out of `Untriaged` as an agent actor returns `403`; the user may move it, and the director may after the user has answered the ticket's question.

### `POST /api/boards/{id}/files/{slug}/labels`

Replaces a ticket's labels: `{ "labels": ["bug", "performance"], "as": "user" }`. Labels are trimmed and de-duplicated. Returns the ticket.

### `POST /api/boards/{id}/files/{slug}/edit`

Corrects selected fields of an existing ticket in place: `{ "title", "body", "lane", "difficulty", "as" }`. Omitted fields are left unchanged; an explicit empty `"body"` or `"lane"` clears it, and `"title"` must be non-empty. Its slug, notes and attachments stay, and the history records an `edited` event with the changed fields (and an `estimated` event when `difficulty` changes). Requests from a worker session or the `worker` actor return `403`. Missing tickets return `404`; invalid input or no fields returns `400`. Returns the ticket.

### `POST /api/boards/{id}/files/{slug}/difficulty`

Sets a ticket's difficulty estimate: `{ "difficulty": "S" | "M" | "L", "as": "director" }`. Another value returns `400`. Returns the ticket, whose `difficulty` is empty until it is estimated.

### `POST /api/boards/{id}/files/{slug}/verdict`

Records the director's review verdict on the ticket branch's current commit and writes its `Review:` note: `{ "verdict": "approve" | "changes", "reason", "text" }`. `changes` needs a `text` and a `reason`: `bug`, `missed-requirement`, `tests`, `docs`, `rebase`, `look` or `environment`. Requests from a worker session, or from an actor other than the director, return `403`. Returns the ticket.

### `POST /api/boards/{id}/files`

Adds a ticket to the board's `.board/` files: `{ "title", "column", "lane", "body", "parent", "labels", "difficulty", "as" }`. Only `title` is required. Without `column`, agent tickets default to `Untriaged` when the board has that column, while user tickets keep the default non-Untriaged column (Backlog when `Untriaged` is first). The response includes `reporter` and normalized `labels`. Its slug comes from the title. Returns `201` and the ticket.

`kanban files` uses these routes when it can't write `.board/` itself. Inside a session, `files note` and `files answer` always use them, because a worker's worktree holds only its branch's copy of `.board/`. Otherwise, `files new`, `difficulty`, `move`, `note`, `ask` and `answer` use them when they can't take the board's lock or write its files, as in a sandbox that mounts `.board/` read-only.

### `POST /api/boards/{id}/tickets/{slug}/land`

Linearly rebases a ticket's branch (`kanban/<project>/<slug>`, or the session's branch) onto the board's base branch in a temporary worktree on the host, then fast-forwards the base branch without creating merge commits, pushing, or force-updating.

Body (all optional): `{ "dry_run": false, "move_to_done": false, "branch": "" }`. `dry_run=true` and `move_to_done=true` are also accepted as query parameters.

Returns `200` with `{ "branch", "base_branch", "previous_sha", "source_sha", "master_sha", "commits": [{ "sha", "short", "subject" }], "dry_run", "moved_to_done", "removed_worktree", "warnings" }`. `source_sha` is the ticket branch tip that was rebased and landed. When `move_to_done` is true (and not a dry run), appends a note listing the landed commits and moves the ticket to `Done`; on success it also stops the ticket's session, removes the session's worktree and branch, and sets `worktree_cleaned_at` on the kept session row. `removed_worktree` names the path that was removed. Before removing it, any ticket attachment pointing inside the worktree is copied into the attachment store and repointed (a `repointed` history event); `POST /api/worktrees/prune` and session deletion do the same. Removal is skipped with a string in `warnings` when the session is busy (`starting`, `working`, `awaiting_perm`, or `reviewing`, read fresh right before cleanup and named in the warning; an `idle` session at its prompt is stopped and removed even with its agent and sandbox alive), when the worktree has uncommitted changes, untracked files or [ignored files that would be lost](/reference/cli#ignored-files), when the branch or worktree `HEAD` moved away from `source_sha` after landing started, or when the branch has commits not patch-equivalent in the base branch (`git cherry`). A branch and clean worktree `HEAD` both still pointing at the landed `source_sha` count as landed even if rebasing onto changed surrounding lines changed its patch id; only the commit this landing replayed is treated that way. A removal failure also only adds a warning: the land itself still returns `200`.

- Returns `403` if called from a worker session (`X-Kanban-Session-ID` set) or by an actor other than `director` or `user`.
- Returns `409` on rebase conflict (`{ "error", "conflicts": ["..."] }`), dirty main checkout on touched files, `core.worktree` set in the repository's shared git config, when the branch has no commits ahead of the base branch, or (not on a dry run) when the ticket's session ran a harness listed in `director.review_required_for` and the ticket lacks a director `Review:` note matching the selected branch tip or that tip changes during replay.
- Returns `500` with Git's diagnostic in `{ "error" }` if the rebase fails without merge conflicts. SSH signing errors include a hint to check the agent with `ssh-add -l`.

In all failure cases, the base branch and checkout are left untouched and the temporary worktree is removed.

### `POST /api/boards/{id}/tickets/{slug}/check`

Prepares a detached temporary worktree outside the repo containing the ticket's branch (and any `with` branches stacked linearly on top) rebased onto the board's base branch, then submits the board's `director.check` command(s) from `.board/board.json` to the job queue. The temporary worktree is removed once the job finishes, fails, times out, is canceled, or after a server restart.

Body (all optional): `{ "with": ["other-slug"], "branch": "", "timeout_sec": 0 }`.

Returns `201` with `{ "job", "branch", "base_branch", "base_sha", "source_sha", "commit_sha", "with", "with_branches", "commits", "commands" }`. The client waits on `/api/jobs/{id}/wait` and parses the full job log from `/api/jobs/{id}/log`.

- Returns `400` if `director.check` is unset in `.board/board.json`, if a slug is invalid, or if `timeout_sec` is negative or over the job limit.
- Returns `403` if called from a worker session, by an actor other than `director` or `user`, or by a director whose `director.forbid` includes `"jobs"`.
- Returns `404` if the board or a requested branch does not exist.
- Returns `409` on rebase conflict (`{ "error", "conflicts": ["..."] }`) or when a branch has no commits ahead of the base branch.
- Returns `429` if a director call exceeds `director.max_jobs_per_hour`.
- Returns `503` if the job queue is unavailable.

### `POST /api/worktrees/prune`

Removes worktrees and branches for sessions whose ticket is in `Done` or archived, plus (when `idle_days > 0`) stopped/error sessions idle for at least that many days (measured from the newest of the session's recorded timestamps and any file mtime under the worktree, failing safe if activity cannot be read), and whose checked-out worktree HEAD branch is fully merged into the base branch (patch-equivalent via `git cherry`), or whose recorded branch is merged when the worktree is absent, plus orphan paths under each board's `worktree_root` that no session references; afterwards it runs `git worktree prune` for the repo. It removes the HEAD branch and keeps the session's original branch when that branch has commits not contained in the base or HEAD branch, warning about the kept branch. An orphan worktree is removed only when it is registered as a worktree of that board's repo and its branch is not `<prefix>/<slug>` for a ticket not in `Done`. An orphan plain directory is removed only when empty; anything else under the root is kept with a reason (`not a worktree of <repo>`), and paths with any modification in the last 10 minutes are skipped so a starting session isn't raced. For a `Done` ticket with no active session whose branch is not merged, only the folder is removed and the branch is kept (`keep_branch: true`); opening or starting the session recreates it. A `Done` ticket's worktree holding [ignored files that would be lost](/reference/cli#ignored-files) is kept. Worktrees with uncommitted changes or untracked files, and unmerged ones outside `Done`, are kept with a warning; unmerged branches are never deleted. Removal uses `git worktree remove` without `--force` and adds a ticket note naming the branch and head commit. Tickets not in `Done` or archived are only considered with `idle_days`.

Body: `{ "board": <id or slug>, "dry_run": false, "idle_days": 0 }`; all are optional (`board` limits the run to one board, default all; `dry_run`, `board` and `idle_days` are also accepted as query parameters; `idle_days` must be an integer from 0 to 3650). Returns `200` with `{ "dry_run", "entries": [{ "path", "size", "action", "reason", "kind", "board_id", "session_id", "branch", "removed", "keep_branch" }], "pruned_repos", "warnings", "freed_bytes" }`. `freed_bytes` totals the sizes of the `remove` entries. `size` is bytes; `action` is `"remove"` or `"keep"`; dry-run removes nothing. Only the board's director or user may call it; worker sessions and other actors receive `403`.

A note also takes `on`, `x` and `y` to pin it to a point on a picture. `on` must match one of the ticket's attachment paths, and `x` and `y` are both required, each from 0 to 1. See [Stills](/guide/board-files#stills).

### `GET /api/worktrees/report`

Read-only lifecycle report: same authorization and query parameters as prune (`board`, `idle_days`), always returns the dry-run result (`dry_run: true`) without removing anything. Lists Done, archived and idle worktrees plus orphan paths with each path's size, action prune would take, and reason, including folders that would be removed with their branch kept, and `freed_bytes`.

### `GET /api/boards/{id}/files`

Lists the board's `.board/` tickets and any broken ticket files as `{ "tickets", "problems" }`; `?all=1` includes archived tickets. Query filters `column`, `lane`, `label` (repeatable/comma-separated), `reporter` (`user`, `agent` or an actor name) and `inbox=1` narrow the list like `kanban files list`. `summary=1` omits each ticket's `body`, `notes` and `history` for callers that only need a listing row; the default response keeps them. If `.board/board.json`, `.board/tickets/` or the whole directory is missing, the server first re-exports the missing mirror from the database without removing any database ticket, column or lane. The other `.board/` read routes restore a missing mirror the same way.

### `GET /api/boards/{id}/files/{slug}`

Returns the ticket's `.board/` file with its `slug`, database `id`, `active_session_id` when one exists, and response-only `attachment_status` (`[{ "exists", "size" }]`, indexed like `attachments`): notes, attachments, `needs_user` and history included. See [Ticket files](/guide/board-files#ticket-files).

### `GET /api/boards/{id}/files/{slug}/attachments/{n}[?w=<px>&v=<hash>&thumb=1]`

Serves the bytes of the ticket's attachment at index `n` with byte-range support (`Accept-Ranges: bytes`, `206 Partial Content`). Only regular files ending in `.png`, `.jpg`, `.jpeg`, `.webp`, `.gif`, `.mp4` or `.webm` are served; others return `403`. Video clips set `video/mp4` / `video/webm` and skip the thumbnail decoder even when `w` is supplied. For images (including plain WebP and animated GIF/WebP, decoded from their first frame), when `w` is given (a positive integer; non-numeric or `<= 0` returns `400`), the server snaps up to the smallest fixed bucket (`160`, `320`, `640`, `960`, `1280`) and serves a cached downscaled thumbnail without upscaling. When `v` matches the file's current content `hash` and either no `w` was requested or a thumbnail was served, the response uses `private, max-age=31536000, immutable`; any `w` fallback to the original always uses `private, max-age=60`. When `thumb=1` is set and thumbnail generation fails on a file larger than 256 KiB, the server returns `422` with `private, max-age=60` instead of sending the full original.

### `DELETE /api/boards/{id}/files/{slug}/attachments/{n}[?as=<actor>]`

Removes the ticket's attachment at index `n`, as `detach` does (a `detached` history event naming the actor from `as`, else `X-Kanban-Actor`, else `worker` in a session or `user`), and then deletes the file when it is a copy in this board's attachment store (`<data dir>/attachments/<board id>/`) that no other attachment on the board names. A file anywhere else, such as the repo, a worktree or the attachment's `source`, and any symlink, are left alone. It has the same permissions as `attach` and `detach`. A non-numeric or negative `n` returns `400`; an unknown ticket or out-of-range `n` returns `404`. Returns the ticket. The **Progress** view's delete button uses it.

### `GET /api/boards/{id}/progress?caption=<caption>`

Lists the captioned image and video attachments across the board's tickets, archived ones included, oldest first: `[{ "slug", "title", "index", "caption", "group", "added", "width", "height", "hash", "media", "no_thumb" }]`. `index` is the attachment's index for the route above; `width`, `height` and `hash` (content token for `?v=`) are omitted when unavailable. `media` is `"video"` for `.mp4`/`.webm` clips, `"animated"` for animated GIF/WebP clips, and omitted for stills. `no_thumb` is `true` when thumbnail generation is known to fail so tiles can render a placeholder without downloading the original. `caption` keeps only those with that caption, ignoring case. Attachments whose file no longer exists are left out; the ticket still lists them.

### `GET /api/boards/{id}/research`

Lists the board's markdown research reports in `.board/research/*.md`, newest first: `[{ "slug", "title", "updated_at", "bytes" }]`. A report's first line is its title (a leading `#` is stripped; an empty title falls back to the slug). Files whose names are not valid slugs (`^[a-z0-9][a-z0-9-]*$`) are ignored. Returns `[]` when `.board/research/` doesn't exist.

### `GET /api/boards/{id}/research/{slug}`

Returns one research report: `{ "slug", "title", "updated_at", "markdown" }`. The slug must match `^[a-z0-9][a-z0-9-]*$`; an invalid slug returns `400` and a missing report returns `404`. Reports are read-only through the API.

### `GET /api/jobs/{id}/outputs/{n}`

Serves the job's output at index `n` of its `outputs`, with the same image/video rule as attachments.

The routes in this section answer 404 for a board that keeps no `.board/` files. Ticket and research slugs in `/{slug}` routes must match `^[a-z0-9][a-z0-9-]*$`; an invalid slug returns 400.

### `GET /api/disk`

The [disk report](/guide/disk): `{ "dry_run": true, "items": [{ "path", "size", "modified", "made_by", "clearable", "reason", "rebuild_cost", "costly", "removed" }], "freed_bytes": 0, "free_bytes", "warnings", "blocked", "notice" }`, biggest first. Sizes are bytes. `costly` is true when `rebuild_cost >= 8`, which `--until` leaves alone unless named. `notice` is present when no board declares a place or declared places await the user's approval, and says what to run; there is no route that approves them. `blocked` is present when a [process can't be inspected](/guide/disk#processes-that-can-t-be-inspected): one line naming all of them.

### `POST /api/disk/clear`

Body: either `{ "items": ["/absolute/path"] }` or `{ "until_gb": 40 }` (not both, else `400`), plus optional `dry_run`. Returns the same shape, listing each item considered; a protected item has `clearable: false` and a `reason`, and the request still returns `200`. `until_gb` skips items with `rebuild_cost >= 8`; if the target is not reached, they are returned with `clearable: false`, `costly: true`, and a `reason` alongside a warning. Naming an item still clears it. What may go is decided by the server from the [approved places and protections](/guide/disk#what-is-never-cleared); no field overrides them. Only the board's director or the user may call it; worker sessions and other actors receive `403`.

## Push notifications

See [Mobile](/guide/mobile#notifications). A subscription is one browser's registration with its push service, identified by its `endpoint` URL.

### `GET /api/push/vapid-key`

Returns `{ "public_key": "<base64url>" }`, the key a browser passes to `pushManager.subscribe` as `applicationServerKey`. The server generates the key pair on first use and keeps it in its database.

### `PUT /api/push/subscription`

Saves a subscription, or replaces the one with the same `endpoint`. The body is the browser's `PushSubscription.toJSON()` plus the events to notify for:

```json
{
  "endpoint": "https://fcm.googleapis.com/fcm/send/...",
  "keys": { "p256dh": "...", "auth": "..." },
  "events": ["awaiting_perm", "finished", "error"]
}
```

`endpoint` must be an `https` URL of at most 2048 characters, and `keys` must be the browser's own subscription keys. `events` can contain `awaiting_perm`, `finished`, and `error`. Returns `{ "endpoint", "events" }`.

The server keeps at most 50 subscriptions. A new one past that returns `409`; updating an existing one still works.

When sending, the server only connects to public addresses and doesn't follow redirects, so an endpoint that points into the server's own network is never contacted.

### `DELETE /api/push/subscription`

Removes a subscription. Body: `{ "endpoint": "<url>" }`. Returns `204`, also when the subscription doesn't exist.

The server also removes a subscription when its push service reports it as gone.

### `POST /api/push/test`

Sends a test notification to one subscription. Body: `{ "endpoint": "<url>" }`. Returns `204`, `404` if the subscription isn't saved, `410` if the push service reports it as gone (the server has removed it, and the browser must subscribe again), or `502` with the push service's answer if it refused the message for another reason.

## Config

Reads and writes the [configuration](/guide/configuration) files. `global` is your user config and `local` is a board's project file (`.kanban.toml` or `.config/kanban/config.toml`). `board` accepts a board ID or slug. A local write returns `422` when that file is a symlink that resolves outside the repo, or when it sets a key read only from the user config (`server.allowed_hosts`, `worktrees.root`, `plans.dir`, `agents.bin_dir`). Keys use dots, such as `sync.allow_rebase`.

### `GET /api/config?scope=<scope>&board=<id>`

`scope` is `effective` (the default), `local`, or `global`. `board` is required for `local`.

Returns `{ "scope", "board", "entries": [{ "key", "value", "source", "writable" }] }`. The `effective` view lists every key with its merged value and where it came from (`local`, `global`, or `default`). It also lists server settings such as `data_dir` with source `runtime`, which can't be changed here. `local` and `global` list only the keys set in that file.

### `PATCH /api/config`

Body: `{ "scope", "board", "set": { "<key>": <value> }, "unset": ["<key>"] }`.

Values are JSON matching the key's type: an array for `sandbox.binds`, an object for `sandbox.env`, and so on. You can set a single variable with `sandbox.env.<NAME>`. Returns the updated view.

Errors:

- `400` for an unknown key, a wrong type, or a missing `board` on a `local` write.
- `403` for a worker session or non-user actor (`X-Kanban-Session-ID` / `X-Kanban-Actor`) changing `global` scope or any of `sandbox.*`, `agents.bin_dir`, `plans.dir`, `worktrees.root`.
- `409` when `worktrees.root` is fixed by `--worktrees-dir`.
- `422` when the board has no repo on disk, or a `local` write targets a user-file-only key (`server.allowed_hosts`, `worktrees.root`, `plans.dir`, `agents.bin_dir`).

Writes rewrite the whole file, dropping comments.

## Server

| Endpoint                     | Description |
| ---------------------------- | ----------- |
| `GET /api/health`            | `200 {"status":"ok"}` when the database is reachable, `503` otherwise. |
| `GET /api/version`           | `{ "version": "...", "commit": "...", "api_version": <n> }`. `api_version` is the [API version](/guide/api-versions); older servers omit it. |
| `GET /api/server/version`    | Running version/commit and `api_version`, plus the last deploy metadata (`previous_commit`, `deployed_at`, `deployed_by`, `bin_path`, `has_prev`, `action`). |
| `POST /api/server/deploy`    | Builds `master` (or `{ "ref": "..." }`) with the web UI embedded, smoke-tests on a spare loopback port, atomically swaps `$KANBAN_SERVER_BIN` (saving `.prev`), responds with `{ "old_commit", "new_commit", "restarting", ... }`, and exits non-zero (75) so systemd restarts it. Pass `{ "dry_run": true }` to build and smoke-test only. Director or user only; worker sessions get `403`. |
| `POST /api/server/rollback`  | Atomically restores `<bin>.prev` over `$KANBAN_SERVER_BIN`, records the rollback in `deploy.json`, responds with old/new commits, and exits non-zero (75) so systemd restarts it. Returns `409` if no `.prev` binary exists. Director or user only; worker sessions get `403`. |
| `GET /api/fs/check?path=<p>` | `{ "state": "git" \| "not_git" \| "unknown" }`. `unknown` means kanban can't see the path. |
| `POST /api/errors`           | Used by the web UI to report frontend errors. |
