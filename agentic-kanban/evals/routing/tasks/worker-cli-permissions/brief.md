# Clarify allowed and forbidden worker CLI commands

Workers sometimes hesitate to run the kanban CLI commands their brief requires.
Extend `harness.WorkerInstruction` (keeping it under 6 lines) so it explicitly
says the kanban CLI commands workers are told to run — including
`kanban files note`, `kanban friction report`, and `kanban job submit` — are
allowed and expected, and that workers must not use direct HTTP to
`127.0.0.1:7474`, touch `kanban.service` or `~/.local/bin`, or run
`kanban server deploy`. Update the director guide wording to match.

Relevant code: `internal/harness/worker_instruction.go`, `docs/guide/director.md`.

Text contract for both the guide and the instruction: name the listed commands
and prohibited targets literally, and use the words “allowed and expected” for
the permitted commands. Markdown backticks, line wrapping and case may vary.
