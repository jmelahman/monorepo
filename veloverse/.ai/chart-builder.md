# Advanced Stats graph builder — review plan

Keep the existing Stats and Advanced Stats summaries. Add **Edit graphs** at the file-based
section (“More ways to see your rides”). Edit mode keeps the two-column cards, numbers them
in reading order, and shows **Add graph**, **Hidden graphs**, and per-card **Up**, **Down**,
**Edit** (local) or **Copy to edit** (built-in), and **Remove**. Up/Down swap neighbours in
reading order, even across rows; disable at ends. Done returns to viewing. Remove hides,
never deletes; offer Undo immediately (until the next layout change or leaving edit mode).
Hidden graphs can always be restored, appended at the end. Focus and scroll follow the card.

**Start from** lists New graph, all 19 shipped files (including the two not shown by default),
and discovered local files, including hidden ones. Show the selected original at right.
Use a copy opens a new draft; Cancel creates nothing. Broken files link to their diagnostic
instead of the copy action. No import flow: externally obtained files go in the local Charts
folder. Saving a new graph appends it; the original and its position are unaffected.

## Exactly what the simple builder writes

Use one validated v1 file, one `history` stream from `rides`, one XY view, one accent layer.
Defaults: Weekly distance, Total distance, Week, Line, Last 90 days, All rides, Off.
Each selector opens one choice list. Do not make the page's Week/Month/Year/All time tabs
change a saved graph's window. Labels and units follow the metric; no free-text expressions.

| Control | Choices and v1 mapping |
| --- | --- |
| Graph name | `title`; 1–80 UTF-8 bytes, nonblank, existing plain-text rules. Name is independent of filename. |
| What to show | Total distance: `[["value","sum","metres"]]`, unit `distance`; Riding time: sum `seconds`, `s`; Elevation gained: sum `climbed_m`, `height`; Ride count: count with JSON null, `rides`; Average ride power: mean `average_w`, `W` (each recorded ride average counts equally, not each second). |
| Group by | Day: `["day","$start"]`; Week: `["week",["day","$start"]]` (Monday); Month: `["-",["day","$start"],["-",["dayofmonth",["day","$start"]],1]]`. Append as `period` with `formula`; `["group",["period"],…]` produces sorted unique dates. |
| Chart type | Line: `mark:"line",style:"markers"`; Columns: `mark:"bar"` (regular). Bind layer `data:"history",x:"period",y:"value"`, except smoothed y below. Axes: auto `["time","day","Day" or "Week of"]` or `["time","month","Month"]`, and `["linear", unit, metric label]`. |
| Date range | Last 30 / 90 / 365 days, All time → `scope:30/90/365/"all"`. Includes today in local civil days; edge buckets may be partial. |
| Include rides | All rides: no filter; Rides of 30 min or more: first step `["filter",[">=","$seconds",1800]]`. |
| Smooth line | Off or Average over 3 groups → append `["mean","value","smooth",3]` after grouping and bind y to `smooth`. Only for Line; selecting Columns clears smoothing. Say “uses the last 3 groups with rides; starts at the third; missing readings are not zero.” |

Groups without rides are omitted, not zero-filled; lines connect plotted groups, with null
values breaking the line. Use normal rider units and the normal no-data message. The preview
uses the existing worker, evaluator and plotter with the current draft and rider units;
cancel superseded requests and publish only the latest draft. No preview data goes to disk.
Empty history or a filter with no matches is a valid graph, not a validation failure.
Keep Cancel and Save visible; same two-panel screen at 1080p and 720p on the design canvas.

## Open, preserve, and diagnose

- **Fully editable:** strict v1 validation succeeds and the file structurally matches a
  whitelisted generated form. Decode the settings, re-encode and compare the entire
  parsed structure (ignoring object key order/whitespace, not extra keys or tuple order).
  Be conservative: equivalent hand-written forms need not match. On changed settings,
  regenerate only this proven form; with no changes, leave the file alone.
- **Partly editable:** valid v1, but not a full match (e.g. workout targets and actuals).
  Offer only Graph name; no fake controls for the rest. The normal renderer previews the
  entire original, including its own ride selector, legends and layers, under the draft name.
  Keep the source bytes and the validated top-level title token span; patch just that token
  with an escaped JSON string, validate again, and leave every other byte untouched. A copy
  uses the same patch (or exact bytes if unchanged), never a rebuilt compiled graph.
- **Won't open:** malformed JSON, rejected schema/unknown keys, or unsupported version.
  Never rewrite or silently downgrade. Add structured parser diagnostics with byte spans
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
  and check case-insensitively. Skip OS-reserved names; no arbitrary paths, links, or
  renaming existing files when the title changes. Shipped files are read-only.
- Save through a same-directory exclusive temporary file (not a chart suffix): validate
  bytes, flush, then atomically replace an unchanged local original, or publish with
  no-clobber for a new file; report failures without losing the draft. Recheck source
  bytes immediately before replace; detect external changes and offer Reload or Save a
  copy, never a forced overwrite. Ignore temp files in discovery. Cancel discards the
  draft, with Keep editing / Discard confirmation if dirty.
- Keep order and hidden IDs in versioned `Charts/layout.json`, never profile or ride files.
  IDs are tagged shipped resource IDs or local basenames, never list indexes. Start with
  the shipped 17 in current order plus discovered locals; append newly discovered IDs in
  deterministic order, retain missing IDs as placeholders in preferences but omit their
  cards. Publish the graph before updating layout; if that update fails the new file still
  appears by discovery. Write layout atomically; report errors and keep prior state.
- **No Steam Cloud in this delivery.** Keep both files and layout local together.
  The five existing Auto-Cloud patterns in `steam-release/README.md` do not cover Charts;
  no Steamworks, profile or device-file changes.
- Click, Tab/Shift+Tab or D-pad/stick between visible actions; Enter/A activates.
  Selectors trap focus until selection or Esc/B; arrows/D-pad navigate options.
  Name uses normal keyboard text entry or a focusable on-screen keyboard (system
  text entry where supported, in-game fallback); Esc/B first closes the inner control.
  Keep the visible focus ring, scroll the focused row into view, return to the originating
  card or Add on close, and never make reordering or undo depend on drag or hover.
  “Show file location” reveals the safe local file in the desktop file manager where
  supported; otherwise show its path in-game. External editing isn't required to save a copy.

## Next stages after review

1. File model and diagnostics: engine-free builder → file → builder tests for all choices
   and compatible combinations; parsed/evaluated fixtures for calendar boundaries, filters,
   missing data and smoothing. Copy all 19 shipped files, byte-diff title-only edits; check
   malformed/new-version/type errors with exact positions, reloads, collisions and failed writes.
2. Layout and screens: fixture profiles for default order, add, swap, hide, undo, restore,
   restart, missing files and migration. Test focus, scrolling, text entry, Cancel and
   Save with mouse, keyboard and controller; no ride writes.
3. Live preview and QA: test cancellation/stale results, zero rides and external edits,
   then capture menu, picker, simple, partial, and broken at both resolutions. Add a
   short rider guide in `docs/` with an example and recovery steps.

Not in v1: sample-level builders, custom expressions/axes, multiple metrics or layers,
chart styles beyond Line/Columns, an in-game JSON editor, accounts, sharing or Workshop.
