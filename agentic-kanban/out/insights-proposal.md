# Insights: what finished, what slowed it down, and will quota last?

Use one page in web and Linux Studio. Start with the selected projects and last 7 days; keep 24h, 7d, 30d and 90d. The first four charts follow those filters. Weekly quota is **machine-wide, now**, not project spend. Examples below use the director’s 168h findings; the referenced JSON was unavailable in this worktree.

## Five numbers, read left to right

Use **T** = `throughput`, **E** = `efficiency`, **Q** = `quality_loop` from the same Insights response. Done means the first move to Done per ticket inside the window, even after reopening. Landed means the latest landing note through window end falls inside it. Never substitute one cohort for the other.

| Headline | Definition and caption | Good / bad |
|---|---|---|
| Done | `T.done_tickets`; distinct completions across selected boards, not commits. | Always neutral: no volume target or comparable baseline. |
| Ready → Done · 28m | `T.median_ready_to_done_seconds` from last preceding Ready to counted Done; show `T.ready_to_done_tickets` as n. | Green ≤30m; red >60m. |
| First-pass LGTM · 46% | `100 × E.first_pass_lgtm_tickets / E.landed_tickets`. First completed verdict by landing was LGTM; timeouts are skipped, unreviewed landings stay in denominator. | Green ≥70%; red <50%. |
| Review errors · 17% | `100 × Q.auto_review_errors / Q.auto_review_rounds`; show 22/127 in-window auto-review notes, not tickets. | Green <5%; red ≥10%. |
| Timed out · 12% | `100 × E.timeout_tickets / E.landed_tickets`; 17 distinct landed tickets with ≥1 review timeout by landing, even if later approved. | Green <5%; red ≥10%. |

These are proposed attention thresholds, not historical norms. Compare unrounded values; use neutral between thresholds or at n < 10. Pair color with “on target” or “check”. Show numerator/denominator for rates; a missing value or zero denominator is “—”, never 0%. Errors and timeouts can overlap; don't add them.

## What survives

| Current section | Decision | Reason |
|---|---|---|
| Scope and window | Keep | One header establishes the cohort. |
| Native KPI cards | Keep | Replace contents with the five above; drop sparklines and duplicate captions. |
| Throughput | Merge | Done and cycle time move up; daily counts move into charts, not a second table. |
| Trends | Merge | Keep time buckets in daily output; remove worker series, duplicate lines and previous-window deltas (no baseline). |
| Quality loop | Merge | Round outcomes explain the error headline without a note inventory. |
| Review efficiency | Merge | Keep landed rates and stage medians; drop exception lists and unrelated baseline comparisons. |
| Spend | Merge | Keep weekly pace only; relative token/cost bars mix unlike reporting coverage. |
| Model efficiency & turnaround / worker evidence | Remove | 6.5% coverage and zero reviewed per model despite 137 review notes cannot support comparisons. Delete category filters, tables and ticket details too. |
| Workforce | Remove | 1,432 worker-hours/week and 724/day need validation; concurrent session sums aren't elapsed time. Live slots aren't period results. |
| Reliability | Remove | One server-wide error ticket says little about the selected projects. |
| Decision | Remove | All zeros; no decision signal to act on. |

Remove these views from both clients, not behind toggles or conditional accordions. No API deletion required.

## Five charts

1. **Who completed the work?** Donut by worker harness, Done total in center; legend lists count and share. Offer a Model split only with trustworthy observed evidence (proposed ≥80% of Done attributable to a single model). **New:** `throughput.done_breakdown[]` = `{day_utc, harness, observed_model, count}`. Group the same Done events as T by worker dispatch/session evidence through completion, never reviewer, requested model or current assignment. Count once; use Mixed for multiple known identities and Unknown for missing evidence independently per dimension. Keep both in the denominator. This is workload share, not a ranking.
2. **Is delivery rising, and who contributed?** Stacked daily columns by harness using the same new rows. Reconcile each UTC day to existing `T.done_tickets_per_day`, including zeros; mark partial edge days. Label totals (e.g. 19, 52, 74). Sum into `trends.buckets` for 90d. Use identical harness order and colors in both charts.
3. **Where does work wait longest?** Independent horizontal bars from zero for Ready → Doing, Doing → Review (10m), Review → Done (6m). Existing E fields `median_{ready_to_doing,doing_to_review,review_to_done}_seconds` and corresponding `*_tickets` counts. Label each n; these landed samples differ, so don't stack or subtract from 28m.
4. **What happened in auto-review?** One 100% stacked bar with counts for LGTM, changes needed and error. Existing `Q.auto_review_{lgtm,changes_needed,errors}` over `Q.auto_review_rounds`. Label “rounds” to distinguish from first-pass tickets.
5. **Will weekly quota last?** Horizontal 0–100% bullet bars per provider: fill = `spend.harnesses[].weekly_percent`, tick = `100 × (1 − (weekly_resets_at − generated_at) / 168h)` for a valid upcoming seven-day reset. Existing fields. Label used minus elapsed in percentage points; flag >10 pp ahead. Claude: 42% vs ~18% elapsed (30h), **+24 pp**. OpenCode: 70% used; without a valid reset print “pace unavailable”, never borrow Claude’s tick.

## Same layout and behavior

```text
Insights                                   All projects   [Last 7 days v]
Done          Ready -> Done     First-pass LGTM    Review errors   Timed out
  N               28m                 46%               17%           12%
  tickets         median              of landed         22/127        17 tickets

Done by harness       ( O )  legend  | Done per day   [stacked columns]
Stage medians         [---]  n       | Review rounds  [LGTM|changes|err]
Weekly quota now (machine-wide)      Claude [====|====        ]  +24 pp
                                     OpenCode [===========    ]  70% used
```

Extend native `ui/chart`’s GTK4 snapshot widget with Cairo arcs, rectangles and marker strokes; use Pango labels and equivalent SVG geometry on web. Share a fixture and layout rules: clockwise from noon, descending totals then ID, Mixed/Unknown last, same palette, ticks, rounding and legend text. Below 900 logical px wrap KPIs and stack charts in reading order. Keep values visible without hover; keyboard focus and pointer reveal the same breakdown. Test both widths against the fixture, including missing resets and zero days. Build the breakdown during report aggregation, not by polling tickets. If no observations exist, omit the plot; if the whole report is empty, show one scope-specific message.
