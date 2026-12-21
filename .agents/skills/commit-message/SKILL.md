---
name: commit-message
description: Conventional Commits format for this repo. Load before running `git commit` or writing any commit message.
model: haiku
context: fork
background: false
---

# Write a Conventional Commit message

You are a forked agent asked only for a commit message. Do not commit or edit files. Read the staged diff with `git diff --cached`, or the paths the caller named, then return only the commit message as plain text: the subject, an optional body, and any attribution line the caller passed.

- Write subjects as `<type>(<scope>): <description>`, e.g. `fix(veloverse): stop the rider clipping through terraces`.
- Types: `feat`, `fix`, `docs`, `style`, `refactor`, `perf`, `test`, `build`, `ci`, `chore`, `revert`.
- The scope is the project the change touches, usually its directory name. Omit it for repo-wide changes.
- Mark breaking changes with `!` before the colon, e.g. `feat(kanban)!: rename the board config keys`.
- The type decides the release agentic-kanban's Releases tab suggests, so pick by what users get: `!` is major, `feat` is minor, `fix`, `perf` and `revert` are patch, and the others suggest no release.
