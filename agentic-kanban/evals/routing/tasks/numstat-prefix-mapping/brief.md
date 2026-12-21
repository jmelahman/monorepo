# Map numstat prefixes and skip landed attempted rows

Two fixes on top of the existing numstat attribution:

- `CommitNumstats` must key results by the requested SHA string, which may be an
  abbreviated landing-note prefix, even though `git show` reports full commit
  IDs. Keep a separate raw map keyed by full IDs, then map each requested SHA
  via prefix match. Both a short SHA and the full SHA in the same request must
  return the commit's stat.
- `addAttemptedHarnesses` must skip tickets that are already in the landed set
  so a reopened/redispatched landed ticket does not create an extra attempted
  row under another harness or `Mixed`. Add a `landed map[ticketTurnKey]bool`
  parameter before `since, now` and pass the landed keys from
  `aggregateHarnessQuality`.

Relevant code: `internal/git/numstat.go`,
`internal/api/insights_harness_quality.go`. Run
`go test ./internal/git ./internal/api`.
