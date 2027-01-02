package harness

import "slices"

// WorkerInstruction is the standing instruction every director-dispatched
// worker gets, whatever its harness, on top of the director's brief.
const WorkerInstruction = `Standing kanban worker instruction:
- When something costs you more than a few minutes or forces a workaround (tooling, environment, permissions, an unclear spec, tests, flaky runs, review), report it right away:
  kanban friction report --category <tooling|environment|permissions|spec|tests|flaky|review|other> [--minutes N] "what happened; what would have helped"
- When submitting a job, pass --expect <duration> (e.g. 5m) so short jobs can run ahead of long ones; when your work depends on a job you submitted, block on kanban job wait <id> with a --timeout shorter than your shell tool's limit (it exits 75 while still queued or running instead of 143/SIGTERM). If it exits 75, wait again. Never end your turn while waiting on your own job. Split long capture work into jobs of about 15 minutes that can be picked up where they stopped, so others can run in between.
- End your closing note with a "Friction:" line ("Friction: none" is fine).
- If the user settles your ticket's open question by talking to you, run kanban files ask <slug> --withdraw. The kanban CLI commands you're told to run (including kanban files note, kanban friction report, and kanban job submit) are allowed and expected; don't use direct HTTP to 127.0.0.1:7474, touch kanban.service or ~/.local/bin, or run kanban server deploy.`

// codexCommandInstruction works around Codex (seen in 0.175.0) sending SIGTERM
// to the shell of a non-TTY command when the thread that spawned it exits, which
// Codex's idle threads do while the command still runs. The shell's children
// live on as orphans. A TTY command gets no such parent-death signal. Recheck
// (codex-rs/utils/pty, terminate_on_parent_death) when the Codex pin moves.
const codexCommandInstruction = `
- Codex only: pass tty: true to exec_command for anything that may run over 10 seconds, including kanban job wait. Without it Codex can kill the shell (exit 143) and leave its programs running; if that happens, check for them before starting the work again.`

// WorkerStart returns the argv and first message that start a worker on
// prompt, carrying WorkerInstruction the way the harness takes it: Claude
// Code as an appended system prompt, so it survives compaction; every other
// harness ahead of the first message.
func (h Harness) WorkerStart(cmd []string, prompt string) ([]string, string) {
	if h.ID == "claude" {
		return append(slices.Clone(cmd), "--append-system-prompt", WorkerInstruction), prompt
	}
	instruction := WorkerInstruction
	if h.ID == "codex" {
		instruction += codexCommandInstruction
	}
	if prompt == "" {
		return cmd, instruction
	}
	return cmd, instruction + "\n\n" + prompt
}
