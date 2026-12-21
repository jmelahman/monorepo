# Worker models and Insights

In the web and native Linux clients, the ticket's **Agent** view shows the
harness, the requested model, and the models observed in persisted session
evidence. A request is not proof of the model that ran. Codex observations may
arrive after the worker starts; **Not observed** is not the harness default.
Multiple observed models are marked **mixed**, including mid-turn switches.

## The Insights page

Open **Insights** and choose a project and a time window (24h, 7d, 30d or 90d).
Both clients show the same page, computed from one shared fixture:

- **KPI row**: Done, the Doing→Done median, the first-pass LGTM rate, and the
  timeout rate. Each one has a color and a matching **on target** or
  **check** label. Doing→Done runs from a ticket's first move into Doing to
  its Done, so time spent waiting in Ready doesn't count. It is on target at
  30 minutes or less and needs a check above an hour. LGTM is on target at
  70% or more and needs a check below 50%. Timeouts are on target below 5%
  and need a check at 10% or more. Samples under ten tickets stay neutral.
  A rate with nothing to divide shows **—**.
- **Done by harness**: a donut of tickets landed in the window. When at least
  80% of them ran on a single known model, a **Model** toggle splits it by
  observed model instead. **Mixed** means one ticket ran on several known
  harnesses or models. A ticket with no known harness in either its dispatch
  history or its session rows is left out of both harness charts, and the
  card's note gives how many were left out.
- **Done per day by harness**: one stacked column per UTC day, or one per week
  in the 90d window. Faded columns are partial days or weeks at the window's
  edges.
- **Stage medians**: Doing→Review and Review→Done for landed tickets.
- **Auto-review outcomes**: one bar splitting every auto-review round into
  LGTM, Changes needed, Timed out (the reviewer hit its time limit) and
  Error (any other failure). Outcomes with no rounds are left out.
- **Weekly quota**: each provider's machine-wide weekly usage now. The tick
  marks how much of the week has passed, and a bar more than 10 points
  ahead of it turns red. Without a reset time in the coming week, the
  label reads **pace unavailable**.
- **Harness quality**: a compact, sortable comparison of landed tickets per
  worker harness, with known observed-model rows nested underneath where
  turn evidence exists. Click a column header to sort; every row carries its
  landed-ticket count, and samples under five tickets are marked `n<5` so a
  small sample is obvious. Columns show abandoned/reopened tickets, review
  churn (auto-review `CHANGES NEEDED` plus director send-backs; `sb` is the
  send-back count and `t` the tickets with at least one), first-pass rate
  (landed tickets with zero send-backs), median time to land, median active
  worker time, median diff size (changed lines/files from the landing
  commits), churn split by small/medium/large diff size (≤100 / ≤500 / >500
  lines), tokens per landed ticket where worker-turn usage exists, and
  post-land defects. Missing evidence shows **—** rather than zero; a
  zero-landed harness with attempted work still appears so underuse is
  visible. **Post-land defects** always shows **—** for now: defects are not
  yet linked back to landing tickets (TODO: derive from a tracked defect
  link), and the API returns `post_land_defects: null` instead of a guessed
  number. **Spend per landed ticket** is unavailable: persisted worker turns
  carry token counts but no per-turn cost evidence, and machine-wide harness
  spend cannot be attributed to individual tickets, so the table shows tokens
  rather than a cost column and the API emits no spend field. Director
  send-backs are derived from director ticket notes using the same rule as
  friction signals; ad-hoc `session send` messages are not persisted yet, so
  they are not counted.

- **Version control**: landed commits per harness, with observed-model rows
  nested where turn evidence exists, and commits no ticket claims are grouped
  under **Manual**. On a board-scoped report, commits claimed by tickets on
  another board sharing the repository are left out rather than counted as
  Manual. Columns show commits, distinct files touched, lines added/removed
  split into non-test and test lines, 14-day rework (the share of added lines
  that do not survive `git blame` at the commit 14 days later, following file
  renames), 7-day follow-up fixes (landed tickets whose files get a
  `fix(...)` commit or that are reopened within 7 days), and median change
  size per ticket. Git history and blame are cached per repository, so
  repeated polls do not run git.

Every value is printed on the chart. Hovering a chart or focusing it with the
keyboard shows the same breakdown as a list. Under 900px the KPIs wrap two
per row and the charts stack in one column. Plots with no observations are
omitted.

The [Insights API](/reference/api#get-apiinsights-hours-24-board-id) still
returns the model-efficiency, workforce and reliability fields, and `kanban
insights` still prints them.
