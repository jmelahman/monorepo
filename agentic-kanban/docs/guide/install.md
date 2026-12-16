# Install

Every option below installs the same `kanban` binary.

## With uv (recommended)

```sh
uv tool install agentic-kanban
```

This puts `kanban` in `~/.local/bin`. Make sure that directory is on your `PATH`.

## Requirements

Sessions run in [bubblewrap](https://github.com/containers/bubblewrap) sandboxes, so the machine running `kanban serve` needs `bwrap` on its `PATH` (Linux only). To run a project's sessions in its nix devShell, it also needs `nix`.

## As a systemd user service

`deploy/systemd/kanban.service` runs `kanban serve` on loopback as your user:

```sh
cp deploy/systemd/kanban.service ~/.config/systemd/user/
systemctl --user daemon-reload && systemctl --user enable --now kanban
```

Put machine-specific settings, such as `PATH` or `SSH_AUTH_SOCK`, in a drop-in with `systemctl --user edit kanban`.

Worker session PTYs run in detached per-PTY holder processes placed in their own transient systemd scopes (`systemd-run --user --scope`), outside `kanban.service`'s cgroup. Restarting `kanban.service` (e.g., for an upgrade or crash recovery) leaves active worker agents running, and the new server reattaches to their PTYs automatically on startup.

## From GitHub Releases

Download a Linux, macOS, or Windows binary from the [Releases page](https://github.com/jmelahman/agentic-kanban/releases) and put it on your `PATH`.

## From source

You need Go and [Bun](https://bun.sh).

```sh
git clone https://github.com/jmelahman/agentic-kanban
cd agentic-kanban
bun install --cwd web --frozen-lockfile && bun run --cwd web build
go build -tags embed -o kanban
```

## Man pages

`pip install agentic-kanban` installs the man pages alongside the binary, so `man kanban` works when the environment's `bin` directory is on your `PATH`.

`uv tool install` keeps them in the tool's private directory, where `man` can't find them. For that and every other install method, generate them with the binary. On Linux and macOS, run:

```sh
kanban man -o ~/.local/share/man/man1
man kanban
```

Each command has its own page, such as `man kanban-ticket-attach`. Run the first command again after upgrading.

`man` finds this directory when `~/.local/bin` is on your `PATH`. If it reports `No manual entry`, add `~/.local/share/man` to `MANPATH`.

GitHub Releases archives also include the pages in `man/man1`.

## Agent skills

Kanban ships a skill that lets your coding agent set a project up for you. `/kanban-init` creates a board for the project, sets up its sandbox, defines its tasks and port mappings, and offers to commit the config.

```sh
kanban skill install                            # ~/.agents/skills, shared between agents
kanban skill install --dir ~/dotfiles/.agents   # somewhere else
```

Claude Code doesn't read `~/.agents`, so if `~/.claude` exists, each skill is also symlinked into `~/.claude/skills`. Pass `--link-claude=false` to skip that.

The skill sets `disable-model-invocation`, so in agents that honor it, such as Claude Code, it stays out of the agent's context until you invoke it. Other agents may list its description or load it on their own.

To update the skill after upgrading kanban, run the command again with `--force`. Without `--force`, the command won't replace a file that differs from the bundled skill, so your edits are safe. `--force` also replaces a link in `~/.claude/skills` that points elsewhere, but never a real directory.

The command never writes through a symlink, even with `--force`. If the skill's directory or `SKILL.md` under `--dir` is a symlink, it stops, so remove the symlink or pass its real location to `--dir`. This matters because session agents can write to `~/.claude`, and could otherwise plant a link that redirects the write to another file on the host.

## Check that it works

```sh
kanban --version
kanban serve
```

Then open <http://localhost:7474/>.

Git LFS files need no `git-lfs`: where it isn't installed, kanban checks out and stages them itself, using the repository's local LFS objects. It can't download or upload any, so a file whose object isn't on the server stays a pointer in the worktree, and new objects reach the remote when something with `git-lfs` pushes them.
