# Worker models and ticket turnaround

In the web and native Linux clients, the ticket's **Agent** view shows the
harness, the requested model, and the models observed in persisted session
evidence. A request is not proof of the model that ran. Codex observations may
arrive after the worker starts; **Not observed** is not the harness default.
Multiple observed models are marked **mixed**, including mid-turn switches.

Open **Insights**, choose a project and time window, and filter **Model
efficiency & turnaround** by **Task category**. Even with **All projects**
selected, each comparison is for one board and category, never a pooled
ranking. Expand **Supporting tickets** for dispatch and landing timestamps,
model and token evidence, review outcomes, and the individual timings.

- **Turnaround** measures first recorded worker dispatch to landing. Earlier
  tickets or manual work with no recorded dispatch show an unavailable
  turnaround; a Doing transition or the first observed turn is not substituted.
- **Active** measures the union of timestamped worker turns, not the sum of
  overlapping turns. **Waiting** is turnaround minus observed active time; it
  includes gaps and may contain unobserved work. Missing timing is not zero.
- **Review rounds** count completed auto-reviews. The denominator is tickets
  with review evidence. Timeouts are separate from changes requested (rework).
- **Tokens per landed ticket** divides known tokens (including retries) by all
  landed tickets in the group. Check the usage coverage before comparing a
  partial total across groups.

Median and p90 always show the measured sample size, which can be smaller than
the landed cohort. Groups of fewer than five landed tickets are flagged as
small samples. Mixed harnesses, mixed models, and work without full model
attribution are kept out of named model comparisons. The current observed
evidence comes from Codex rollout records; other harnesses can have recorded
dispatch and review evidence without comparable active time, observed model, or
tokens. See the [Insights API](/reference/api#get-apiinsights-hours-24-board-id)
for field definitions.
