# Configuration

Kanban reads settings from two TOML files that share the same schema:

- **Project**: `<repo>/.kanban.toml` or `<repo>/.config/kanban/config.toml`, checked into the repo. It applies to every ticket on that repo's boards.
- **User**: `~/.config/kanban/config.toml` (or `$XDG_CONFIG_HOME/kanban/config.toml`). It holds your personal settings across all repos.

Both are optional. When both set a key, the user file wins. On a [monorepo](./monorepos) board, a project file in the subproject sits between the two. It overrides the repo root's file and is overridden by yours.

Some host settings are read from your user file only: `[server].allowed_hosts`, `[agents].bin_dir`, `[worktrees].root`, `[plans].dir`, and `[disk]`. They are ignored in a project file, and a local config write (`kanban config set --local` or `PATCH /api/config` with `scope: "local"`) for them returns `422`.

To use a different user file, pass `kanban serve --config <path>` or set `$KANBAN_CONFIG`.

### Keeping the project file out of the repo root

If a repo keeps its dotfiles under `.config/`, put the project file at `.config/kanban/config.toml`. When both locations exist, `.kanban.toml` is used. `kanban config set --local` edits whichever file exists. If neither exists, it creates `.config/kanban/config.toml` when the repo already has a `.config/` directory, and `.kanban.toml` otherwise.

With [undot](https://github.com/jmelahman/undot), add `nolink kanban` to `.config/undot.conf` so undot doesn't link `.config/kanban/` back into the root. Kanban reads that path directly. A `.kanban.toml` that `undot migrate` moved to `.config/.kanban.toml` also works through its root symlink, and kanban edits the linked file without replacing the link.

A project file that is a symlink must resolve to a path inside the repo. Kanban ignores one that points outside the repo, and refuses to write through it, because the repo's contents decide where the link goes.

## Example

Every key is shown below with its default unless noted.

```toml
[board]
default = "kanban"            # board for CLI commands that aren't given one (unset by default)

[server]
allowed_hosts = ["kanban.example.com"]  # extra Host names accepted besides loopback (none by default)

[harness]
id = "claude"                 # default agent: "claude", "agy", "opencode" or "codex"
opencode_model = "opencode-go/deepseek-v4.1-flash"  # model OpenCode workers run (this is the default)
# agy_worker_model = ""        # model Antigravity workers run (unset: uses the agy CLI default)
# codex_worker_model = ""      # model Codex workers run (unset: falls back to codex_model, then Codex's ~/.codex/config.toml default)
# codex_director_model = ""    # model a Codex director runs (unset: falls back to codex_model, then Codex's ~/.codex/config.toml default)
# codex_model = ""             # legacy shared fallback for both Codex roles

[agents]
bin_dir = "~/.local/share/kanban/agents/bin"  # pinned agent CLIs dir (user config only; unset falls back to PATH)

[worktrees]
root = "/path/to/worktrees"   # where new worktrees go (user config only; unset by default)

[branches]
prefix = "kanban/<board-slug>" # ticket branches are named <prefix>/<ticket-slug>

[plans]
dir = "~/.claude/plans"       # directory shown in the ticket's "plans" tab (user config only)

[sync]
allow_rebase = true
allow_merge  = true

[merge]
allow_merge_commit = true
allow_squash       = true
allow_rebase       = false
default_strategy   = "squash" # unset by default
ai_commit_message  = false

[git]
sign_commits = false

[disk]
warn_free_gb = 20             # warn when the data filesystem has less free than this
warn_free_percent = 5         # or this percent of its total size, whichever is smaller

[sandbox]
enabled     = true                     # false runs sessions straight on the host
profile     = "default"                # "default" or "restricted" (opt-in isolated state home)
nix_develop = ".#default"              # run every session process in this devShell (unset by default)
binds       = ["~/.cache/myproject"]   # extra read-write paths (none by default)
ro_binds    = ["/srv/datasets"]        # extra paths bound read-only (none by default)
inherit_env = []                       # extra server env names to pass through (user config only)

[sandbox.env]
RUST_LOG = "info"

[[task]]
label          = "Start Frontend"
container_port = 3000
```

Two more sections are mainly for people working on kanban itself: `[errors]` files server errors as tickets on a board (`enabled`, `board_name`, `notify_staff`, `notify_board`), and `[dev_toolbar]` (`enabled`) is still read by the server but no longer shows anything in the web app. Both are off by default. Tickets filed for frontend errors show original source locations (`src/components/Foo.tsx:12:3`) when the server was built with the frontend embedded; frames from a tab still running an older build stay as the browser reported them. It also watches API routes: repeated slow responses (default 3 over 5 seconds within 15 minutes; over 30 seconds and 5 requests for session start/restart and director start routes such as `POST /api/boards/{id}/run`) or clients abandoning requests after waiting at least 2 seconds file an error ticket for the route pattern with count, typical/worst time, first seen and server commit, and append a recovery note only after a 15-minute quiet window with at least one normal response. Quick cancellations are ignored. Long-lived streams, websockets, log follow, deploy/land/merge/prune routes are exempt. The native Linux client reports failed page loads to `POST /api/errors` with only the route and a bounded reason, deduplicated and rate limited client-side.

### Error alerts to a staff agent

`[errors]` can hand new error reports to a long-running staff agent such as an
SRE (see [SRE error alerts](/guide/staff-agents#sre-error-alerts)):

```toml
[errors]
enabled = true
board_name = "Errors"
notify_staff = "sre"
notify_board = "agentic-kanban"
```

- `notify_staff` names the staff agent to alert (empty, the default, turns
  alerts off). Configure the agent's `director.staff` entry and `brief_file`
  in the `notify_board` board's `board.json`.
- `notify_board` names the board that runs that staff agent, as a board id,
  slug or name. Leave it empty to send to the errors board itself; because
  the errors board is database-only (no `.board/` files), an ordinary repo
  board such as `agentic-kanban` is the usual target.
- Alerts are delivered asynchronously and rate-limited per agent to one
  message per **5 minutes**. Inside that window, updates (including repeats
  of one ticket and a storm of distinct new tickets) are coalesced into one
  counted message instead of flooding the agent. Repeats for a ticket already
  in `Investigating` are dropped, and an `Investigating` ticket stays there on
  recurrence. Delivery is best-effort to the agent's running session; the
  error ticket on the Errors board remains the system of record.

### Decision models (advisory scoring)

An optional external decision model can score advisory call sites: SRE
error pre-triage, finished-work triage, pending-notice attention ranking
(finished notices reuse their triage urgency as the attention score),
permission pre-classification, and stuck-worker hints in director check-ins.
No model is loaded into the kanban process — both backends are HTTP services.
Configure the shared backend in `[decision]`:

```toml
[decision]
backend = "kev"                                             # "kev", "clef", or empty (off)
endpoint = "http://127.0.0.1:8085/v1/systemone"            # kev only
# account_id = "your-cloudflare-account-id"                 # clef only
model = "kev-4b"                                            # model label for kev; "clef" or "clef-flash" for clef
timeout = "30s"                                             # default per-call limit (default "30s")
finished_timeout = "30s"                                    # finished-work triage override (default: timeout)
error_timeout = "30s"                                       # SRE error pre-triage override (default: timeout)
checkin_timeout = "30s"                                     # per-worker check-in override (default: timeout)
checkin_total_timeout = "2m"                                # cap for a whole check-in run (default "2m")
sre_threshold = 0.7                                         # SRE call site only (default 0.7)
checkin_progressing_threshold = 0.8                         # director check-ins only (default 0.8)
permission_threshold = 0.8                                  # permission classifier (kev only)
capacity_alerts_enabled = true                              # idle-capacity and queue stall notices
idle_capacity_cooldown = "30m"                               # per-board finish notice interval
ready_stall_after = "10m"                                    # queued work not starting
```

- `backend` chooses a backend; unset or empty turns decision models off, and
  every call site keeps its existing behavior with no outbound request, so
  private content is handled locally by default. `kev` is the local option;
  `clef` is the explicit hosted opt-in. The model is never loaded into the
  kanban process — both backends are HTTP services. Before either backend
  sends state, `internal/systemone` redacts credentials centrally and truncates
  the state to about 4 KB; the payload fields per call site are listed under
  [decision-model outbound fields](#decision-model-outbound-fields).
- `kev` posts to a local service exposing kev-go's `POST /v1/systemone`
  handler. `endpoint` must point at it (for example
  `http://127.0.0.1:8085/v1/systemone`). Run the service separately; kanban
  does not start it. Set `model` (for example `"kev-4b"`) so recorded calls and
  Insights keep models separate when you swap the model behind the endpoint; if
  `model` is unset, kanban records any `model` returned by the service. Because
  Kev answers one request at a time, kanban queues requests through a shared
  priority gate (interactive calls ahead of background check-ins) and starts
  each call's timeout after it gets the slot so waiting in the queue does not
  make later calls fail needlessly.
- `clef` posts to Cloudflare Workers AI's hosted `@cf/cloudflare/clef` model
  using `account_id` and `model` (`clef` or `clef-flash`). The API token is
  read from the **`KANBAN_CLEF_TOKEN`** environment variable, never from the
  config file and never logged. **Choosing `clef` sends error text,
  finished-work summaries, ticket titles/slugs, diffstat file paths, and
  pending-notice state to Cloudflare. Finished-work triage sends the ticket
  title and slug, worker harness id, auto-review state and detail, diffstat by
  file category, commit count, ticket age, waiting-on-user / failed-checks /
  security-relevant-path signals, and the worker summary. Pending-notice
  attention sends the notice kind (`finished` or `waiting`), ticket title and
  slug, worker harness id, waiting-on-user flag, any existing triage tag, and
  the sanitized one-line notice with its session id and worker summary.
  Stuck-worker hints send the last 40 lines of a long-running worker's
  terminal screen, its ticket slug, column and harness id, and how long it
  has worked and gone without output.**
  Cloudflare describes clef as zero data retention and priced at
  $0.24 per million input tokens. Leave the backend unset (or use the local
  `kev` endpoint) if that content must not leave the machine.
- **SRE error pre-triage:** before an immediate new-error alert wakes the
  staff agent, the hook renders a compact state (error message, source,
  occurrence count, first-seen context) and asks whether to "wake the SRE
  agent" or "batch as low-signal noise". If the probability of waking is
  **below** `sre_threshold`, the error goes into the existing batch/digest
  path instead of an immediate alert. A batch choice without an explicit
  wake probability still triggers the immediate alert.
- **Finished-work triage:** when a worker finishes, the hook renders a compact
  state (ticket title/slug, harness, auto-review verdict/detail, diffstat by
  go/web/native/docs/other, commit count, ticket age, and waiting-on-user /
  failed-checks / security-relevant-path signals) and asks two typed questions:
  `review_depth` (skim the diff, full read, or full read plus rerun checks)
  and `attention_urgency`. A score prefixes the director notice with
  `[triage depth=... 0.91 · urgency=0.35]` and
  reports `attention_urgency` as the notice's attention score so delivery
  ordering reuses that same score without a second model call. The tag's
  urgency is the one score used for both display and ordering.
  It is advisory only: it never gates `review_required_for` or the auto-review
  loop, and scoring runs off the activity lock and HTTP request path.
  The failed-checks signal uses explicit pass or failure reports from the
  worker summary or review. A finish or LGTM alone leaves it unknown.
- **Permission pre-classification:** with `kev`, recognized command dialogs
  on waiting workers can add a `[permission advisory: …]` tag to the director's
  notice. The typed choice is `in-scope read-only`, `mutating`, `network`, or
  `needs-user`. Only probabilities at or above `permission_threshold` (default
  `0.8`, between 0 and 1, read at server start) appear. This replaces the
  attention question for those notices, not the director's review of the live
  prompt. It never authorizes commands or changes session state. The
  classifier itself never sends dialog text to hosted Clef.
- **Stuck-worker hints:** for each worker a [director check-in](#director-check-ins)
  lists as running over `director.checkin_after_minutes`, the check-in asks one
  typed choice question, `worker_state`: `progressing`, `waiting_for_input`,
  `unsent_prompt_text`, `looping`, or `finished_unreported`. The most likely
  answer and its probability annotate that worker's entry, such as
  `— likely waiting for input 0.82`. When every worker scores `progressing` at or
  above `checkin_progressing_threshold` (default `0.8`, between 0 and 1; an
  unset or out-of-range value uses the default), the line is terser. The
  threshold only shapes the line. It is read once when the server starts. The hint never changes which tickets are listed and
  never acts on its own. Workers are scored one at a time, each with
  `checkin_timeout` (default `30s`) and capped at `checkin_total_timeout`
  (default `2m`) for the whole check-in.
- **Time limits and fail-open:** every decision call defaults to a **30-second**
  limit (`timeout`), with optional per-use overrides (`finished_timeout`,
  `error_timeout`, `checkin_timeout`) and a whole-check-in cap
  (`checkin_total_timeout`, default `2m`). 30 seconds (or the configured limit)
  is the most a notice may be delayed; an answer sooner releases it at once, and
  a refused connection or transport error releases it immediately. While one
  call waits, other notices, answers from the user, and permission prompts are
  still delivered on time. Every error, missing/malformed answer, or timeout
  fails **open**, leaving the SRE alert or director notice unchanged and
  delivering check-in entries without a hint.
- State text is capped at about 4 KB before sending, truncated safely.
- The same configured backend also ranks pending director notices as they arrive.
  Finished notices reuse the triage `attention_urgency` as their attention
  score, so one model call supplies both the triage tag and delivery priority;
  no separate attention request is made. Other notices not sent for permission
  pre-classification are scored for how much the director needs to see them now (waiting on user input or permissions, failed
  or blocked work, urgent changes), and within a delivery batch the highest
  score is typed first. Ties keep arrival order. A scored non-triaged line gets
  a compact `[attention 0.82]` prefix showing the priority used for delivery,
  while a finished notice carries its single `[triage … urgency=…]` score.
  Each new turn gets a fresh score. A replacement keeps its pending position
  and cancels the old request. Triage, attention, and permission classification
  each get their own per-notice deadline (default `30s`, or `finished_timeout`
  for finished work) so a slow call never blocks other notices, user answers, or
  permission prompts.
  Up to eight notices can be scored concurrently across boards. On saturation,
  error or timeout, unscored notices follow scored ones in arrival order.
  `decision.sre_threshold`
  applies only to error pre-triage, not notice ranking, and
  `decision.checkin_progressing_threshold` only to check-ins.

#### Decision calls

Every SRE pre-triage (`error_pretriage`), finished-work triage
(`finished_triage`), notice-attention (`notice_attention`), permission
pre-classification (`permission_classification`), and stuck-worker check-in
(`checkin_worker_state`) call is recorded in the server database's
`decision_calls` table, answered or failed: call site, board and subject
(ticket slug, or `session N` for a notice without one), backend and model,
latency, status (`ok`, `timeout`, or `error`), the bounded (up to 4 KB)
already-redacted `state` text sent to the model, full answer probabilities, any
error, the notice-queue depth at scoring time (attention only), and when it
ran. When the call site acts on the answer, the row is marked applied with what
it did: the review depth (`skim`, `full`, `full+checks`) for triage, `wake` or
`batch` for SRE pre-triage. This record replaces the old free-text `Triage:`
ticket note. A failed or timed-out call still writes its row and the call site
fails open as before; a failed row write only logs.

The director or user can inspect recorded calls and record whether each answer
matched what really happened (`correct`, `wrong`, or `unsure`, stored in
`decision_reviews`) using [`kanban decision`](/reference/cli#decision) or the
[`/api/decisions`](/reference/api#decision-call-review) endpoints. Workers are
refused (`403`), and timeouts or errors cannot be reviewed (`409`).

Rows and their reviews are kept for **90 days** and capped at the newest
**50,000**; each write prunes the rest. `--in-memory` discards them on shutdown
with the rest of the database. `kanban insights`, `GET /api/insights`, and the
**Decision models** section on the Insights page (web and Linux app) summarize
them server-wide per use for the currently configured model without mixing
different models: calls, share answered in time, p95 time, and accuracy from
reviewed calls (shown as a percentage from 10 reviewed; timeouts, errors, and
`unsure` reviews are excluded). Earlier models stay separate in the API
(`other_models`) and `kanban insights`. The CLI and API also report hit rate,
queue depth at scoring time, and outcome joins (`skim` followed by auto-review
`CHANGES NEEDED`, and SRE wakes closed as noise).

## How the files merge

Most keys merge one at a time: a key in the user file replaces the same key in the project file, and everything else is kept. Two keys work differently:

- `[sandbox].binds` and `ro_binds` are **appended**, project entries first. `[sandbox.env]` merges per variable. `[sandbox].enabled`, `profile` and `nix_develop` take the user's value over the project's.
- `[[task]]` entries merge by `label`. A user entry replaces a project entry with the same label.

## Director autostart

When `kanban serve` launches, it resumes every board's director that was on before it stopped, in the background once it is listening. It never starts a director that wasn't running. A board opts out with `"autostart": false` under `director` in its `.board/board.json`; it defaults to `true`. With `--in-memory` the server starts from an empty database, so autostart is skipped and nothing is resumed. See [Autostart on server launch](/guide/director#autostart-on-server-launch).

## Director check-ins

While a board's director takes notices (`director.notify`), the server types it a check-in line listing workers running longer than `director.checkin_after_minutes` (default `30`) and Review/Doing tickets idle that long. It comes every `director.checkin_minutes` (default `60`; `0` turns it off). With a decision model configured under `[decision]`, each long-running worker gets a hint about what it is likely doing. When every worker scores as progressing at or above `[decision].checkin_progressing_threshold` (default `0.8`), the line is terser. The `director.*` keys go under `director` in `.board/board.json`; the threshold is server config, next to `sre_threshold`. See [Check-ins](/guide/director#check-ins).

The server also reports usable worker capacity when the [queue](/guide/director#the-queue) is empty. Set `[decision].capacity_alerts_enabled = false` to turn off all capacity warnings without disabling other check-ins. Under `[decision]`, set `idle_capacity_cooldown` (default `"30m"`) to rate-limit the extra notice on worker finish per board, or `"0"` to disable it without disabling the hourly capacity line. Set `ready_stall_after` (default `"10m"`) to flag queued work that hasn't started despite free slots (`queue stalled`), or `"0"` to disable that warning. These are non-negative duration strings read at server startup, like the progressing setting; neither requires a decision model.

The check-in also warns when the filesystem holding the kanban data directory has less free space than the smaller of `[disk].warn_free_gb` (default `20` GB) and `[disk].warn_free_percent` (default `5`% of total). Set either to `0` to disable that bound, or both to `0` to turn the warning off. The warning fires once when free space crosses below the limit (not on every check-in), stays quiet while it remains low, and re-arms after recovering; it never deletes anything. It names the largest kanban-owned things it can measure: worktrees of Done tickets, job logs, and caches (`<data-dir>/sandbox-state` and `~/.cache/kanban`). The breakdown is worked out in the background at the first crossing and refreshed at check-ins, never during a status request. To free space, see [Disk space](/guide/disk). `[disk]` is a user-config-only host setting, read at server startup; the same warning appears in `kanban director status` while the filesystem is low, with the free space sampled fresh and the stored breakdown plus its `breakdown_at` time from the last background calculation.

## Server network and HTTP hardening

`kanban serve` and `kanban web` listen on `127.0.0.1:7474` by default. Because the API has no login, an explicit non-loopback `--addr` logs a warning. The HTTP surface also rejects DNS-rebinding and cross-site browser requests:

- `/api/*` and `/ws/*` requests must name an allowed `Host`: loopback (`localhost`, `127.0.0.1`, `[::1]`) or a host in `[server].allowed_hosts`. A host entry without a port matches any port; `host:port` restricts the match to that port. This key is read from your user config only, never a repo's `.kanban.toml`, and `$KANBAN_ALLOWED_HOSTS` (comma-separated) overrides it. Configure the hostname you use to reach kanban when putting it behind tailscale serve, nginx, or `kanban web`.
- Mutating API requests with an `Origin` header must be same-origin, and requests with a body must use `Content-Type: application/json` (`403`/`415` otherwise). JSON bodies are limited to 1 MiB (`413` beyond that).

See [REST API conventions](/reference/api#host-origin-and-body-checks).

## Editing config from the CLI

You can edit either file by hand, or use `kanban config`, which works like `git config`. It needs a running server.

```sh
kanban config list                                  # merged view, with where each value comes from
kanban config set sync.allow_rebase true --global   # your user file
kanban config set branches.prefix feat --local --board playground  # the board's .kanban.toml
kanban config unset plans.dir --global
```

Writes rewrite the whole file, so comments and key order are lost. The same operations are available over [REST](/reference/api#config). Changing global config, or any sandbox or host key (`sandbox.*`, `agents.bin_dir`, `plans.dir`, `worktrees.root`) even in local scope, is user-only: requests carrying a worker session ID or a non-user actor header are refused with `403`. The user-file-only keys (`server.allowed_hosts`, `agents.bin_dir`, `plans.dir`, `worktrees.root`) can't be written to a project file at all: local writes return `422`.

## Default board

`[board].default` names the board that CLI commands use when you don't give them one. It takes a board ID, slug, or name, and replaces [working the board out from your current directory](/reference/cli#finding-the-board). Set it when that gets the wrong answer or none, such as when several boards share a directory:

```toml
[board]
default = "kanban"
```

Put it in the project file: a default in your user file applies in every repo, overriding each repo's own. In a monorepo, the project file nearest your current directory wins.

To turn off a default, set `default = ""`. In a subproject, this turns off a default set at the repo root. In your user file, it turns off the defaults in every repo's project files, so commands always use your current directory.

A value that matches no board, or more than one, is an error, and commands don't fall back to the current directory. A board's ID, slug, and name are all checked, so use the slug if two boards share a name. A default can name a board that kanban maintains itself, such as the error reports board. `--board` and an explicit ID always win. The default only affects the CLI: REST calls still name their board.

## Agent harness

`[harness].id` sets the default agent. To use a different one on a single ticket, pick it on the **Harness** row of `kanban ticket create` or `kanban ticket attach`, or pass `--harness <id>`. The choice is saved on the ticket's session and overrides both config files. Switching stops an agent that's already running. See [`ticket attach`](/reference/cli#ticket-attach-id).

`[harness].opencode_model` picks the model OpenCode sessions run, as `provider/model` (optionally `#variant`). It defaults to `opencode-go/deepseek-v4.1-flash`, DeepSeek through the OpenCode Go subscription. Kanban passes it in `OPENCODE_CONFIG_CONTENT`, layered over your OpenCode config, and writes a per-session `XDG_STATE_HOME/opencode/model.json` under `~/.cache/kanban/opencode-state/` holding only that model so workers never read or modify your own `~/.local/state/opencode/model.json`. Override it for one worker session with `kanban session run --harness opencode --model provider/model`; `--model default` clears the override. Set `OPENCODE_CONFIG_CONTENT` in `[sandbox].env` or the board's env vars to supply your own inline config. Kanban layers the activity plugin and the board's context settings onto that config at agent launch. See [OpenCode workers](/guide/opencode) and [Budgets](/guide/director#budgets).

`[harness].codex_worker_model` picks the model Codex workers run, and `[harness].codex_director_model` picks the model a board's Codex director runs, so the expensive director and cheaper workers can use different models. Each role is independent across config layers: if its key is unset or empty, it falls back to the legacy shared `[harness].codex_model`, and if that is also unset or empty, kanban passes no `--model` flag and Codex uses the default from your `~/.codex/config.toml`. These keys are opt-in; kanban ships no model IDs and does not rewrite your config. You can also override the model for one Codex worker session at launch with `kanban session run --harness codex --model <id>` (saved on the session). See [Codex workers](/guide/codex).

`[harness].agy_worker_model` picks the model Antigravity (`agy`) workers run, for example `"gemini-helium-high"` (run `agy models` for IDs). Kanban passes it as `--model` without editing Antigravity settings. When the key is unset or empty, kanban passes no model flag and agy uses its own default. Override it for one session with `kanban session run --harness agy --model <id>`; `--model default` clears that override. This key does not affect the director.

Claude Code has no global worker model key. Set a per-session override with `kanban session run --harness claude --model <id>`, passing aliases such as `opus` or `sonnet` or a full model ID as `claude --model <id>`. `--model default` clears the override so Claude uses the model from your `~/.claude/settings.json`; kanban does not edit that file.

`[agents].bin_dir` (user config only, overridden by `$KANBAN_AGENTS_BIN`) points the server at a directory of pinned agent CLIs (`claude`, `agy`, `opencode`), such as `~/.local/share/kanban/agents/bin` built by `nix build .#agents` / `scripts/update-agents.sh`. The directory is placed first on each session's `PATH` and used to resolve the harness binary directly; if a harness binary is missing there, starting it fails with an error instead of silently falling back to an unpinned copy on `PATH`. The flake's `.#agents` package does not pin Codex yet: to run Codex workers with `bin_dir` set, put a `codex` binary in that directory alongside the pinned three. When `bin_dir` is unset, the server falls back to `PATH`. Update the flake-pinned versions with `nix flake update`.

## Sync and merge

`[sync]` and `[merge]` control which options appear in the ticket's **Sync** and **Merge** menus. Sync uses rebase unless `allow_rebase = false`, in which case it merges.

### Default merge strategy

`[merge].default_strategy` is used when a merge doesn't name a strategy, for example `kanban ticket merge 12` without `--strategy`. It's also listed first in the merge menu, and preselected on the **Strategy** row of the `kanban ticket merge` ticket list.

If it's unset and the board allows only one strategy, that one is used. Otherwise the merge is rejected and the error lists the allowed strategies; the `kanban ticket merge` ticket list asks you to choose one instead. Setting a default that the same config disables is an error.

### Commit messages

When kanban merges a ticket that has uncommitted changes, it commits them first using the ticket title as the message. Set `ai_commit_message = true` to have the agent write a one-line message from the diff instead. If that fails or takes longer than 90 seconds, kanban falls back to the title.

### Commit identity

Kanban makes merge and squash commits itself, so it needs a git name and email. If none is configured where kanban runs, the merge fails with `Author identity unknown`. Either:

- Set the board's `git_author_name` and `git_author_email` with [`PATCH /api/boards/{id}`](/reference/api#patch-api-boards-id). This applies only to that board and takes priority.
- Or make your `~/.gitconfig` visible to kanban. Sessions see it already, since the sandbox binds your whole filesystem read-only.

### Signing

Kanban turns off commit signing for its own commits so merges don't fail when no signing key is available. To sign them, set `[git] sign_commits = true`. Kanban then follows your gitconfig's `commit.gpgsign`.

With SSH signing (`gpg.format = ssh`), kanban signs through your ssh-agent itself, so it needs no `ssh-keygen` and no key files. It needs:

- An agent holding the key, reachable at `SSH_AUTH_SOCK`.
- `user.signingkey` set to the public key, as a path or inline (`key::ssh-ed25519 AAAA...`).

If kanban can't sign with the agent, it falls back to `ssh-keygen` when one is installed. If you've set `gpg.ssh.program` yourself (for example, 1Password's `op-ssh-sign`), kanban uses that instead. Any other signing setup, such as OpenPGP (`gpg.format = openpgp`), uses the program your gitconfig signs with (`gpg`, by default), so it must be on the server's `PATH`.

## GitHub

Kanban looks up the pull request for each session's branch on the board's `origin` remote and shows its number, state, review decision and checks on the ticket. It doesn't move tickets when a pull request changes state.

Kanban reads a GitHub token from `$GH_TOKEN`, then `$GITHUB_TOKEN`, then `gh auth token`. Set `$GITHUB_API_URL` for GitHub Enterprise Server.

## Sandbox

Each session runs in a [bubblewrap](https://github.com/containers/bubblewrap) sandbox on the machine running `kanban serve`, so `bwrap` must be on the server's `PATH`. Every process a session starts (the agent, a shell, a task) is its own sandbox, and it ends when the server does. The sandbox:

- sees the whole filesystem read-only, with an isolated PID namespace (`--unshare-pid`, so host processes and `/proc/<pid>/environ` are not visible) and private tmpfs mounts over `/tmp` and (in the default profile) your home directory; `/tmp/.X11-unix` is not mounted by default (add it to `[sandbox].ro_binds` only if a session explicitly needs X11);
- can write to the ticket's worktree, the repo's `.git`, and the agent and tool state in your home: `~/.claude`, `~/.gemini`, `~/.codex`, `~/.local/share/opencode`, `~/.local/state/opencode`, `~/.cache`, `~/go`, `~/.npm`, `~/.bun`, `~/.cargo/registry` and `~/.cargo/git` (`~/.codex` holds Codex's auth, config and session rollouts). Only minimal read-only home paths stay visible over the masked home: `~/.gitconfig`, `~/.config/git/config`, `~/.config/git/ignore`, `~/.config/opencode`, `~/.local/bin` (plus the resolved executable target of `~/.local/bin/kanban` when it lives under `$HOME`, rejecting sensitive directories), `~/.cargo/bin`, `~/.cargo/config.toml`, `~/.cargo/config`, `~/.rustup` toolchains, Nix user config/profiles (`~/.config/nix`, `~/.local/state/nix`, `~/.nix-profile`, `~/.nix-defexpr`), and a configured `[agents].bin_dir`. Cargo credentials (`~/.cargo/credentials`, `~/.cargo/credentials.toml`) are not mounted by default; add them to `[sandbox].ro_binds` if a session needs a private registry token. The rest of `$HOME` (such as `~/.ssh`, `~/.aws`, `~/.gnupg`, and `~/.local/share/kanban/kanban.db`) is hidden. The shared build caches are created before mounting: `~/.cache/go-build` (`GOCACHE`), `~/go` (`GOPATH`), `~/go/pkg/mod` (`GOMODCACHE`), `~/go/pkg/sumdb`, `~/.bun/install/cache` (`BUN_INSTALL_CACHE_DIR`), `~/.cache/kanban/cargo-home` (`CARGO_HOME`, writable lock and state files with `registry` and `git` linked to `~/.cargo/registry` and `~/.cargo/git` and existing config/credentials files linked read-only from `~/.cargo`), `~/.cache/kanban/uv/tools` (`UV_TOOL_DIR`) and `~/.cache/kanban/uv/cache` (`UV_CACHE_DIR`), so worktrees on the same filesystem reuse Go modules, Cargo downloads, uv tools and Bun packages instead of fetching them again. Cargo build output is not shared: `CARGO_TARGET_DIR` is left unset, so each worktree builds into its own `target/` (no shared build lock or overwritten binaries), and removing the worktree removes it. On session start, a tracked `Cargo.lock` with an ignored, missing `target/debug` is seeded with a copy of the compiled dependencies from the most recently built sibling worktree with an identical lockfile, or else from the board checkout; the workspace's own crates are never copied. Bun sessions link each ignored `node_modules` to `~/.bun/install/kanban-node-modules/<worktree-hash>` so Bun installs from the shared cache hardlink within the `~/.bun` mount, adding anchored patterns to the repository's `.git/info/exclude` when a `node_modules/` ignore pattern would not match the symlink. On session start an empty store is seeded by copying files from the board checkout's installed `node_modules`, recreating symlinks without following them, when the package's `package.json` and lockfile match; it never hardlinks from the checkout, so a session cannot mutate the read-only checkout through its `node_modules` symlink. The copy is staged in a temporary sibling directory and renamed into place on success, so a failed seed leaves the store empty to retry. A fresh worktree can run `bun test` and `bun x tsc --noEmit` without `bun install`; a changed manifest or uninstalled package starts empty and needs one cached `bun install --frozen-lockfile`. Session processes also put `~/.local/bin` and `~/.cargo/bin` first on `PATH` unless they are inside a writable mount, and drop inherited `PATH` entries under session-writable mounts such as `~/.bun/bin`, `~/go/bin` and the worktree (read-only entries keep their order); explicit `[sandbox].env` or board variables win over these defaults; the bundled Bun configs set `[install] backend = "hardlink"`;
- has its own empty, writable runtime directory (`$XDG_RUNTIME_DIR`, `/run/user/<uid>`) in place of yours, in both profiles. See [Runtime directory and host sockets](#runtime-directory-and-host-sockets);
- shares the host's network, so a session reaches the kanban API and the internet directly.

Claude Code can't save `~/.claude.json` from a read-only home, so sessions set `CLAUDE_CONFIG_DIR=~/.claude` and keep that file as `~/.claude/.claude.json`. Kanban copies your `~/.claude.json` there the first time, and after that the two are separate: a folder you trust in a session isn't trusted outside one, and the reverse. Set `CLAUDE_CONFIG_DIR` in `[sandbox].env` to use another directory.

`[sandbox]` adds to that:

- `profile` selects the sandbox profile: unset or `"default"` uses the shared agent-state mounts above; `"restricted"` is the opt-in least-privilege profile described below. Any other value is rejected as a config error.
- `binds` and `ro_binds` add paths, read-write or read-only. `~` and `$VARS` are expanded; a path that doesn't exist is skipped. Both are ignored by the restricted profile.
- `env` sets environment variables. Board variables and kanban's own win on conflict.
- Session processes and hooks inherit only an allowlisted slice of the server's environment: `PATH`, `HOME`, `USER`, `LOGNAME`, `SHELL`, `LANG`, `LC_*`, `TERM`, `COLORTERM`, `TZ`, `TZDIR`, `TMPDIR`, `EDITOR`, `VISUAL`, `PAGER`, `LOCALE_ARCHIVE`, `TERMINFO`, `TERMINFO_DIRS`, `NIX_PATH`, `NIX_PROFILES`, `NIX_SSL_CERT_FILE`, `SSL_CERT_FILE`, `SSL_CERT_DIR`, `GIT_SSL_CAINFO`, `XDG_RUNTIME_DIR`, `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_CACHE_HOME`, `XDG_STATE_HOME`, `XDG_CONFIG_DIRS`, `XDG_DATA_DIRS`, `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY` (both cases), and `SSH_AUTH_SOCK`. Server-only variables such as `GH_TOKEN`, `GITHUB_TOKEN`, `DBUS_SESSION_BUS_ADDRESS`, `DISPLAY` and `WAYLAND_DISPLAY` are not passed through. Put anything sessions need in `[sandbox].env` or the board's environment variables, or add specific variable names to `[sandbox].inherit_env` in your user config to extend the allowlist.
- `nix_develop` runs each session process as `nix develop <ref> -c <command>`, so the agent gets the project's devShell. See [Worker toolchain](./workers) for the canonical checks.
- `enabled = false` runs sessions without a sandbox. Only do this on a machine where the agent may change anything you can.

Kanban reads `[sandbox]` from your user config and the board's checkout (`repo_path`), never from the ticket's worktree, so a session can't loosen its own sandbox. A change to `[sandbox]` on a ticket's branch takes effect once it's merged and the board's checkout has it.

The sandbox keeps a session from editing files outside its worktree by accident and masks unmounted files under `$HOME`. It isn't a full security boundary against a hostile agent: it can still read files outside `$HOME` that you can, and it has your network. It can also write the repo's `.git` (refs, objects, hooks and worktree admin data), and kanban runs git on the host, but the shared `.git/config` is re-mounted read-only so a worker cannot set `core.worktree` or other repo-wide config for the main checkout.

### Runtime directory and host sockets

A read-only mount doesn't stop a process from connecting to a socket, and the sockets in your runtime directory control your desktop session: through the D-Bus session bus or `systemd/private` a process could start a unit outside its sandbox. Every sandbox therefore hides all of `/run/user` and the server's `$XDG_RUNTIME_DIR`: the session bus, `systemd/`, podman, docker, PipeWire and PulseAudio, Wayland, compositor IPC, keyring, dconf and the rest. `systemctl --user` and `systemd-run --user` don't work in a session.

These stay reachable from that directory:

| Exposed | Who gets it | Why |
| --- | --- | --- |
| The socket named by the server's `SSH_AUTH_SOCK` | every sandbox | Signing commits and pushing over SSH. A session can use every key the agent holds. If the agent restarts on a new socket, restart the session. |
| `gnupg/`, when it exists | every sandbox | gpg-agent, for GPG-signed commits. `~/.gnupg` itself is hidden unless you bind it. |
| `bus`, filtered to `org.freedesktop.secrets` | Antigravity (`agy`) processes, the director and the director shell | `agy` keeps its login in the desktop keyring and is signed out without it. Directors run `agy models`. These processes can read and change anything in an unlocked keyring, but reach nothing else on the bus. |

The filter is [`xdg-dbus-proxy`](https://github.com/flatpak/xdg-dbus-proxy), one per process, which ends with it. Kanban looks for it in `[agents].bin_dir` (the flake's `.#agents` package includes it) and then on the server's `PATH`. Without it there is no bus at all, the server logs why, and `agy` is signed out if its login is in the keyring. `agy` started by hand in another harness's session or in a ticket's shell or job gets no bus either.

To give sessions another socket, such as `$XDG_RUNTIME_DIR/pipewire-0`, name it in `[sandbox].ro_binds` (default profile only). Don't add `bus`, `systemd` or a container engine's socket: each lets a session run programs outside its sandbox.

Sockets outside the runtime directory are still visible, and a session can connect to those your user may use: the D-Bus system bus (`/run/dbus/system_bus_socket`), the system `systemd` and `journald` sockets, the nix daemon, and system services such as libvirt, docker or podman if your account has access to them. If your user is in the `docker` or `libvirtd` group, that is a way out of the sandbox. Abstract Unix sockets and localhost ports are shared with the host too, as the network is.

### Restricted sandbox profile

Set `profile = "restricted"` in `[sandbox]` (normally in your user config) to opt into
least-privilege sandboxing for workers, directors, staff and reviewers:

```toml
[sandbox]
profile = "restricted"
```

- **Dedicated state:** each sandbox gets its own directory under `<data-dir>/sandbox-state/<role-key>/home`, bound read-write at the user's `$HOME` inside the sandbox. `--in-memory` uses an ephemeral temporary directory instead, removed on shutdown. The shared `~/.claude`, `~/.codex`, `~/.local/share/opencode`, `~/.gemini`, caches and other `DefaultHomeBinds` are not mounted, and the host's real `$HOME` is shadowed inside the sandbox, so agent credentials, conversation history and caches are isolated per role and per session. Use `[sandbox].env`, board env vars or `[sandbox].inherit_env` to supply credentials the agent needs; they remain visible to the agent by design. Restricted-profile host-side features (conversation logs/resume checks, context compaction and Codex session watchers) read the same dedicated state home instead of the host's home.
- **Minimal mounts:** only the role's working paths from the table below stay writable, plus the dedicated state home. Project and user `[sandbox].binds` / `ro_binds` are ignored. Host `~/.gitconfig`, `~/.config/git/config` and `~/.config/git/ignore` are mounted read-only at the same paths inside the sandbox so git commits still use your identity and ignore rules; no other home files are inherited. To override git config inside the sandbox, point `GIT_CONFIG_GLOBAL` (via `[sandbox].env`) at a file under the dedicated state home; the repository's shared `.git/config` is mounted read-only, and per-worktree values use `git config --worktree` where `extensions.worktreeConfig` is enabled. The rest of the filesystem is still readable read-only, and `/dev`, `/proc`, private `/tmp` and the host network behave as in the default profile.
- **Fail closed:** if the dedicated state home cannot be created, mounted or resolved, the role refuses to start rather than falling back to the shared or real host home. `bwrap` also fails closed if a restricted state mount source is missing. A role bind whose resolved source or destination equals `$HOME` or is an ancestor of it is rejected, so it cannot shadow the dedicated state home with the real host home.
- **Persistence:** the dedicated state is keyed by role (`session-<id>`, `director-<board>`, `director-shell-<board>`, `staff-<board>-<name>`, `auto-review-<session>`), so a restarted role keeps its state until you delete that directory. Role keys are sanitized and always suffixed with a SHA-256 hash of the original key, so distinct names cannot share a state home. Set `enabled = true` (the default); `enabled = false` still bypasses all sandboxing, including the restricted profile.

### Role privileges

All sandboxes use the same base environment allowlist described above and share the host network (so they can reach the kanban API on loopback and the internet). The table adds each role's writable paths and control variables. `[sandbox].env`, board env vars and the authoritative `KANBAN_*` values layer over the base allowlist as noted. In the restricted profile, "state home" means the dedicated per-role state directory above; otherwise it means the shared `DefaultHomeBinds` under the real home.

| Role | Read/write access | Environment | Network |
| --- | --- | --- | --- |
| **Worker** (session) | Writes the ticket worktree (and board mount path when configured), the repo's `.git` except the shared `.git/config` (read-only), the state home, and (default profile only) configured `[sandbox].binds` and `ro_binds`. Reads everything else read-only. In the restricted profile, host `~/.gitconfig`, `~/.config/git/config` and `~/.config/git/ignore` are read-only additions. | Base allowlist + `[sandbox].env` + board vars; default `CLAUDE_CONFIG_DIR` (unless set) and `OPENCODE_CONFIG_CONTENT`; pinned-agents `PATH` when configured; authoritative `KANBAN_SESSION_ID`, `KANBAN_API_URL`, `KANBAN_BOARD_ID`. | Host network shared; kanban does not isolate or filter network access. |
| **Director** (board agent) | Writes the board's `.board/` directory and project board `.board/` directories passed to it, the state home, and (default only) configured binds. Rest of the filesystem read-only. | Base allowlist + `[sandbox].env` + board vars; default `CLAUDE_CONFIG_DIR` (unless set), `OPENCODE_CONFIG_CONTENT`, pinned-agents `PATH`, and `CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=1` when running Claude; `KANBAN_BOARD_ID`, `KANBAN_API_URL`, `KANBAN_ACTOR=director`, optional `KANBAN_PROJECT_BOARDS`. | Host network shared; kanban does not isolate or filter network access. |
| **Director shell** | Writes the board checkout, repo, `.git` (except the shared `.git/config`, read-only), and the state home, plus (default only) configured binds. Rest of the filesystem read-only. | Base allowlist + `[sandbox].env` + board vars; default `CLAUDE_CONFIG_DIR` (unless set), `OPENCODE_CONFIG_CONTENT` and pinned-agents `PATH`; only `KANBAN_BOARD_ID` and `KANBAN_API_URL` are added by the shell (no `KANBAN_ACTOR`, `KANBAN_PROJECT_BOARDS` or Code Mode), and `KANBAN_SESSION_ID` is unset. | Host network shared; kanban does not isolate or filter network access. |
| **Staff** (named staff agent) | Writes the board's `.board/` and project board `.board/` directories passed to it, the state home, and (default only) configured binds. Rest of the filesystem read-only. | Base allowlist + `[sandbox].env` + board vars; default `CLAUDE_CONFIG_DIR` (unless set), `OPENCODE_CONFIG_CONTENT`, pinned-agents `PATH`, and `CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=1` when running Claude; `KANBAN_BOARD_ID`, `KANBAN_API_URL`, `KANBAN_ACTOR=<staff name>`, optional `KANBAN_PROJECT_BOARDS`. | Host network shared; kanban does not isolate or filter network access. |
| **Reviewer** (headless auto-review) | No role paths writable: the repo and worktree are mounted read-only (plus `[sandbox].ro_binds` in the default profile). Only the state home is writable. Never mounts the worktree, repo `.git` or project `[sandbox].binds` read-write. In the restricted profile, host `~/.gitconfig`, `~/.config/git/config` and `~/.config/git/ignore` are read-only additions. | Base allowlist + only `CLAUDE_CONFIG_DIR`, `OPENCODE_CONFIG_CONTENT` and pinned-agents `PATH`; no `[sandbox].env` or board vars, and all `KANBAN_*` variables are unset. Credentials a reviewer harness needs can be supplied through user-config `[sandbox].inherit_env` (inherited by all sandboxes) or a harness-specific auth file under its state home. | Host network shared; kanban does not isolate or filter network access. |

### Decision-model outbound fields

Decision models are advisory and off by default (`decision.backend` unset or
empty: no request is made). `kev` sends to the configured local endpoint;
`clef` is the only hosted backend and is a deliberate opt-in. Every request
state goes through the same central redaction (Bearer tokens, credential
key/value assignments, prefixed API tokens) and 4 KB truncation before it
leaves the process, regardless of backend. The following fields are rendered for server decision calls:

| Call site | Outbound fields | Not sent |
| --- | --- | --- |
| **SRE error pre-triage** (new-error immediate alert) | `message` (cleaned ticket title), `source`, `occurrences`, `new_ticket`, `first_seen`. | Stack trace, request metadata, ticket id/slug, file paths, error ticket body. |
| **Finished-work triage** (worker finishes) | Ticket title and slug, worker harness, auto-review verdict/detail (or `none`), worker summary (one sanitized line, up to 300 runes), diffstat counts by category (`go`, `web`, `native`, `docs`, `other`), commit count, ticket age, and signals `waiting-on-user`, `failed-checks`, `security-relevant-paths` (up to 8 sorted relative paths plus `… +N more`). | Diff body/content, non-security-relevant file paths, absolute host paths, full worker output, board env or secrets. |
| **Permission pre-classification** (kev only) | Bounded ticket title/body, harness, and recognized command dialog from the visible screen, including the requested command. | Full scrollback, raw PTY stream, environment, or file contents read separately. Redaction is best effort; point kev at a trusted local service. |
| **Stuck-worker hints** (director check-in, per long-running worker) | `slug`, `column`, `worker-harness`, `working-for`, `since-last-output`, and `screen-tail` (the last 40 non-empty lines of the worker's terminal, escape sequences stripped). | Ticket title and body, session id, diff, full scrollback, idle Review/Doing tickets, board env. |
| **Pending-notice attention ranking** (director/staff notice queue) | `notice-kind`, `slug`, `title`, `worker-harness`, `waiting-on-user`, `existing-tag` (existing `[triage …]`/`[attention …]` or `none`), and `notice-line` (the sanitized one-line notice, which includes the session id and summary). | Staff target name, notices not evicted to this queue, raw multiline output, credentials, other session fields. |

`security-relevant-paths` is filtered by the path allowlist (env files,
auth/credential/crypto/password/permission/secret/security/session/sandbox/token
segments, and migrations) and draws only from `git diff --numstat` relative
paths; file contents never leave the host. For private repositories or
sensitive content, leave `decision.backend` unset (fully local/no outbound) or
point it at a local `kev` service.

## Task ports

Kanban runs the tasks in the repo's `.vscode/tasks.json`. Besides `shell` and `process` tasks, it runs these task types the way their VS Code extension would:

| `type`                   | Runs                                                                                    |
| ------------------------ | --------------------------------------------------------------------------------------- |
| `npm`                    | `<pm> run <script>` in `path`, where `<pm>` is npm, yarn, pnpm, or bun, detected from the lockfile or `packageManager` field, or bun with neither. The `install` script runs `<pm> install` |
| `typescript`             | `bunx tsc -p <tsconfig>`, plus `--watch` when `option` is `watch`; `npx` if not on Bun  |
| `gulp`, `grunt`, `jake`  | `bunx <type> <task>`; `npx` if not on Bun                                               |
| `rake`                   | `rake <task>`                                                                           |
| `cargo`, `go`, `deno`    | `<type> <command> <args>`                                                               |

A typed task without a `label` gets the name VS Code gives it, such as `npm: dev`. Tasks of other types are skipped with a warning.

To show a link to a task's server, map its label to the port it listens on:

```toml
[[task]]
label          = "Start Frontend"
container_port = 3000
```

When that task runs, the ticket shows a link to port 3000 on the kanban host. Sessions share the host's network, so two tickets running the same task need different ports.

On a monorepo board, tasks come from the subproject's `.vscode/tasks.json`, so put the matching `[[task]]` entries in the subproject's `.kanban.toml`.

## Plans

The ticket's **plans** tab lists the markdown files in `[plans].dir` (set in your user config). It only appears when that directory has at least one `.md` file. An absolute path is shared by every ticket. A relative path such as `./plans` is resolved inside each ticket's worktree, so each ticket sees its own plans.

## Board environment variables

Board environment variables are set in every session on a board. Use them for secrets the agent's tools need, such as an API key for an MCP server. Unlike `[sandbox.env]`, they're kept out of `.kanban.toml`, so they can't be committed by accident.

```sh
kanban env set playground MY_API_KEY=sk-abc123
kanban env list playground     # prints key names only
kanban env unset playground MY_API_KEY
```

- **Values can't be read back.** Nothing in kanban displays a stored value. To change one, set it again.
- **Values are encrypted on disk** with a key stored at `<data-dir>/secrets.key`. Back up that file along with `kanban.db`. If you lose it, you'll need to set the values again.
- **Changes apply the next time a session starts or restarts.**

Anyone who can read the session's processes in `/proc` can see the values, and so can the agent. Only give a board the secrets its sessions need.

If a key is set in more than one place, board variables override `[sandbox.env]`. Kanban's own `KANBAN_*` variables override everything, and you can't set keys with that prefix.

## Claude Code resume

When a session restarts, Claude Code picks up the previous conversation.

To start a fresh conversation instead, clear the saved conversation ID:

```sh
sqlite3 "$KANBAN_DATA_DIR/kanban.db" \
  "UPDATE sessions SET claude_session_id = NULL WHERE id = <session_id>"
```

Resume relies on a hook in `.claude/settings.local.json`, which kanban writes into the worktree. Kanban won't overwrite a file it didn't write, so if your repo already has one, resume is off. Delete the file and restart the session to turn it on. A file that an older kanban generated is updated when the session next starts. Only Claude Code supports resume. Other harnesses start fresh each time.

## Serving the UI from another machine

`kanban web` serves the UI and forwards everything else to a kanban server elsewhere. Set `KANBAN_BACKEND_URL` (or pass `--backend`) to that server's base URL, for example `http://devbox:7474`. See [UI on a different machine](/guide/mobile#ui-on-a-different-machine).

## Board files

A repo board also keeps its tickets as JSON in the repo's `.board/`, and the server commits changes there to git about 30 seconds after they stop. Set `KANBAN_BOARD_COMMIT=0` before `kanban serve` to commit them yourself. The board's columns, lanes, director budgets, auto-review and friction meta-review (`director.max_sessions`, `director.harness_limits`, e.g. `{"claude": 0, "agy": 2, "opencode": 4}`, `director.max_jobs_per_hour`, `director.autocompact_tokens`, `director.auto_review`, `director.meta_review`, and `auto_columns`) live in `.board/board.json`, not in these TOML files. See [Board files](/guide/board-files) and [Budgets](/guide/director#budgets).

`director.auto_review` runs a fresh-context reviewer before the director is notified that a matching worker finished:

```json
{
  "director": {
    "auto_review": {
      "enabled": true,
      "for": ["opencode", "agy"],
      "reviewer": "opencode",
      "model": "opencode-go/gpt-6-luna#xhigh",
      "fallback_reviewer": "opencode",
      "fallback_model": "opencode-go/deepseek-v4.1-flash",
      "max_rounds": 2,
      "timeout": "10m"
    }
  }
}
```

`enabled` defaults to `false`. `for` selects worker harnesses to review (such as `["opencode", "agy"]`), `reviewer` picks the reviewer harness (`"opencode"` default, or `"claude"`), and `model` optionally pins the reviewer model in that harness's syntax by passing `--model` (including `#variant` for OpenCode effort, which is also written into `OPENCODE_CONFIG_CONTENT` and an isolated per-reviewer `XDG_STATE_HOME/opencode/model.json`). `fallback_reviewer` (defaults to `reviewer` when `fallback_model` is set) and `fallback_model` override what auto-review falls back to when the primary reviewer runs the same model or model family as the worker (comparing observed worker model first, then per-session override, then configured default). When `reviewer` is `"opencode"` and no explicit fallback is configured, kanban automatically falls back between `opencode-go/gpt-6-luna#xhigh` and `opencode-go/deepseek-v4.1-flash` to pick a different family. If no different-family reviewer is available without overriding an explicit fallback (or without switching away from `claude`), kanban keeps the primary reviewer, logs a warning, appends `[warning: ...]` to the ticket note, and queues a deduplicated director warning notice. Both reviewers are read-only and receive only the ticket body, notes, and diff on stdin, with no shell, edit or write access; the prompt tells them not to run tests, builds, or repository-wide searches. `max_rounds` defaults to `2`, and `timeout` (a Go duration string such as `"10m"`, maximum `"60m"`) defaults to `"10m"`. `timeout` applies to each reviewer attempt for diffs up to 1000 lines; larger diffs scale it proportionally, up to three times the configured value and never past 60m. A reviewer that times out is retried once in the same round, so a hang does not use up `max_rounds`; a second timeout ends the round with an error. Each auto-review note ends with the reviewer's duration, attempts, prompt size and diff size, such as `[reviewer 2m14s, 2 attempts, prompt 48213 bytes, diff 1310 lines]`, followed by `[fallback: ...]` or `[warning: ...]` when applicable and `(reviewed <sha>)`. See [Automatic peer review](/guide/director#budgets) for the full loop.

`director.meta_review` opts a board into a model-assisted review of flagged worker session traces. It is off by default because it spends model quota:

```json
{
  "director": {
    "meta_review": {
      "enabled": true,
      "harness": "claude",
      "model": "small",
      "max_per_day": 3
    }
  }
}
```

`enabled` defaults to `false`. `harness` chooses `"opencode"` or `"claude"` (default `"opencode"`), `model` optionally pins the model in that harness's syntax, and `max_per_day` defaults to `5` and must be `>= 0`; it caps model attempts per board per UTC day, reserved atomically before each call so failed, invalid and repeated reviews count too. The reviewer runs read-only in the same sandbox style as auto-review, gets a bounded, redacted condensed trace (signals plus selected event excerpts) with a checked-in fixed rubric, and returns JSON `{category, root_cause, evidence, cause, suggested_fix, confidence}` with terminal control sequences stripped before storing or displaying it. It runs after a flagged session is analyzed on stop or by `kanban friction analyze`; it never runs for clean sessions or when no board opted in. Verdicts are stored on the session, deduplicated against open friction tickets, friction reports and earlier verdicts, shown in `kanban friction sessions`, announced in the next check-in, and can be inspected and dry-run with `kanban friction meta-review --session N [--dry-run]`. See [Agent friction](/design/agent-friction).

### Automatic column moves

The server moves a ticket to the board's Doing column when its worker starts, and to Review when the worker finishes with commits ahead of the base branch. Turn this off for a board in `.board/board.json`:

```json
{ "auto_columns": false }
```

It's on by default. See [Automatic column moves](/guide/board-files#automatic-column-moves) for the exact rules.
