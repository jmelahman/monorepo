---
name: commit-message
description: Conventional Commits format for this repo. Load before running `git commit` or writing any commit message.
model: haiku
context: fork
background: false
---

# Write a Conventional Commit message

When run as a forked subagent (Claude Code), you were asked only for a message: don't commit or edit files. Read the staged diff (`git diff --cached`) or the paths you were given, and return only the message: subject, optional body, and any attribution line passed in. Inline, just follow the rules below for your own commit.

- Write subjects as `<type>(<scope>): <description>`, e.g. `fix(veloverse): stop the rider clipping through terraces`.
- Types: `feat`, `fix`, `docs`, `style`, `refactor`, `perf`, `test`, `build`, `ci`, `chore`, `revert`.
- The scope is the project the change touches, usually its directory name. Omit it for repo-wide changes.
- Mark breaking changes with `!` before the colon, e.g. `feat(kanban)!: rename the board config keys`.
- The type decides the release agentic-kanban's Releases tab suggests, so pick by what users get: `!` is major, `feat` is minor, `fix`, `perf` and `revert` are patch, and the others suggest no release.
