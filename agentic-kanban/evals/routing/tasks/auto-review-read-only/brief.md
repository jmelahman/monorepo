# Run auto-review as a bounded read-only reviewer

Auto-review currently launches the opencode and claude CLIs with their full tool
sets, so reviewers run shells, tests and whole-repo searches and often hit the
review timeout. Make the reviewer bounded and read-only.

Acceptance criteria:
- `autoReviewerArgv(reviewer, model string)` accepts an optional model; trim the
  model and append `--model <model>` only when it is non-empty.
- opencode uses `--agent auto-review` via a new exported constant
  `harness.OpencodeReviewerAgent = "auto-review"`. claude uses
  `--permission-mode plan --tools Read,Grep,Glob` (never Bash).
- Add `harness.OpencodeReviewerConfig(model, pluginDir string) string`: start
  from `OpencodeConfig(model, pluginDir)` and add an `agents["auto-review"]`
  entry with `mode: "primary"` and permissions in this order:
  deny `*` on `*`, allow `read` on `*`, allow `grep` on `*`, allow `glob` on `*`.
- Wire the reviewer session's `OPENCODE_CONFIG_CONTENT` to that config and
  strengthen the prompt so the reviewer reasons from the supplied ticket,
  notes and diff without running commands, tests, builds or searches.
- Keep existing verdict parsing and reviewer behaviour unchanged.

Relevant code: `internal/api/auto_review_prompt.go`, `internal/api/auto_review.go`,
`internal/harness/opencode.go`, `internal/session/headless.go`,
`internal/session/start.go`. Add or update focused tests and run them with
`go test ./internal/api ./internal/harness ./internal/session`.

Prompt copy contract (case and whitespace may vary): include “Review only the
ticket body, notes, and git diff supplied below.” and “Do not modify files,
run tests or builds, run shell commands, or search the repository” in the
generated reviewer prompt. Preserve existing non-policy CLI options.
