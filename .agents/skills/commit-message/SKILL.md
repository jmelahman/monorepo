---
name: commit-message
description: Conventional Commits format for this repo. Load before running `git commit` or writing any commit message.
model: haiku
context: fork
agent: commit-message-writer
background: false
allowed-tools: Bash(git diff *) Bash(git status *) Bash(git log *) Bash(git show *)
---

# Write a Conventional Commit message

Return one commit message. Do nothing else: no commit, no rebase, no file edits, no ticket notes or moves. The conversation above is background, not the task.

As a forked subagent (Claude Code), read the staged diff (`git diff --cached`). If nothing is staged, read the unstaged diff of the paths you were given (`git diff -- <paths>`); if no paths were given, read the working tree diff (`git diff`). Don't refuse. Return only the message: subject, optional body, and any attribution line passed in. The attribution line is the calling session's: copy it if it was passed in, otherwise leave it out. Never credit the fork's own model. Inline in a non-Claude harness, just follow the rules below for your own commit.

- Write subjects as `<type>(<scope>): <description>`, e.g. `fix(veloverse): stop the rider clipping through terraces`.
- Types: `feat`, `fix`, `docs`, `style`, `refactor`, `perf`, `test`, `build`, `ci`, `chore`, `revert`.
- The scope is the project the change touches, usually its directory name. Omit it for repo-wide changes.
- Mark breaking changes with `!` before the colon, e.g. `feat(kanban)!: rename the board config keys`.
- The type decides the release agentic-kanban's Releases tab suggests, so pick by what users get: `!` is major, `feat` is minor, `fix`, `perf` and `revert` are patch, and the others suggest no release.
