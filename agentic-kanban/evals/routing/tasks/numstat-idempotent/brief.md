# Make numstat parsing idempotent per commit

`parseNumstat` adds a duplicate commit block's lines/files a second time when
the same full SHA is emitted twice, and a batch that names the same commit by
short and full SHA can double count.

Acceptance criteria:
- `parseNumstat(raw string, out map[string]CommitNumstat)` ignores lines from a
  commit block whose key is already present in `out` (first block wins).
- `CommitNumstats(ctx, repo, shas)` returns correct stats and resolved full IDs
  for both an abbreviated and full SHA in the same request, whether the batch
  succeeds or falls back to individual `git show` calls.

Relevant code: `internal/git/numstat.go`. Run `go test ./internal/git`.
