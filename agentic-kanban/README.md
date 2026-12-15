# Agentic Kanban

[![Test status](https://github.com/jmelahman/agentic-kanban/actions/workflows/test.yml/badge.svg)](https://github.com/jmelahman/agentic-kanban/actions)
[![Deploy Status](https://github.com/jmelahman/agentic-kanban/actions/workflows/release.yml/badge.svg)](https://github.com/jmelahman/agentic-kanban/actions)
[![Docs](https://github.com/jmelahman/agentic-kanban/actions/workflows/docs.yml/badge.svg)](https://jmelahman.github.io/agentic-kanban/)
[![Go Reference](https://pkg.go.dev/badge/github.com/jmelahman/agentic-kanban.svg)](https://pkg.go.dev/github.com/jmelahman/agentic-kanban)
[![PyPI](https://img.shields.io/pypi/v/agentic-kanban.svg)](https://pypi.org/project/agentic-kanban/)

A kanban board for managing AI agent sessions.

<p align="center">
  <picture align="center">
    <source media="(prefers-color-scheme: dark)" srcset="https://github.com/jmelahman/agentic-kanban/blob/master/assets/demo_dark.png">
    <source media="(prefers-color-scheme: light)" srcset="https://github.com/jmelahman/agentic-kanban/blob/master/assets/demo_light.png">
    <img src="https://github.com/jmelahman/agentic-kanban/blob/master/assets/demo_light.png">
  </picture>
</p>

Each ticket is bound to an agent session (Claude Code, Antigravity CLI) running inside its own git worktree, in a bubblewrap sandbox on your machine. The active harness is selected globally in the app's settings.

## Features

**Agent sessions**

- Every ticket runs an AI agent in its own git worktree, inside a bubblewrap sandbox — no contention, no rebasing pain.
- Runs sessions in the repo's nix devShell when `[sandbox].nix_develop` names one, so the agent has the project's own toolchain.
- Pluggable harnesses (Claude Code, Antigravity CLI), switchable globally in settings.
- Drive the agent from a full terminal in the browser, plus a second plain shell — both backed by a WASM terminal emulator.
- Claude Code conversations resume automatically across container and server restarts.

**Boards & tickets**

- Kanban boards tied to a git repo, with configurable columns and drag-and-drop tickets with markdown bodies.
- Sync (rebase/merge from base) and merge (merge-commit / squash / rebase) straight from the ticket panel.
- Optional AI-generated merge commit messages and per-board commit identity.
- Archive, unarchive, and delete tickets; archived drawer with bulk actions.
- Multi-board overview with tiling, resizable session panels for working several tickets at once.

**Diff, tasks & ports**

- Built-in diff viewer with a changed-files tree, syntax highlighting, whole-file view, and expandable context.
- Tasks tab discovers `.vscode/tasks.json` tasks, runs them, streams live output, and stops them.
- Per-task port forwarding proxies in-container dev servers to host ports `13000–13099` and surfaces them on the ticket.
- Plans tab renders the `.md` plans the agent writes (e.g. Claude Code's `/plan` mode).

**GitHub integration**

- Auto-moves tickets when their linked PR or issue changes state, with configurable column mappings.
- Live PR detail: diff totals, rolled-up review decision, and CI check status.

**Interfaces & ops**

- Web UI with light / dark / high-contrast themes, accent colors, and remappable keyboard shortcuts.
- Native Linux GTK4/libadwaita/VTE desktop client — see [`native/linux/README.md`](native/linux/README.md).
- REST API with Server-Sent Events for live updates and noun-verb CLI subcommands.
- Ships as a single self-contained ~20 MB Go binary — also distributed as a PyPI wrapper — backed by local SQLite.
- A `/health` endpoint; project + user `.kanban.toml` config that merge.

## Install

```sh
uv tool install agentic-kanban
```

This installs the binary to `~/.local/bin/kanban`.
Make sure to have that on your `PATH`.

## Run

```sh
kanban serve
```

The server listens on `:7474`. Open <http://localhost:7474/>.

Sessions need [bubblewrap](https://github.com/containers/bubblewrap) (`bwrap`) on the server's `PATH`. To run kanban as a systemd user service, see `deploy/systemd/kanban.service`.

## 📖 Documentation

Full documentation lives at **<https://jmelahman.github.io/agentic-kanban/>**:

- [Quickstart](https://jmelahman.github.io/agentic-kanban/guide/quickstart) — your first board and ticket in five minutes.
- [Configuration](https://jmelahman.github.io/agentic-kanban/guide/configuration) — `.kanban.toml` schema and merge rules.
- [REST API](https://jmelahman.github.io/agentic-kanban/reference/api) — endpoints exposed by the running server.
- [CLI](https://jmelahman.github.io/agentic-kanban/reference/cli) — `serve`, `files`, `board list`, `ticket create`.
- [Native Linux client](native/linux/README.md) — GTK4/libadwaita/VTE desktop client.
