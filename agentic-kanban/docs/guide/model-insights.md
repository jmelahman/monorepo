# Worker models and Insights

In the web and native Linux clients, the ticket's **Agent** view shows the
harness, the requested model, and the models observed in persisted session
evidence. A request is not proof of the model that ran. Codex observations may
arrive after the worker starts; **Not observed** is not the harness default.
Multiple observed models are marked **mixed**, including mid-turn switches.

## The Insights page

Open **Insights** and choose a project and a period, from the last 24 hours to
the last 90 days. On a phone, **Insights** is at the top of the director screen.

The web page starts with a sentence and [five numbers](/guide/insights-kpis),
each with its verdict and target. Below them:

- **Where a ticket's time goes**: the shares of the time from Doing to Done, for
  this period and, once there is a full one, the period before.
- **Models compared**: right the first time, and time and cost on small tickets,
  for models with at least 5 reviewed tickets. A hollow dot stands on fewer
  than 10 tickets.
- **What got in the way**: the causes that cost the most time, and whether the
  problem was reported again after a fix landed.
- **Weekly quota**: how much each provider's week is used, against how much of
  the week has passed.

Point at a chart, or move to it with Tab, for its figures. The arrow keys step
through a number's days. **Details** at the bottom holds the charts and tables
below. The native Linux client shows those as its whole page:

- **KPI row**: Done, the Doing→Done median, the first-pass rate, and the
  timeout rate. Each one has a color and a matching **on target** or
  **check** label. Doing→Done runs from a ticket's first move into Doing to
  its Done, so time spent waiting in Ready doesn't count. It is on target at
  30 minutes or less and needs a check above an hour. First-pass is the
  share of reviewed tickets that were never sent back. It is on target at 70%
  or more and needs a check below 50%. Timeouts are on target below 5% and
  need a check at 10% or more. Samples under ten tickets stay neutral. A rate
  with nothing to divide shows **—**.
- **Done by harness**: a donut of tickets landed in the window. When at least
  80% of them ran on a single known model, a **Model** toggle splits it by
  observed model instead. **Mixed** means one ticket ran on several known
  harnesses or models. A ticket with no known harness in either its dispatch
  history or its session rows is left out of both harness charts, and the
  card's note gives how many were left out.
- **Done per day by harness**: one stacked column per UTC day, or one per week
  in the 90d window. Faded columns are partial days or weeks at the window's
  edges.
- **Where the time went**: all Doing → Done time of the window, split into
  working, queued for a job, job running, waiting for you or a harness limit,
  waiting for review and **unknown**, each beside the share it had the window
  before. Below it are the median working time and the mix of models and
  sizes, without which the overall figures can't be compared, and the date
  from which each harness's worker turns have been recorded. Claude and
  Antigravity turns come from their hooks: a turn that was interrupted or
  lost ends at its last report, so some working time stays unknown, as does
  time at a Claude permission prompt.
- **Time by model and size**: one row per board, model and size with at least
  5 tickets, with the window before beside each figure. A higher **Working**
  figure at the same size means the model got slower; more tickets in the
  larger sizes means the work got bigger; a higher **Queued** share means it
  waited. The line below counts the tickets in no row. The
  [API reference](/reference/api#get-apiinsights-hours-24-board-id) has the
  exact definitions.
- **Estimated cost of Done tickets**: the median and total cost by model and
  size, beside the window before, and by week. It counts only tickets with
  full figures and says how many those are. See
  [tokens and cost](#tokens-and-cost).
- **Weekly quota**: each provider's machine-wide weekly usage now. The tick
  marks how much of the week has passed, and a bar more than 10 points
  ahead of it turns red. Without a reset time in the coming week, the
  label reads **pace unavailable**.
- **Quality by model**: one row for each model that did the work, largest
  first. A ticket that several models worked on is under **Several models**. A
  model that was asked for but never seen answering is marked **requested**,
  and work without a known model is **Unknown** with its harness. Groups under
  five tickets are greyed.
  - **First pass**: reviewed tickets that were never sent back, by the
    auto-review or the director. A model without a verdict reads **not
    reviewed**.
  - **Sent back**: how many reviews asked for changes.
  - **Follow-up fix**: tickets where a later `fix:` commit from another ticket
    changed at least 5 of their lines within 7 days of landing. Blank and
    moved lines, lockfiles, generated files and docs don't count. Tickets that
    landed less than 7 days ago are counted apart as **so far**.
  - **Reviewed by**: the reviewing models, or the director, with their number
    of reviews. Director reviews count from the day under the table.
- **Friction**: reports and stated minutes per worker-hour by day and category,
  plus linked landed fixes with before/after counts and recorded worker-hours.
  Reports without minutes are counted separately (`no min`), never as zero.
  Worker-hours come from completed recorded turns only; periods before all
  harnesses began recording are marked `before recording` or `partial` with no
  rate, and fixes read **too early** until both periods reach the configured
  threshold (10h). A fix shows **none linked since** when no later report has
  been linked to it; a repeat only counts once its report is linked to the fix.

In Details, every value is printed on the chart. Hovering a chart or focusing it with the
keyboard shows the same breakdown as a list. Under 900px these KPIs wrap two
per row and the charts stack in one column. Plots with no observations are
omitted.

The [Insights API](/reference/api#get-apiinsights-hours-24-board-id) still
returns the workforce and reliability fields, and `kanban
insights` still prints them.

## Tokens and cost

Each worker turn, automatic review, director and staff agent has its tokens
recorded with the model that answered. The figures come from the harness's own
logs on this machine: Claude Code's transcripts, subagents included, Codex's
rollout files, and Antigravity's and OpenCode's databases. Only usage, model,
id and time fields are read. Tickets from before recording began are filled in
from the same logs where they still exist, and are marked as backfilled.

Tokens are split into new input, cache reads, cache writes and output, which
includes any reasoning.

**Costs are estimates at public API list prices, not what you pay.** On a
subscription you pay the plan's price whatever the tokens. List prices make
models comparable and give cache reads, which are most of the tokens but cheap,
their proper weight. The prices are in one file,
`internal/pricing/prices.toml`, each with the page it came from and the day it
was read. A model whose price isn't confirmed there shows tokens only.

**On a ticket**, the tokens and cost are by model over all its attempts,
including those sent back. Automatic reviews are counted in the total and shown
apart. When an attempt or review has no tokens on record, the ticket is partly
known and its cost reads **at least**.

**In Insights**, a ticket counts when it is in Done, at its last move there.

- **Full figures** are the tickets with all their tokens on record and a price
  for every model. Only these are in the medians and totals: a ticket with a
  part missing would look cheap. The fewer tickets have full figures, the less
  the medians say about the rest.
- **Model** is the one behind at least 90% of the work's new tokens, meaning all
  but cache reads. Otherwise the ticket is under **several models**.
- **Groups under 5** tickets with full figures are greyed. One ticket can move
  their median a lot.
- **By week** covers this window and the one before, in 7-day spans counted
  back from now. To see whether tickets get cheaper, follow one size: the
  overall median also moves when the mix of sizes changes.
- **Directors and staff agents** work on no single ticket, so their total for the
  window has a line of its own and is in no ticket's cost.
