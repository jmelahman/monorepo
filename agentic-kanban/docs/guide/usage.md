# Header usage and agent status

The **agent status** chip in the native and web Studio header (for example
`○ IDLE · QUEUED 0 · Claude 92.5% 5h`) is a dropdown. Open it to see:

- **Queue:** whether the board's queue is running, stalled or idle, its reason
  when stalled, the queued count (see [The queue](/guide/director#the-queue)) and how many slots are in use.
- **Harnesses:** each harness's running workers vs its `director.harness_limits`
  cap, summed across project boards. A harness with no configured cap shows
  just its running count. Plan usage appears beside the cap where kanban can
  read it locally; current figures past 80% are shown in the warning color.
- **Running workers:** grouped by harness, with each worker's ticket title,
  project, activity (`working`, `waiting` or `prompt-blocked`) and duration.
  Click a worker to open its ticket in the Studio ticket view (or the Board's
  ticket pane once it is open there).

The web Claude headline, native rings and harness rows show the fullest
reported plan window, with ties favoring the shorter window. Claude's 5-hour
session limit is labeled `5h` where the percentage is printed; the weekly
limit is labeled `wk`. Hover a harness row or native ring for all reported
windows, reset times, rolling cost/tokens and observation times.

In the native header, each harness's logo keeps its harness color across the
app: Claude is orange (`#fb923c`), agy is blue (`#60a5fa`), Codex is green
(`#4ade80`) and OpenCode is silver (`#c0c0c0`). The same harness colors and
icons appear on ticket assignee badges in the native and web boards, so a
worker's harness reads the same in the header and on its ticket. In the light
web theme the harness colors use darker shades of the same hues to stay
readable on light surfaces. On native ticket cards, the assignee badge sits in
the top-right corner and the reporter (`by ...`) sits bottom-right.

Each native usage ring is filled to its fullest plan window and colored by
that window: session/hourly (Claude/Codex 5h or OpenCode 1h)
is yellow (`#facc15`), weekly (`wk`) is orange (`#f97316`), and monthly (`mo`)
is red (`#ef4444`). A ring whose fraction comes from worker slots rather than
a plan percentage keeps the harness color. Past 80% the fill keeps its window
color and the unfilled track is tinted dim red (`#5a1d1d`) so a nearly full
ring still stands out. The tooltip includes the `session`, `weekly` and
`monthly` limit lines (for example `Monthly limit: 75%`) and names the window.

## Where the numbers come from

Kanban reads only local files and processes no network requests for usage.
The web chip polls while the tab is visible, and the native Studio polls even
when there is no director board. Polling does not force Claude to fetch from
its provider. When neither the local cache nor a worker screen changes, the
last observed figures stay visible **until their reset**. At the reset the
window disappears rather than reporting 0% or carrying the old percentage
forward. If no percentage remains, the ring falls back to worker slots.

A reading is **stale** if it is more than 30 minutes old and a worker of
that harness has been active since the observation. Readings without a
known observation time are also marked stale. The header labels a stale
headline instead of giving it the high-usage warning, and the native ring
dims. Hover for each window's status and observation time. A new session
reading does not make a weekly reading current.

### Workers vs caps

`GET /api/usage` counts running worker agents per harness across all boards and
sums each board's `director.harness_limits` caps. A harness missing from every
board's limits has no cap shown; `0` is a real cap (that harness is disabled).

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

OpenCode's rolling subscription percentages come from the
`1h N% · 7d M% · 30d K%` footer shown on running OpenCode worker screens (kanban
does not read them from `opencode stats`). Kanban maps `1h` to
`session_percent`, `7d` to `weekly_percent`, and `30d` to `monthly_percent`;
these labels mean OpenCode's 1h, 7d and 30d subscription windows (the native
header's `ses` / `wk` / `mo` labels are approximations of those rolling
windows). The native header headline picks the fullest of the three windows and
its tooltip shows the monthly value as `Monthly limit: N%`. The parsed
percentages and the time they were seen are cached in
`<data-dir>/usage-opencode-screen.json`, so the last seen value survives the
footer scrolling away or the worker stopping. Cost and tokens still come from
the database or `opencode stats` fallback as above; when percentages are
present they take priority over cost in the native header headline.

When a window runs out, OpenCode stops updating the footer and instead reports
`OpenCode Go usage limit reached (weekly, resets in 23h 34m)`. Kanban reads
that message from worker screens and from OpenCode's own log
(`$XDG_DATA_HOME/opencode/log/*.log`, whose lines are timestamped), and shows
the window as full (100%) with its reset time in both the web and native
header dials. While the limit stands, footer percentages for that window are
ignored, since they are the stale pre-failure reading. Once the reset time
passes the 100% reading is dropped until a new footer is seen. Each window
keeps its own as-of time (`weekly_as_of` and so on), so an old reading does
not pass as current.

The Claude `.claude.json` read, the OpenCode database query and the
Antigravity conversation scan are cached in memory for a few seconds, so
multiple header polls and clients share one local read instead of hitting
disk on every refresh.

### Antigravity (`agy`)

Antigravity keeps no quota figures locally — its 5-hour and weekly limits are
fetched from Google's servers, which kanban never contacts — but every
conversation's SQLite database under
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
Gemini 4 models). Kanban shows the fullest recent conversation's fraction as
the session percentage — the same gauge as the CLI's own context ring — so a
worker heading for Antigravity's automatic compaction is visible before it
stalls there. There is no reset time; compaction drops the conversation's
context, not a quota.

Two approximations apply, in the same spirit as OpenCode's: a conversation
touched inside the window contributes all of its generations (the records
carry no timestamps), and the token counts come from a protobuf layout Google
does not document — a CLI update can silently change them, in which case the
plan degrades to zeros or disappears rather than failing. When no conversation
was modified in the window, `agy` shows running workers vs its cap only.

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
