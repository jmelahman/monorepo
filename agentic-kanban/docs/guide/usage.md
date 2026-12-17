# Header usage and agent status

The **agent status** chip in the native and web Studio header (for example
`○ IDLE · READY 0 · Claude 92.5%`) is a dropdown. Open it to see:

- **Queue:** whether the board's queue is running, stalled or idle, its reason
  when stalled, the Ready count and how many slots are in use.
- **Harnesses:** each harness's running workers vs its `director.harness_limits`
  cap, summed across project boards. A harness with no configured cap shows
  just its running count. Plan usage appears beside the cap where kanban can
  read it locally; figures past 80% are shown in the warning color.
- **Running workers:** grouped by harness, with each worker's ticket title,
  project, activity (`working`, `waiting` or `prompt-blocked`) and duration.
  Click a worker to open its ticket in the Studio ticket view (or the Board's
  ticket pane once it is open there).

Hover a harness row for the full detail: cap, weekly/session percentages, reset
time, rolling cost/tokens and when the value was last seen.

## Where the numbers come from

Kanban reads only local files and processes no network requests for usage.
Every plan value records a `last_seen_at` timestamp; the tooltip shows it next
to the source name, and the figures can lag the provider until that source is
updated.

### Workers vs caps

`GET /api/usage` counts running worker agents per harness across all boards and
sums each board's `director.harness_limits` caps. A harness missing from every
board's limits has no cap shown; `0` is a real cap (that harness is disabled).

### Claude Code

1. **Cached utilization** — first kanban reads Claude Code's own cached
   utilization block in `.claude.json` (`cachedUsageUtilization`). Kanban
   checks `$CLAUDE_CONFIG_DIR/.claude.json`, then `~/.claude.json`, then
   `~/.claude/.claude.json`, and uses the newest one. This has the weekly
   (`seven_day` / `weekly_all`) and session (`five_hour` / `session`)
   percentages, their reset times, and the timestamp Claude fetched them.
2. **Worker screen fallback** — if no cached utilization is found, kanban
   parses the `You've used N% of your weekly limit · resets ...` line printed
   on running Claude worker screens (and the session-limit equivalent). The
   parsed value and the time it was seen are cached in
   `<data-dir>/usage-claude-screen.json`, so the last seen value survives the
   line scrolling away or the worker stopping. Relative reset text such as
   `in 2h 30m` is resolved against the current time; an unrecognized reset
   string is still shown as printed.

### OpenCode

Kanban reads OpenCode's local SQLite database at
`$XDG_DATA_HOME/opencode/opencode.db` (default
`~/.local/share/opencode/opencode.db`) and sums `cost`, input/output/reasoning
tokens and cache read/write tokens for sessions updated in the last 7 days.
This is a **session-level approximation**: OpenCode's schema stores totals per
session rather than per message, so kanban filters `session_v2` rows by
`time_updated` and sums each matching session's whole lifetime columns. A
session created earlier and touched again inside the window therefore
contributes its entire history. `opencode stats --days 7 --json` produces the
same shape and its parser is covered by the same tests; kanban doesn't spawn
the CLI on every poll. The database is opened read-only.

Both the Claude `.claude.json` read and the OpenCode database query are cached
in memory for a few seconds, so multiple header polls and clients share one
local read instead of hitting disk on every refresh.

### Antigravity (`agy`)

Antigravity CLI exposes no local quota information kanban can read, so `agy`
shows running workers vs its cap only.
