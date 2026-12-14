# Introduction

Agentic Kanban is a kanban board where each ticket is worked on by an AI agent. It runs as a single binary that serves a web UI, a REST API and a CLI, and it stores everything in a local SQLite database.

## How it works

You create a board for a git repository. When you start a session on one of its tickets, kanban:

1. Creates a git worktree on a new branch off the board's base branch.
2. Starts a bubblewrap sandbox for that worktree: the agent can write to the worktree and its own state, and sees the rest of your machine read-only.
3. Launches the agent (Claude Code by default) in the sandbox. You interact with it from the ticket in your browser.
4. Links the dev-server ports its tasks listen on, so you can open the app the agent is building.

When the work looks good, you sync the branch with its base and merge it, both from the ticket.

## Concepts

**Board**
:   A workspace for one git repository. Its columns default to `Backlog`, `In Progress`, `Review`, and `Done`.

**Ticket**
:   A unit of work with a title and a markdown description. A started ticket has one session.

**Session**
:   The sandbox, worktree, and agent working on a ticket.

**Harness**
:   The agent program that runs in the session, such as Claude Code, pi.dev, opencode or Antigravity CLI. Set the default in the app's settings. You can override it for a single ticket.

**Worktree**
:   The ticket's checkout of the repo, stored under `<data-dir>/worktrees/`. The agent edits it in place, so its changes show up on your machine too. Deleting the ticket deletes the worktree.

**Sandbox**
:   What a session runs in. You can add paths, environment variables and a nix devShell per repo in [`.kanban.toml`](./configuration#sandbox).

::: tip Removing a worktree by hand
Kanban locks its worktrees so that a `git worktree prune` can't delete them. To remove one yourself, run `git worktree remove -f -f <path>`.
:::

## Where data lives

| Path                                | Contents                              |
| ----------------------------------- | ------------------------------------- |
| `$KANBAN_DATA_DIR` or XDG data dir  | SQLite database and worktrees         |
| `$KANBAN_CONFIG` or XDG config dir  | Your user-level `config.toml`         |
| `<repo>/.kanban.toml` or `<repo>/.config/kanban/config.toml` | Project config, checked into the repo |
| `<data-dir>/worktrees/<board>/<id>` | Per-ticket worktrees                  |

## Next steps

- [Install](./install) kanban.
- Follow the [Quickstart](./quickstart) to create your first board and ticket.
- Read [Configuration](./configuration) to set per-repo policy.
