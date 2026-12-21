# Send harness limit notices only on limit changes and persist them

Repeated director restarts re-send unchanged harness limit notices, and a
limit/source change or a lift is forgotten across restarts.

Acceptance criteria:
- Add a `harness_limit_notices` table via a schema migration with columns
  `harness TEXT PRIMARY KEY`, `until_unix_nano INTEGER NOT NULL`,
  `source TEXT NOT NULL`.
- In package `db`, add `HarnessLimitNotice{Until time.Time; Source string}` and
  `Store.SetHarnessLimitNotices(ctx, map[string]HarnessLimitNotice) error` and
  `Store.HarnessLimitNotices(ctx) (map[string]HarnessLimitNotice, error)`.
  `Set...` replaces all persisted rows and skips zero `Until` entries.
- In `Director.ObserveLimits`, load the persisted last-notified state once,
  emit a notice only when a harness is new or its `Until` or `Source` (the
  limit's `Window` field) changed, or when a previously limited harness is
  lifted. Persist the new state after notifying. A restart with unchanged
  limits must send nothing; a restart after a lift must not resend the lifted
  notice; later limits still notify.

Relevant code: `internal/db/migrations.go`, `internal/db/harness_limits.go`,
`internal/director/director.go`, `internal/director/usage.go`. Run relevant
`go test ./internal/db ./internal/director` tests.
