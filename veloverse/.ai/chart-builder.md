# Advanced Stats graph builder — review plan

Keep the existing summaries. **Edit graphs** at “More ways to see your rides” opens a
numbered two-column list with **Add graph**, **Hidden graphs**, and per-card **Earlier**,
**Later**, **Edit** (local) or **Make a copy** (built-in), and **Hide**. Earlier/Later swap
neighbours in numbered order, even across rows; disable at ends. Focus and scroll follow
the card. Ellipsize long names before the buttons. Hide offers Undo until another layout
change or exit. Restore appends. Locals also have **Delete** in edit mode
(use a second action row if necessary). Confirm with Keep graph focused: “Move this file to
Charts / Deleted?” Move without overwriting; leave the card if the move fails. Recover by
moving the file back manually. Done returns to viewing.

**Start from** lists New graph, all 19 shipped files (including the two not shown by default),
and discovered local files, including hidden ones. Show the selected original at right.
Use a copy opens a new draft; Cancel creates nothing. Broken files link to their diagnostic
instead of the copy action. Externally obtained files go in the local Charts folder.
Saving a new graph appends it; the original and its position are unaffected.

## Exactly what the simple builder writes
One validated v1 file, one `history` stream from `rides`, one XY view and one accent layer.
Defaults: Weekly distance, Total distance, Week, Line, Last 90 days, All rides, Off.
Selectors open one list at a time. The Stats timeframe tabs do not apply to these cards;
hide them while arranging and say “Each graph has its own date range” at the section.
Names follow the choices until overridden (explicit default accent marks automatic names).
Custom titles are nonblank, 1–80 UTF-8 bytes. Repeat titles are fine; files get suffixes.

**What to show** picks one metric. Use `["value",op,field]` for grouped rides and
`["linear",unit,label]` for y. Each ride uses the same source field directly (Ride count
uses `["formula","value",1]`); remove “Total” from the per-ride axis label. Numeric means
are unweighted across recorded ride values; missing readings aren't zeros.

| Heading | Labels → operator, field, unit |
| --- | --- |
| Volume | Total distance → sum `metres/distance`; Riding time → sum `seconds/s`; Climbing → sum `climbed_m/height`; Ride count → count with JSON null and unit `rides`; Average speed → mean `average_ms/speed`. |
| Effort | Training load → sum `load/points`; Energy → sum `kj/kJ`; Average power → mean `average_w/W`; Weighted power (Normalized) → mean `weighted_w/W`; Peak power → max `max_w/W` (highest saved peak, not a duration record). |
| Heart and cadence | Average heart rate → mean `average_bpm/bpm`; Average cadence → mean `average_rpm/rpm`; Efficiency factor (EF) → mean `efficiency/W/bpm` (field `efficiency`, unit `W/bpm`). |

**Group by** determines both the x binding and allowed **Chart type** choices. Grouped
modes calculate one key using `formula` and use `["group",["period"],…]`, yielding sorted
unique keys. Line → `mark:"line",style:"markers"`; Columns → `mark:"bar"`; Dots → `mark:"point"`.

| Group by | period expression and axis | Chart types |
| --- | --- | --- |
| Day | `["day","$start"]`; `["time","day","Day"]` | Line, Columns, Dots |
| Week | `["week",["day","$start"]]` (Monday); `["time","day","Week of"]` | Line, Columns, Dots |
| Month | `["-",["day","$start"],["-",["dayofmonth",["day","$start"]],1]]`; `["time","month","Month"]` | Line, Columns, Dots |
| Day of week | `["weekday",["day","$start"]]`; `["linear","weekday","Day of week",[0,7]]` for fixed Mon–Sun category labels | Columns, Dots |
| Time of day | `["hour","$start"]`; `["linear","clock-hour","Start time",[0,24]]` for fixed local hour bins | Columns, Dots |
| Each ride | `["day","$start"]`, no group; `["time","day","Ride date"]` (same-day dots can overlap; append a start-hour formula for a clock-hour tooltip, plus the saved route label) | Dots only |

For weekday/hour Columns add `["formula","edge",["+","$period",1]]` after grouping, bind
`x:"period",x2:"edge"`; Dots instead bind x to a midpoint formula (`period+0.5`).
Other modes bind x to `period`. Use Dots when a grouping change disallows the current type.
Filter and smoothing are compact controls on the same screen:

| Control | Choices and v1 mapping |
| --- | --- |
| Date range | Last 30 / 90 / 365 days, All time → `scope:30/90/365/"all"`. Includes today, by local ride start. |
| Include rides | All rides: no filter; 30 min or more: first step `["filter",[">=","$seconds",1800]]`; Workouts only: `["filter",["not",["isnull","$workout"]]]` (no saved workout name → null); One route: `["filter",["=","$route",label]]` for one distinct saved route label, across maps. Use the history index, not arbitrary text: only nonempty names valid as v1 literals (at most 80 UTF-8 bytes, no leading `$`/`@`, existing text rules). Never truncate names to make a filter fit. |
| Smooth line | Off or Average over 3 groups → append `["mean","value","smooth",3]` and bind y to `smooth`. Line only; switching away clears it. Help: “Uses the last 3 groups with rides; starts at the third.” |

Omit empty groups, break lines on null readings. Keep the incomplete week/month point as
drawn by v1 (no per-point hollow markers); show “Current week is still in progress” or
“Current month is still in progress” under the preview and card when plotted, and flag a
clipped first bucket too. Do not write a second layer merely to style one point.
**Compare with is out for now:** separate v1 views autoscale separately; sharing dates
reliably with sparse metrics would add domain logic and halve the preview at 720p.
Preview uses the existing worker/evaluator/plotter, rider units, and latest draft only;
cancel stale work. No preview data goes to disk. No rides or no matches is valid.
Keep Cancel and Save visible on the same two-panel canvas at 1080p and 720p.

## Open, preserve, and diagnose

- **Fully editable:** strict v1 validation succeeds and the file structurally matches a
  whitelisted generated form. Decode the settings, re-encode and compare the entire
  parsed structure (ignoring object key order/whitespace, not extra keys or tuple order).
  Be conservative: equivalent hand-written forms need not match. On changed settings,
  regenerate only this proven form; with no changes, leave the file alone.
- **Partly editable:** valid v1 outside the whitelist. Offer Graph name; also offer Date
  range if every reachable ride-backed root explicitly has the same scalar scope token
  (integer or `"all"`); derived streams inherit and are not patched. Ignore non-ride roots
  such as `one`; never patch selected, implicit, or input scopes or guess a shared range.
  Offer the standard range choices plus the current value if different. Patch only changed
  top-level title and eligible scope token spans in the original bytes, validate again,
  never regenerate from the compiled chart. Preview normally with existing inputs and
  ride selector; explain what stays as-is.
  A copy is exact bytes when unchanged. Offer Show file location after saving.
- **Name and date range (6):** Power zones by week; Easy, moderate and hard by week;
  Monthly efficiency; Monthly power and heart-rate drift; Power after 1,000 and 2,000 kJ;
  Critical power and work reserve.
- **Name only (13):** Ride calendar; Power vs cadence; When you ride; Heart-rate drift
  within a ride; Ride average power; Ride load and weekly fitness ramp; Interval targets
  and actual power; Same step across matching workouts; Estimated work reserve through a
  ride; Planned and completed sessions; Planned and recorded load by plan week;
  Fitness, fatigue and form; Best power across two periods.
- **Won't open:** malformed JSON, rejected schema/unknown keys, or unsupported version.
  Never rewrite, auto-fix or silently downgrade. Add structured parser diagnostics with byte spans
  (including schema keys and offending operands), convert to 1-based line/column,
  and show filename, plain reason and read-only excerpt where available. Unsupported
  versions point to `version` and say what the game supports. For unreadable files or
  runtime data/limit errors without a source location, say so rather than invent a line.
  Detect changes on the chart worker while Stats is open, including errors with no ride
  history or a hidden graph open in the editor. Revalidate on change and refresh the
  card; keep dirty drafts separate and flag conflicts, never auto-overwrite them.

## Local files and controls

- Use `<rider profile>/Charts/<id>.chart.json`. Generate a lowercase ASCII title slug
  (fallback `graph`), valid identifier up to 32 chars, add a collision suffix within the cap
  and check case-insensitively, skipping OS-reserved names. No arbitrary paths, links,
  or renaming files for title changes. Shipped files are read-only.
- Save through a same-directory exclusive temporary file (not a chart suffix): validate
  bytes, flush, then atomically replace an unchanged local original, or publish with
  no-clobber for a new file; report failures without losing the draft. Recheck source
  bytes immediately before replace; detect external changes and offer Reload or Save a
  copy, never a forced overwrite. Ignore temp files in discovery. Cancel discards the
  draft, with Keep editing / Discard confirmation if dirty.
- Delete quarantines in `Charts/Deleted` (not scanned). Keep order and hidden IDs in versioned `Charts/layout.json`, never profile or ride files.
  IDs are tagged shipped resource IDs or local basenames, never list indexes. Start with
  the shipped 17 in current order plus discovered locals; append newly discovered IDs in
  deterministic order, retain missing IDs as placeholders in preferences but omit their
  cards. Publish the graph before updating layout; if that update fails the new file still
  appears by discovery. Write atomically; on damage, set it aside and use defaults.
  A newer layout also uses defaults but stays untouched and cannot be saved over.
- **No Steam Cloud in this delivery.** Keep both files and layout local together.
  The five Auto-Cloud patterns in `steam-release/README.md` do not cover Charts.
- Click, Tab/Shift+Tab or D-pad/stick between visible actions; Enter/A activates.
  Selectors trap focus until selection or Esc/B; arrows/D-pad navigate options.
  Use physical keyboard text entry, or system text entry where Steam already provides it;
  no in-game keyboard. Automatic names make typing optional. Esc/B closes the inner control.
  Keep the visible focus ring, scroll the focused row into view, return to the originating
  card or Add on close, and never make reordering or undo depend on drag or hover.
  “Show file location” reveals the safe local file in the desktop file manager where
  supported; otherwise show its path in-game. External editing isn't required to save a copy.

## Next stages after review

1. File model and diagnostics: engine-free builder → file → builder tests for all choices
   and compatible combinations; parsed/evaluated fixtures for calendar boundaries, filters,
   missing data, time bins, route literals, peak power and smoothing. Copy all 19 shipped files, byte-diff title/scope edits; check
   malformed/new-version/type errors with exact positions, reloads, collisions and failed writes.
2. Layout and screens: fixture profiles for default order, add, swap, hide, undo, restore, confirmed delete,
   restart, missing files and migration. Test focus, scrolling, text entry, Cancel and
   Save with mouse, keyboard and controller; no ride writes.
3. Live preview and QA: test cancellation/stale results, zero rides and external edits,
   then capture menu, picker, simple, partial, and broken at both resolutions. Add a
   short rider guide in `docs/` with an example and recovery steps.

Not in v1: sample-level builders, custom expressions/axes, multiple metrics or layers,
chart styles beyond Line/Columns/Dots, an in-game JSON editor, accounts, sharing or Workshop.
