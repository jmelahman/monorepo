# Show the queue as QUEUED N in the web queue chip

The web queue chip still labels the board's queue as `READY N`, but the server
now reports `queued_count` and `queue_column` (falling back to `ready_count`
from older servers). Update the web UI:

- Add `queued_count?: number`, `queue_column?: string` and a deprecated
  `ready_count` to `QueueSummary` in `web/src/api/director.ts`, plus an exported
  `queuedCount(q: Pick<QueueSummary, "queued_count" | "ready_count">): number`
  helper returning `queued_count` when defined and otherwise `ready_count`.
- `queueChipLabel` and `queueChipTitle` in `web/src/components/studio/shell.ts`
  use the helper. Labels say `QUEUED N` (empty state is `○ IDLE · QUEUED 0`).
  The title includes `N queued` or `queued N` and names the column when present.
- The QueueChip popover in `web/src/components/studio/QueueChip.tsx` renders
  `QUEUED {…}` using `queuedCount`.
- Update the unit tests (`web/tests/unit/studioShell.test.ts`) for the new
  wording; keep the fallback behaviour for older servers.

Use source and unit-test edits only; do not start servers.
