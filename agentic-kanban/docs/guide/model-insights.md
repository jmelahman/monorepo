# Worker models and Insights

In the web and native Linux clients, the ticket's **Agent** view shows the
harness, the requested model, and the models observed in persisted session
evidence. A request is not proof of the model that ran. Codex observations may
arrive after the worker starts; **Not observed** is not the harness default.
Multiple observed models are marked **mixed**, including mid-turn switches.

## The Insights page

Open **Insights** and choose a project and a time window (24h, 7d, 30d or 90d).
Both clients show the same page, computed from one shared fixture:

- **KPI row**: Done, the Ready→Done median, the first-pass LGTM rate, and the
  review error and timeout rates. Each one has a color and a matching **on
  target** or **check** label. Ready→Done is on target at 30 minutes or
  less and needs a check above an hour. LGTM is on target at 70% or more
  and needs a check below 50%. Errors and timeouts are on target below 5%
  and need a check at 10% or more. Samples under ten tickets stay neutral.
  A rate with nothing to divide shows **—**.
- **Done by harness**: a donut of tickets landed in the window. When at least
  80% of them ran on a single known model, a **Model** toggle splits it by
  observed model instead. **Mixed** means one ticket ran on several known
  harnesses or models; **Unknown** means it left no evidence.
- **Done per day by harness**: one stacked column per UTC day, or one per week
  in the 90d window. Faded columns are partial days or weeks at the window's
  edges.
- **Stage medians**: Ready→Doing, Doing→Review and Review→Done for landed
  tickets.
- **Auto-review outcomes**: one bar splitting every auto-review round into
  LGTM, Changes needed and Error.
- **Weekly quota**: each provider's machine-wide weekly usage now. The tick
  marks how much of the week has passed, and a bar more than 10 points
  ahead of it turns red. Without a reset time in the coming week, the
  label reads **pace unavailable**.

Every value is printed on the chart. Hovering a chart or focusing it with the
keyboard shows the same breakdown as a list. Under 900px the KPIs wrap two
per row and the charts stack in one column. Plots with no observations are
omitted.

The [Insights API](/reference/api#get-apiinsights-hours-24-board-id) still
returns the model-efficiency, workforce and reliability fields, and `kanban
insights` still prints them.
