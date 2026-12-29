# Agentic Kanban — Agent Notes

A Go backend (repo root) plus a React/Vite frontend (`web/`). Run commands
below translate `.vscode/tasks.json` (the source of truth) for shell use.

## Worker toolchain

Worker sessions get their toolchain without setup: the server puts
`~/.local/bin` and `~/.cargo/bin` first on their `PATH`, drops inherited
entries under session-writable mounts (such as `~/.bun/bin`, `~/go/bin` and
the worktree), seeds each worktree's ignored `node_modules` by copying the
board checkout's installed copy when `package.json` and the lockfile match
(never hardlinking into the read-only checkout; only a changed lockfile or an
uninstalled package needs a cached `bun install --frozen-lockfile`), and
this repo's `.config/kanban/config.toml` sets `nix_develop = ".#default"`, whose
devShell provides Go, Bun, Cargo/Rust, pkg-config, the native GTK inputs,
`ruff`, the pre-commit and perf tools, and a Nix-native Chromium. `uvx`
state is redirected to writable shared dirs under `~/.cache/kanban/uv`
(`UV_TOOL_DIR`, `UV_CACHE_DIR`), so `uvx` runs without touching read-only
`~/.local/share`; uvx-downloaded Linux binaries still cannot run on NixOS, so
use the devShell's `ruff` instead of `uvx ruff`.
Canonical checks from the project root, all working in a fresh worktree:

```bash
go test ./...                                   # or touched packages
cd web && bun test                              # unit tests
cd web && bun x tsc --noEmit                    # types
cd web && bun run lint && bun run format:check
ruff check .                                    # Nix-native, not uvx ruff
cd web && bun run test:e2e                      # headless; browser setup in web/tests/e2e/README.md
./native/linux/scripts/test.sh                  # root devShell has GTK/pkg-config/xvfb-run
cd native/linux && cargo test                   # skips real-window GTK tests without a display
```

Outside a session, native checks run as `./native/linux/scripts/test.sh` (which enters `nix develop ./native/linux` automatically when `cargo` or `xvfb-run` is missing) or `nix develop ./native/linux -c ./scripts/test.sh`.
See [docs/guide/workers.md](docs/guide/workers.md).

## Running the app

Both processes are long-running. Start them with `run_in_background: true`,
then poll until their ports answer before driving the UI.

```bash
wgo run . serve                                          # backend :7474
cd web && bun install && bun run dev --host 0.0.0.0      # frontend :5173
```

Against a backend on the host, add `KANBAN_BACKEND=localhost:7474` and
`--port 5174` to the frontend command. Wait for both before navigating:

```bash
until curl -sf -m 1 http://localhost:7474/api/boards >/dev/null \
   && curl -sf -m 1 http://localhost:5173/ >/dev/null; do sleep 2; done
```

For fresh-install issues, run `wgo run . serve --in-memory`: it logs
`WARNING: --in-memory set` and uses an ephemeral SQLite DB — each launch
starts from zero and shutdown discards everything.

To look at the UI with sample data, run `scripts/demo-server.sh [port]` in the devShell and open the address it prints.
It touches nothing of the live kanban and removes all it made on Ctrl-C; `scripts/demo-server_test.sh` checks that.

## Tests / typecheck / lint

- Go: `go test ./...`
- Integration tests are files named `*_integration_test.go`: they drive the
  real handler, database, git repo and filesystem, and lint (`forbidigo`)
  rejects any `fake*`/`mock*`/`stub*` identifier in them. A fake for a real
  external edge (an LLM API, GitHub) goes in a `*test` helper package.
  Not caught by lint, but equally off-limits there: overriding a package-level
  seam variable. Prefer an integration test for new behaviour; a plain
  `_test.go` is for logic that is pure enough not to need one.
- Frontend types: `cd web && bun run typecheck`
- Frontend format: `cd web && bun run format:check` (`format` to apply). The
  `prek` `bun-fmt` hook runs the same check. Lint: `bun run lint` (`lint:fix` to apply), also the `oxlint` hook.
- Desktop client: `cd desktop && bun test` and `bun run format:check`.
- Playwright E2E: `cd web && bun run test:e2e`. It runs headless on its own
  :17474/:5174 servers; override `KANBAN_E2E_BACKEND_PORT` /
  `KANBAN_E2E_FRONTEND_PORT` when another suite may hold them. Browser setup
  (why NixOS uses the devShell's `KANBAN_E2E_CHROMIUM` instead of
  `test:e2e:install`) and fixture rules live in `web/tests/e2e/README.md`; read
  it before adding or modifying a spec.
- Pre-commit hooks: the `go-test` and `golangci-lint-full` hooks check only
  what the commit affects — the changed Go packages plus the packages that
  import them, via `scripts/go-check-affected.sh` (with `require_serial: true`
  so prek runs each hook once instead of batching in parallel), which falls
  back to the whole module when `go.mod`, vendored code, migrations or
  embedded data change. Before landing, run the full suite once with
  `prek run --all-files` (CI runs the same on pushes).
- DB perf: `go test -tags=perfbench -run TestPerfReport -v ./internal/db/`
  times hot queries with vs. without `idx_*` indexes. Run it for
  schema/query changes; `MaxPosition`/`ListArchived` regressing is the canary.
- API perf: `scripts/perf/check.sh` (~20s) benchmarks the hot read handlers
  (insights, usage, sessions, board state, inbox, queue, research) over the
  `internal/perffixture` boards at sizes S/M/L. It fails when allocs/op, SQL
  statements/op (`queries/op`) or files opened/op (`opens/op`) go over
  `perf/budgets.json`, and only warns on ns/op through benchstat against
  `perf/baseline.txt`. Run it for handler, store or board-file changes. For
  an intended change, run `scripts/perf/check.sh --update` and commit `perf/`
  with it; a rise in queries or opens should be explained in the commit.

## Playwright MCP

`.mcp.json` registers `@playwright/mcp --browser chromium --headless --isolated
--no-sandbox` (Chromium refuses to run as root with its sandbox on). It
drives Playwright's bundled Chromium from `~/.cache/ms-playwright`, which
persists across sessions (the sandbox binds `~/.cache`); if it reports the
browser missing, run `bunx @playwright/mcp install-browser chrome-for-testing`
once and restart the session. Use the `mcp__playwright__browser_*` tools
(`browser_navigate`, `browser_snapshot`); never spawn `bunx playwright`
ad-hoc.

## Layout

- `main.go`, `cmd/`, `internal/` — Go server and CLI subcommands.
- `web/` — Vite + React 19 + Tailwind 4 frontend.
- `desktop/` — Linux Electron client for a running server; holds no server code.
- `flake.nix`, `nix/` — Nix package (`nix build .#kanban`) and home-manager
  module. Changing `web/bun.lock` or `go.sum` changes the fixed-output hashes
  in `nix/package.nix` (`outputHash`, `vendorHash`): rebuild and copy the
  `got:` hash. `nix flake check` renders the module's unit.
- `docs/` — VitePress site (`guide/`, `reference/{api,cli}.md`).
- `.config/kanban/config.toml` — this repo's board, merge rules, and task
  label → port map.

## Recurring regression notes

The default fix for a bug is a regression test plus a short comment at the code.
Add an entry to `REGRESSIONS.md` only when all three hold: a later change
somewhere else could plausibly break it, no test or lint can catch that, and a
comment at the code would not be seen by the person making the change. Prefer
extending an entry over adding one; keep each entry to about 6 lines (what to
check, not what happened) and add a `See REGRESSIONS.md: "<title>"` comment at
the code. Skim its headings before finishing a change and read any entry that
touches what you changed.

## Security audit hints

`/improve track security` keeps the `agentic-kanban Security` board. Beyond
its generic checklist, look at:

| Area | What to check | Where |
|------|---------------|-------|
| Go source | `fmt.Sprintf` into `database/sql` queries, `os/exec` with request-derived args, path traversal in worktree/repo-path handling, missing `context` timeouts, the `sessions` row multi-writer race (REGRESSIONS.md) | `main.go`, `cmd/server/`, `internal/{api,db,git,github,harness,sandbox,session,tasks}/` |
| Frontend | `dangerouslySetInnerHTML`, secrets in console output or SSE payloads, tokens in `localStorage` | `web/src/api/`, `web/src/storage.ts`, `web/src/components/` |
| HTTP API | auth, CSRF and body limits on state-changing `/api/*` routes, SSE auth, `Host`-header trust | `internal/api/`, router registrations |
| Session sandboxes | what's bound read-write (`sandbox.DefaultHomeBinds`, `[sandbox].binds`), `[sandbox].enabled = false`, `[sandbox]` read from anywhere a session can write (it comes from the board's checkout, not the worktree), the writable `.git` (hooks and config run by host git), env leaking secrets into every process, processes outliving their session | `internal/sandbox/`, `internal/session/` |
| Configuration | insecure defaults in `.kanban.toml` and `KANBAN_*` env handling, `--in-memory` discarding the audit trail | `cmd/server/`, `internal/config/`, `internal/kanbantoml/`, `docs/guide/configuration.md` |
| Network | `http.Server` timeouts, loopback-only listen address (sessions share the host network) | server setup in `cmd/server/`, `internal/api/` |

Audit statically and don't paste code into external tools.

## Documentation upkeep

User-facing changes need a docs update in the same PR:

- CLI flags or subcommands → `docs/reference/cli.md`.
- HTTP endpoints or request/response shapes → `docs/reference/api.md`.
- Config keys (`.kanban.toml`, env vars, `--in-memory`) → `docs/guide/configuration.md`.
- Install/setup steps → `docs/guide/install.md` or `docs/guide/quickstart.md`.

Otherwise add a page under `docs/guide/` linked from `docs/.vitepress/config.ts`.
Skip docs only for internal refactors with no observable behavior change.
