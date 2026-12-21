# Tighten harness quality attribution and numstat batching

Two related Insights fixes:

1. Harness quality attribution:
   - A landed ticket whose observed model is the `Mixed` label must stay on its
     harness row and must not create a nested `Mixed` model row.
   - `addAttemptedHarnesses` must not create phantom rows for archived tickets
     that were never worked on. An archived ticket that was worked on but never
     landed counts as abandoned on its harness row and on its known observed
     model row. Its signature stays unchanged in this task:
     `addAttemptedHarnesses(files, accs, turnsByKey, sessionSets, since, now)`.
2. Numstat batching:
   - When the batched `git show --numstat` fails because a requested SHA is
     missing, retry the SHAs in that chunk individually so every valid commit
     still gets a stat and the missing one is simply absent.

Relevant code: `internal/api/insights_harness_quality.go`,
`internal/git/numstat.go`, and their tests. Run `go test ./internal/api ./internal/git`.
