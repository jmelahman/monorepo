# Decision replay fixture provenance

[fixtures.json](fixtures.json) is a labelled **synthetic reconstruction**, not
a dump of a live board. It contains 10 SRE first-alert inputs (5 wake, 5 batch)
and 10 finished-turn inputs (5 attend now, 5 routine; 3 skim, 2 full,
5 full+checks).

- **Errors history:** The crash, stuck-notice queue and teardown cases borrow
  failure patterns from [the repository's regression notes](../../REGRESSIONS.md)
  (terminal dispose, stuck typing count, cleanup after landing). The SRE intake
  [integration cases](../../internal/api/errreport_sre_pretriage_integration_test.go)
  supply the first-alert vs. digest scenarios. Related synthetic examples cover
  service degradation, retries and low-impact client errors.
- **Ticket history:** The reviewer timeout and review-round cases reconstruct
  patterns from [the checked-in auto-review audit](../../out/auto-review-failures.md).
  The notice, cache, terminal and UI cases use the change shapes documented in
  the regression notes and the repo's ticket-derived commit history.

Titles, slugs, state details, ages, counts and timestamps are invented. No
user data, credentials, live config, raw review output, or live Errors/board
exports were used. Labels are hand-assigned policy judgments, not prior
model answers or inferred historical actions.

Label an error `positive: true` when delaying its **first** alert to the next
digest would risk lost work or prolong an active outage. Label recovered,
known-benign, or low-impact failures negative. For finished work, mark
`positive: true` if the director should interrupt its normal review order.
Assign depth independently: `skim` for trivial changes, `full` for ordinary
logic changes, and `full+checks` for high-risk or broad changes or where
checks need to be rerun. Urgent work need not be high risk, and high-risk work
can wait for its normal review slot.

When replacing these fixtures, extract and redact **outside** this runner,
then keep only the compact decision state that would have been available at
the decision time. Keep outcomes and labels in the fixture metadata, not in
`state`. Have another reviewer validate labels on any corpus intended for a
rollout decision and hold out cases that weren't used to pick the threshold.
