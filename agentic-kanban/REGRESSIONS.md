# Recurring regression notes

Cross-cutting traps that neither a test nor a local code comment can catch:
what to check, not what happened. Skim the headings before finishing a change
and read any entry it touches.

The default is a regression test plus a short comment at the code. Add an entry
only when **all three** hold:
1. a later change somewhere else could plausibly break it,
2. no test or lint can catch that, and
3. a comment at the code would not be seen by the person making the change.

Prefer extending an entry over adding one. Keep each entry to about 6 lines,
and add a `See REGRESSIONS.md: "<title>"` comment at the code it guards. Code
quotes these titles (`scripts/check-regressions.sh` checks every reference), so
update references when renaming or removing an entry. This file is internal and
kept out of the published `docs/` site.

### `ghostty-web` canvas doesn't fill its container

- Don't use `ghostty-web`'s bundled `FitAddon` (reserves a 15px gutter);
  `fitToHost` stretches the canvas to `100%` inline in JS, not CSS `!important`.
- On a `ghostty-web` bump, re-check whether anything besides `term.resize()`
  resets inline canvas size, and re-apply `fitToHost` there.

### Soft keyboard covers the terminal

- Full-screen surfaces that can hold a focused input must be top-anchored and
  sized to `--app-height` (never `inset-0`/`h-screen`/`100vh`).
- `mobile-keyboard.spec.ts` fakes `visualViewport`; verify layout changes on a
  real phone.

### Soft keyboards don't type through keydown

- On a `ghostty-web` bump, test on a real Android phone that ghostty still
  cancels handled `keydown`s (else hardware keys double) and still hides
  composition events handled by `attachSoftKeyboardInput`
  (`web/src/terminalInput.ts`, else words send twice).

### `sessions` row has multiple writers

- The session manager, GitHub poller, and API handlers all write `sessions`;
  any path that doesn't own every column must use column-scoped updates
  (`UpdateSessionLifecycle`, `UpdateSessionPR`, etc.), never `UpsertSession`.
- Refetch before publishing `session_updated` (`publishSessionUpdated`).

### Server restart reconciles worker activity and idle prompts

- Run `Manager.Recover` **after** `api.NewMux` wires notifiers and the activity
  reconciler, and reconcile active sessions **after** `Director.Autostart`.
- `wsPTY` must reconcile before `AttachAgent` with a socket-independent context
  (reconnect tests must keep the WebSocket open while waiting for the notice).
- Screen-marker rules (dialog scan independent of prompt, `codex`/`opencode`-only
  prompt override, anchored busy line, no output-recency override of
  `awaiting_perm`) live with comments in `internal/session/activity.go` and
  `internal/api/session_reconcile.go`.

### `sessions` rows don't track sandbox liveness

- Call `Manager.Reconcile` before acting on a session's sandbox from its DB row
  alone; rows without a recovered `internal/ptyhold` holder never match a live
  sandbox.
- Keep `Reconcile` off hot polled reads (`/state`, summaries).

### Filesync watches a board's current root, not its first one

- Any path changing a board's `repo_path`/`project_dir` must call
  `Syncer.Reboard`; deletion must call `Syncer.ForgetBoard` *before* deleting
  the DB row (re-adopting on failure).
- Filesync session teardown must go through the API lifecycle wrapper
  (canceling deferred finishes and auto-reviews first), never
  `Manager.Stop`/`Destroy` directly.

### A new board is mirrored before it has tickets

- Any path creating a board in a running server whose repo already has
  `.board/` must call `Syncer.Reboard` while empty; otherwise tickets created
  before rescan read as deleted on adoption.
- Leave repos *without* `.board/` to rescan (mirroring at creation opens a
  restart-deletion race in `TestServerRestartReconcilesIdleWorkerAndNotifiesOnce`).

### A missing `.board/` mirror is not a deletion

- `.board/` is a mirror of the DB: missing `board.json`/`tickets/`/dir must
  re-export from DB under `fb.mu` (preserving known lanes), never delete DB
  tickets or create a missing repo root.
- New `files` commands/routes must recover through the server; `files init`
  checks the server first and fails closed. `board.Store.Watch` must re-add
  recreated inode dirs, and `startWatchLocked` waits for `WatchReady`.

### Closing a PTY broker doesn't end its process

- Any path replacing a PTY in a live session must remove the broker under lock
  *before* shutting it down and end its process group via `sandbox.PTY.End`
  (SIGHUP, then SIGKILL after grace; model: `Manager.StopAgentUnless`).
- Reset stopped-agent activity with `ResetSessionActivity`, never
  `PATCH …/status` (which fires `session.idle` hooks).

### Per-origin SSE streams starve the WebSocket pool

- Never open a per-board `EventSource` in `web/`: browsers cap HTTP/1.1
  per-origin connections at 6, starving terminal WebSocket handshakes.
- Always use `subscribeBoard` / `useBoardSubscription` (one multiplexed
  `GET /api/events?boards=…` stream).

### Insights reports are cached and built behind the request

- Keep Insights and Research (including Research staff reprobes) on the slow
  poll (≥30s); reuse cached snapshots for equivalent scopes/windows,
  invalidated by ticket SSE and the filesync watcher.
- Build under server context (never request context), returning 503
  `"status": "preparing"` after `insightsFirstWait` (3s, < native client's 15s
  timeout); serve stale while rebuilding and keep last good on failure.
- Key git caches by commit/`HEAD` (never drop them in `invalidateInsights`),
  never cache git failures/timeouts, and avoid per-file/per-ticket/per-bucket
  git or DB rescans.

### Ticket progress is derived, not stored, and must ride every ticket response

- `Ticket.Progress` is response-only (never persist). Any handler publishing a
  `db.Ticket` over SSE must decorate it first (`decorateTicket` /
  `decorateTicketsWithProgress`).
- Snapshot review state under `reviewMu` (`liveAutoReviewSnapshotsLocked`) and
  publish outside `activityMu` to avoid lock re-entry; never call
  `landingBlockedReason` (runs git `sessionBranchHead`) under
  `columnSortCache.mu`.
- Keep `landing-blocked` gated on `review_required_for` and read-only so
  `/state` doesn't spawn git on ordinary boards.

### Process sites recompute the session's workspace folder

- Always derive a session process's cwd from `sess.WorkspaceDir()`, never a
  literal path or `board.ProjectDir` re-joined at call time (the cwd is fixed
  at start).
- Write `sessions.workspace_folder` via `UpdateSessionLifecycle`, never
  `UpsertSession` (which also drops `harness`).

### Worktree locking, removal, and attachments

- Create/remove worktrees through `internal/git` helpers (create with `--lock`).
  Cleanup uses `RemoveCleanWorktree` (unlock, then remove without `--force`);
  only session deletion forces (`--force --force`; one refuses locked ones).
- A session with no `worktree_cleaned_at` may have no folder (branch kept):
  call `restoreWorktree` before writing into it, or `MkdirAll` fakes one.
  Fix orphaned worktrees with `git worktree repair <path>`, never by pruning.
- Every new worktree removal path must call `attachstore.RescueBoard` first
  (attachments live in `<data dir>/attachments/<board>/<slug>/`, up to
  `attachstore.MaxBytes`), run `git status --porcelain` + `git cherry` safety
  gates (or `source_sha` check on land), skip busy states (`starting`,
  `working`, `awaiting_perm`, `reviewing`), and remove the Bun `node_modules`
  store even if the directory is already gone.

### A bind of a directory git can recreate goes read-only

- Never bind a director's checkout root to avoid `.board/` going `EROFS` after
  host `git checkout`/`stash`/`reset` recreates `.board/` (Linux detaches
  recreated bind mounts across mount namespaces).
- Every new write subcommand in `kanban files` must have a server route fallback
  (`cmd/server/files_cli.go`).

### A mounted `~/.gitconfig` can require git-lfs

- Never disable `filter.lfs` with `-c` (raw files get committed as ordinary
  blobs) and keep `filter.lfs.process` set when `git-lfs` is absent
  (`internal/lfs`).
- Anything setting `GIT_CONFIG_COUNT` must append to the existing count, never
  replace it.

### Piping a daemonizing helper's stdio hangs `cmd.Run()`

- Never pipe stdout/stderr (`bytes.Buffer`) of a command that may daemonize
  (`xclip`, `wl-copy`, `systemd-run`, holders); use `nil` or an `*os.File`, or
  `Wait()` hangs until every child closes the fd.
- Synchronous commands on a tcell event loop need a timeout.

### Tests inherit the developer's kanban user config

- Tests reading merged config must point `$KANBAN_CONFIG` (not just
  `$XDG_CONFIG_HOME`) at a temp path after `TestMain` (which pins
  `KANBAN_CONFIG` to `os.DevNull`).
- Use `gittest.IsolateEnv` / `testenv.ClearKanbanEnv` (keeps `KANBAN_E2E_*`) so
  tests don't inherit an agent's `KANBAN_BOARD_ID`, `KANBAN_SESSION_ID`,
  `KANBAN_API_URL`, etc.

### Tests must not race for loopback ports

- Route every Go test loopback listener through `internal/testenv`
  (`NewServer`/`StartServer`/`ListenLoopback`/`ReserveLoopbackAddr`), never
  `httptest.NewServer` or `net.Listen("tcp", "127.0.0.1:0")` directly.
- Lock files under `/tmp/kanban-test-ports-<uid>` (ports `20000–31999`) are
  never unlinked; first start retries on `address already in use`, and restarts
  must reuse the reserved address.

### Host usage limits change dispatch and notices

- Any test calling `api.NewMux` or spawning `kanban serve` outside
  `internal/api` must use a temp `HOME`, clear
  `XDG_DATA_HOME`/`CLAUDE_CONFIG_DIR`/`CODEX_HOME`, and pin `KANBAN_AGENTS_BIN`
  to an empty dir or fake agent (queue/dispatch/activity sample
  `agy usage --json` and OpenCode limits).
- Never run `agy usage --json` or `opencode stats` inline or under
  `h.quotas.mu`; serialize `director.ObserveLimits` with `observeMu` and never
  cache cancelled runs.

### Ticket slugs are paths, not free-form input

- Go `ServeMux` unescapes `%2F` in path wildcards: never join a caller-supplied
  slug into a filesystem path without `Store.ticketPath` / `board.ValidSlug`
  (`^[a-z0-9][a-z0-9-]*$`, HTTP 400).

### Opening a ticket starts its agent

- Any client view opening a ticket must attach to
  `/ws/sessions/{id}/pty?attach=existing` (409 when idle) and never call
  `ensure`/`start`; omitting the flag launches an agent.

### Schema changes go in the numbered migration list

- Append schema changes to `migrations` in `internal/db/migrations.go` — never
  reorder, edit, or delete shipped entries, and never edit frozen `schema.sql`
  (SHA-256 pinned) or `legacyMigrate`.
- Pre-versioning DB tests set `PRAGMA user_version = 0` and restore dropped
  `sessions.mount_path`/`sessions.repo_path`. `PRAGMA foreign_keys` cannot
  change inside a transaction; rebuilding a referenced table needs runner
  support.

### A resumed Claude conversation keeps its first system prompt

- Claude Code's `--system-prompt-snapshot` defaults to `on`, silently replaying
  the conversation's first system prompt (`--append-system-prompt` included) on
  `--resume` until compaction even though `/proc/<pid>/cmdline` shows the new
  text.
- Any resumed Claude launch whose system prompt can change between builds must
  pass `--system-prompt-snapshot off`.

### Nested harness sandboxes break inside kanban bwrap

- Inner sandboxes can't create namespaces or mount `/nix/store` inside kanban's
  `bwrap`:
  - `agy` (v1.5.7+ defaults `agentMode` to `"auto"`, enabling `sbox`;
    `--sandbox=false` does not disable it): keep
    `--settings '{"agentMode":"accept-edits","enableTerminalSandbox":false}'`,
    use `--dangerously-skip-permissions` for directors, never pass
    `--mode auto`.
  - `codex`: keep `--sandbox danger-full-access --ask-for-approval never`.

### OpenCode workers must run --standalone

- Keep `--standalone` on OpenCode workers (without it, tools run in a shared
  host server outside bwrap) and keep `.local/share/opencode` and
  `.local/state/opencode` read-write in `sandbox.DefaultHomeBinds` (else
  `EROFS` on start).
- Plugins must be package directories (a lone `.js` is dropped with
  `"configured plugin path must be a directory"`), and `--session` IDs must
  start with `ses` (`ses_<uuid without hyphens>`).

### Antigravity's conversation stats are undocumented protobuf

- `internal/harness/agy_usage.go` reads undocumented, reverse-engineered
  protobuf from `gen_metadata` blobs in
  `~/.gemini/antigravity-cli/conversations/<id>.db`, for Insights' totals
  (`internal/usage/agy.go`) and each ticket's tokens.
- A CLI update can renumber fields and silently degrade to zeros/missing plan;
  re-check against a real DB before changing or adding queries.

### A file edit between a sync's write and its snapshot is un-synced, not carried

- In `Sync`, record the state `board.Store.Put` returns (never re-read the
  file), or an edit landing between write and re-read is silently treated as
  synced and reverted on the next sync.
- Tests editing a freshly synced file must call `waitBaselined()` first, or the
  edit is treated as made while stopped (activity only, no ticket event).

### SQLite write transactions must reserve the lock before reading

- In SQLite, `busy_timeout` does not apply when a deferred transaction upgrades
  from read to write, so concurrent writers fail immediately with
  `SQLITE_BUSY`.
- Start any read-then-write transaction with a no-op `UPDATE` before reading
  (see `MoveTicket`, `UnarchiveTicket`, `ClaimNewMetaReviews`,
  `migrations.beginLocked`).

### Detached jobs run as units, so their files must be visible to systemd

- A detached job's unit runs in the user manager's mount namespace and cannot
  see a private `/tmp` or tools only on the server/prek `PATH`.
- Keep job dirs, logs, scripts, and sandboxes out of `/tmp` (`$HOME`/cache temp
  dirs in detached-job tests; ephemeral `jobs.Load` otherwise), and write unit
  scripts with shell builtins.

### Host-side cache operations must not follow sandbox-planted symlinks

- Any host-side helper operating on sandbox-writable home, worktree, or git
  metadata paths must traverse with descriptor-based no-follow ops
  (`openat`/`mkdirat`/`symlinkat`/`unlinkat`), never plain
  `os.MkdirAll`/`OpenFile`/`RemoveAll` or racy `Lstat`-then-open.
- Open exclude files with `O_NOFOLLOW|O_NONBLOCK` (FIFOs), refuse multi-hardlink
  excludes, replace atomically via `O_EXCL|O_NOFOLLOW` + rename, bound host Git
  commands (`ls-files`/`check-ignore`) with a timeout, and derive exclude paths
  from the trusted repo checkout.

### devShell prek needs the FHS sandbox

- Keep `prek` wrapped in `buildFHSEnv` (`flake.nix`, mirroring
  `nixos/modules/common.nix`) with `/lib64`, `gcc`, `stdenv.cc.cc.lib`,
  `libffi`, `zlib`, and `openssl`.
- Exposing `pkgs.prek` directly shadows the system FHS wrapper on NixOS and
  breaks prebuilt hooks (`ruff`, `ty`, `zizmor`, `uv`, `rustup`) with
  `Could not start dynamically linked executable`.

### Perf allocs/op depend on TMPDIR

- A nested `nix develop` `/tmp/nix-shell.*/nix-shell.*` `TMPDIR` adds ~40
  allocs/op to size S, enough to fail `perf/budgets.json` with no code change.
- Run budgets through `scripts/perf/check.sh` (which sets `TMPDIR=/tmp
  GOTMPDIR=''`), not bare `go test -bench`.

### Typed text must not answer a dialog

- Every caller of `Manager.SendAgent` must handle `ErrPermissionPrompt` by
  retrying (`SendAgentWhenClear`/notices) or returning 409 — never drop text;
  only `session send --answer` types into a dialog.
- Codex keeps its placeholder under a live dialog, so it gets neither the
  transcript-above-box nor stale-`awaiting_perm` override.

### Ticket files are parsed strictly, so a new key breaks older servers

- `board.Store` decodes `.board/tickets/*.json` with `DisallowUnknownFields`,
  so any new JSON key breaks older servers.
- Store new ticket facts in free-form `history` events, derive the field, and
  drop it in `writeTicket` (see `Difficulty`).

### An attempt is a process, not a connection to it

- Open `work_attempts` only where an agent process starts (never attach, rejoin,
  or `Recover`); any new way to end an agent must close its attempt before
  ending the process.
- Capture only logs failures without delaying dispatch, review, landing, or
  stop; exclude the `auto-review` agent when querying OpenCode's DB for the
  worker model.
