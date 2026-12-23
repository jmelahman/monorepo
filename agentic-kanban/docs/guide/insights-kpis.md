# Insights KPIs

Insights opens with five numbers. Each shows the chosen period beside the one of
the same length before it, your target, and a trend.

| Card | What it is | Good |
| --- | --- | --- |
| **Getting cheaper?** | The median cost of a done ticket, [at public list prices](/guide/model-insights#tokens-and-cost), which is not what you pay. Only tickets whose cost is fully known count; the card says how many don't. | Down |
| **Getting faster?** | The median time from a ticket's first move into Doing to its Done. Waiting in Ready doesn't count. | Down |
| **Right the first time?** | The share of reviewed tickets that landed without being sent back by the automatic review or the director. | Up |
| **Does it stay right?** | The share of landed tickets where a later fix changed their code within 7 days. A ticket counts once it is 7 days old, so this card looks at the tickets that landed a week before the period. | Down |
| **Tools in the way?** | Minutes that workers reported lost, per hour they worked. Many reports give no time, so the real loss is higher; the card says how many. Until work hours are recorded for the whole period, it shows only the sum of minutes. | Down |

## Better, worse, steady

A card says **better** or **worse** when the number moved by at least a tenth
(for the two shares: 10 points for right the first time, 5 points for later
fixes, and at least two tickets). Less than that is **steady**.

Small tickets are cheaper and faster than large ones. So each size is compared
only with the same size, and the verdict is the average over the sizes. When the
mix of sizes changed, the number can move one way and the verdict the other; the
card then says so. It also says when different models did the work.

A card says **too early to tell**, and why, when:

- either period has fewer than 10 tickets, or 10 work hours;
- the records don't reach back over the whole earlier period;
- the way of counting changed between the periods. For example, reviews by the
  director count only from the day they were first recorded;
- much more is known about one period than about the other;
- too few tickets have a size to compare.

The sentence at the top is put together from these verdicts by fixed rules and
claims nothing more. A trend has a point only for a day, or week, with at least 3
tickets.

## Targets

You set the targets in **Settings → Insights**, or with
[`kanban insights targets`](/reference/cli#insights-targets). There are none to
begin with. Start from the last 7 days: **Fill in from the last 7 days** sets the
empty ones to those values.

A target only decides whether the card says it is met. It never changes better
or worse. Targets apply to all boards, and only you can change them: a worker or
the director is refused.
