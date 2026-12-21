# Keep workers waiting on their jobs and notify only idle agents

When a worker submits a job it can end its turn instead of waiting, and job
completion notices can be typed into a busy agent.

Acceptance criteria:
- `kanban job submit` prints a `Next: kanban job wait <id>  (don't end your turn while it runs)`
  line after the state line when `KANBAN_SESSION_ID` is set and output is not
  JSON. `kanban job wait` gains `--timeout <duration>` (default 0 waits
  indefinitely, negative is an error). On timeout, return an error mentioning
  that the job was not canceled and wrap `context.DeadlineExceeded`; do not
  cancel the job.
- Add `[kanban] job <id> (<name>) finished: <state>; continue your task` job
  completion text, sanitising non-printable characters and using `unnamed` for
  an empty name. Add package `api` helper `jobCompletionText(jobs.Job) string`
  and notify a job's worker session only when it is idle, never waiting on a
  busy prompt.
- In package `session`, add `idlePromptShown(harnessID string, raw []byte, cols, rows int) bool`,
  `(*sessionPTY).idleAtPrompt(status string) bool`, and
  `(*Manager).SendAgentIfIdle(id int64, status, text string) error`. Use the
  rendered screen tail rather than raw history, reject permission prompts,
  closed PTYs, recent user input and wrong statuses, and never block waiting
  for an idle prompt.
- Add one line to `harness.WorkerInstruction`: block on `kanban job wait <id>`
  with a suitable `--timeout` in the same turn, wait again if the job is still
  running, and never end the turn while waiting on your own job.

Relevant code: `cmd/server/job.go`, `internal/api/api.go`,
`internal/api/job_notice.go`, `internal/session/headless.go`,
`internal/session/idle_prompt.go`, `internal/harness/worker_instruction.go`.

Standing instruction copy (use this line, ignoring case and whitespace):
- When your work depends on a job you submitted, block on kanban job wait <id> with a suitable --timeout in the same turn. If the wait times out but the job is still running, wait again. Never end your turn while waiting on your own job.

Update existing tests for the extra line. The timeout message should explicitly
say “not canceled” (or “not cancelled”) or that the job is still running.
