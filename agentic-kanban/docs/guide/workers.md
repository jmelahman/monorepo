# Worker toolchain

A worker session starts in a fresh git worktree with the project's toolchain
already on `PATH`. There is no setup step: run the checks below directly from
the worktree.

## What a fresh worktree has

- **Read-only user tool directories on `PATH`.** Every session process
  (agent, shell, task) gets `~/.local/bin` and `~/.cargo/bin` ahead of the
  server's `PATH`, even when the server itself runs under a minimal systemd
  `PATH`. That is where `kanban` and rustup's `cargo` live. Entries under any
  session-writable mount (the worktree, `~/.bun`, `~/go`, `~/.cache`, custom
  binds, and `~/.cargo/bin` when `~/.cargo` is bound writable) are dropped
  from both those tool directories and the inherited `PATH`, so a previous
  session cannot plant a binary there and hijack a later one. Read-only
  entries keep their original order; Bun comes from the project devShell
  rather than `~/.bun/bin`.
- **`PREK_ALLOW_NO_CONFIG=1` for the global prek hook.** Every session
  process and job carries `PREK_ALLOW_NO_CONFIG=1`, so the user's global
  `core.hooksPath` prek shim exits 0 in the throwaway repositories a worker
  creates (test fixtures, seeded servers, prek's own cache clones) instead of
  failing their commits and checkouts. Repositories that have a prek
  configuration still run every hook: nothing is skipped. A board's
  `[sandbox].env` or a job's `Env` can override the value deliberately.
- **The project devShell when configured.** If the project has a `flake.nix`
  devShell, set `[sandbox] nix_develop` in [`.kanban.toml`](./configuration#sandbox)
  (this repository's `.config/kanban/config.toml` sets
  `nix_develop = ".#default"`). Each session process then runs as
  `nix develop <ref> -c <command>`. This repository's devShell includes
  Nix-native `ruff` and `chromium` (see `web/tests/e2e/README.md` for the
  Playwright browser setup), so the documented checks run without a workaround.
- **Writable `uvx` tools and cache.** The session sets `UV_TOOL_DIR` to
  `~/.cache/kanban/uv/tools` and `UV_CACHE_DIR` to `~/.cache/kanban/uv/cache`,
  both under the shared writable `~/.cache` bind, instead of uv's default
  read-only `~/.local/share/uv`. `uvx` can install and run Python tools
  without a setup step. On NixOS a uvx-downloaded Linux binary such as ruff
  still cannot start: use the devShell's Nix-native `ruff` command rather
  than `uvx ruff`.
- **No startup pause on unapproved `.mcp.json` servers (Claude Code).**
  Claude worker launches read `.mcp.json` (in the launch directory and its
  ancestors) and pass `--settings '{"disabledMcpjsonServers":[...]}'` for any
  server the user has not already approved for that project — matching
  "Continue without using this MCP server" for that session only. Servers
  already approved in user settings, `.claude/settings.json`,
  `.claude/settings.local.json`, or `.claude.json` (keyed by the main git
  checkout for worktrees) stay usable; `~/.claude.json`,
  `~/.claude/settings.json`, and `.mcp.json` are never modified, and
  `enableAllProjectMcpServers` is never turned on. Director and staff launches
  keep their existing flags.
- **Installed `node_modules`.** Each tracked `package.json`'s ignored
  `node_modules` is linked to that worktree's store under
  `~/.bun/install/kanban-node-modules/<worktree-hash>`. On session start the
  store is seeded by copying files (never hardlinking, so the session cannot
  write back into the read-only board checkout) from the board checkout's
  installed `node_modules`, recreating symlinks without following them, when
  the package's `package.json` and lockfile match. The copy goes into a
  temporary sibling directory renamed into place only on success, so a failed
  seed leaves an empty store to retry. Seeding takes about a second, so
  `bun test`, `bun x tsc --noEmit` and Vite work in a brand-new worktree
  without running `bun install`.

If a branch changes a `package.json` or lockfile, the store is left empty and
you run `bun install --frozen-lockfile` in that package directory. That is
fast: Bun hardlinks package files from the shared `~/.bun/install/cache`, so it
does not download or copy packages already cached. Packages the checkout has
never installed also need one `bun install --frozen-lockfile`.

## Canonical checks

Run from the project root inside the worktree:

```sh
# Go backend
go test ./...
# or just the packages you touched, e.g.
go test ./internal/sandbox ./internal/session

# Web frontend
cd web
bun test               # unit tests (bun run test:unit runs ./tests/unit)
bun x tsc --noEmit     # types (bun run typecheck is equivalent)
bun run lint
bun run format:check

# Python linting (Nix-native ruff from the devShell; uvx ruff downloads a
# generic Linux binary that cannot run on NixOS)
ruff check .

# Playwright E2E (headless; browser setup in web/tests/e2e/README.md)
cd web
bun run test:e2e

# Native Linux client (the root devShell includes cargo, rustc, pkg-config,
# xvfb-run and the GTK/libadwaita/VTE build inputs, so no second nix develop is
# needed; scripts/test.sh runs real-window GTK tests under Xvfb and fails if no
# display is available)
./native/linux/scripts/test.sh
```

Each worktree builds into its own `native/linux/target`, so parallel builds
never wait on each other or replace each other's binary. A new worktree's
dependencies are seeded from another worktree's build (see
[configuration](configuration.md)); removing the worktree removes the output.

Outside a worker session, `./native/linux/scripts/test.sh` enters
`nix develop ./native/linux` automatically if `cargo` or `xvfb-run` is missing,
or run it explicitly in that shell:

```sh
nix develop ./native/linux -c ./scripts/test.sh
```

Playwright's browser setup, ports and fixture rules are in
`web/tests/e2e/README.md`.

## Commit hooks

The pre-commit hooks are scoped so a small commit finishes fast: `go-test` and
`golangci-lint-full` run [`scripts/go-check-affected.sh`](https://github.com/jmelahman/agentic-kanban/blob/master/scripts/go-check-affected.sh),
which runs `go test` and `golangci-lint` over only the packages the commit
changes plus the packages that import them. A commit that touches `go.mod` or
`go.sum`, vendored code, `internal/db` migrations, anything a `go:embed`
pattern pulls in, or that deletes a Go package falls back to the whole module,
and commits with no Go changes skip the Go hooks. Both hooks run with
`require_serial: true` so prek passes the whole file list in one invocation
instead of splitting large commits into parallel runs.

Nothing is silently skipped: `prek run --all-files` still checks every file,
which for the Go hooks means the whole module. Run it once before landing a
branch; CI runs the same thing on pushes (and only the changed files' hooks on
pull requests).
