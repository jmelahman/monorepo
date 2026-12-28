# Custom Stats charts — format 1, for review

One UTF-8 JSON object per `.chart.json`. Workshop ships data, not code. Keep the
existing Stats page. Use Unreal's `FJsonSerializer` where the game already reads
saves; for chart files propose vendoring **RapidJSON** (pinned, MIT), using its
iterative SAX reader with UTF-8 validation in the engine-free core. Check keys
before inserting them; a DOM that silently overwrites duplicates isn't enough.
No network dependency at runtime or in tests.

## File fields

Tables below are exhaustive. **Required** means no default. No JSON null unless
listed. An identifier is ASCII `[A-Za-z_][A-Za-z_0-9]{0,31}`; names beginning
`_` are reserved. A field is an identifier in the input schema. An output is a
new identifier, never an overwrite. Text is plain UTF-8 (no control characters
or bidi controls), 1–80 bytes unless noted. Numbers are finite binary64, absolute
value at most 10^100; integers must be exact. Array lengths below include endpoints.

| Object | Key | Type and default |
|---|---|---|
| Chart | `version` | required integer, exactly 1 |
| | `title` | required text |
| | `data` | required array of 1–6 stream objects, in dependency order |
| | `views` | required array of 1–2 view objects, drawn top to bottom |
| Stream | `id` | required unique identifier, not a built-in source name |
| | `from` | required built-in name below or earlier stream ID |
| | `scope` | `"selected"`, `"all"` or integer 1–3650 (trailing civil days including today); default selected for samples and intervals, all for other ride-backed sources. Scope is accepted only by rides/samples/zones/segments/efforts/intervals. |
| | `steps` | array of transform tuples; default [], 24 total across the file |
| View | `x`, `y` | required axis tuples (below) |
| | `coord` | `"xy"` (default) or `"polar"` |
| | `facet` | categorical field, absent = one panel. Union across layers, at most 8 distinct non-null values; axes shared across panels. |
| | `layers` | required array of layer objects, 1–8 total across views |
| Layer | `data` | required stream ID |
| | `mark` | required: `line`, `area`, `bar`, `point`, `cell`, `rule`, `band`, `text`, `arc` |
| | `x`, `y`, `x2`, `y2` | field bindings; none by default. Required/allowed by mark below. |
| | `series` | categorical field; absent = one series; at most 16 values per layer across all facets. |
| | `role` | palette role below, default `accent` |
| | `color`, `size` | numeric field, absent = no ramp / fixed size. Color allowed for point/cell/bar/arc; size only for point. |
| | `stack` | boolean, default false; true only for area/bar with series, non-log numeric y, no y2 |
| | `label` | legend text, default none (series still get keys) |
| | `text` | field for text mark, required there, otherwise forbidden |
| | `tip` | array of up to 6 `[field, unit, label]` tuples, default [] (extra tooltip entries) |

Axis tuple: `[scale, unit, label, domain?]`. First three required. Scales:
`linear`, `log` (base 10), `time` (civil days, unit day), `category`
(unit raw). Domain defaults to auto, or `[low, high]` finite ascending
numbers (positive for log; whole days for time; forbidden for category).
Polar requires explicit linear x domain (one revolution), linear y with
zero lower bound (explicit or auto), and only arc/point marks. Units below.
A categorical field is text, boolean or integer. Mixed kinds are not allowed.

All marks need x/y except rule (exactly one of x/y) and band (exactly x/x2
or y/y2). Cell needs x2/y2; arc needs x2 and uses y as its outer radius.
Bar may take x2 for exact bin edges; area may take y2 for a baseline.
Bar/area/arc otherwise start at zero; zero-baseline marks cannot use log y.
No other secondary positions. Secondary positions require continuous axes.
Stack uses ascending series keys and separate positive/negative baselines;
absent series at an x contributes no height. Reject repeated x per
facet/series for stacks and paths (line/area); aggregate or add a series first.
Null y breaks a path at that x. No interpolation across a null or across series.
No author fonts, HTML, images, URLs, paths, callbacks or interactivity scripts.

## Expressions and transforms

Expressions are JSON trees, not strings to execute. Complete grammar:
`expr = number | boolean | null | string | [op, expr...]`. A string starting
with `$` is a field reference (e.g. `"$watts"`); starting with `@` is one of
the constants below (or `"@prev"` within a recurrence body); other strings are
literal text. No escape for those two prefixes in v1. Type-check both branches
against the current schema, even if only one branch runs. Null is valid for
any nullable result; otherwise no implicit coercion. Max depth 12 (literal
depth 1), 64 nodes per expression, 2,048 nodes per file.

| Full operator list | Arguments and result |
|---|---|
| `+`, `-`, `*`, `/`, `mod`, `pow`, `min`, `max` | two numbers → number; mod uses x − floor(x/y)·y, y > 0 |
| `abs`, `floor`, `log`, `exp` | one number → number; natural log, positive argument |
| `=`, `!=` | two compatible scalars → boolean (exact equality; no tolerance); text compares UTF-8 bytes |
| `<`, `<=`, `>`, `>=` | two numbers → boolean |
| `and`, `or`, `not` | two, two, one booleans respectively; three-valued logic (false AND null = false; true OR null = true); short circuit |
| `if`, `coalesce`, `isnull` | boolean + two same-type branches (null condition → null); two same-type values (first non-null); one value (boolean result). Lazy branches/fallback. |
| `day`, `hour` | one civil timestamp (seconds) → civil day index or whole hour 0–23 |
| `weekday`, `week`, `month`, `year`, `dayofmonth` | one whole civil day → Monday=0…Sunday=6, Monday's day index, month 1–12, year, or day of month 1–31 |

Null propagates except as stated, including `null = null`. Divide by ±0,
invalid domain (including negative base to fractional power and 0 to
nonpositive power), invalid date, overflow, NaN or magnitude above the
numeric cap → null. Underflow may round to zero; canonicalize −0 to 0.
Check each arithmetic result, including aggregate accumulators, not just
the final cell. A failed accumulator is null (not silently a partial sum).

Each step is an exact tuple. Slots marked ? may be omitted only at the end.
All writes append a column unless the step explicitly replaces rows.
`keys` is 0–4 distinct fields (default [] where optional); null is a group
key but never a join match. All window steps use input row order within
partition keys; sort first when needed. Rows initially have source order.

| Tuple | Effect |
|---|---|
| `["filter", expr]` | keep only true; boolean expression required |
| `["formula", out, expr]` | append scalar result |
| `["bin", field, low, high, width, outLow, outHigh]` | numeric; 1–256 bins, width > 0, ceil((high−low)/width) bins, all half open, last ends at high. Null/outside → two nulls; no clamping. Compute edges by integer index, reject non-increasing edges. |
| `["group", keys, aggregates]` | replace by keys + 1–8 aggregate columns, keys in ascending tuple order (null last); no input → no groups, even with empty keys |
| `["sort", orders]` | stable sort on 1–4 distinct `[field,"asc"/"desc"]` pairs; null last both ways |
| `["total", field, out, keys?]` | running numeric sum, starts zero; null outputs null without adding |
| `["mean", field, out, n, keys?]` | trailing mean over n rows, including current, integer 1–1024; null until n rows, all must be non-null |
| `["ewma", field, out, tau, keys?]` | starts at zero, then s += (value−s)·(1−exp(−1/tau)); tau numeric 1–3650 in rows; null outputs null and leaves state unchanged |
| `["lag", field, out, n?, keys?]` | value n rows back, integer 1–1024, default 1; absent row → null |
| `["diff", field, out, n?, keys?]` | current minus lag, same defaults, numeric field |
| `["join", rightId, pairs, columns]` | left lookup only; earlier stream ID, 0–4 distinct `[leftField,rightField]` pairs of compatible types, 1–8 `[rightField,out]` pairs. Right keys must be unique (ignore null keys). Empty pairs = singleton right/zero matches if empty. Missing match → nulls. No changes to left row count/order. |
| `["fit", x, y, slopeOut, interceptOut]` | unweighted least-squares line with intercept; replace table with those two numbers in one row, or zero rows if <2 valid pairs, zero x variance or bad arithmetic |
| `["scan", out, seed, expr, keys?]` | numeric bounded recurrence; numeric literal seed per partition, body uses numeric `@prev`. Evaluate once per row, updating state only on non-null result; output null on failure. No access to other scans' state (earlier output columns are ordinary fields). |

Aggregate tuple `[out, op, field, p?]`: ops `sum`, `mean`, `max`,
`percentile`, `count`. Input numeric except count (any scalar; JSON null
field counts rows). Ignore null inputs, count returns zero for no valid
values; other ops return null. Only percentile takes required numeric p
in [0,100]; sort valid values, linearly interpolate at (n−1)·p/100.
Fit uses a centered two-pass sum of products, slope = Sxy/Sxx, intercept =
mean(y) − slope·mean(x). Total/mean use bounded accumulators (rolling mean
may use a ring and fixed-depth pairwise sum tree so invalid windows recover);
failed recurrence state updates (including EWMA) do not erase the last valid state.

## Sources and saved data

Below, columns are numeric unless marked text (T) or boolean (B).
Identities are opaque text, not paths; `ride` is a local stable ID for a save.
Source order is oldest start first (ties by ride ID), then natural row index
unless noted. Future dates are excluded by day scopes, not by `all`.
Select a ride through Stats (default newest, no selection if empty).

| Source | Columns and units | Where it comes from |
|---|---|---|
| `rides` | `ride`, `route`, `map`, `workout` (T); `start` (civil s), `ftp_w` (W), `weight_kg` (kg), `max_bpm` (bpm, ride setting) | `RideRecord.h/.cpp`: `FRideEntry` and ride JSON root `started,route,map,workout,ftp_w,weight_kg,max_bpm`; workout and weight need reading from the root, not currently on the entry. |
| `rides` continued | `seconds` (s), `metres,climbed_m` (m), `average_w,weighted_w,max_w` (W), `kj` (kJ), `average_rpm` (rpm), `average_bpm,peak_bpm` (bpm), `average_ms` (m/s), `relative_power,variability` (ratios), `load` (points), `efficiency` (W/bpm), `drift_pct` (%) | `summary` JSON via `SummaryOf/FSummary`: same keys except `weighted_w ← normalized_w`, `peak_bpm ← max_bpm`, `relative_power ← intensity`, `variability ← vi`, `load ← tss`, `efficiency ← ef`, `drift_pct ← decoupling_pct`. Retain the reader's variability/efficiency fallback for older saves; nonpositive efficiency and absent drift are null. |
| `samples` | `ride` (T), `start` (civil s), `ftp_w` (W), `max_bpm` (bpm setting), `second` (riding s from 1), `metres` (m), `watts` (W), `rpm`, `bpm`, `speed_ms` (m/s), `elevation_m,east_m,south_m` (m) | `FRideRecorder::LoadSamples/FSample`, one row per second from ride JSON `samples.m,w,rpm,bpm,ms,ele_m,east_m,south_m`, ride metadata as above. Whole selected files, not wall time; keep coasting zero, heart rate ≤0 is null. Missing fields never become sensor zero. |
| `zones` | `ride` (T), `start` (civil s), `zone` (1–7), `seconds` (s) | `summary.zone_seconds` in order; recorded ride FTP, not today's. |
| `segments` | `ride,name` (T), `start` (ride start, civil s), `segment` (1-based occurrence), `seconds` (s), `watts` (W), `rank,of` (counts), `pr` (B) | ride JSON `climbs`, saved from `FRideSegments::Results`; no start/end sample or lap boundary. No general laps source until actual lap timings are saved. |
| `efforts` | `ride` (T), `start` (civil s), `duration` (s), `watts` (W) | `curve_w` at `RideReview.h::CurveDurations` (1, 5, 15, 30, 60, 120, 300, 600, 1200, 1800, 3600, 7200 s); else `summary.best_w` at 5/60/300/1200/3600 s. As in `Best`, propagate positive longer efforts backwards by max per ride (equivalent before or after combining rides); omit durations still without a positive value. |
| `days` | `date` (civil day), `load` (points), `rides` (count) | exactly 270 ascending days through today, grouped by ride start, same lead-in as `URideMenu::WorkOutStats`. Empty days zero; a day with rides but no known loads is null, not a rest day. No rows when no rides in the 270 days. |
| `intervals` | `ride,workout,revision,label` (T), `start` (civil s), `step` (1-based integer), `seconds` (ridden s), `planned_w,actual_w` (W) | **Needs new saves**: snapshot an opaque immutable workout-definition revision, ordered step index/label, and `FWorkoutPlayer::BlockStats` seconds, total target and actual watt-seconds while ridden. Divide sums by seconds; free step planned value null; omit zero-time steps. Targets include in-ride bias. Sort by ride then step. |
| `plan_sessions` | `plan,workout,note` (T), `session` (1-based index), `week` (1-based plan week), `done` (B), `planned_load,actual_load` (points) | active `BuiltInPlans()` entry in `TrainingPlan.h`; `FRideProfile::IsPlanSessionDone(session−1)` (including its legacy migration); planned via `FWorkout::Tss()` for named built-in. Sort by session; no active plan → no rows. Actual needs the new link below. |
| `one` | no columns, one row | seed for constants and guides; no saved file |

Chart constants: `@ftp_w` (W), `@weight_kg` (kg), `@max_bpm` (bpm)
from the loaded profile (defaults 175/80/190 before setup); `@today` (civil
day) from the host's local date, frozen for the evaluation. `@prev` is not a
profile constant. No direct filenames, positions outside saved columns, rider
names, or raw profile access from a chart.

`RideImport.h` imports FIT/GPX into the same summary/sample JSON; it resamples
to 1 Hz, compresses pauses and discards original per-record wall-clock time.
A zero-power or zero-cadence sample can't distinguish missing sensor from
coasting in existing saves, including imports. Imported laps/targets aren't
preserved. The saved workout name cannot establish definition, skipped steps,
bias changes or actual interval boundaries. Do not guess from today's
workout library. For future plan load, save plan ID, enrollment ID and session
index on rides launched from that session; keep enrollment ID in the profile.
Take the latest linked ride for each done session. A manual tick, an unlinked
ride or an old enrollment has no actual load. Show a partial recorded total
and count of linked sessions, never fill from planned load. True historical
W′ capacity, environmental conditions and timezone offsets are not known.

**Cheap vs. samples.** Summary, effort, zone, segment and day streams use only
summary/root values; new interval results and plan links belong in that same
small index. Current History parses the whole JSON including sample arrays.
Build a small local summary index on save/import/delete; for older files do
one bounded worker pass that skips sample tokens, without materializing them.
Cold I/O still reads those files. Only `samples` reads and decodes every
selected ride's per-second payload; scatter and within-ride drift need one,
durability needs each ride in its range, and W′ balance needs the selected
ride plus cached best efforts. No implicit per-ride backfills. Cache decoded
columns by ride ID + file revision in a 64 MiB LRU; summary entries by the same
key (after upgrade validate replacement files too). Cache final card results
up to 32 MiB, keyed by validated file bytes, relevant data revisions,
selection, profile constants, and today. Units, size and focus only invalidate
layout as needed. Coalesce in-flight reads and cancel stale generations on
the worker; don't publish stale results. Do not persist derived Workshop
results or upload ride data.

**Dates and units.** Treat saved `started` as a local *wall-clock label* even
with its serialization's Z suffix: native rides use `FDateTime::Now()`;
imports add the import-time local offset before saving. Use a proleptic
Gregorian civil calendar (years 1–9999), store start as seconds from civil
1970-01-01, floor-divide by 86400 for day (also before 1970); no DST day-length
arithmetic or leap seconds. Week starts Monday 00:00; key by date, not bare
week number. A ride belongs wholly to its start day/week. Timezone travel
does not move old rides; today's date changes with the local clock. V1 has
no timezone selector and makes no claim about reconstructing UTC.
Formula inputs, thresholds and domains do not change with display units.
Axis/tooltip unit enums: `raw`, `day` (date), `s`, `distance` (m → km/mi),
`height` (m → m/ft), `speed` (m/s → km/h or mph), `mass` (kg → kg/lb),
`W`, `rpm`, `bpm`, `kJ`, `W/bpm`, `%`, `points`. Display conversions
use `Units.h` (1609.344 m/mi, 3.28084 ft/m, 2.20462 lb/kg); leave other
units as-is. Authors select units for derived fields; no dimensional
inference. A tooltip formats null as “—”.

**Stats parity.** Prefer saved values over recomputing rounded samples.
`RideStats.h`: weighted power = fourth root of mean of fourth powers of
complete 30-s rolling means (plain mean below 30 s); relative power =
weighted / max(FTP,1); load = sample count / 3600 × relative power² × 100.
Zones use inclusive lower bounds at 55/75/90/105/120/150% of ride FTP.
Efficiency = weighted power / mean of positive heart rates, if mean >1 bpm
(a W/bpm ratio, not a mechanical-efficiency percentage). Drift keeps only
power >1 W and heart rate >30 bpm, requires 600 valid seconds, splits at
floor(n/2), uses independent weighted power in each half, and reports
100 × (first efficiency − second) / first when both exceed 0.0001.
The sample chart may differ slightly from the saved drift (saved sample
rounding can change values and eligibility); the monthly chart uses saved
drift, no Stats-style backfill of up to 24 older rides. Fitness/fatigue use
the same 180-day warmup before 90 displayed days, zero initial state,
`1−exp(−1/42)` and `1−exp(−1/7)`, and yesterday's difference for form;
weekly ramp is current fitness minus fitness seven days earlier, sampled
once per week on today's weekday (including today). The power comparison
is lifetime now vs lifetime as of the end of day today−90, not the current
Stats recent-90 vs all-time view; no future timestamps included. The
three-way split is an explicit custom power grouping (zones 1–2 / 3 / 4–7),
not a physiological threshold test. Plan load uses the existing workout
estimate (ridden steps, free at half FTP, targets sampled at mid-second).
The two-parameter critical-power fit and W′ model are estimates new to Stats.

## Evaluation, limits and rider messages

1. Read at most 64 KiB of chart bytes. Validate JSON (max nesting 20), reject
   duplicate/unknown keys and wrong types, resolve prior dependencies, type-check
   formulas/marks, and check literal sizes, transform/view/layer counts before
   touching ride data. Max 64 columns per stream at every step; source strings
   cap at 256 UTF-8 bytes (long labels clipped safely, IDs never truncated).
2. Snapshot the index, profile, ride selection and today. Preflight requested
   source counts/bytes including repeated scans; evaluate only reachable
   streams (validate all definitions). Missing data is null, not guessed;
   malformed input saves are skipped with “Some saved rides could not be read.”
   Ordinary no-match joins, missing sensors and short histories don't fail a card.
3. On one cancellable background worker run streams in declaration order and
   steps left to right. Use stable merge sorts and sorted lookups (no unbounded
   hash collision cost); percentile sorts within groups, never repeatedly per
   row. Release intermediates after last use. Keep joined fields nullable and
   measure fitted/window arithmetic in binary64. No user callbacks, fan-out,
   recursive queries or implicit cross-products.
4. Check facets/series and count drawable marks before preparing geometry.
   Derive stacks/ranges, split paths at gaps, build bounded hit targets.
   On success publish an immutable result; do not compute transforms on paint.

| Limit | Why |
|---|---|
| 10,000 indexed rides per evaluation; ≤100,000 rows per table, ≤86,400 samples per ride, ≤250,000 samples scanned in total | 1,000 rides fit summary charts; one full imported ride fits; don't silently truncate long-history metrics. Reusing one decoded stream doesn't reread samples. |
| ≤8 MiB per ride JSON, ≤128 MiB of ride JSON read per evaluation | Bound cold I/O; index maintenance is a separate incremental job, sliced by the same read budget, with progress. |
| ≤8,192 marks or path vertices across all facets/views, ≤8 facets/view and ≤16 series/layer | Keep paint and hover bounded. No implicit downsampling; use a bin and aggregate to reduce. |
| 10 million work credits; 128 MiB evaluator working set, separate from cache limits | Charge one per row visit, expression node, scalar operation, scalar cell copy or scalar key comparison, including setup, sorting, derived layouts and hit-index builds. String comparisons have a byte cap. Check before each charged operation or reserve a safe upper bound for a batch. Charge cache hits for the same logical source/transform work, so the same file doesn't fail based on cache state. Hard-stop at the cap, never wait for arbitrary input. |

Reject an over-limit source before decoding it (use indexed counts/bytes or
a bounded token count pass); derived cardinalities are checked before
allocation/use as they become known. At most 24 steps, at most 100k inputs to
one sort, no row-expanding step, no unmetered linear scan in a window, and
a checked byte budget including buffers/strings. Check cancellation at least
every 1,024 charged operations and each ≤64 KiB I/O chunk; queue only visible
cards and cancel obsolete ones. Preflight doesn't promise that every larger
data set will fit: no partial card on a limit. Set wall-time targets in QA,
not an allow/deny rule that changes with the machine.

| Refused or empty | Card message |
|---|---|
| Malformed JSON, duplicate key, invalid UTF-8, bad field/type/enum or unknown op/column | “Chart file is invalid: {short reason}.” |
| Newer integer version / unsupported older version | “This chart needs a newer game version.” / “This chart format is no longer supported.” |
| Path/URL, scripts, markup-as-instructions, external fonts/assets, undeclared references, cycles | “Chart file is invalid: unsupported field or value.” Plain labels are escaped as text, never interpreted. |
| Byte/depth/operation/memory/sample/facet/mark cap | “Chart is too large. Use fewer rides or group the data.” |
| Nonunique join key or repeated path/stack x | “Chart has repeated keys. Group the data first.” |
| No plottable values after filtering/null/log rules | “No data for this chart.” If the selected ride has only legacy workout data: “Interval results weren't saved for this ride.” For no valid fit: “Not enough best efforts for a fit.” |

Clamp diagnostics to 120 display bytes at a character boundary, strip controls,
and never show a save path, raw JSON or stack trace. Numeric faults yield null,
not a file failure. If all actual data are missing, guides alone don't count.

## Slate cards

Build an engine-free layout from measured text sizes and normalized coordinates;
paint with Slate (`SlatePainter.h` and `RideMenuStyle.h`), clipped to the card.
Reserve title, compact legend, label gutters and plot rectangle in that order;
share both domains across layers/facets of a view. Category keys sort by
numeric/boolean or byte order. Numeric/time auto domains use drawable data
in input units (guides do not extend them); include baselines for bars/areas,
and stack extents; single values get ±1 day or ±max(1,5% of magnitude), log
singletons divide/multiply by 10. A null position or a nonpositive log position is a gap. Noninteger
numeric categories or nonincreasing secondary edges are skipped. Null
facet or series keys are omitted. Clip to explicit domains. Sort paths by x within series. Bars without
x2 use category width or 80% of nearest numeric x spacing (24 Slate units
when alone), stick to the bin exactly with x2. Draw band/line rules full span,
cell as an edge-to-edge rectangle, arc as a wedge clockwise from twelve
o'clock, y as radius. Numeric color uses a monotone ramp from quiet to the
role hue; numeric size maps to 3–10 Slate-unit diameters; both normalize
over visible finite values in the layer (constant → midpoint, null → quiet
or minimum). Text marks draw plain numbers/strings, skip null, and elide to
available width. Use at most 24 segments per arc and bounded batched geometry.

Roles: `accent` (rider theme), `ink`, `muted`, `sky`, `heart`,
`fatigue`, `ok`, `zones` (existing ZoneHex for integer series 1–7).
Use contrasting dashes/points/patterns or grouped labels as well as color.
For other series cycle the fixed game roles starting at the requested role;
differentiate repeats with patterns. Legend follows layer then series order,
with ramp/size range when used. Use 3–7 legible ticks (1/2/5 numeric steps,
log powers, calendar boundaries for time); at small widths reduce to 2–3,
wrap/elide legend, and reflow facet grid to one column below 640 Slate units.
Below 240×120 plot allowance, offer “Expand chart” instead of tiny axes.
Never drop data just to fit. QA at 1920×1080 and 1280×720.

Hover snaps to a hit mark/vertex (nearest within 12 Slate units, ties by
layer then stable row index); show chart/series label, x/y with units and
extra tooltip fields. Heat cells and wedges use shape containment first.
Use a worker-built hit index, or a bounded scan only on pointer movement;
never a widget per point. Tab/D-pad enters the card and its controls; Enter
or controller Accept enters inspection. Left/right step through x, up/down
cycle layers/series at that x (or nearest x in target series); shoulder
buttons and Page Up/Down change panel; Escape/B exits inspection and returns
focus to card. Visible focus, same tooltip for mouse/focus and accessible
spoken labels; empty/error cards still expose their message and allow exit.

## Eight shipped files

**Fitness, fatigue and form** — daily load models, with form taken before the day's ride.

```json
{
  "version":1,"title":"Fitness, fatigue and form",
  "data":[{"id":"trend","from":"days","steps":[
    ["ewma","load","fitness",42],["ewma","load","fatigue",7],
    ["formula","balance",["-","$fitness","$fatigue"]],["lag","balance","form"],
    ["filter",[">=","$date",["-","@today",89]]]
  ]}],
  "views":[{"x":["time","day","Day"],"y":["linear","points","Load points"],
    "layers":[
      {"data":"trend","mark":"line","x":"date","y":"fitness","role":"sky","label":"Fitness"},
      {"data":"trend","mark":"line","x":"date","y":"fatigue","role":"fatigue","label":"Fatigue"},
      {"data":"trend","mark":"line","x":"date","y":"form","role":"ink","label":"Form"}
    ]}]
}
```

**Ride calendar** — daily load by Monday-start week and weekday (Mon = 0).

```json
{
  "version":1,"title":"Ride calendar",
  "data":[{"id":"calendar","from":"days","steps":[
    ["filter",[">=","$date",["week",["-","@today",84]]]],
    ["formula","monday",["week","$date"]],["formula","next",["+","$monday",7]],
    ["formula","weekday",["weekday","$date"]],["formula","edge",["+","$weekday",1]]
  ]}],
  "views":[{"x":["time","day","Week of"],"y":["linear","raw","Day of week (Mon = 0)",[0,7]],
    "layers":[{"data":"calendar","mark":"cell","x":"monday","x2":"next","y":"weekday","y2":"edge",
      "color":"load","label":"Daily load","tip":[["date","day","Ride day"],["load","points","Load"],["rides","raw","Rides"]]}]}]
}
```

**Power-duration now and 90 days ago** — compares both lifetime curves at the saved durations.

```json
{
  "version":1,"title":"Best power now and 90 days ago",
  "data":[
    {"id":"current","from":"efforts","steps":[
      ["filter",["<=",["day","$start"],"@today"]],
      ["group",["duration"],[["best","max","watts"]]]
    ]},
    {"id":"earlier","from":"efforts","steps":[
      ["filter",["<=",["day","$start"],["-","@today",90]]],
      ["group",["duration"],[["best","max","watts"]]]
    ]}
  ],
  "views":[{"x":["log","s","Duration"],"y":["linear","W","Best power"],"layers":[
    {"data":"current","mark":"line","x":"duration","y":"best","role":"sky","label":"Now"},
    {"data":"earlier","mark":"line","x":"duration","y":"best","role":"muted","label":"As of 90 days ago"}
  ]}]
}
```

**Power vs cadence** — selected ride, 25 W × 5 rpm scatter buckets sized by seconds, with 90 rpm and FTP guides.

```json
{
  "version":1,"title":"Power vs cadence",
  "data":[
    {"id":"scatter","from":"samples","steps":[
      ["bin","rpm",0,200,5,"rpm_low","rpm_high"],
      ["bin","watts",0,2000,25,"w_low","w_high"],
      ["filter",["and",["not",["isnull","$rpm_low"]],["not",["isnull","$w_low"]]]],
      ["group",["rpm_low","w_low"],[["seconds","count",null]]],
      ["formula","cadence",["+","$rpm_low",2.5]],["formula","power",["+","$w_low",12.5]]
    ]},
    {"id":"guides","from":"one","steps":[["formula","cadence",90],["formula","power","@ftp_w"]]}
  ],
  "views":[{"x":["linear","rpm","Cadence",[0,200]],"y":["linear","W","Power",[0,2000]],"layers":[
    {"data":"scatter","mark":"point","x":"cadence","y":"power","size":"seconds","tip":[["seconds","s","Time in bucket"]]},
    {"data":"guides","mark":"rule","x":"cadence","role":"muted","label":"90 rpm"},
    {"data":"guides","mark":"rule","y":"power","role":"muted","label":"Current FTP"}
  ]}]
}
```

**Power zones by week** — stacked time across the seven recorded ride power zones.

```json
{
  "version":1,"title":"Power zones by week",
  "data":[{"id":"weekly","from":"zones","scope":90,"steps":[
    ["formula","monday",["week",["day","$start"]]],
    ["formula","next",["+","$monday",7]],
    ["group",["monday","next","zone"],[["seconds","sum","seconds"]]]
  ]}],
  "views":[{"x":["time","day","Week of"],"y":["linear","s","Time in zone"],"layers":[
    {"data":"weekly","mark":"bar","x":"monday","x2":"next","y":"seconds","series":"zone","role":"zones","stack":true}
  ]}]
}
```

**Ride start hour** — local start counts in one-hour wedges; midnight at the top.

```json
{
  "version":1,"title":"When you ride",
  "data":[{"id":"clock","from":"rides","steps":[
    ["formula","hour",["hour","$start"]],["group",["hour"],[["rides","count",null]]],
    ["formula","end",["+","$hour",1]]
  ]}],
  "views":[{"coord":"polar","x":["linear","raw","Start hour",[0,24]],"y":["linear","raw","Rides"],"layers":[
    {"data":"clock","mark":"arc","x":"hour","x2":"end","y":"rides","color":"rides"}
  ]}]
}
```

**Heart-rate drift within a ride** — compares half efficiencies and reports their drop; splits only valid riding samples.

```json
{
  "version":1,"title":"Heart-rate drift within a ride",
  "data":[
    {"id":"active","from":"samples","steps":[
      ["filter",["and",[">","$bpm",30],[">","$watts",1]]],["scan","n",0,["+","@prev",1]]
    ]},
    {"id":"counted","from":"active","steps":[["group",[],[["count","count",null]]]]},
    {"id":"halves","from":"active","steps":[
      ["join","counted",[],[["count","count"]]],["filter",[">=","$count",600]],
      ["formula","half",["if",["<=","$n",["floor",["/","$count",2]]],1,2]],
      ["mean","watts","rolling",30,["half"]],["formula","fourth",["pow","$rolling",4]],
      ["group",["half"],[["fourth_mean","mean","fourth"],["heart","mean","bpm"]]],
      ["formula","efficiency",["/",["pow","$fourth_mean",0.25],"$heart"]],
      ["diff","efficiency","delta"],["lag","efficiency","first"],
      ["formula","drift",["if",["and",[">","$first",0.0001],[">","$efficiency",0.0001]],
        ["*",100,["/",["-",0,"$delta"],"$first"]],null]]
    ]}
  ],
  "views":[{"x":["category","raw","Half"],"y":["linear","W/bpm","Efficiency"],"layers":[
    {"data":"halves","mark":"bar","x":"half","y":"efficiency","tip":[["drift","%","Drop from first half"]]}
  ]}]
}
```

**Ride power histogram** — counts rides by their average power, in 25 W bins below 2,000 W.

```json
{
  "version":1,"title":"Ride average power",
  "data":[{"id":"histogram","from":"rides","steps":[
    ["bin","average_w",0,2000,25,"low","high"],["filter",["not",["isnull","$low"]]],
    ["group",["low","high"],[["rides","count",null]]]
  ]}],
  "views":[{"x":["linear","W","Average power"],"y":["linear","raw","Rides"],"layers":[
    {"data":"histogram","mark":"bar","x":"low","x2":"high","y":"rides"}
  ]}]
}
```

## Training files

**Ride load and weekly ramp** — load per ride and change in fitness over seven days.

```json
{
  "version":1,"title":"Ride load and weekly fitness ramp",
  "data":[
    {"id":"ride_load","from":"rides","scope":90,"steps":[["formula","date",["day","$start"]]]},
    {"id":"ramp","from":"days","steps":[
      ["ewma","load","fitness",42],["diff","fitness","change",7],
      ["filter",[">=","$date",["-","@today",89]]],
      ["filter",["=",["weekday","$date"],["weekday","@today"]]]
    ]}
  ],
  "views":[
    {"x":["time","day","Day"],"y":["linear","points","Ride load"],"layers":[
      {"data":"ride_load","mark":"point","x":"date","y":"load"}
    ]},
    {"x":["time","day","Week ending"],"y":["linear","points","Fitness change per week"],"layers":[
      {"data":"ramp","mark":"line","x":"date","y":"change"}
    ]}
  ]
}
```

**Interval targets vs actual** — average executed target and actual power per ridden step, including bias.

```json
{
  "version":1,"title":"Interval targets and actual power",
  "data":[{"id":"steps","from":"intervals"}],
  "views":[{"x":["category","raw","Workout step"],"y":["linear","W","Average power"],"layers":[
    {"data":"steps","mark":"bar","x":"step","y":"actual_w","role":"sky","label":"Actual",
      "tip":[["label","raw","Step"],["seconds","s","Ridden"]]},
    {"data":"steps","mark":"point","x":"step","y":"planned_w","role":"ink","label":"Target"}
  ]}]
}
```

**Repeat the same interval** — compares step 2 across rides matching the selected ride's exact workout revision.

```json
{
  "version":1,"title":"Step 2 across matching workouts",
  "data":[
    {"id":"selected_workout","from":"intervals","steps":[
      ["group",["revision"],[["steps","count",null]]]
    ]},
    {"id":"attempts","from":"intervals","scope":"all","steps":[
      ["filter",["=","$step",2]],
      ["join","selected_workout",[["revision","revision"]],[["steps","matched"]]],
      ["filter",[">","$matched",0]],["formula","date",["day","$start"]]
    ]}
  ],
  "views":[{"x":["time","day","Ride day"],"y":["linear","W","Average power"],"layers":[
    {"data":"attempts","mark":"point","x":"date","y":"actual_w","role":"sky","label":"Actual",
      "tip":[["label","raw","Step"],["seconds","s","Ridden"]]},
    {"data":"attempts","mark":"point","x":"date","y":"planned_w","role":"ink","label":"Target"}
  ]}]
}
```

**Easy, moderate and hard** — three stacked weekly power bands across the recorded zones.

```json
{
  "version":1,"title":"Easy, moderate and hard by week",
  "data":[{"id":"split","from":"zones","scope":90,"steps":[
    ["formula","monday",["week",["day","$start"]]],["formula","next",["+","$monday",7]],
    ["formula","band",["if",["<=","$zone",2],"Easy",["if",["=","$zone",3],"Moderate","Hard"]]],
    ["group",["monday","next","band"],[["seconds","sum","seconds"]]]
  ]}],
  "views":[{"x":["time","day","Week of"],"y":["linear","s","Time"],"layers":[
    {"data":"split","mark":"bar","x":"monday","x2":"next","y":"seconds","series":"band","stack":true}
  ]}]
}
```

**Efficiency over months** — mean of per-ride weighted-power-to-heart-rate ratios, by month.

```json
{
  "version":1,"title":"Monthly efficiency",
  "data":[{"id":"monthly","from":"rides","scope":365,"steps":[
    ["formula","date",["day","$start"]],
    ["formula","month_first",["-","$date",["-",["dayofmonth","$date"],1]]],
    ["group",["month_first"],[["value","mean","efficiency"],["count","count","efficiency"]]]
  ]}],
  "views":[{"x":["time","day","Month"],"y":["linear","W/bpm","Efficiency"],"layers":[
    {"data":"monthly","mark":"point","x":"month_first","y":"value","tip":[["count","raw","Rides with efficiency"]]}
  ]}]
}
```

**Power/heart-rate drift over months** — mean of the saved per-ride drift; no readings don't count as zero.

```json
{
  "version":1,"title":"Monthly power and heart-rate drift",
  "data":[{"id":"monthly","from":"rides","scope":365,"steps":[
    ["formula","date",["day","$start"]],
    ["formula","month_first",["-","$date",["-",["dayofmonth","$date"],1]]],
    ["group",["month_first"],[["value","mean","drift_pct"],["count","count","drift_pct"]]]
  ]}],
  "views":[{"x":["time","day","Month"],"y":["linear","%","Efficiency drop"],"layers":[
    {"data":"monthly","mark":"point","x":"month_first","y":"value","tip":[["count","raw","Rides with drift"]]}
  ]}]
}
```

**Power after 1,000/2,000 kJ** — per ride, mean power in the 100 kJ band immediately after each threshold; partial bands are labeled by seconds.

```json
{
  "version":1,"title":"Power after 1,000 and 2,000 kJ",
  "data":[{"id":"durability","from":"samples","scope":14,"steps":[
    ["formula","kj",["/","$watts",1000]],["total","kj","work",["ride"]],
    ["formula","threshold",["if",["and",[">=","$work",1000],["<","$work",1100]],1000,
      ["if",["and",[">=","$work",2000],["<","$work",2100]],2000,null]]],
    ["filter",["not",["isnull","$threshold"]]],["formula","date",["day","$start"]],
    ["group",["ride","date","threshold"],[["power","mean","watts"],["seconds","count",null]]]
  ]}],
  "views":[{"x":["time","day","Ride day"],"y":["linear","W","Mean power"],"facet":"threshold","layers":[
    {"data":"durability","mark":"point","x":"date","y":"power","tip":[["threshold","kJ","After work"],["seconds","s","Time in band"]]}
  ]}]
}
```

**Critical power and W′ fit** — straight-line work vs duration fit to best 2–20 minute efforts over 90 days; slope is critical power and intercept is W′. A fit from these saved efforts is not a replacement for a controlled test.

```json
{
  "version":1,"title":"Critical power and work reserve",
  "data":[
    {"id":"best","from":"efforts","scope":90,"steps":[
      ["filter",["and",[">=","$duration",120],["<=","$duration",1200]]],
      ["group",["duration"],[["best","max","watts"]]],
      ["formula","work",["/",["*","$duration","$best"],1000]]
    ]},
    {"id":"model","from":"best","steps":[
      ["fit","duration","work","slope","reserve"],["formula","critical",["*","$slope",1000]],
      ["filter",["and",[">","$critical",0],[">","$reserve",0]]]
    ]},
    {"id":"fitted","from":"best","steps":[
      ["join","model",[],[["slope","slope"],["critical","critical"],["reserve","reserve"]]],
      ["formula","prediction",["+",["*","$slope","$duration"],"$reserve"]],
      ["filter",["not",["isnull","$prediction"]]]
    ]}
  ],
  "views":[{"x":["linear","s","Duration"],"y":["linear","kJ","Work"],"layers":[
    {"data":"fitted","mark":"point","x":"duration","y":"work","role":"sky","label":"Best work"},
    {"data":"fitted","mark":"line","x":"duration","y":"prediction","role":"ink","label":"Fit",
      "tip":[["critical","W","Critical power"],["reserve","kJ","Work reserve (W′)"]]}
  ]}]
}
```

**W′ balance** — reserve remaining during the selected ride, depleted above critical power and recovering exponentially below it (fixed 300 s time constant, illustrative not a validated personal model). Shows minimum balance in each 15 s bin.

```json
{
  "version":1,"title":"Estimated work reserve through a ride",
  "data":[
    {"id":"best","from":"efforts","scope":90,"steps":[
      ["filter",["and",[">=","$duration",120],["<=","$duration",1200]]],
      ["group",["duration"],[["best","max","watts"]]],
      ["formula","work",["/",["*","$duration","$best"],1000]]
    ]},
    {"id":"model","from":"best","steps":[
      ["fit","duration","work","slope","reserve"],["formula","critical",["*","$slope",1000]],
      ["filter",["and",[">","$critical",0],[">","$reserve",0]]]
    ]},
    {"id":"balance","from":"samples","steps":[
      ["join","model",[],[["critical","critical"],["reserve","reserve"]]],
      ["filter",[">","$reserve",0]],
      ["scan","spent",0,["if",[">","$watts","$critical"],
        ["min","$reserve",["+","@prev",["/",["-","$watts","$critical"],1000]]],
        ["if",["<","$watts","$critical"],["*","@prev",["exp",["/",-1,300]]],"@prev"]]],
      ["formula","left",["-","$reserve","$spent"]],
      ["formula","bucket",["*",15,["floor",["/",["-","$second",1],15]]]],
      ["formula","negative",["-",0,"$left"]],
      ["group",["bucket"],[["worst","max","negative"]]],["formula","minimum",["-",0,"$worst"]]
    ]}
  ],
  "views":[{"x":["linear","s","Riding time"],"y":["linear","kJ","Remaining reserve"],"layers":[
    {"data":"balance","mark":"line","x":"bucket","y":"minimum"}
  ]}]
}
```

**Planned vs completed sessions** — active plan session counts by plan week, including manual ticks.

```json
{
  "version":1,"title":"Planned and completed sessions",
  "data":[{"id":"weeks","from":"plan_sessions","steps":[
    ["formula","complete",["if","$done",1,0]],
    ["group",["week"],[["planned","count",null],["done","sum","complete"]]]
  ]}],
  "views":[{"x":["category","raw","Plan week"],"y":["linear","raw","Sessions"],"layers":[
    {"data":"weeks","mark":"bar","x":"week","y":"planned","role":"muted","label":"Planned"},
    {"data":"weeks","mark":"point","x":"week","y":"done","role":"sky","label":"Completed"}
  ]}]
}
```

**Load by plan week** — planned estimate vs load from linked rides only; the tooltip gives coverage.

```json
{
  "version":1,"title":"Planned and recorded load by plan week",
  "data":[{"id":"weeks","from":"plan_sessions","steps":[
    ["group",["week"],[["planned","sum","planned_load"],["recorded","sum","actual_load"],
      ["linked","count","actual_load"],["sessions","count",null]]]
  ]}],
  "views":[{"x":["category","raw","Plan week"],"y":["linear","points","Load"],"layers":[
    {"data":"weeks","mark":"bar","x":"week","y":"planned","role":"muted","label":"Planned",
      "tip":[["linked","raw","Linked rides"],["sessions","raw","Planned sessions"]]},
    {"data":"weeks","mark":"point","x":"week","y":"recorded","role":"sky","label":"Recorded (linked only)",
      "tip":[["linked","raw","Linked rides"],["sessions","raw","Planned sessions"]]}
  ]}]
}
```

## Alternatives and slices

- Vega/Vega-Lite: expressive, but embedding its runtime and reproducing its
  renderer adds much more surface than our bounded evaluator and Slate cards.
- Lua: a sandbox still runs third-party programs; quotas don't make scripts
  a readable, stable data format. SQL is good for grouping but brings a query
  engine and planner, and leaves encoding/layout and recurrence to other systems.
- If time runs short, ship **private built-in JSON cards from summaries**:
  fitness, calendar, best-power comparison, weekly zones, hour-of-day and
  histogram. No public Workshop contract until sample charts, save gaps
  and hostile-file tests are ready. That's a reduced milestone, not ticket done.

Proposed slices, each at most a day; files named here are future work:

| Slice | Files and verification |
|---|---|
| 1. Strict JSON, shape and limits | `ThirdParty/RapidJSON/`, `Public/CustomChartSpec.h`; `tests/custom_chart_spec_test.cpp`: duplicate keys, Unicode, version, budgets, invalid refs |
| 2. Typed formulas and scalar nulls | `Public/CustomChartExpr.h`, `tests/custom_chart_expr_test.cpp`: domains, date boundaries, units invariant, lazy branches |
| 3. Row transforms and group/lookup | `Public/CustomChartTable.h`, `tests/custom_chart_table_test.cpp`: stable order, bin edges, percentile, nulls, duplicate joins, charged sort |
| 4. Windows, scan and fit | `Public/CustomChartWindow.h`, `tests/custom_chart_window_test.cpp`: gaps, partitions, degeneracy, fitness/ramp/drift against existing math |
| 5. Index and snapshot | `Private/ChartRideIndex.cpp`, `RideRecord.cpp`; index fixture tests for old/imported saves, malformed columns, change/delete and cold scan bounds |
| 6. Sample worker and cache | `Private/CustomChartWorker.cpp`, core worker tests for cancellation, byte caps, cache eviction and stale delivery |
| 7. Capture new interval/plan metadata | `RideRecord.h/.cpp`, `RidePawn.cpp`, `RideMenuPages.cpp`; fixture tests for bias, skipped/free steps, enrollment/manual ticks, old saves |
| 8. Domains and geometry | `Public/CustomChartLayout.h`, `tests/custom_chart_layout_test.cpp`: stack signs, null/log gaps, polar clipping, facets, limits and hit order |
| 9. Slate paint | `Private/CustomChartSlate.cpp`, `RideMenuPages.cpp`; card/legend/empty screenshots at both sizes, clipping/resize |
| 10. Inspect and focus | `Private/CustomChartSlate.cpp`, `RideMenu.cpp`; keyboard/controller walkthrough, accessible labels, no per-vertex widgets |
| 11. Built-ins and numeric QA | `Content/Charts/*.chart.json`, `tests/custom_chart_files_test.cpp`, `tests/run.sh`: load every file and compare to synthetic and existing Stats results |
| 12. Workshop boundary and capture | `Private/CustomChartLibrary.cpp`, storybook QA: inert file intake/no paths, 1,000-ride cold/warm worker and paint timings, demo/empty stills (split captures into short jobs) |

Review decisions: confirm “as of 90 days ago” rather than a rolling-window
comparison, and whether forward-only interval and plan-load capture is a
launch requirement. Recommend the stated as-of view and adding forward-only
capture; never infer historical targets. General lap timing should wait for
a real recording format. Recommend plain “weighted power,” “relative power”
and “training load” throughout.

## Example proof

Throwaway `check.py` in
`~/.cache/veloverse/scratch/stats-graphs-are-drawn-from-small-chart-files-that-can-describe-unusual-graphs/`
(with `.keep`) compiled the example schemas and formulas, then evaluated the
streams and checked plottable rows on synthetic data and empty history. This
is a format check, not a Slate, cache-budget or ride-save integration test.

> 19/19 files parsed, checked and produced marks on synthetic rides; 19/19 empty-history checks passed; 8/8 malformed cases refused.
>
> Spot checks passed: form, 7-day ramp, 20% drift, both work thresholds, 240 W / 16 kJ fit, depleted reserve, and linked-only plan load.
