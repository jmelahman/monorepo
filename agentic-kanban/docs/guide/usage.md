# Header usage and agent status

The **agent status** chip in the native and web Studio header (for example
`○ IDLE · QUEUED 0 · Claude 92.5% 5h`) is a dropdown. Open it to see:

- **Queue:** whether the board's queue is running, stalled or idle, its reason
  when stalled, the queued count (see [The queue](/guide/director#the-queue)) and how many slots are in use.
  A queue is stalled only when tickets are queued, a slot is free and no agent is
  working or reviewing. A finished worker waiting in Review or Done is never the
  reason. When the reason names a worker, click it to open the ticket.
- **Harnesses:** each harness's running workers vs its `director.harness_limits`
  cap, summed across project boards. A harness with no configured cap shows
  just its running count. Plan usage appears beside the cap where kanban can
  read it locally; current figures past 80% are shown in the warning color.
- **Running workers:** grouped by harness, with each worker's ticket title,
  project, state (worded as on its ticket, such as `working` or `ready for review`) and duration.
  Click a worker to open its ticket in the Studio ticket view (or the Board's
  ticket pane once it is open there).

The web Claude headline, native rings and harness rows show the fullest
reported plan window, with ties favoring the shorter window. Claude's 5-hour
session limit is labeled `5h` where the percentage is printed; the weekly
limit is labeled `wk`. Hover a harness row or native ring for all reported
windows, reset times, rolling cost/tokens and when the harness was last seen.

In the native header, each harness's logo keeps its harness color across the
app: Claude is orange (`#fb923c`), agy is blue (`#60a5fa`), Codex is green
(`#4ade80`) and OpenCode is silver (`#c0c0c0`). The same harness colors and
icons appear on ticket assignee badges in the native and web boards, so a
worker's harness reads the same in the header and on its ticket. In the light
web theme the harness colors use darker shades of the same hues to stay
readable on light surfaces. On ticket cards, the assignee badge sits in the
top-right corner and the agent's state (such as `working 4m` or `waiting on
you`) sits bottom-right. The ticket's reporter is on its **Info** tab.

Each native usage ring is filled to its fullest plan window and colored by
that window: session/hourly (Claude/Codex 5h or OpenCode 1h)
is yellow (`#facc15`), weekly (`wk`) is orange (`#f97316`), and monthly (`mo`)
is red (`#ef4444`). A ring whose fraction comes from worker slots rather than
a plan percentage keeps the harness color. Past 80% the fill keeps its window
color and the unfilled track is tinted dim red (`#5a1d1d`) so a nearly full
ring still stands out. The tooltip includes the `session`, `weekly` and
`monthly` limit lines (for example `Monthly limit: 75%`) and names the window.

## Where the numbers come from

Kanban reads local files and local harness commands for usage and makes no
provider network requests of its own. The OpenCode worker plugin reads
OpenCode's limits through OpenCode's own authenticated client (the same call
behind its `/usage` dialog) and forwards the response to kanban. Antigravity's
account quota is queried through the installed `agy usage --json` command
(cached for a minute). The web chip polls while the tab is visible, and the
native Studio polls even when there is no director board. Polling does not
force Claude to fetch from its provider. When neither the local cache nor a
worker screen changes, the last observed figures stay visible **until their
reset**. At the reset the window disappears rather than reporting 0% or
carrying the old percentage forward. If no percentage remains, the ring falls
back to worker slots.

A worker's screen is read once more when its agent is stopped, replaced or
exits, so a limit banner printed since the last poll is still recorded.

A reading is **stale** if it is more than 30 minutes old and a worker of
that harness has been active since the observation. Activity means real agent
output (or a newly started worker); stopping an idle worker is not activity.
Readings without a known observation time are also marked stale. The header
labels a stale headline instead of giving it the high-usage warning, dims the
harness row, and shows its age (for example `stale · as of 2d ago`), while the
native ring dims. Hover for each window's status and the harness's last-seen age: reset
times are relative countdowns (for example `resets in 3h 12m` or
`resets in 4d 2h`, with a passed reset shown as `reset due`), an out-of-date
window is marked `stale`, and the `Last seen` line shows the observation age
once (for example `Last seen 5m ago`).
Free-text reset text is shown as provided. A new session reading does not make
a weekly reading current.

### Workers vs caps

`GET /api/usage` counts running worker agents per harness across all boards and
sums each board's `director.harness_limits` caps. A harness missing from every
board's limits has no cap shown; `0` is a real cap (that harness is disabled). A
[limit across all boards](/reference/cli#worker-limits) is shown instead
when it is lower than that sum, or when no board has one.

A plan window at 100% with a known future reset temporarily sets
the harness cap to **zero across all boards**, including otherwise uncapped
boards. Running workers are not stopped. The queue tooltip and director
check-ins show the reset; directors taking notices hear when a limit starts
and lifts. The last-notified limit per harness is persisted, so restarting the
server does not resend an unchanged limit notice. A detected limit stays in
force until its reset even when the usage reading goes stale or the worker
session restarts; only fresher usage that positively shows quota available, or
the reset passing, clears it. Missing percentages and unknown reset times
never block dispatch. The queue flags uncertain readings on listed harnesses.

For unreported quotas use [`kanban harness limit`](/reference/cli#harness).
When windows or manual limits overlap, the last active deadline wins.
At reset, dispatch uses the configured cap again without changing `board.json`.

### Claude Code

1. **Cached utilization** — first kanban reads Claude Code's own cached
   utilization block in `.claude.json` (`cachedUsageUtilization`). Kanban
   checks `$CLAUDE_CONFIG_DIR/.claude.json`, then `~/.claude.json`, then
   `~/.claude/.claude.json`, and uses the newest one. This has the weekly
   (`seven_day` / `weekly_all`) and session (`five_hour` / `session`)
   percentages, their reset times, and the timestamp Claude fetched them.
2. **Worker screen readings** — kanban also checks running Claude worker
   screens for the `You've used N% of your weekly limit · resets ...` line
   (and the 5-hour session equivalent). A newer screen observation can
   replace a cached limit even if the JSON snapshot was fetched recently, but
   never replaces a reading for a later reset window. One limit can update
   while the other keeps its value and timestamp. Screen observations are
   saved in `<data-dir>/usage-claude-screen.json`, so they survive the line
   scrolling away or the worker stopping. Relative reset text such as
   `in 2h 30m` is resolved against the observation time; an unrecognized
   reset string is shown as printed.

### OpenCode

Kanban reads OpenCode's local SQLite database at
`$XDG_DATA_HOME/opencode/opencode.db` (default
`~/.local/share/opencode/opencode.db`) and sums `cost`, input/output/reasoning
tokens and cache read/write tokens for sessions updated in the last 7 days.
This is a **session-level approximation**: OpenCode's schema stores totals per
session rather than per message, so kanban filters `session_v2` rows by
`time_updated` and sums each matching session's whole lifetime columns. A
session created earlier and touched again inside the window therefore
contributes its entire history. The database is opened read-only.

When that database can't be read — missing, locked, or a schema kanban doesn't
know — kanban falls back to running `opencode stats --days 7 --json` (resolved
like any harness binary, so `KANBAN_AGENTS_BIN` / `[agents].bin_dir` pinning
applies) and parsing that output with the same parser. The CLI run's result is
cached for a minute, so an unreadable database can't turn every header poll
into a subprocess. Only when both the database read and the CLI run fail is
no plan shown.

OpenCode 2.5.0's primary subscription source is its
`/api/experimental/usage/limits` response: the Go `rolling`, `weekly` and
`monthly` meters (`percent`, `limited`, `resetsAt`). Kanban's OpenCode worker
plugin runs a TUI module that reads the same meters through
`context.client.experimental.usage.limits()` and posts the response to
`POST /api/sessions/{id}/opencode-limits`; kanban caches them in
`<data-dir>/usage-opencode-limits.json`. The plugin refreshes at startup, every
five minutes, and shortly after OpenCode reports `session.usage.updated`, so an
active worker keeps the dials current without kanban touching provider
credentials. Kanban maps `rolling` to `session_percent`, `weekly` to
`weekly_percent`, and `monthly` to `monthly_percent`; the native header's
`ses` / `wk` / `mo` labels are approximations of those windows. A meter marked
`limited` reads as 100%. The native header headline picks the fullest of the
three windows and its tooltip shows the monthly value as `Monthly limit: N%`.
Cost and tokens still come from the database or `opencode stats` fallback as
above; when percentages are present they take priority over cost in the native
header headline.

The older worker-screen footer `1h N% · 7d M% · 30d K%` (which OpenCode 2.5.0
no longer renders by default) remains a fallback, cached in
`<data-dir>/usage-opencode-screen.json`. Kanban also still reads
`OpenCode Go usage limit reached (weekly, resets in 23h 34m)` from worker
screens and from OpenCode's own log (`$XDG_DATA_HOME/opencode/log/*.log`,
whose lines are timestamped), showing the window as full (100%) with its reset
time. A newer timestamped observation wins per window: a fresh limits report
replaces an old footer or old reached-limit cache, while a newer logged
reached-limit error still wins over an older report. While a reached limit
stands, footer percentages for that window are ignored, since they are the
stale pre-failure reading. Once the reset time passes the 100% reading is
dropped until a new observation arrives. Each window keeps its own as-of time
(`weekly_as_of` and so on), so an old reading does not pass as current.

The Claude `.claude.json` read, the OpenCode database query and the
Antigravity conversation scan are cached in memory for a few seconds, so
multiple header polls and clients share one local read instead of hitting
disk on every refresh.

### Antigravity (`agy`)

Antigravity's plan quota comes from the installed CLI's local
`agy usage --json` command (resolved like any harness binary, so
`KANBAN_AGENTS_BIN` / `[agents].bin_dir` pinning applies). Kanban reads each
enabled quota group bucket's remaining fraction, window (`weekly` / `5h`) and
reset time and converts it to a used percentage. Gemini models and Gemini
orchestrators share one quota pool; Claude and GPT models share another.
Worker dispatch checks the model it will launch: the requested model, the
session override, or the configured `agy_worker_model`. This also applies
when restarting a running worker on a different model. Unknown models and
unclassified quota buckets keep the conservative harness-wide check.
Queue and director slot counts use the configured worker model and note an
exhausted alternate pool without closing those slots. The usage widget shows a
measured pool with quota left rather than a spent pool when one can still run.

Disabled buckets are skipped: Antigravity disables the 5-hour
bucket while its weekly limit is exhausted, so a hit weekly limit shows as
100% with its reset. The CLI result is cached for a minute; if a later run
fails transiently, the last successful reading is kept instead of erasing a
detected limit before its reset.

A running worker screen showing `Individual quota reached ... Resets in ...`
is also read as a 100% limit with its reset and cached in
`<data-dir>/usage-agy-screen.json`, so the limit survives the screen scrolling
away or the worker stopping. It applies to the worker’s model pool (or to all
pools if its model is unknown). It is a weekly, 5-hour or monthly limit only when
the banner says so, and otherwise an unnamed quota limit. The banner text and observed screen are remembered
so an unchanged idle screen does not roll its countdown forward before or after
the reset; only a new banner occurrence re-arms the limit. A reached limit with
a known reset outranks a newer reading in the same pool until that reset passes.

An exhausted weekly or 5-hour bucket that `agy usage --json` reports with a
reset time is saved in the same file and holds until that reset, even if a later
reading disables or omits the window, shows a percent or so left, or the server
restarts. A complete newer CLI reading showing both pools replaces legacy
harness-wide CLI holds with the reported per-pool limits.

The other exception is an early usage reset. A successful `agy usage --json` run
taken after the limit was seen lifts a weekly, 5-hour or unnamed limit when it
reports both pools and shows at least 5% left in every window of the affected
pool, including its weekly and 5-hour windows. An unclassified screen limit
requires that headroom in both pools. A partial or failed reading does not
lift a hold. A banner is remembered as cleared, so a screen still
showing it doesn't bring the limit back, while a new banner does.
`kanban harness clear` removes only limits set with `kanban harness limit`.

Separately, every conversation's SQLite database under
`~/.gemini/antigravity-cli/conversations/<id>.db` records what the CLI itself
knows about each model generation. Kanban reads the databases modified in the
last 7 days (read-only) and sums, over all of their generations:

- **Input tokens** — the generation's prompt that wasn't served from cache,
  plus the fixed per-request instruction and tool-call overhead — and
  **cache-read tokens**, the prompt content Google served from Antigravity's
  implicit cache. The cache figure dominates long conversations, since each
  request re-sends the whole cached context.
- **Output and reasoning tokens.**

No dollar cost is reported for Antigravity: nothing local prices it.

The generation records also carry how many context tokens the conversation has
consumed against Antigravity's compaction ceiling (512,000 tokens for the
Gemini 4 models). That is a conversation occupancy gauge, not plan quota, so
it is not presented as a usage percentage.

Two approximations apply, in the same spirit as OpenCode's: a conversation
touched inside the window contributes all of its generations (the records
carry no timestamps), and the token counts come from a protobuf layout Google
does not document — a CLI update can silently change them, in which case the
plan degrades to zeros or disappears rather than failing. When neither a quota
nor a conversation in the window is available, `agy` shows running workers vs
its cap only.

### Codex

Codex writes a `token_count` event after each model call into its rollout
files under `$CODEX_HOME/sessions/YYYY/MM/DD/rollout-*.jsonl` (default
`~/.codex`), and each event carries the plan's `rate_limits`. Kanban takes
the newest snapshot that has a window: `primary` (the 5-hour window) becomes
the session percentage and `secondary` (the weekly window) the weekly
percentage, each with its reset time, and `last_seen_at` is the event's
timestamp. Snapshots with neither window, which Codex also writes for other
limit ids, are skipped.

To keep polling cheap, kanban lists only the two newest day directories and
reads the last 1 MiB of the six most recently modified rollouts. With no
unexpired window, `codex` shows running workers vs its cap only.

When a Codex worker's screen shows its `You've hit your usage limit ... try
again at 3:32 PM` banner, kanban re-detects the 5-hour session limit at 100%
and resolves the printed clock time in the server's local timezone, or uses a
full date when the banner includes one. The parsed banner is cached in
`<data-dir>/usage-codex-screen.json`, so it survives the screen scrolling away
or the worker session restarting. A clock-only reset is only accepted within
the 5-hour session window, and each observed screen/banner occurrence is
tracked independently in the cache by screen digest and original observation
time, so the same unchanged screen left idle after its reset cannot roll
forward to the next day or overwrite a newer banner; a changed screen showing
the same clock time on a later day is still accepted, and re-parsing a banner
on changed screen text does not restamp it as new. A fresh, non-stale rollout
reading that shows session quota available supersedes and persists over an
older screen-detected 100% limit, so the banner cannot resurrect or re-block
dispatch if rollout data later goes missing or unrelated screen text changes.
