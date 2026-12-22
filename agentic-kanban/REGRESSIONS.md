# Recurring regression notes

Tripwires for code that has bitten us before: what to check, not what
happened. Skim the headings before finishing a change and read any entry it
touches. Several fire from changes that don't look risky.

When you fix something likely to recur, add an entry (or extend one) **and**
a `See REGRESSIONS.md: "<title>"` comment at the code it guards. Code quotes
these titles, so don't rename one without updating its references. This file
is internal and kept out of the published `docs/` site.

### `ghostty-web` terminal dispose poisons the WASM heap

- `Terminal.dispose()` after a multi-codepoint grapheme (flag, ZWJ emoji)
  corrupts the shared WASM heap; the next terminal traps on `write()`.
- `PtyTerminal.tsx` clears the private `wasmTerm` before `dispose()` to skip
  the buggy free. Keep it until coder/ghostty-web#142 lands and we bump.

### `ghostty-web` canvas doesn't fill its container

- Don't use the bundled `FitAddon` (it reserves a 15px gutter). `fitToHost`
  sizes the grid and stretches the canvas to `100%` inline.
- Keep the fit in JS, not CSS `!important`. If a package bump resets the
  inline canvas size somewhere besides `term.resize()`, re-apply it there.

### Director terminal takes focus only for a direct action

- `PtyTerminal` autofocuses on mount, and ghostty's `open()` also focuses its
  host synchronously and again on the next tick. The director terminal passes
  a one-shot `focusRequested` request instead: opening/showing the pane, switching
  tabs, or its shortcut sets it; connecting, reconnecting, status polls and
  new output must not.
- `DirectorBody` clears a pending request when there is no terminal to focus
  (director stopped), so a later connect does not spend it. Keep the
  `director-pane.spec.ts` test "connecting, reconnecting and redrawing never
  takes focus from a text field" passing, and keep clicking the terminal and
  opening the pane moving focus into it.

### Soft keyboard covers the terminal

- Full-screen surfaces that can hold a focused input size to `--app-height`
  (top-anchored, explicit height), never `inset-0`/`h-screen`/`100vh`.
- `mobile-keyboard.spec.ts` fakes `visualViewport`; check on a real phone.

### Soft keyboards don't type through keydown

- Android text arrives via composition/`beforeinput`, not `keydown`;
  `attachSoftKeyboardInput` (`web/src/terminalInput.ts`) handles it.
- On a ghostty-web bump, re-check that it still cancels the `keydown`s it
  handles (or hardware keys double) and that composition events stay hidden
  from it (or words send twice). Test on a real phone.

### Status hooks repeat, so push notifications key off the transition

- Hooks report the same status repeatedly, and `awaiting_perm` also fires
  for an idle reminder. Notify on the transition from the row read *before*
  the update, never on the reported status.
- `awaiting_perm → idle` is a finish too: approving a prompt doesn't always
  report `working`. Don't write tests that insert a `working` in between.
- Failure notifications come from failed starts and `Reconcile`, never from
  `Stop`, and `Reconcile` stays quiet while a user `Stop` is in flight.

### `sessions` row has multiple writers

- The session manager and the GitHub poller both write the row. Use
  column-scoped updates (`UpdateSessionLifecycle`, `UpdateSessionPR`), not
  `UpsertSession`, from any path that doesn't own every column.
- Refetch before publishing `session_updated` (`publishSessionUpdated`).

### Server restart reconciles worker activity and idle prompts

- Startup runs `Manager.Recover` **after** `api.NewMux` wires the session
  manager's notifiers and activity reconciler. Recovering earlier reattaches
  PTYs without permission/rollout watchers and without a way to re-derive
  activity. `Recover` itself sets `hasOutput` from replay but leaves
  `lastOutput` zero, so idle detection must come from rendered screen markers,
  not output recency alone.
- After `Director.Autostart`, the server reconciles every running session in
  an active DB status, not just `working`: a rendered ready prompt applies
  the missed `finished` transition immediately on Codex (`› Ask Codex to do
  anything` or a bare `>`/`❯`/`›` line) and OpenCode (`Ask anything…` or a
  bare glyph), and on Claude/agy when the idle hook reported idle; a rendered
  permission dialog applies `waiting`; a busy screen applies
  `working` (for example an `awaiting_perm` worker approved while
  disconnected, or an `idle` worker that resumed). The derived target status
  is the dedupe: later restarts and reconnects see the row already there and
  send nothing. A stored `awaiting_perm` is overridden only by a positive busy
  signal (agy background tasks, an OpenCode spinner/busy line, Codex's
  working status) or an OpenCode/Codex rendered idle prompt.
  Recent output alone—including startup grace on a recovered PTY—must not
  override it: an unrecognized dialog screen keeps `prompt-blocked` rather
  than sending a spurious `working` notice.
- `wsPTY` reconnect reconciliation runs before `AttachAgent` with a
  socket-independent context. `AttachAgent` only returns when the websocket
  disconnects, and `r.Context()` may already be canceled by then, so running
  reconciliation after it can silently skip the missed notice. Keep the
  websocket open in reconnect tests while waiting for the notice. A
  positive-ID reconnect also skips `stopped` and `error` rows: only
  `starting`, `idle`, `working` and `awaiting_perm` reconcile, or a lingering
  PTY could revive an inactive session.
- Status-line repaints (for example Codex's `5h limit` footer) bump
  `last_output_at` while the worker is idle, so Codex/OpenCode's rendered
  idle prompt check must run before recent-output/busy-status fallbacks.
  Scope that unconditional rendered-prompt override to harnesses with a
  complete positive busy-screen signal (`codex`, `opencode`): Claude and agy
  can render their composer prompt or bare glyph while a turn is still
  running, and agy's busy detector only covers background tasks/spinner, so
  keep the idle-hook gate for them or fresh output with a working hook gets
  misclassified as waiting/finished. Don't add a bare `>`/`❯ ` prefix rule to
  the general legacy raw-tail path: an approval dialog's `> 1. Yes, run
  command` starts with the same glyph. Render the
  screen at the PTY's cols/rows (`vtscreen.Render`) instead of stripping
  escapes from the raw stream. Scan rendered permission-dialog patterns
  independently of a visible ready prompt: Codex keeps `› Ask Codex to do
  anything` below an active approval dialog, so truncating the scan at the
  prompt hides the dialog and misreports the worker as waiting-for-input. A
  rendered dialog above a visible prompt must classify as `prompt-blocked`
  regardless of `dbStatus` or `PromptBlockedGrace`; otherwise a working
  session falls through to the prompt and appears `waiting-for-input`.
  Persistent footer hints (`? for shortcuts`, `shift+tab to cycle`) are not
  ready-prompt anchors: they stay visible while busy and are not input
  placeholders. Keep Codex busy detection anchored to its status line or
  standalone footer (`• Working (12s • esc to interrupt)`), not unanchored
  interrupt-key substrings: ordinary transcript prose such as `Press Ctrl+C
  to interrupt` would otherwise keep an idle screen classified as working
  and hide a missed finish notice.

### `sessions` rows don't track sandbox liveness

- Before acting on a session's sandbox from the row alone, call
  `Manager.Reconcile`.
- Sandbox ids carry a per-process instance; on startup `Manager.Recover`
  reattaches any surviving detached PTY holders (`internal/ptyhold`) and
  restores their original sandbox ids in memory. Any row without a recovered
  holder never matches a live sandbox, so Reconcile marks it stopped.
- Keep reconciliation off hot polled reads (`/state`, summaries).

### Late hook status must not resurrect a stopped session

- Hook/activity status writes (`UpdateSessionStatus`) apply only while the
  row is not `stopped`/`error`; a late Stop/Notification hook after `Stop`
  must be a 204 no-op with no events, push, hooks or auto-moves. Manager-owned
  failures use `MarkSessionError` instead.
- Tests that seed a session via `seedSession` start with a `stopped` row;
  set the status through `UpsertSession`/`UpdateSessionLifecycle` when the
  test needs an active session, not `PATCH /status`.

### Filesync watches a board's current root, not its first one

- Board update of `repo_path`/`project_dir` must call `Syncer.Reboard` and
  board delete must call `Syncer.ForgetBoard` (wired through `api.Deps`).
  Otherwise the old watcher runs forever, edits keep going to the old
  checkout, and a deleted board produces foreign-key errors.
- `deleteBoard` forgets/detaches the board *before* deleting the DB row and
  re-adopts it if the delete fails, so a queued sync never sees a deleted
  board.
- Watchers use a per-board context derived from `Run`'s context; detach
  cancels it and waits for any in-flight `Sync` before adopting a new root.
  `Reboard` before `Run` (or in `--in-memory`, where `Run` never starts) only
  detaches; it must not fall back to `context.Background()` or initialize
  `.board/`.
- Filesync teardown goes through the API's handler lifecycle wrapper, not
  `Manager.Stop`/`Destroy` directly: it must cancel pending deferred finishes
  and auto-reviews first, or the reviewer can still write notes/notify/send
  into a stopped or deleted worker.

### Sync adopts a late board before a lookup reads its files

- A board created after the last rescan (or during the startup race before
  `Run`'s first scan) is in the database but has no `fileBoard`. `Sync` used to
  return `nil` for it, so a ticket lookup or `runTicket` for a ticket already
  in `.board/tickets` failed as not known until the 30s rescan adopted it.
- `Syncer.boardForSync` adopts on demand under `lifecycleMu` when `Run` is
  active and the board's root exists, matching `Reboard`/`scan` watcher and
  locking rules; callers only need `Sync` once.
- Lookup misses say the board/ticket is not known yet (not a bare "not
  found"), so a mistyped board slug is distinguishable from an adoption lag.

### An early PTY exit must name the program and its last output

- `ptyhold` writes `errPath` for setup failures only. When the child exits
  immediately (for example bwrap cannot find a program hidden by the sandbox),
  the holder exited `nil` and `Start` returned a bare "pty holder exited before
  listening".
- `sandbox.CheckProgram` now rejects a program missing or hidden in the
  sandbox before the holder spawns (including the restricted state home
  replacing `$HOME`), naming the program and path. `ptyhold` also records the
  child's status, program and redacted output tail in `errPath` when it exits
  before any client attaches, and `Start` includes the program on other holder
  exits.

### A new board is mirrored before it has tickets

- Adoption takes the database as the last synced state, so a ticket the files
  lack reads as deleted while the server was down. A board adopted by the
  periodic rescan lost every ticket created through the API since it was made,
  if its repo already had a `.board/`.
- `createBoard` calls `Syncer.Reboard` so such a board is adopted while it is
  still empty. Another path that creates boards in a running server must do
  the same.
- A repo without a `.board/` is left to the rescan, which writes the database's
  tickets out. Writing the mirror at creation instead opens a window where a
  restart deletes tickets the syncer has not flushed yet
  (`TestServerRestartReconcilesIdleWorkerAndNotifiesOnce`).

### A missing `.board/` mirror is not a deletion

- The database is the durable copy and `.board/` is a mirror. If
  `board.json`, `tickets/` or the whole directory is gone, re-export the
  missing parts from the database; never let an empty directory delete
  database tickets or let a rebuilt `board.json` drop columns. Preserve known
  lanes when restoring `board.json`.
- The server restores a missing mirror in `filesync.ensureFiles` and, for API
  file routes, through `Syncer.Ensure` while holding `fb.mu` so a concurrent
  sync can't read a half-restored directory as deleted tickets; it reuses the
  last valid `board.json` metadata and resets the ticket snapshot. File routes
  never create a missing repo/project root.
- `kanban files list`/`show` recover through the server. `kanban files init`
  must check the server board for its root first (including with only a server
  URL configured) and fail closed if that lookup fails, rather than writing an
  empty board over a database board.
- Recreated `.board/` directories have new inodes: `board.Store.Watch` re-adds
  the directories when they come back, or later edits stop syncing.
- `Syncer.startWatchLocked` waits for `board.Store.WatchReady` to signal that
  fsnotify has attached before exposing the board or running the adopt sync.
  Without that handshake, an edit made right after adopt (before the watcher
  goroutine calls `w.Add`) is missed until some unrelated kick.

### Native terminal replay must not answer replayed queries

- The server replays up to 64 KiB of raw PTY output on every attach. A VTE
  terminal parses replayed output asynchronously and answers any historical
  queries in it (DA1 `ESC[?61;...c`, OSC color replies, DECRPM, cursor and
  cell-size reports) through VTE's `commit` signal. Forwarding those replies
  to the PTY input leaves them in the app's input; when its line discipline
  echoes (shell prompt, cooked/suspended TUI), the terminal shows raw
  caret-escaped garbage on every tab switch.
- The native client must swallow `commit` output until a sentinel query
  appended to the replay frame has been processed (and drop the sentinel plus
  superseded sentinels). Do not gate only around `feed()`: VTE processes the
  feed on the frame clock, after `feed()` has returned.
- Also gate by connection generation so a previous socket's buffered output or
  close notice can't feed into a freshly reset terminal or fire `on_closed`
  against the new connection.
- The gate needs a failsafe: if the VTE build never answers the sentinel
  DECRQM (unassigned private mode), the gate would swallow keyboard input and
  live query replies forever. Clear it on a timer as well as the exact-match
  reply; VTE flushes replay replies within a couple of frame ticks, so a gate
  still holding after 750ms is stuck, not busy.

### An unmapped VTE answers window-size probes with 0x0

- VTE answers XTWINOPS pixel-size probes (`CSI 14 t`) from its cell metrics,
  which stay 0x0 until the widget is mapped. Folding the director dock hides
  the pane but keeps the terminal's WebSocket attached, so an agent probing
  the window while the dock is folded is told its window is 0x0 pixels.
- Claude Code runs directors in Code Mode, whose renderer probes the window
  dimensions; a `CSI 4 ; 0 ; 0 t` reply surfaces as "Claude Code is trying to
  find the fullscreen dimensions of the window". A missing reply is the
  failure apps already handle with guarded defaults — so the native client
  must drop zero pixel-size reports instead of forwarding them.


### Progress stills must not crop to fill their box

- Before and after are only comparable if both render the same way. With
  `gtk4::ContentFit::Cover`, a 1:1 or 9:16 still in a box sized by a fixed
  16:9 ratio is cropped and zoomed while a 16:9 one is not, so one side looks
  zoomed in. Fitting `Contain` into a fixed 16:9 box also leaves horizontal or
  vertical letterbox whitespace inside the card; overview cards must take their
  height from the loaded image's own aspect ratio.
- Stills in `native/linux/src/ui/progress/layout.rs` share `still_contents`:
  the fit is `STILL_FIT` (`Contain`), the `Picture` is an `Overlay` child so the
  box size comes from its layout slot rather than the image's natural request,
  and each `PreviewFrame` follows its picture's paintable ratio. Web overview
  images use `h-auto w-full` with no fixed aspect box. `progress_stills_letterbox_instead_of_cropping`
  fails on `ContentFit::Cover` or a `.content_fit(gtk4::...)` there.

### Progress scale changes only the preview images

- Measure scale against the space left for the preview, not against a fixed
  pixel cap or the still's intrinsic size. Preview scale is a column count in
  five steps: 5, 4, 3, 2 and 1 column. Each card is (row width − gaps) /
  columns (16px gap) wide, so a full row fills the width, at least 120px per
  card; a narrow window then wraps to fewer columns than the step asks for.
  The largest step is one full-width column, so don't bring back a two-column
  minimum. Cards keep that width when a row has fewer cards, so rows never
  stretch a lone card. Cards take their height from their content
  (top-aligned, no equal-height stretching/FlowBox homogeneity). Stack a
  camera's before/after previews except at the smallest scale, where pairs use
  two side-by-side columns. A single still needs no second column. Keep the
  sidebar and filmstrip outside the scaled layout.
- In GTK, `ProgressGrid` (native/linux/src/ui/progress/layout.rs) lays cards
  out from its allocated width in `size_allocate`, so a resize reflows without
  a notify callback and `GtkGrid` does not add placeholder-free stretching.
  `GtkWidget` has no notify-signalled `width` property; measuring and
  allocating in one `HeightForWidth` widget also gives each card its own height.
  Focus returns to a card's header button (the card root is not focusable), and
  the grid's key controller moves focus between cards with arrows/Home/End.
- In one camera's detail view the single still must not be forced to the full
  column width: cap its width by the container width and the viewport height
  left after the header and ticket panel, keep the image's ratio, and leave no
  vertical scrolling. Compare modes keep their full-width stage.

### Bulk progress deletion must work from the highest index down

- Progress images use ticket-wide attachment indices, even when different
  cameras are shown separately. Deleting an attachment shifts all higher
  indices on that ticket. Deduplicate the selected stills and delete them
  serially from the highest index down, after checking that the selected
  snapshots still match the current list.

### A hidden native terminal must repaint its TUI when shown again

- Folding the director dock hides the VTE pane but keeps its PTY socket
  attached. Unfolding lays the pane out over several frames while the paned
  hands the strip's height back, so the grid passes through sizes that last a
  frame or two. VTE rewraps its own grid at each one, and the old 100ms poll
  forwarded whichever it caught as a resize. Claude Code then redrew for a
  size that was already gone, or (when the final size matched the PTY's)
  never redrew at all, leaving a garbled screen until the app restarted.
- `ResizeGate` in `native/linux/src/terminal.rs` sends nothing while the
  terminal is unmapped, unallocated or under 2x2, sends a size only after two
  matching samples, and after a hide/show forces a repaint by sending one row
  less and then the real size 150ms later. The kernel only raises SIGWINCH
  when the size changes, and Node only emits `resize` when the size it reads
  differs, so a same-size resize or two back-to-back frames repaint nothing.

### VTE drops OSC 52, the only way a session can copy

- Agents run in bwrap with no Wayland or X socket, so `wl-copy`/`xclip`
  can't reach the desktop and programs fall back to OSC 52
  (`cmd/server/clipboard.go` does the same). Claude Code's fullscreen
  renderer also turns on mouse tracking, so a plain drag selects inside
  Claude Code, which copies with OSC 52, and VTE never gets a selection
  for `Ctrl+Shift+C` or the context menu to copy.
- VTE ignores OSC 52 entirely, so copying from the native terminal "did
  nothing" even with the context menu and shortcuts working. `osc52.rs`
  scans live PTY output (not the replay, which would re-copy old text) and
  sets the GDK clipboard. Never answer `Pc;?` queries: that would let a
  session read the user's clipboard.

### Closing a PTY broker doesn't end its process

- Closing the PTY only sends SIGHUP, which an agent can ignore. Replacing a
  PTY in a live session must end the process group (`sandbox.PTY.End`:
  SIGHUP, then SIGKILL after a grace period; `Manager.StopAgentUnless` is the
  model).
- Remove the broker from the set under its lock *before* shutting it down.
- Reset a stopped agent's status with `ResetSessionActivity`, not
  `PATCH …/status` (which fires `session.idle` hooks).

### Server shutdown cancels request contexts first

- `serve` and `web` servers give every request a cancellable `BaseContext`.
  Cancel it before `srv.Shutdown`: open `/api/events` SSE streams and 5-minute
  `/wait` long-polls only end on request-context cancellation, so otherwise
  Shutdown waits out its 10s timeout and a self-deploy returns an error
  instead of exit 75 (`restartError`), so systemd won't restart with the new
  binary.

### Per-origin SSE streams starve the WebSocket pool

- Never open a per-board `EventSource`. Use `subscribeBoard` /
  `useBoardSubscription` (one multiplexed `GET /api/events` stream).

### Native report requests can outlive a connection

- Two servers can reuse board IDs and report slugs. Clear the request identities
  on reconnect and check the latest request before applying successes or errors.
  A late list must never start a body fetch on the new connection.
- List and body refreshes fail independently. Keep each successful snapshot
  with its load time and derive document metadata from the displayed body.

### Insights polling must not rescan the board

- Keep native Insights and Research out of the fast status poll. The idle
  interval is at least 30 seconds; refresh immediately on tab entry or
  scope/window changes. Keep Research staff reprobes on the slow tick too.
- Reuse the full snapshot for equivalent scopes and windows. Ticket SSE and
  the filesync watcher mark it stale: note/history edits can leave the DB
  mirror unchanged and may not emit any ticket SSE. A load that was
  invalidated while it ran is stale as soon as it is stored.
- Follow-up fix counts must not run git on every request: cache commit
  history per repo and blame per fix commit, checked against `HEAD` rather than cleared by
  board edits (see "Insights reports are built once, behind the request").
  Never cache a failed `git log` as an empty history. A git failure or
  timeout must never be cached or counted as a fix that changed nothing.
- SQL can drop terminal sessions that ended before the window, but must
  keep sessions that overlap the cutoff or may still be active. For a
  legacy file-backed Errors board, list once rather than calling `Get`
  for every DB ticket.

### Insights reports are built once, behind the request

- On a busy board a cold report took 30 to 110 seconds, nearly all of it in
  `git blame`, `ls-tree` and `diff`, while the native client gives up after 15.
  The build ran under the request, so leaving cancelled it, and every ticket
  edit deleted the report and the git results. No client ever got an answer.
- Build under the server's context, once per key, never under a request's.
  Edits and age only mark a report stale: serve it at once and rebuild behind
  it. A failed rebuild keeps the last good report.
- With no report yet, wait less than any client's timeout, then answer 503
  with `"status": "preparing"`. Clients ask again; it is not an error.
- Key git results by commit, so a landing only costs its own commits. Don't
  drop them in `invalidateInsights`. Don't run git per file or per ticket for
  something one call per repo or commit can answer, and bound what runs at once.

### Board state column_sort must not rescan ticket files

- `/api/boards/{id}/state` can include the default Done newest-first sort, so
  it must not call `fs.List(true)` on every poll: that reads every ticket file
  and multiplies opens/op and allocs/op with board size. Cache each board's
  `column_sort` and per-ticket last-move times, validating board.json and ticket
  files by mtime/size so later API or on-disk edits still take effect.
- `parse_rfc3339_unix` keeps whole seconds for callers that need epoch seconds;
  native Progress and Research ordering must use the fractional-second key
  (`parse_rfc3339_unix_nanos`) or same-second updates sort by timestamp lost.

### Ticket progress is derived, not stored, and must ride every ticket response

- `Ticket.Progress` is response-only; never persist it or add it to insert/update
  statements. Derive Doing time and review rounds from the ticket file's history
  and notes via the stat-stamped `columnSortCache` (same cache as `column_sort`),
  and the worker from the active session and live auto-review state, so `/state`
  still reads each ticket file at most when its stamp changes.
- Any API handler that publishes a loaded `db.Ticket` over SSE must decorate it
  first (`decorateTicket`/`decorateTicketsWithProgress`); otherwise web clients
  that store the event payload directly lose the progress chip until the next
  state fetch. File-sync events also go through the API decorator and a file
  note/history edit publishes a decorated `ticket_updated`; the web client
  keeps the last known progress for a progress-less payload and refetches
  board state as a fallback.
- Decoration takes a pre-snapshotted live-review map (round plus active and
  awaiting-fix flags); it must not re-lock `reviewMu`. Activity reports and
  auto-review outcome/send-back publish `ticket_updated` only after releasing
  `activityMu` (locked helpers return a deferred publication), because
  decoration reads live activity/review state and running it under the lock
  risks re-entry. Snapshot inside the existing `reviewMu` section
  (`liveAutoReviewSnapshotsLocked`) or before decorating from non-locked
  handlers (`publishTicketProgress`).
- The `wait` phrase is derived too: a live capped worker is `limited`, a live
  idle worker in Doing is `worker-idle` (Review still shows
  `waiting-director`/`landing-blocked`), and `stale` means there is no live
  worker session at all. Review with no active work is `waiting-director`
  unless a guarded harness needs a director review for the branch head. Keep
  the landing-blocked check gated on `review_required_for` and read-only so
  `/state` does not spawn git lookups on ordinary boards or mutate branches
  while rendering chips.
- Never call `landingBlockedReason` while holding `columnSortCache.mu`: it runs
  git (`sessionBranchHead`) and opens board files, which would stall sorting
  and progress decoration for every board. Gather review-column safety state
  from the cache under a short lock, derive blocked reasons outside it (or cache
  per head), then assemble progress.

### Ticket listing must not query per ticket or reparse unchanged files

- `GET /api/boards/{id}/files` must load database ticket ids and active
  sessions once per request (`ListTickets`, `ListArchivedTickets`,
  `ListSessionsByBoard`), never per listed ticket: `fileTicketMeta` scanning
  all board tickets for each row made listing a Done-heavy board spend most
  of the request in SQLite.
- `board.Store.List` caches each parsed ticket file by path and stat identity
  (size, mtime, same-file inode) and clones cache entries when returning.
  Validation still runs against the current `board.json` on every list, broken
  files report their cached parse error, and write/read-modify-write paths
  read fresh from disk. Without the identity check an outside edit (even one
  keeping the same size) would be hidden; without revalidation a board.json
  column/lane edit would not reject stale cached tickets.
- `GET /api/boards/{id}/files?summary=1` and `kanban files list --summary`
  omit `body`, `notes` and `history`; keep the default API and
  `kanban files list --json` responses complete.

### Hot session polls must not redo per-row work

- Keep `task_category` out of the board-list session projection: it is used for
  trace attribution, not by `/state`, `/sessions`, `/queue` or `/usage`.
  Reuse scan destinations when reading a board's session rows; leave single
  session reads with the full projection.
- Resolve fallback harness/model configuration once per board per poll, not
  for every historical session. Keep this request-scoped so edits apply on
  the next poll. Queue counts don't need a sorted copy of ticket rows.
- Share that one merged config load between the fallback-harness resolve and
  worker-model resolution. Giving another harness a model flag (claude, after
  codex) makes the sessions poll load the same files twice per request — once
  via `harness.Resolve`, once for models — which once pushed every sessions
  allocs budget over; `perf/budgets.json` caught it.

### Codex turn persistence must not rewrite or invalidate on every poll

- Codex appends rollout lines continuously while a worker runs. The watcher must
  fingerprint turns and call the turn recorder only when persisted metadata
  changed; offset changes from ignored transcript/tool records must not upsert
  every known turn or invalidate the insights cache.
- Cache session turn attribution (board/ticket/requested model/category) for
  the running session and coalesce non-terminal insights-cache invalidations to
  about 30 seconds; terminal turn status notifies immediately.
- Filter `worker_turns` by turn-window overlap plus landed ticket keys in SQL.
  Keep the `started_at` predicates direct and the NULL-started fallback branch
  separate so SQLite uses `idx_worker_turns_board_started` and
  `idx_worker_turns_board_ticket` rather than scanning all history. Bind landed
  ticket keys as one JSON array (`json_each`) so a long window cannot exceed
  SQLite's variable limit or expression depth.
- `ListWorkerTurnsInWindow` must treat an empty `boardIDs` as selecting no
  boards (returning no turns), not as "all boards": retained `worker_turns`
  evidence from deleted boards would otherwise leak unfinished/mixed work into
  an empty server insights report.
- Keep `sessions.task_category` out of the board-list session projection that
  `/state`, `/sessions`, `/queue` and `/usage` read; only `GetSession` /
  `GetSessionByTicket` need it. Decoding the extra column on hot list reads
  raises allocations on paths this evidence should not affect.

### Turnaround needs dispatch and observed intervals

- Record a worker dispatch after the handoff succeeds, even if auto-columns
  is off or the ticket was already in Doing. A Doing transition is not
  evidence of dispatch, and the first observed turn can arrive much later.
- Overlapping turns count once against wall clock. Don't report waiting as
  the whole turnaround when turn timing is missing, or attribute a mixed
  or partially attributed model cohort to a single observed model.

### A deleted board can refetch its `/state` on a loop

- No board-level SSE exists, so other clients' deletions aren't seen. The
  `QueryClient` in `web/src/main.tsx` never retries 4xx and refetches the
  boards list on a `["board", …]` 404. Keep that.
- If you add `board_deleted`, evict proactively instead of relying on the 404.

### Process sites recompute the session's workspace folder

- A process's working directory comes from `sess.WorkspaceDir()`, never a
  literal path or `board.ProjectDir` re-joined at call time.
- Record, don't recompute: the session's cwd is fixed when it starts.
- `sessions.workspace_folder` is written by `UpdateSessionLifecycle`, not
  `UpsertSession` (which also drops `harness`).

### `git worktree prune` from the other side of the mount orphans worktrees

- Create worktrees through `internal/git` helpers (or pass `--lock`).
- Remove with `--force --force`; one `--force` refuses a locked worktree.
- Fix an orphan with `git worktree repair <path>`, never by pruning.

### Cleaning worktrees after landing

- `gofmt`/`git status` safety applies to every automatic removal: a worktree
  with uncommitted changes or untracked non-ignored files, or a branch with
  commits not patch-equivalent in base (`git cherry`, not ancestry — land
  rebases) must be kept with a warning. `git status --porcelain` with untracked
  files included is the gate; inspection errors fail safe by keeping the
  worktree. Check safety before stopping the session so a skipped cleanup
  leaves a working session alone. Landing's own cleanup reads the session
  status fresh (with the `reviewing` overlay) right before checking and skips
  only busy states (`starting`, `working`, `awaiting_perm`, `reviewing`),
  naming the state in the warning; an `idle` session sitting at its prompt is
  stopped and cleaned up even while its agent and sandbox are alive. Landing
  also knows the exact source commit (`source_sha`) it rebased: when both the
  branch and the worktree's `HEAD` still point at it and the worktree is clean,
  keep cleaning up even if the rebase changed the commit's patch id so
  `git cherry` lists it as missing. If the branch or worktree `HEAD` moved
  after landing started (including detached HEAD commits or another branch
  checked out there), keep it with a warning; never guess that a previously
  landed patch-id mismatch is safe.
  For `Done` tickets, `worktree prune` checks
  the branch checked out in the worktree (its HEAD), because work landed
  through a separate `<branch>-land` branch leaves the original branch on
  stale pre-rebase commits. It removes the HEAD branch and keeps the original
  branch unless all its commits are contained in the base or HEAD branch.
  Archived-ticket cleanup uses the same HEAD-based safety check, and the
  read-only report/dry-run path simulates that branch selection so warnings
  about kept unmerged branches appear before anything is removed.
- Idle pruning uses the newest of the session lifecycle timestamps and any
  file mtime recursively under the worktree, never the session stop time
  alone; an unreadable worktree or unknown activity is kept, not pruned.
- Remove with `git.RemoveWorktree` (`--force --force` for locked worktrees) plus
  `os.RemoveAll`, then delete the branch. Keep the session row and set
  `worktree_cleaned_at`; `Manager.Start` refuses cleaned sessions with a clear
  error instead of failing later on a missing worktree. Also remove the
  worktree's Bun `node_modules` store whenever the session has a worktree path,
  even if that directory was already deleted externally, or the store leaks.

- Prune only sessions whose ticket is in a column named `Done` (case-insensitive)
  and only scan direct children of each board's `worktree_root`; never sweep a
  board's `repo_path` or a path any session references. `worktree_root` is
  user-settable, so orphan cleanup must be narrow: orphan worktrees only when
  registered to this board's repo (`git worktree list` / `.git` gitdir) and not
  on a non-`Done` ticket's branch, plain dirs only when empty, and skip paths
  modified in the last 10 minutes so a starting session isn't raced. Remove
  orphan git worktrees with `git worktree remove`, then run `git worktree prune`.

### Ticket attachments must not live in a worktree

- Workers render stills inside their worktree (`.shots/*.png`). Landing
  deletes that worktree, and 11 attachments on 6 tickets ended up pointing at
  nothing: Progress showed broken tiles, and the files were lost for good.
- `kanban files attach` and `POST /api/boards/{id}/files/{slug}/attach` copy
  images (up to `attachstore.MaxBytes`) into
  `<data dir>/attachments/<board>/<slug>/` and record the original as
  `source`. Sandboxes can't write the data dir, so the server makes the copy.
  The route only accepts paths under the board's repo, its worktree root, the
  worktrees dir or the store, so a caller can't copy arbitrary host images
  in and read them back.
- Every worktree removal (`Manager.Destroy`, land/cleanup, orphan prune) calls
  `attachstore.RescueBoard` first. That copies and repoints any attachment
  that still points inside the worktree. A new removal path needs the same
  call.
- `GET /api/boards/{id}/progress` omits stills whose file is gone, and
  the web and native Progress views hide a still whose image fails to load
  (404). Ticket detail keeps the entry so `kanban files detach` can drop it on
  purpose. That command is the only way to remove an entry, and it records a
  `detached` history event.

### Terminal shell history must use a writable bind

- The Studio TERMINAL pane's board shell runs inside bwrap with `$HOME` and
  `~/.zsh_history` read-only, so zsh prints a "locking failed ... read-only
  file system" warning on startup and commands. Don't make `$HOME` or
  `~/.zsh_history` writable, and don't widen worker agent sessions.
- Set `HISTFILE` for the board shell to a file under its persistent per-board
  state dir and bind that dir read-write in the shell's sandbox, so history
  works within and across shells without warnings. A board-specific `ZDOTDIR`
  wrapper sources the user's zsh startup files, re-applies `HISTFILE` after
  `.zshrc` and `.zlogin`, and keeps `ZDOTDIR` on the wrapper so nested shells
  also pin `HISTFILE` instead of reverting to `~/.zsh_history`.

### A bind of a directory git can recreate goes read-only

- A sandbox's `--bind` of a directory is detached when the host deletes that
  directory. Linux does this for mountpoints in other mount namespaces. When
  the host recreates the directory, the sandbox sees the new one through
  `--ro-bind / /`: read-only, `EROFS`. A director binds `.board/`, so a
  `git checkout`, `stash` or `reset` that removes and restores it in the
  board's checkout leaves the director unable to write it until it restarts.
- Don't fix this by binding the checkout's root: the director must not write
  code. `kanban files` writes through the server whenever it can't take the
  board's lock (`cmd/server/files_cli.go`), so every write it makes needs a
  server route.

### A mounted `~/.gitconfig` can require git-lfs

- `git lfs install`'s `filter.lfs.required=true` fails every checkout of a
  repository tracking LFS files where the filter can't run, with exit 128.
- Don't disable the filter with `-c`: `git add -A` would commit the real files
  as ordinary blobs. `internal/lfs` stands in for git-lfs instead.
- Keep `filter.lfs.process` set whenever git-lfs is absent; git ignores
  `clean` and `smudge` while it's set, and config can't unset it.
- Anything else setting `GIT_CONFIG_COUNT` must add to it, not replace it.

### Land's temporary worktree looked dirty

- A file committed raw under `filter=lfs` reads as modified in every fresh
  checkout, and smudge fails when an LFS object was never fetched. The user's
  `rebase.autoStash` then stashed (into the stash every worktree shares) and
  the rebase failed on a branch that rebases cleanly.
- Git in Land's temp worktree runs with `GIT_ATTR_SOURCE` at the empty tree
  (no filters, no eol conversion), `GIT_LFS_SKIP_SMUDGE=1`, autostash and
  updateRefs off and no hooks. It only checks out and rebases there, never
  `git add`s, so nothing gets committed unfiltered.

### Land signing errors are not merge conflicts

- With an empty SSH agent, a default key command can emit a bare `key::`.
  Git writes an empty inline key file and the signer may report that it
  couldn't load `.git_signing_key_tmp*`, even though the file exists.
- A failed rebase without unmerged index entries is not a merge conflict.
  Preserve Git's diagnostic and suggest `ssh-add -l` for SSH signing errors
  instead of returning a 409 or retrying unsigned.

### `core.worktree` in the shared git config

- `git config core.worktree ...` in a linked worktree writes the shared
  `.git/config`; workers must use `git config --worktree`. Linked worktrees
  ignore it, but the main checkout then acts on the other directory: land's
  ff-merge moved HEAD and the index while the files on disk stayed behind.
- Worker, standalone (director/staff/lab) and board-shell sandboxes mount the
  repo's common `.git` read-write for refs/objects/worktree admin data, but
  re-mount its shared `config` and `config.worktree` read-only over it,
  seeding an empty placeholder for either file when missing and failing closed
  if one cannot be protected. Workers cannot create `config` or
  `config.worktree` (even after `extensions.worktreeConfig` is enabled) or set
  `core.worktree` for the main checkout; `git config core.worktree ...` (or
  `--worktree` targeting the main checkout) in a sandboxed worker fails loudly
  and leaves the shared config unchanged, while commit and rebase still work.
- `git.CheckWorkTree` detects a pre-existing bad value: Land refuses and the
  server warns at start.

### Piping a daemonizing helper's stdio hangs `cmd.Run()`

- When shelling out to anything that may daemonize (`xclip`, `wl-copy`),
  send stdout/stderr to `nil` or an `*os.File`, never a `bytes.Buffer`.
- Anything synchronous on a tcell event loop gets a timeout.

### Task stop can't use the shell's PID

- A task's children can leave its process group (daemonizing dev servers).
  Stop by the `KANBAN_TASK_RUN` env tag (plus descendants), never by PID.
- Don't swallow the stop exec's error; UIs trust a 204.

### `task_runs` rows outlive the process watching them

- A `running` row the runner isn't watching (`live`) is an orphan: `Stop`
  closes it itself, `Reconcile` closes it on definitive evidence only.
- Session `Stop` closes remaining runs (`StopRunningTaskRuns`).
- Close runs only with `FinishTaskRun` (conditional on `running`); the first
  writer wins. Start's failure paths use `abandon`.
- Without an `execState` probe (the default), a run from an earlier server
  is stopped: its sandbox ended with that server.

### Tests inherit the caller's git environment and gitconfig

- Every package whose tests run git calls `gittest.IsolateEnv()` in
  `TestMain`. It also neuters `~/.config/git/{ignore,attributes}`.
- It clears all of `git rev-parse --local-env-vars`, not a fixed list. `git
  commit -a` points `GIT_INDEX_FILE` at the real `index.lock`, so a temp repo's
  `git add` would write to the commit in progress. Without isolation, `git
  init` in a hook's `go test` wrote `core.bare` into the shared config.
- The pre-commit `go-test` hook in the shared Go profile clears those same
  repo-local `GIT_*` vars before running the hook's original `go test ./...`
  command; hooks still propagate them to every package.
- `internal/gittest`'s `TestEveryTestPackageThatRunsGitIsolatesEnv` scans Go
  packages and fails when one runs git without calling `IsolateEnv` in
  `TestMain`.
- Tests that commit set identity on the repo or with `-c`.

### Tests inherit the developer's kanban user config

- A test that reads merged config points `$KANBAN_CONFIG` (or
  `$XDG_CONFIG_HOME`) at a throwaway path first. `$KANBAN_CONFIG` wins, so
  a package that sets it can't steer the user file with `$XDG_CONFIG_HOME`.
- Tests run by a kanban worker or director inherit its `KANBAN_BOARD_ID`,
  `KANBAN_SESSION_ID`, `KANBAN_ACTOR`, `KANBAN_API_URL` and every other
  `KANBAN_*` variable the product reads, which CLI commands take as defaults
  (`job list` filtering to the agent's board, say) and tests can pass to the
  server (`KANBAN_ALLOWED_HOSTS`, `KANBAN_DATA_DIR`). `testenv.ClearKanbanEnv`
  clears them all except the browser runner's `KANBAN_E2E_*`, and
  `gittest.IsolateEnv` (used by `kanbantest.IsolateEnv` too) calls it.
  `KANBAN_CONFIG` is then pinned to the null device; a test needing its own
  value sets it with `t.Setenv` after `TestMain`.

### Tests must not race for loopback ports

- Every Go test loopback listener goes through `internal/testenv`:
  `testenv.NewServer`/`StartServer` for `httptest`, `testenv.ListenLoopback`
  for raw `net.Listen`, and `testenv.ReserveLoopbackAddr` for spawned
  `kanban serve` processes. Don't call `httptest.NewServer` or
  `net.Listen("tcp", "127.0.0.1:0")` directly in tests, or it can take a port
  another test has reserved between server runs.
- `testenv` picks ports below Linux's default ephemeral range (20000-31999),
  takes an exclusive flock under `/tmp/kanban-test-ports-<uid>` before
  binding, and holds it until the test ends, so a restart can reclaim the same
  port while every other test listener skips it. Lock files are never unlinked
  (unlinking races with the next opener).
- A first server start retries on a fresh port if `address already in use`
  appears; restarts reuse the same address because recovered sessions and
  their `KANBAN_API_URL` still point at it.

### Host usage limits change dispatch and notices

- Queue reads, dispatch and director capacity checks sample local quotas even
  without a browser polling usage. A real OpenCode limit in the caller's log
  changed queue fixtures and inserted a notice ahead of a review result, and a
  host-installed `agy` reports real quota through `agy usage --json`. Keep API
  tests on a temporary home, clear the provider path overrides, and point
  `KANBAN_AGENTS_BIN` at an empty dir; set those paths explicitly for quota
  fixtures.
- The activity-report endpoint samples quotas synchronously before answering,
  so a bare-`api.NewMux` test without an isolated agents dir blocked on the
  host's `agy usage --json` (measured 1.7s) and saw the host's real limit as a
  director notice line. `internal/api`'s TestMain now points
  `KANBAN_AGENTS_BIN` at an empty dir for the whole package, and
  `kanbantest.RecordAgentArgv` pins its fake agent as the bin dir (its script
  answers `usage --json` with no plan); a test that needs PATH resolution
  clears the variable with `t.Setenv("KANBAN_AGENTS_BIN", "")`. A spawned
  `kanban serve` inherits the test's env, so give it the same fake and a
  temporary `HOME`.
- Never run harness usage commands (`agy usage --json`, `opencode stats`)
  inline or hold `h.quotas.mu` across `collectUsage`, DB queries, or
  `director.ObserveLimits`. `usageCache.cachedUsageCmd` returns the
  last-known reading at once (nil/unknown before the first sample) and runs
  at most one background refresh per command key bound to `Deps.Context`,
  publishing limit changes and affected active tickets when it finishes.
  Serialize `director.ObserveLimits` with a separate `observeMu` so it stays
  single-threaded without blocking quota reads. Don't cache cancelled
  `RunAgyUsage` or `RunOpencodeStats` runs as fresh samples.

### A push subscription is tied to one VAPID key

- `subscribe` (`web/src/push.ts`) replaces a subscription whose key doesn't
  match `/api/push/vapid-key`; `sendTestPush` renews on 404/410.
- Keep surfacing the push service's own status (`push.ErrGone` → 410)
  rather than a generic 502.

### Config writes must follow symlinks

- Project and user config files are often symlinks (undot, dotfiles). Any
  writer resolves the path with `filepath.EvalSymlinks` before renaming or
  deleting, as `kanbantoml.EditFile` does.

### Project config links must stay inside the repo

- Repo contents can plant `.kanban.toml -> /anywhere`. Project-scope paths
  must resolve under the repo: `kanbantoml.ProjectFile` for writers (422 on
  escape), `readProjectAt` for `Load`/`LoadLayers` (absent layer). The user
  config may link anywhere.
- Never write config through a predictable path: temp files use
  `os.CreateTemp`, not `<path>.tmp`, which a planted link can redirect.

### Ticket slugs are paths, not free-form input

- `.board/tickets/<slug>.json` is built from the route's `{slug}`, and Go's
  `ServeMux` unescapes `%2F` inside a wildcard. `board.ValidSlug` is the one
  allowlist (`^[a-z0-9][a-z0-9-]*$`): every `Store.ticketPath` join validates
  through it, and the `/files/{slug}` HTTP routes reject bad slugs with 400.
- Don't add another path join from a caller-supplied slug without going
  through `ticketPath`.

### Host hook files must not follow worktree symlinks

- The agent owns its worktree. A symlinked `.claude` or `.agents` can point at
  a host directory, so `prepareHookFile` Lstats every component and rejects
  symlinks, checks `EvalSymlinks` stays inside the worktree, and writes through
  an `os.Root` (temp file + rename) before rechecking the resolved target.

### Staff brief files must not follow symlinks

- `brief_file` comes from `.board/board.json` in a worktree, and its content
  is passed to the staff agent's argv. A symlinked brief or parent directory
  (or an absolute path) can pull a file from outside the board root into that
  prompt.
- `board.StaffBriefPath` rejects absolute/escaping paths, Lstats every path
  component for symlinks, and requires `EvalSymlinks` to stay under the board
  root. `board.validateStaff` and `director.readStaffBrief` both go through it,
  and the latter reads through an `os.Root` after validating.

### Opening a ticket starts its agent

- Attaching to `/ws/sessions/{id}/pty` launches the agent when no broker is
  running, and `POST /api/sessions/{id}/start` starts the sandbox. A client
  that called either just because a ticket was opened started stray agents,
  even on Done tickets.
- Viewing a ticket attaches with `?attach=existing` (409 when no agent runs)
  and never calls `ensure`/`start`; starting an agent is an explicit action.

### Proxying `/ws` must preserve `Host`

- Anything proxying to kanban forwards the browser's `Host` unchanged
  (`kanban web`: `newWebHandler`). Never loosen `CheckSameOrigin` instead.

### Error tickets are only symbolicated while the build embeds source maps

- Keep `build.sourcemap: true` and the maps beside their bundles in
  `web/dist`. After changing the Vite output layout or embed, file a
  frontend error and check the ticket shows `src/` paths.
- The dedup fingerprint hashes frame locations only, never function names.

### Staff PTYs belong to names across board edits

- Reordering Scout and SRE in a running board used to redirect terminals,
  messages and worker notices to whichever process occupied the new list
  position. Resolve configured names through the board's launch records.
- Give replacements fresh PTY IDs because queued notices retain their target.
  Stop from the launch records even when the staff list has been cleared.

### Error alerts to staff need a running agent

- The error reporter delivers SRE alerts through `errreport.StaffSender`
  (`SendStaff(ctx, boardID, name, text)`), wired in `cmd/server` directly to
  `*director.Director` so the compiler enforces the interface.
- Keep alert delivery asynchronous and bounded: `Report` enqueues a coalesced
  update after releasing its re-entrancy guard, and a single worker flushes at
  most one prompt per agent per 5-minute window. `SendAgent` can block for up
  to 60 seconds waiting for a TUI prompt, so never call it in the intake path
  or hold the reporting guard across it.
- Batch both new-ticket storms and repeats with counts; drop updates for
  tickets in `Investigating`. Recurrences must leave an `Investigating` ticket
  in place (not bump it to New), so that triage state is durable across
  restarts instead of relying on in-memory mute state.
- `[errors].notify_board` names the board that hosts the staff agent because
  the errors board is database-only and has no `.board/` root.

### Worker notice scores belong to a pending turn

- Activity hooks share a lock across boards. Reserve the notice's position
  before running triage or attention asynchronously. Bound both concurrency
  and batch wait time so an unavailable scorer cannot stall delivery.
- A session can finish repeatedly. Replace the pending item in place and
  cancel its old request. Never reuse a delivered score or a failed lookup.
  A stopped director's flush loop must leave a replacement queue alone.
- Keep one queue per destination PTY (director vs each staff agent). An unready
  target must not delay another target's notices, and stopping the director
  clears only its own items, never a staff target's.
- Keep arrival order intact while scores settle. Finished notices reuse their
  triage `attention_urgency` as the attention score, so one model call supplies
  both the tag and ordering and the two never disagree.

### A stuck typing count holds director notices

- The notice queue holds notices while the broker's typing count is above
  zero. That count is a guess from raw client bytes; any submit or clear it
  misses leaves it stuck for as long as a client stays attached, and notices
  then pile up silently (sessions 165/166, Dec 2026).
- `trackTyping` must reset on every encoding of Enter, Esc, Ctrl-C and
  Ctrl-U: bare bytes (VTE, legacy ghostty-web), kitty CSI u (ghostty-web
  once a TUI enables the protocol) and modifyOtherKeys CSI 27;m;c ~. Add a
  case to `typing_test.go` for any new client or key protocol.
- Keep `holdReason`'s staleness bound (`typingStaleAfter`): a count with no
  input for that long is ignored. Keep the hold log and the status fields
  `pending_notices` / `oldest_notice_age_seconds` so a stall is visible.

### Worker notices must reach a director that acts on them

- A repo-root operator director runs workers on its project boards, and those
  boards autostart directors of their own, usually `interactive` with
  `notify` unset (off). Routing to the project's running director first and
  returning "no target" when its notify was off dropped every notice and
  check-in. The root director heard nothing for a day (boards 27/28/30, Dec
  2026). A project director that won't take notices must fall through to
  the root. Only an explicit `notify = false` on the project board stops
  that.
- Never drop or skip a notice silently: log the reason (no director, notify
  off, agent stopped). Keep the force bound (`forceAfter`) so a screen that
  never settles can't hold notices forever. Never force past live typing.

### Worker capacity notices belong to the source board

- Several subprojects can notify the same root director. Key the finish
  cooldown and pending capacity line by source board, not destination PTY.
- A finish hook means a turn ended, not that its agent exited. Count live
  agents against the slot budget, and apply both the overall and harness
  caps before calling a slot free.

### Missing decision numbers look like zero

- JSON decoding into a float turns omitted and null fields into a plausible
  zero. Keep numeric wire values nullable until the question kind and its
  required values have been checked. A missing wake probability must alert
  even when the model selected batching.
- A finished worker or an LGTM alone says nothing about check results.
  Preserve unknown when the summary gives no explicit outcome.

### Schema changes go in the numbered migration list

- Append to `migrations` in `internal/db/migrations.go`. Never edit
  `schema.sql` (hash-pinned; don't update the hash) or `legacyMigrate`.
- The list is append-only: never reorder, edit or delete a shipped entry.
- Tests simulating a pre-versioning DB set `PRAGMA user_version = 0` and
  restore columns later migrations dropped (`sessions.mount_path`,
  `sessions.repo_path`).
- `PRAGMA foreign_keys` can't change inside a transaction; rebuilding a
  referenced table needs runner support.

### Antigravity's nested terminal sandbox breaks inside kanban bwrap

- `agy` runs shell commands inside its own Linux namespace/pivot_root sandbox
  (`sbox`) whenever `enableTerminalSandbox` is true or `agentMode` is `"auto"`
  (the default since `agy` v1.5.7). Inside kanban's `bwrap` sandbox (and on
  NixOS, where `sbox` doesn't mount `/nix/store` for glibc), `execve("/proc/self/exe")`
  fails with `ENOENT` and surfaces as `connecting to sandbox server: read unix @->@: recvmsg: connection reset by peer`.
- `--sandbox=false` does not disable it while `agentMode` defaults to `"auto"`.
- Keep `--settings '{"agentMode":"accept-edits","enableTerminalSandbox":false}'`
  on the `agy` harness `PTYCommand` and avoid passing `--mode auto` (the
  director uses `--dangerously-skip-permissions` instead; kanban's `bwrap`
  already enforces the filesystem boundary).

### Text typed into a starting agent is lost

- An agent's TUI drops input that arrives before it is up (splash, trust
  dialog). Typing a worker's first prompt after a fixed 3 s sleep left about
  half of new `agy` workers at an empty prompt (`? for shortcuts`).
- Give the first prompt on the command line where the harness takes one
  (`PromptPositional` / `PromptFlag` in `internal/harness`, agy's
  `--prompt-interactive`). `SendAgent` waits for the harness's `ReadyMarker`
  and a quiet terminal before typing into an agent started under a minute ago.
- Only set a `ReadyMarker` the TUI shows on every start in every mode:
  Claude Code's footer hint changes with its permission mode, so it has none.
- `internal/session/ready_integration_test.go` drives a real script that drops
  early input; don't replace it with a mock.

### `kanban wait` cursors are keyed by consumer and board

- A cursor is keyed by consumer name and board. Every board's director acts
  as `director`, and a root director also waits on its project boards. A
  default consumer of `$KANBAN_ACTOR` alone made the directors share the
  project boards' cursors and take each other's events. Defaults name the
  board (`activity.Consumer`) or the session. The server's `Mark` on director
  start must use the same name as the CLI default.
- A multi-board wait reads the committed cursors on every pass, and claims
  what it returns (`Feed.Take`) before replying. It undoes the claim only if
  the reply wasn't delivered. Otherwise two waits by one consumer that run
  at once both return the same events.

### A resumed Claude conversation keeps its first system prompt

- Claude Code's `--system-prompt-snapshot` defaults to `on`: the system
  prompt, `--append-system-prompt` included, is recorded on a conversation's
  first request and replayed on every `--resume` until it compacts. New text
  in a later launch's argv is silently dropped, though `/proc/<pid>/cmdline`
  shows it.
- Any agent the server resumes with a system prompt that can change between
  builds (the director's skill, in `internal/director`) passes
  `--system-prompt-snapshot off`. Check the argv of a resumed launch, not
  only a fresh one.

### Antigravity's permission prompts fire no hook

- agy's `.agents/hooks.json` events don't fire when it stops at "Run this
  command?" (or the trust-folder dialog), so a worker there never reported
  `waiting` and `kanban wait` never woke the director. Harnesses with
  `WatchPermissionPrompt` get a screen watcher (`watchPermission` in
  `internal/session`) that reports through the same path as the activity
  hook.
- Escape sequences split agy's footer into many short pieces, so the prompt
  text sits well above the last few "lines" `screenTailLines` returns:
  `promptTailLines` must cover it. `testdata/agy-run-command-prompt.raw` is a
  real capture; re-capture it when agy's dialog changes.

### agy's Stop hook fires while background tasks still run

- agy's `Stop` hook fires when its turn ends even with a background task
  still running; the screen footer shows `N task(s)` and a Braille spinner.
  Reporting `finished` then wakes the director and can auto-move the ticket
  to Review too early.
- `applySessionActivity` keeps a finished report as `working` while the
  running agy agent's screen shows a background task, and starts a settle
  watcher that re-applies the deferred `finished` once the footer clears (no
  second Stop hook is needed). The watcher is cancelled by a new activity
  report or a session stop/agent replacement, and exits without finishing if
  the agy agent is no longer running or its screen can't be read (crash, exit,
  harness switch) — a missing screen is not a settled screen.
- `AgyBackgroundTasksRunning` only inspects the live footer/prompt area below
  the newest prompt/footer marker in `screenTailLines`, using `screenText` so
  cursor moves splitting `1 task(s)` still match; scanning raw history would
  let old spinner/redraw frames keep a finished worker working forever.

### Fresh agy worktrees stop at the folder-trust prompt

- agy keeps `trustedWorkspaces` in `~/.gemini/antigravity-cli/settings.json`
  and stops at "Do you trust the contents of this project?" in a new kanban
  worktree. `sandbox.TrustAgyDir` adds the session's workdir before every agy
  start (`prepareHarness`, used by both headless starts and interactive
  `AttachAgent`), preserving the file's other settings. Tests that start an
  agy harness must set `HOME` to a temp dir so they don't edit the
  developer's settings.

### Session screen text comes from terminal state, not escape stripping

- Full-screen TUIs (OpenCode's opentui especially) position nearly every run
  with absolute cursor moves on the alternate screen. Stripping escape
  sequences turns those moves into one fragment per line.
- Keep `AgentScreen` raw for hooks/activity/usage; render `/screen` responses
  through `internal/vtscreen` at the PTY's tracked size (`AgentScreenSize`).
  Initialize and recover that size (120x40 default) rather than assuming zero.

### Stale usage does not clear detected limits

- A blocked plan window at 100% with a known future reset stays in force until
  that reset even when its observation goes stale or a worker waits without
  writing new usage. Stale readings only warn below 100%; fresher data showing
  quota available is what clears a limit early.
- Codex re-detects its usage-limit banner from worker screens and persists the
  parsed local-time reset in `usage-codex-screen.json`; an expired idle banner
  must not roll forward to tomorrow or let a session restart clear it. Track
  each observed screen/banner occurrence independently in the cache by screen
  digest (and resolved reset) with its original observation time, including
  rejected rolled banners and seen-only cache entries, so multiple workers
  showing the same reset text neither overwrite each other nor rewrite the
  cache on every poll. Reject a clock-only reset beyond the 5-hour session
  window so an unchanged idle screen cannot re-apply when its next-day clock
  enters the window, while a changed screen showing the same printed clock
  time on a later day is still accepted. Do not restamp a re-parsed banner's
  as-of time to the current poll: unrelated screen text changes must not make
  an old banner look newer than fresh available rollout evidence.
- A fresh, non-stale Codex rollout reading showing session quota available must
  supersede and persist over an older screen-detected 100% limit in the screen
  cache; otherwise a later missing or unreadable rollout resurrects the old
  banner block until its reset. Mark rollout windows stale against harness
  activity before superseding and never let a stale available window clear a
  detected limit.

### Usage resets expire even on a cache hit

- Apply the shared window rules at response time, including on a memo hit.
  An expired quota is unknown, not 0%. Keep the raw screen observation for
  deduplication: otherwise a frozen countdown becomes new on the next poll.
- Never date a window from an unrelated total, file or worker. A newer
  Antigravity conversation can update token totals without updating the
  fullest conversation. Use relative reset times in endpoint fixtures.

### Stopping an idle worker is not harness usage

- A plan reading's freshness compares its observation time with the harness's
  last real activity. A session's `stopped_at` is not usage: stopping an idle
  Codex worker after its last rollout wrote a fresh snapshot dimmed that
  accurate reading as stale. Inactive sessions contribute no activity (a
  stopped PTY carries no last-output time); running sessions use their last
  PTY output, falling back to start/now when no output timestamp exists.

### Antigravity's context gauge is not plan quota

- The generation context pair in Antigravity's conversation databases
  (`~/.gemini/antigravity-cli/conversations/*.db`) measures conversation
  occupancy against the compaction ceiling (~512000 tokens), not the account's
  plan allowance. Never report it as `session_percent`.
- Antigravity's plan quota comes from the installed CLI's `agy usage --json`
  command: each enabled quota group bucket reports `remaining_fraction`,
  `window` (`weekly` / `5h`) and `reset_time`; convert to used percent, take
  the fullest window across groups, skip disabled buckets (Antigravity
  disables 5h while weekly is exhausted), cache the CLI result for a minute,
  and keep the last successful reading across transient CLI failures.
- Worker screens showing `Individual quota reached ... Resets in ...` are also
  collected for `agy` and persisted in `<data-dir>/usage-agy-screen.json` as a
  100% weekly limit with its reset. Remember each banner signature (window +
  reset text) in `reached_seen` with the absolute reset first computed for it
  and the screen digests that displayed it, and never recompute that reset from
  the relative countdown on later polls or let alternating stale texts push it
  forward. Retain those screen identities as tombstones after the reset so the
  same unchanged screen still present past the reset stays ignored; only a new
  banner occurrence on changed screen output re-arms it. A detected 100% limit
  with a known future reset outranks a newer OK CLI/other-group reading until
  that reset passes (`MergeAgyPlans`).

### Claude usage freshness belongs to each limit

- Compare the response time with Claude's `fetchedAtMs`, not the file mtime
  or the short-lived read memo's expiry. A stale JSON snapshot must not
  hide newer screen readings. Do not skip the merge just because the JSON
  snapshot is recent; the 5-hour limit can change quickly.
- The headline must compare reported windows rather than prefer weekly.
  Poll native usage independently of the director/inbox so standalone Studio
  views and slow queue calls don't leave the ring stale.
- Keep the screen cache separate from the JSON snapshot and timestamp each
  limit independently; a fresh session reading doesn't refresh the weekly
  reading. Repeated polls of an unchanged relative reset line don't make it
  newer.

### OpenCode reached limits outrank the footer

- When an OpenCode Go window runs out, the `1h · 7d · 30d` footer freezes at
  its last pre-failure percent (70% in the original report) and OpenCode
  prints `usage limit reached (weekly, resets in 23h 34m)` instead. Treat that
  message as 100% until its reset, and ignore footer readings for that window
  meanwhile, even ones gathered in the same poll.
- Keep an as-of time for each window. Don't stamp a cached screen percent with
  the database's fresh `last_seen_at` as if it were new.
- A screen line has no timestamp, and idle workers keep showing the old error
  long after the reset. Remember the screen lines already applied
  (`reached_seen` in the cache file, never served), and prefer OpenCode's
  timestamped log line for the same message. Drop reached readings once their
  reset has passed.
- OpenCode's log grows by megabytes a day (mostly `--version` probes). Read it
  incrementally from the last offset, not as a fixed tail.

### OpenCode 2.5.0 removed the footer usage text

- OpenCode 2.5.0 no longer draws the `1h · 7d · 30d` footer on worker TUIs, so
  the screen scraper silently stopped updating (leaving a day-old stale cache).
  The authoritative source is the CLI's experimental usage-limits API, which
  kanban's OpenCode worker package exposes as a `./tui` module: it calls
  `context.client.experimental.usage.limits()` through OpenCode's own
  authenticated client and posts the response to
  `POST /api/sessions/{id}/opencode-limits`. Kanban must not read provider
  credentials itself or assume workers expose the HTTP server.
- The plugin package needs `"./tui":"./tui.js"` in its `package.json` exports
  or OpenCode won't load the TUI module. The response's `resetsAt` is Unix
  milliseconds (not the ISO Date used by `/zen/go/v1/usage`); cache it in
  `<data-dir>/usage-opencode-limits.json` with source `opencode-limits`.
- Each successful limits report is a new observation, so update the window's
  as-of time even when the percentage is unchanged; otherwise an active
  worker's dial goes stale beside the plugin's healthy refresh. Keep the old
  screen-footer/log parser as fallback and let the newest as-of per window
  win, so a newer logged reached-limit error still outranks an older report.

### Codex's rollout JSONL schema varies across releases

- The server watches `~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl` for turn
  activity because Codex has no lifecycle hooks kanban wires. Only `event_msg`
  `task_started` and `task_complete` are stable enough to read; keep the parser
  limited to those and treat `task_complete.last_agent_message` as a
  best-effort summary. Keep message parsing out of worker activity. The director reads
  `agent_message` and `token_count` separately for best-effort handovers.
  Use `info.last_token_usage.total_tokens` for context size. Cumulative
  usage can exceed the limit even when the current context is small.
- A missing rollout file must degrade quietly: the watcher reports nothing and
  terminal-output recency plus the screen permission-prompt watcher remain the
  fallback. The watcher must also be restarted for recovered detached Codex
  PTYs after a server restart, starting at the existing rollout's end.
- `token_count` events also carry `rate_limits`, which the header usage reads.
  Codex interleaves snapshots for other limit ids (`"limit_id":"premium"`)
  whose `primary`/`secondary` are null; skip those rather than taking the last
  line, or the Codex ring blanks after every call. Keep the discovery bounded
  to the newest day directories and file tails: it runs on every usage poll.
- Worker/director rollout discovery walks only the today/yesterday
  `sessions/YYYY/MM/DD` directories (UTC and local), never the whole tree;
  Codex accumulates years of dated directories. Watchers back off from 250ms
  to 2s and give up after 10 minutes without finding a rollout, with a log
  line, so a missing rollout doesn't leave a goroutine polling forever.

### Codex's own Linux sandbox nests inside kanban bwrap

- Codex CLI on Linux runs model commands through its own bubblewrap + seccomp
  sandbox (`--sandbox read-only` / `workspace-write`) by default. That is the
  same nested-sandbox trap as Antigravity's `sbox`: inside kanban's `bwrap`
  the inner sandbox can't create its namespaces or mount `/nix/store`, so
  every shell command fails. Codex's own docs say to run
  `--sandbox danger-full-access` inside a container when the container is the
  isolation boundary.
- Keep `--sandbox danger-full-access --ask-for-approval never` in the `codex`
  harness `PTYCommand` (`internal/harness`): kanban's bwrap stays the
  filesystem boundary, and Codex never stalls on an approval prompt. The
  permission screen watcher is still the backstop for a prompt that shows.

### Codex's shell environment policy hides KANBAN_*

- Codex CLI's default `shell_environment_policy.inherit = "core"` gives its
  shell commands only a small allowlist (`HOME`, `PATH`, `USER`, ...) and
  drops the session's `KANBAN_API_URL`, `KANBAN_SESSION_ID`, `KANBAN_BOARD_ID`
  and `KANBAN_ACTOR`. `kanban files note --as worker` then falls back to the
  offline path, finds no `.board/` in the worktree, and reports no local board
  without contacting the server. Keep
  `-c shell_environment_policy.inherit="all"` on every Codex launch
  (`CodexContextCommand`): the other harnesses inherit the session env, and
  Codex's default `KEY`/`SECRET`/`TOKEN` exclusions still apply.

### OpenCode workers must run --standalone

- Without `--standalone`, `opencode` attaches to (or starts) a background
  server shared by every OpenCode client on the host. That server runs the
  agent's tools, so a worker's shell commands and file edits would run
  outside its bwrap sandbox, with the host's view of the filesystem. Keep
  `--standalone` in the harness's `PTYCommand` (`internal/harness`), so each
  worker runs a private server inside its own sandbox.
- OpenCode writes its log and database into `~/.local/share/opencode` on
  start and dies with `EROFS` when that dir is read-only, so it is a
  read-write home bind in `sandbox.DefaultHomeBinds`, as is
  `~/.local/state/opencode`.
- OpenCode loads a plugin only from a package directory: a lone `.js` path in
  `plugins` is dropped with "configured plugin path must be a directory".
- OpenCode `--session` IDs must start with `ses`; anything else is rejected with
  `Expected a string starting with "ses"`. Director ids are generated as
  `ses_<uuid without hyphens>`.

### OpenCode --prompt races config loading

- OpenCode 2.5.0 starts its TUI and private server concurrently. With
  `--prompt`, the TUI submits the prompt before `OPENCODE_CONFIG_CONTENT`
  finishes loading (`GET /api/model` can still return 503, and
  `ctx.model.default()` starts as `opencode/big-pickle` until `model.updated`
  fires). When that race happens, OpenCode picks `recent[0]` from
  `$XDG_STATE_HOME/opencode/model.json` (the user's last interactive pick) or
  falls back to `opencode/big-pickle` when the configured provider is not yet
  loaded. Even a clean `model.json` still races to `big-pickle` under load.
- OpenCode's default TUI has no `--model` flag (`opencode mini --model` skips
  plugins and the footer hints kanban relies on). Instead:
  - Leave `PromptFlag` empty on the `opencode` harness so `SendAgent` types
    the worker's first prompt only after `ReadyMarker` (`ctrl+p commands`) and
    the `kanban-activity` plugin reports `ready` with the expected model from
    `model.updated` / `ctx.model.default()`.
  - Don't type on a shorter timer than `agentReadyTimeout` when that report is
    late. A 15s fallback typed into a TUI with no provider loaded on a loaded
    machine, and the worker never got its prompt.
  - Give each OpenCode agent its own `XDG_STATE_HOME` under
    `~/.cache/kanban/opencode-state/<key>` holding an `opencode/model.json`
    with only the configured model, leaving the user's own `model.json`
    untouched.
  - Have `kanban-activity` report `session.created`, `session.step.started`,
    and `session.step.ended` to `POST /api/sessions/{id}/opencode-model`, so
    observed models show on `GET /api/sessions/{id}/worker-models` and any
    mismatch against the requested model queues a single director notice.

### OpenCode director session tracking

- The director chooses its own OpenCode session id (`--session ses_...`), so
  `State.OpencodeSessionID` can resume it across restarts and `director log`
  can read its messages from OpenCode's SQLite database. See REGRESSIONS.md:
  "OpenCode workers must run --standalone".

### Harness config overlays merge inherited extensions

- Codex merges empty MCP tables into existing config. Apply `enabled=false`
  to each named server and disable plugins and apps separately.
- OpenCode accumulates plugins and MCP servers from its config sources. Use
  inline policy to deny them with an exception for kanban's activity plugin.
  The plugin clamps model input limits after OpenCode's plugin inventory
  settles, since configured model limits can override the initial transform.
  `compaction.buffer` is subtracted from the input window.
- Antigravity CLI 1.5.6's `--settings` accepts session overrides, but its
  settings schema has no documented live token threshold.

### Antigravity's conversation stats are undocumented protobuf

`internal/usage/agy.go` reads token counts from the protobuf blobs in
`~/.gemini/antigravity-cli/conversations/<id>.db`'s `gen_metadata` rows. The
layout is reverse-engineered (the file's comments hold the field map), not
documented by Google: a CLI update can renumber fields or push the stats
message past the 8 KB blob head kanban reads, and the read silently degrades
to zeros or a missing plan instead of erroring. If `agy`'s usage numbers look
wrong after a CLI upgrade, re-check the map against a real database before
touching anything else, and don't add new queries against these blobs without
doing the same.

### Job retention follows completion order

Jobs on different resources can finish out of submission order. Pruning by ID
can delete a long-running job and its log as soon as it finishes. Use the
finish time for retention. Even then, more completions can evict the job
before a waiter wakes. Wait and Cancel must read the entry they captured.

### Insights rates say what they are divided by

First-pass once read 30% because unreviewed tickets counted as failures, and
100% for agents whose send-backs weren't recorded. Follow-up fixes read 82-90%
because any later fix of the same file counted.

- Divide by the tickets that could have shown the outcome: reviewed ones for
  first pass, ones that landed 7 days ago for follow-up fixes. Give the others
  as their own count, and no rate when there are none.
- Read recorded verdicts and attempts, never note text. A requested model is
  not an observed one.
- Credit a fix by the lines it changed (`git blame`), not by the file.

### Auto-review send-backs count as rounds

Every round leaves its own note. A successful send-back needs one too, even
though only the final round emits `session.finished`. A failed send uses the final error path once. Take findings
from the verdict onward before truncating, since reviewer progress can fill
the whole note. Use the same commit for the diff and the recorded SHA.

### Auto-review parses the reviewer's final verdict

Reviewers are agents: their plain output mixes progress, the `$ cmd` lines of
the shell commands they ran, and stderr logs around the verdict. Taking the
first verdict line and everything after it fed hundreds of transcript lines
back into the worker. Parse only the answer (structured JSON text or stdout),
take the last verdict line, drop `$ ` lines, and cap the send-back while
keeping its tail. A reviewer timeout retries within the same round; never let
it consume `max_rounds`.

### Auto-review stays a bounded read-only reviewer

An unconstrained reviewer agent spends 30–160 tool calls per review running
tests, builds, and repo-wide searches, hitting the timeout on normal diffs.
Run `opencode` with the server-supplied `auto-review` agent (`--agent
auto-review`) whose permissions deny everything except `read`, `grep`, and
`glob`, and `claude` with `--permission-mode plan --tools Read,Grep,Glob`.
Keep the prompt scoped to the supplied ticket, notes, and diff (no tests,
builds, shell commands, or repository-wide searches), pass `--model` only when
`auto_review.model` is configured, and keep the timeout as a safety net.

### Auto-review picks a different model family than the worker

With `reviewer: "opencode"` and no `model`, auto-review passed no `--model` and
`ReviewerSpec` still injected the worker's `[harness].opencode_model` into
`OPENCODE_CONFIG_CONTENT`, so DeepSeek reviewed DeepSeek's own diffs (and even
with an explicit `auto_review.model`, OpenCode's config and user `model.json`
still carried the worker model or remembered variant). Always resolve the
worker's model (latest observed turn in `worker_turns`, then session override,
then configured default), compare model families via `harness.ModelFamily`,
apply `fallback_reviewer`/`fallback_model` (or the built-in OpenCode alternate
between `opencode-go/gpt-6-luna#xhigh` and `opencode-go/deepseek-v4.1-flash`
when no explicit fallback is set), pass the resolved OpenCode model into both
`OPENCODE_CONFIG_CONTENT` and an isolated `XDG_STATE_HOME/opencode/model.json`,
and warn (log, ticket note, and deduplicated director notice) whenever the
final reviewer still shares the worker's model or family.

### Required reviews follow the ticket commit

A historical `Review:` note used to authorize later worker commits. Only a
director note with the full source commit ID counts. Validate the same SHA
used for the detached replay and check for branch movement before updating
the base. Never infer a legacy note’s commit from the current branch.

### OpenCode can report finished during a spinner redraw

- A worker can still show a spinner below an older ready prompt when the
  plugin reports completion. Check the last visible line before publishing
  the finish, so the director never gets a spinner as the turn summary.
  Let the deferred finish watcher deliver the turn once the screen settles.

### OpenCode completion footer misread as a permission wait

- A completed OpenCode turn leaves an empty composer (no `Ask anything…`
  placeholder) and ends on a completion line with elapsed time such as
  `▣ Build · DeepSeek V4.1 Flash · 5m 59s · 189.2 tok/s` above the input box,
  with its `ctrl+p commands` footer (which can wrap onto two lines in a narrow
  terminal). A stale plugin `waiting` report (a stuck permission/question
  counter) then left the worker `awaiting_perm`: the classifier did not see
  an idle prompt, auto-review never ran, the ticket stayed in Doing, and the
  director got no finished notice.
- For OpenCode, recognize both the elapsed-time completion line and the ready
  footer (`ctrl+p commands`, joining bottom lines oldest-first after rendering
  so a wrapped footer still matches) as idle prompts, after busy detection.
  Busy detection checks the bottom five rendered lines for a spinner or
  `esc [to] interrupt`, not only the newest line: newer footers put the busy
  line below the prompt box and spell it `esc interrupt`, while old completion
  lines remain near the bottom. Keep the deferred finish watcher using the same
  bottom-lines busy check.
- A `waiting` report on a running worker is verified against the live screen
  across a few polls (debouncing so a real permission dialog finishes rendering
  first). If the screen settles at an idle prompt with no dialog, apply the
  normal `finished` transition so branch commits trigger auto-review and move
  the ticket to Review and the director receives the finished notice. A
  rendered permission dialog (`Permission required`, `Allow once`) keeps the
  worker waiting, and any newer activity report, stop/restart/delete, or
  auto-review cancellation cancels the verification.

### Filesync reporter backfill must not overwrite a newer ticket

When a mirror file gains a reporter the database row lacks, `filesync.toFile`
must only fill that empty reporter (`BackfillTicketReporter`), never call
`UpdateTicket` with the stale full ticket snapshot loaded at the start of the
sync. A concurrent `MoveTicket`/`UpdateTicket` during the file write would
otherwise be clobbered by the older title, body, labels and position, leaving
the file stuck without the newer edit.

### A file edit between a sync's write and its snapshot is un-synced, not carried

`Sync` records what it wrote to a ticket file in its snapshot so its own
write is not read back as a pending file change (otherwise every later
database edit would lose to "both sides changed, files win"). The record must
be the state `board.Store.Put` returns — what the sync put in the file,
including fields Put derives, such as a reporter inferred from the creation
history — never a fresh read of the file. `keepWrittenFile` re-read the file
instead, so an edit landing between the write and that read (an agent
archiving a ticket right after the first sync creates its file is the one
that kept failing under load) was recorded as already synced; the next sync
then saw only the database as changed and reverted the edit. Tests that edit
a file the sync just wrote must first wait for a completed sync (the
`waitBaselined` helper), or their edit lands before the sync's activity
baseline and is treated as made while the server was down: activity, but no
ticket event.

### SQLite write transactions must reserve the lock before reading

`MoveTicket` and `UnarchiveTicket` begin a deferred transaction and read the
ticket first. If another connection writes between that read and the later
write, SQLite returns `SQLITE_BUSY` immediately (`busy_timeout` does not apply
to a read-to-write upgrade). Start such transactions with a no-op `UPDATE` so
they hold the write lock before the read, as `migrations.beginLocked` does.

### A job finishing does not resume a waiting worker by itself

Workers should block on `kanban job wait` in the same turn rather than
promise to pick up later. The completion prompt is only a backstop. Don't
send it based on PTY silence or an old ready footer: a quiet worker may
still be waiting inside a tool. Require idle status and a visible input
prompt, and skip busy or disconnected agents rather than force delivery.

### Detached jobs run as units, so their files must be visible to systemd

A job's unit runs in the user manager's mount namespace, not the server's. A
job dir, log, script or sandbox under a private `/tmp` is invisible to it, and
the job fails at once. Tests for detached jobs use `$HOME`-based temp dirs;
tests that only need a job to run use an ephemeral queue (`jobs.Load`). Tools
found on the server's `PATH` may be missing there too, as under a prek hook, so
the unit's script does its own work with shell builtins.

### A job holds its resource until its whole unit is gone

Jobs that share a resource, such as the Unreal editor, must never overlap. A
detached job's unit can outlive its main process: a stop signal goes to every
process, and one that saves its work first takes a while. So an exit file or a
dead PID doesn't end a job; `unitGone` asks the user manager, and an unanswered
question counts as still running. The unit's name is saved before the launch,
so a server that dies in between looks for that unit instead of starting the
job again. A reattached job is matched by unit name and boot ID, never by a
bare PID.

### Host-side cache operations must not follow sandbox-planted symlinks

`EnsureSharedCaches`, `PrepareBunNodeModules`, `ensureGitIgnored` and
`RemoveBunNodeModules` run on the host over paths under sandbox-writable home
directories and worktrees. A session can replace `.cache/kanban`, a Bun store
directory, `.git/info`, `info/exclude`, or a package directory with a symlink;
a plain `os.MkdirAll`, `os.Symlink`, `os.OpenFile` or `os.RemoveAll` then acts
on the target outside the sandbox mount. A `Lstat` check before a path-based
operation is also racy: the session can swap the checked parent before the
operation resolves the path again. Traverse every component with
descriptor-based no-follow `openat`/`mkdirat`/`symlinkat`/`unlinkat`, read
exclude files relative to a held git-dir fd with `O_NOFOLLOW|O_NONBLOCK` (a
planted FIFO would otherwise block open without a writer), refuse an exclude
with multiple hardlinks, and replace it atomically by renaming a fresh
`O_EXCL|O_NOFOLLOW` file in the held `info` directory rather than rewriting the
existing inode. Bound host-side Git commands (`ls-files`/`check-ignore`) with a
timeout because Git can block on the same session-writable FIFOs. Derive the exclude path from the board's trusted repo checkout
rather than the writable worktree's git metadata, and test with planted
symlinks and hardlinks.
`RemoveBunNodeModules` is called during prune on host paths, so never remove
through a symlink.

### Cargo needs a writable cache home

Cargo writes lock files (`.package-cache`, `.package-cache-mutate`) and its
SQLite global cache directly in `CARGO_HOME`, so pointing `CARGO_HOME` at the
read-only `~/.cargo` fails even with writable `registry` and `git` mounts.
Keep `CARGO_HOME` in the writable shared cache
(`~/.cache/kanban/cargo-home`), symlink its `registry` and `git` entries to
`~/.cargo/registry` and `~/.cargo/git` so those remain the shared caches, and
symlink existing `config*`/`credentials*` files from `~/.cargo` so Cargo still
reads them through the read-only root view.

### uv tools and cache need writable shared directories

uv writes installed tools to `~/.local/share/uv/tools` by default, which is
read-only inside the default sandbox because `~/.local/share` itself is not a
writable bind (only `~/.local/share/opencode` is). Keep `UV_TOOL_DIR` and
`UV_CACHE_DIR` under the shared `~/.cache` mount (`~/.cache/kanban/uv/tools`
and `~/.cache/kanban/uv/cache`) and pre-create them with `EnsureSharedCaches`
so the first `uvx` run works without making `~/.local/share` writable. A
uvx-downloaded generic Linux binary (such as ruff) still cannot start on
NixOS; provide those tools from the project devShell (Nix-native ruff and
Chromium) instead of relying on uvx.

### devShell prek needs the FHS sandbox

prek downloads prebuilt Linux binaries (ruff, ty, zizmor, uv, rustup) that
cannot start on NixOS outside an FHS environment. The devShell wraps `pkgs.prek`
in `buildFHSEnv` (with `/lib64`, the C linker, libffi, zlib and OpenSSL),
mirroring `nixos/modules/common.nix`; keep it wrapped rather than exposing
`pkgs.prek` directly, which shadows the system FHS wrapper and breaks those
hooks. A full `prek run --all-files` in the devShell should not report
`Could not start dynamically linked executable` or fail to install rustup.

### Bun node_modules symlinks need their ignore state repaired

`PrepareBunNodeModules` must ensure the `node_modules` symlink is ignored
before creating it and verify Git agrees afterward, removing the link if not.
Later starts must also revalidate the ignore state for an existing symlink
that targets the store, because a transient failed ignore update must not
leave an untracked symlink that blocks worktree cleanup.

### Bun hardlinks need one mount

Linux `link()` returns `EXDEV` across distinct bind mounts even when both
mounts are the same host filesystem, so Bun silently falls back to copying
when `~/.bun` and the worktree are separate sandbox binds. Keep the target
`node_modules` on the `~/.bun` mount: `PrepareBunNodeModules` points each
ignored `node_modules` at `~/.bun/install/kanban-node-modules/<hash>` before
the sandbox starts, and worktree removal deletes that store. Only link paths
where `node_modules` is gitignored, and never replace an existing path or
put the store in Git's tracked tree.

### Bun node_modules symlinks are seeded from the board checkout

`PrepareBunNodeModules` points each ignored `node_modules` at the worktree's
store and fills an empty store from the board checkout's installed
`node_modules` for that package directory, but only when `package.json` and
lockfiles match between checkout and worktree. Copy regular files
into the session-writable store; never hardlink from the board checkout,
because a session writing through its `node_modules` symlink would mutate the
checkout's supposedly read-only inode and poison future seeds. Recreate
symlinks verbatim without following them; never follow a symlinked checkout
`node_modules`, and never overwrite a non-empty store (the worktree already
installed its own deps). Stage the copy in a temporary sibling directory and
rename it over the target only after the whole copy succeeds, cleaning the
temp on error, so a partial seed can never leave a non-empty store that later
sessions trust. A changed manifest leaves the store empty so
`bun install --frozen-lockfile` runs against the new lockfile instead of
silently using stale packages.

Also never put session-writable directories on `PATH`, whether prepended or
inherited from the server: a session can plant `bun`/`bunx`/tool-named
binaries there and poison every later session. Prepend only `~/.local/bin`
and `~/.cargo/bin` when they are outside writable mounts, and filter inherited
`PATH` entries against the sandbox's writable mounts (`Spec.Binds` and
`HomeBinds`, plus `StateHome` and its mounted `$HOME` destination in the
restricted profile, and project `[sandbox].binds`). That drops `~/.bun/bin`,
`~/go/bin`, `~/.cache/...`, worktree paths, and `~/.cargo/bin` when `~/.cargo`
is bound writable, while entries under read-only binds and other read-only
entries stay in their original order.

### Filesync archive cleanup follows the archive write

Filesync may stop a ticket's session before writing the archive so the
worker doesn't keep running, but removing the worktree and branch must wait
for `ArchiveTicket` to succeed. If the write fails, cleanup would strip an
active ticket's worktree while the file and database still disagree. Keep
`StopSessionForTicket` and `CleanupArchivedSessionForTicket` separate in
`internal/filesync/state.go` and only call cleanup after the archive write
returns nil. Archive writes, unarchive writes and cleanup share a per-ticket
lock on the DB store, and cleanup re-checks that the ticket is still archived
under that lock, so an unarchive between the write and cleanup wins.

### awk arrays create on reference, and `i "," j` is not `i, j`

- The affected-package awk in `scripts/go-check-affected.sh` has bitten three
  ways, each silently: testing `changed[ip[i]]` creates that element (awk
  arrays autovivify on reference), so every package looked changed and the
  "scoped" run was the whole module — use `ip[i] in changed`. Storing under
  `emb[np "," j]` while reading `emb[i, j]` reads a different array (a
  one-string key vs a SUBSEP key), so `go:embed` matches never fired and
  commits touching embedded data skipped the full-module fallback — use one
  subscript form. And `go list -f '{{.ImportPath}}\t...'` prints the `\t`
  literally, so `FS = "\t"` saw a single field and package dirs never
  matched — build the template with `printf '%b'`.

### NixOS login shells reset PATH unless `__NIXOS_SET_ENVIRONMENT_DONE` is set

On NixOS, `/etc/profile` (read by `bash -lc` and `sh -l`) and `/etc/zshenv`
(read by every `zsh` invocation) source `set-environment` whenever
`__NIXOS_SET_ENVIRONMENT_DONE` is unset. `set-environment` unconditionally
overwrites `PATH` with the system/profile directories, wiping out `~/.local/bin`
(or any custom `kanban` CLI directory), `KANBAN_AGENTS_BIN`, `~/.cargo/bin`, and
any `nix develop` devShell tools. `sandbox.BaseEnv()` previously dropped
`__NIXOS_SET_ENVIRONMENT_DONE`, and systemd user services do not set it. Keep
`sandbox.ApplyCLIEnv` setting `__NIXOS_SET_ENVIRONMENT_DONE=1` when unset (used
by both `session` specs and `Sandbox.Command` / `Sandbox.PTYCommand` so workers
and transient-unit jobs share one helper), and keep it appending the resolved
`kanban` CLI directory without duplicating it or shadowing devShell tools.

### Global prek hooks break throwaway repositories

The user's global `core.hooksPath` runs prek in every repository, including
throwaway ones that worker sessions and jobs create: test fixtures, seeded
servers, prek's own cache clones. Those have no prek configuration, so the
hook fails every commit, clone and checkout ("No prek configuration found",
"invalid reference: main") unless `PREK_ALLOW_NO_CONFIG=1` is set — which the
user's interactive zshrc does, but a worker's env does not. Keep
`sandbox.ApplyCLIEnv` setting `PREK_ALLOW_NO_CONFIG=1` when unset (workers,
agent PTYs and in-process or detached jobs all build env through it). It only
silences the missing-config error: a repository that does have a prek config
still runs every hook, failing hook included, so never treat it as a hook
skip. An explicit board `[sandbox].env` or per-job `Env` value wins over the
default. Separately, concurrent prek processes serialize on the
`~/.cache/prek/.write.lock` store lock while a hook environment is being
installed or a repo cloned — warm runs hold it for milliseconds — so a worker
blocking on it is waiting behind someone's install, not a stuck cache.

### Cargo target directories are per worktree

A `CARGO_TARGET_DIR` shared by a repository's worktrees made parallel builds wait
on one build lock, and one worktree's build replaced `debug/<binary>` between
another's build and its run, so a worker could check the wrong program. Leave
`CARGO_TARGET_DIR` unset so output stays in the worktree. For a warm start,
`PrepareCargoTargets` copies compiled dependencies only, preserving mtimes and
leaving out the workspace's own crates: their fingerprints are not tied to the
source path, so a copied one can pass another branch's binary off as fresh.
Scripts that kill a running build must match this worktree's binary path, not
just its name.

### Perf allocs/op depend on TMPDIR

- The perf fixtures live under the temp dir, and handlers allocate more for
  longer paths. The `/tmp/nix-shell.*/nix-shell.*` `TMPDIR` of a nested
  `nix develop` adds about 40 allocs/op to size S, enough to fail
  `perf/budgets.json` with no code change.
- `scripts/perf/check.sh` pins `TMPDIR=/tmp` for the benchmarks. Run budgets
  through it, not through a bare `go test -bench`.

### Typed text must not answer a dialog

- The Enter after a message approves a permission prompt's highlighted
  choice. `Manager.SendAgent` refuses with `ErrPermissionPrompt` while one
  shows, so every new caller must decide what to do with the text: retry
  (notices, `SendAgentWhenClear`) or report a 409. Never drop it.
- Only an explicit answer (`session send --answer`) types into a dialog.
- A false "dialog" now holds messages for good. Text above Claude's empty
  input box or OpenCode's finished-turn line is transcript, and the box also
  outranks a stale `awaiting_perm` (no hook fires when a prompt is
  dismissed). Codex keeps its placeholder under a live dialog, so it gets
  neither rule.

### An interrupt must not answer a dialog

- Escape ends a running turn, and it also answers (cancels) a permission
  prompt or question. `session send --interrupt` presses it only on positive
  evidence of a running turn, and not while the rendered screen shows a
  dialog or the hook says `awaiting_perm` with no busy marker. "Can't tell"
  refuses.
- A harness gets `harness.Harness.Interrupt` only if a running turn and its
  dialogs can be told apart. agy shows "esc to cancel" on both, so it has
  none; plain sends tell them apart by its spinner.
- Claude Code fires no Stop hook for an interrupted turn, so the stored
  status stays `working`; whether it ended is read from the screen.
- Pasting into a dialog answers it too: after the interrupt the screen is
  checked again before the message is typed.

### Old agent runs must not report finished after stop or switch

- Stopping a worker (`POST /api/sessions/{id}/stop`) and immediately starting
  another harness on the same session ID used to let the old agent's queued
  notice, deferred finish, waiting check, late hook, or in-flight auto-review
  report the old run as finished minutes later (sessions 363, 364, 368, 369,
  Dec 2026).
- Every activity hook and plugin should include `pty_id` (`$KANBAN_PTY_ID`),
  and notices, deferred finishes, waiting checks, and auto-review runs carry
  the agent PTY's marker as `RunID`. Explicit stop, restart, harness/model
  switch, archive, delete, and done call `DropWorkerNotices(sessionID)` under
  `activityMu`; starting a new agent drops stale run notices; `noticeQueue`
  also drops any queued notice whose `RunID` differs from the session's active
  running agent. A session with no running agent keeps its queued notice so a
  real finish just before an unrequested exit is still delivered.
- Auto-review notices include `(reviewed <short-sha>)` (truncating the detail
  first so the SHA survives the 160-rune cap), and starting a new turn via
  `working` or `POST /api/boards/{id}/run` cancels an active review and drops
  queued auto-review notices for that session.
- Never use a spinner, progress bar (including OpenCode's `⬝⬝⬝⬝⬝⬝⬝⬝ 80 1`),
  box border, version badge, or TUI status/footer line as a notice summary;
  `session.IsSpinnerOrStatusLine` filters them and `OpenCodeBusyLine` treats
  OpenCode's progress-bar line as busy.

### systemd --collect discards Result=oom-kill

- Passing `--collect` to `systemd-run --user` unloads transient units even
  when they fail, so `systemctl --user show --property=ActiveState --property=Result`
  immediately reports `ActiveState=inactive` and `Result=success` instead of
  `ActiveState=failed` and `Result=oom-kill`.
- `jobs.Queue.startUnit` omits `--collect` so a failed unit stays loaded until
  `watchUnit` reads its `Result` (and records `oom_killed: true` on disk), then
  calls `systemctl --user reset-failed` after `complete` returns (never on
  shutdown, so a restarted server can still read the failed unit's `Result`).
  Succeeding transient units unload automatically without `--collect`.

### A dropped holder connection must not orphan a worker or start a second one

- Under memory pressure or a server stall longer than `holderWriteTimeout`
  (5s), the detached PTY holder closes the server's Unix socket without
  sending `frameExited` while keeping the holder and child alive. Previously
  `ptyhold.Client.Read` turned that into a bare `io.EOF`, `sessionPTY.readLoop`
  shut down the broker without logging or reconnecting, and the next attach
  called `ptyhold.Start`, which unlinked the live socket/meta and launched a
  second agent over the first (session 361, Dec 2026).
- `ptyhold.Client.Read` returns `ptyhold.ErrDisconnected` unless `frameExited`
  was received (or `Close` was called); `ptyhold.Dial` returns
  `*ptyhold.ExitedError` if the holder reports `frameExited` during handshake.
- `sessionPTY.readLoop` logs drops, reconnects with replay when the holder is
  still alive (verifying the child PID matches), logs the rejoin, and only
  records exit / shuts down when the child actually exits or the holder is
  unreachable. After the initial 10s fast-backoff window, `reconnectHolder`
  keeps retrying every 5s for as long as the verified holder process remains
  alive and the broker is not closed.
- `brokerSet.attach` / `brokerSet.rejoin` rejoin an existing live holder for
  `(sessionID, kind)` (or refuse on sandbox/harness mismatch or unreachable live
  holder) and return `started=false` so `dispatchTicketAgent` delivers any
  argv prompt to the live agent instead of dropping it. `StartAgent` and
  `AttachAgent` rejoin before calling `workerAgentContext` or `prepareHarness`
  so a live OpenCode agent keeps its original `pty_id` marker, does not reset
  its private `XDG_STATE_HOME/opencode/model.json`, and does not wait for
  `model-ready`.
- `ptyhold.Start` refuses with `ErrAlreadyRunning` rather than removing a live
  holder's socket or metadata. Exiting holders only remove their own socket
  inode and metadata PID/start ticks.
- Never signal or trust a PID from metadata alone: `Meta` and `Hello` record
  kernel start ticks (`HolderStartTicks`, `ChildStartTicks`), and older
  metadata without them is verified by scope cgroup / `--spec` cmdline (for
  holders) or parent PID / `KANBAN_PTY_ID` environ (for children). Mismatches
  are treated as stale in `Start`, `Client.End`, `EndSessionHolders`, and
  `reconnectHolder`.
- `Manager.stop` also calls `ptyhold.EndSessionHolders` to end any extra live
  holder metadata entries and matching `kanban-pty-<sessionID>-*.scope` units
  (strictly matching `<id>-` so session `36` never touches `361`).

### Ticket files are parsed strictly, so a new key breaks older servers

- `board.Store` decodes `.board/tickets/*.json` with `DisallowUnknownFields`:
  a server from before a key reports every file that has it as broken.
- Keep new ticket facts in `history` events, whose `kind` is free-form, and
  derive the field, as `Difficulty` does. `writeTicket` drops it from the file.

### An attempt is a process, not a connection to it

- A row in `work_attempts` belongs to one agent process, by its PTY marker.
  Open it only where a process is started, never on attach, rejoin or
  `Recover`: a restarted server finds the same workers still running.
- A new way to end an agent must close its attempt before ending the process,
  as the exit code of one the server closes is never reported.
- Capture only logs its failures. It must not fail or delay a dispatch, a
  review, a landing or a stop.
- OpenCode's reviewer runs in the worker's worktree, so its messages are in
  the same database under the same directory. Leave out the `auto-review`
  agent when reading which model did the work.
