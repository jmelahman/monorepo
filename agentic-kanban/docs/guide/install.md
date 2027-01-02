# Install

Every option below installs the same `kanban` binary.

## With uv (recommended)

```sh
uv tool install agentic-kanban
```

This puts `kanban` in `~/.local/bin`. Make sure that directory is on your `PATH`.

## Requirements

Sessions run in [bubblewrap](https://github.com/containers/bubblewrap) sandboxes, so the machine running `kanban serve` needs `bwrap` on its `PATH` (Linux only). To run a project's sessions in its nix devShell, it also needs `nix`. To run Antigravity (`agy`) with its login in the desktop keyring, it needs [`xdg-dbus-proxy`](https://github.com/flatpak/xdg-dbus-proxy), which the flake's `agents` package includes (see [host sockets](./configuration#runtime-directory-and-host-sockets)).

## With Nix

The repository is a flake. Its `kanban` package builds the binary with the web UI embedded, and installs the man pages and shell completions with it:

```sh
nix run github:jmelahman/agentic-kanban -- serve
nix profile add github:jmelahman/agentic-kanban
```

The package is built for `x86_64-linux`.

On the Amber NixOS host, see the [dedicated account and cutover guide](/dedicated-user)
for the separate opt-in system service.

### As a home-manager service

The flake's `homeManagerModules.default` runs `kanban serve` as a systemd user service, like `deploy/systemd/kanban.service` below. Add the flake as an input and import the module:

```nix
# flake.nix
inputs.agentic-kanban = {
  url = "github:jmelahman/agentic-kanban";
  inputs.home-manager.follows = "home-manager";
};

# home-manager configuration
{ inputs, ... }:
{
  imports = [ inputs.agentic-kanban.homeManagerModules.default ];
  services.kanban = {
    enable = true;
    # Sessions need bwrap, nix and your agent CLIs on PATH.
    environment = {
      SSH_AUTH_SOCK = "%t/ssh-agent";
      PATH = "%h/.local/bin:/run/wrappers/bin:/etc/profiles/per-user/%u/bin:/run/current-system/sw/bin";
    };
  };
}
```

| Option | Default | |
|--------|---------|---|
| `services.kanban.enable` | `false` | Install `kanban` and run the `kanban` user service. |
| `services.kanban.package` | the flake's `kanban` | The package to run. |
| `services.kanban.agentsPackage` | the flake's `agents` | Pinned agent CLIs (`claude`, `agy`, `opencode`, `codex`), passed as `KANBAN_AGENTS_BIN`. Set to `null` to fall back to `PATH`. |
| `services.kanban.addr` | `127.0.0.1:7474` | `--addr`. Keep it on loopback: kanban has no login. |
| `services.kanban.dataDir` | `$XDG_DATA_HOME/kanban` | `KANBAN_DATA_DIR`. |
| `services.kanban.environment` | `{ }` | Extra variables. systemd specifiers such as `%h` and `%t` are expanded. |
| `services.kanban.extraArgs` | `[ ]` | Extra `kanban serve` arguments. |

This service runs the package from the Nix store, so update it by updating the flake input. [`kanban server deploy`](/reference/cli#server) swaps `$KANBAN_SERVER_BIN`, which this service doesn't run.

The flake pins its own nixpkgs, because `go.mod` needs a recent Go. Don't make its `nixpkgs` input follow yours unless yours has that Go version.

### Pinned agent CLIs

The flake's `agents` package (`nix build .#agents`) pins `claude`, `agy`, `opencode`, and `codex` in `flake.lock` so worker and director sessions run known versions rather than whatever happens to be on the host's `PATH`.

- **Home-manager module**: sets `KANBAN_AGENTS_BIN` to `${services.kanban.agentsPackage}/bin` by default.
- **Standalone systemd service** (or servers updated with `kanban server deploy`, which builds with Go rather than Nix): run `./scripts/update-agents.sh` to build `.#agents` with a GC root at `~/.local/share/kanban/agents`, write a systemd drop-in setting `KANBAN_AGENTS_BIN`, and restart `kanban.service`.

To bump the pinned agent versions, update `flake.lock` and rebuild:

```sh
nix flake update
./scripts/update-agents.sh
```

Run `kanban server version` (or `GET /api/harnesses`) to confirm the resolved binary path and version for each harness. When `KANBAN_AGENTS_BIN` (and `[agents].bin_dir`) is unset, the server falls back to `PATH`.

## As a systemd user service

`deploy/systemd/kanban.service` runs `kanban serve` on loopback as your user:

```sh
cp deploy/systemd/kanban.service ~/.config/systemd/user/
systemctl --user daemon-reload && systemctl --user enable --now kanban
```

Put machine-specific settings, such as `PATH` or `SSH_AUTH_SOCK`, in a drop-in with `systemctl --user edit kanban`.

Worker session PTYs run in detached per-PTY holder processes placed in their own transient systemd scopes (`systemd-run --user --scope`), outside `kanban.service`'s cgroup. Restarting `kanban.service` (e.g., for an upgrade or crash recovery) leaves active worker agents running, and the new server reattaches to their PTYs automatically on startup. If a slow or stalled server drops its connection while the holder is still alive, the broker reconnects with replay instead of starting a second agent, and stopping a session also ends any extra live holders (or matching transient scopes) left for that session.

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
