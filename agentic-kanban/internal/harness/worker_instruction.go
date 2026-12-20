package harness

import "slices"

// WorkerInstruction is the standing instruction every director-dispatched
// worker gets, whatever its harness, on top of the director's brief.
const WorkerInstruction = `Standing kanban worker instruction:
- When something costs you more than a few minutes or forces a workaround (tooling, environment, permissions, an unclear spec, tests, flaky runs, review), report it right away:
  kanban friction report --category <tooling|environment|permissions|spec|tests|flaky|review|other> [--minutes N] "what happened; what would have helped"
- End your closing note with a "Friction:" line ("Friction: none" is fine).`

// WorkerStart returns the argv and first message that start a worker on
// prompt, carrying WorkerInstruction the way the harness takes it: Claude
// Code as an appended system prompt, so it survives compaction; every other
// harness ahead of the first message.
func (h Harness) WorkerStart(cmd []string, prompt string) ([]string, string) {
	if h.ID == "claude" {
		return append(slices.Clone(cmd), "--append-system-prompt", WorkerInstruction), prompt
	}
	if prompt == "" {
		return cmd, WorkerInstruction
	}
	return cmd, WorkerInstruction + "\n\n" + prompt
}
