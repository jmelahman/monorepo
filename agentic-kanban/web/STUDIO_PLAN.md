# Web Studio rebuild plan

This plan brings `web/` to the Studio layout that `native/linux` implements.
Native is the reference. Where native and the `.board/mockups/studio` mockups
disagree, native wins: the mockups still put the director on the left, and
native has since moved it to the bottom.

Parent ticket: `rebuild-the-web-app-on-the-studio-layout-to-match-the-native-client`.
The child tickets proposed below are for the director to create (see
[Child tickets](#child-tickets)).

## How this was gathered

- **Native:** read `native/linux/src` (`ui/mod.rs`, `board.rs`, `overview.rs`,
  `ticket.rs`, `director.rs`, `director_prefs.rs`, `terminal_prefs.rs`,
  `progress.rs`, `labs.rs`, `api.rs`) and the committed screenshots in
  `native/linux/screenshots/`.
- **Mockups:** the `.board/mockups/studio/*.dc.html` files (Studio, Collapsed,
  Veloverse, Antigravity, Settings, Progress, Labs, Phone).
- **Web:** read `web/src` and captured the screenshots in
  `web/docs/studio-plan/`. They come from the built app (`bun run build`,
  served by a `-tags embed` binary) on a throwaway server at
  `127.0.0.1:17611` with a temp data dir. The seed repo had a root board
  (`studio-demo`) and two project boards (`veloverse`, `agilecbt`), file
  tickets with stills, notes and asks. Capture used Playwright headless
  Chromium at 1440×900 (phone 390×844), dark scheme. The director terminal
  is a browser-side stand-in, as `tests/e2e/fixtures/director.ts` does, so no
  agent ran.

## Side by side

Native screenshots are from `native/linux/screenshots/`. A few of them still
show the older layout, with the director on the left and a "Talk to the
director" box. `native/linux/README.md` also links four images that aren't in
the repo: `studio-board.png`, `studio-ticket.png`,
`studio-director-hidden.png` and `studio-settings-terminal.png`. Native has no
committed screenshot of the Board view. Ticket 3 should add one.

| Screen | Native (reference) | Web today |
|---|---|---|
| Studio, ticket open | ![](../native/linux/screenshots/overview-sidebar.png) | ![](docs/studio-plan/web-studio-ticket.png) |
| Studio, nothing open | ![](../native/linux/screenshots/director-flush.png) | ![](docs/studio-plan/web-studio.png) |
| Director fullscreen / maximized | ![](../native/linux/screenshots/director-fullscreen.png) | ![](docs/studio-plan/web-director-maximized.png) |
| Ticket: Info | ![](../native/linux/screenshots/ticket-info.png) | ![](docs/studio-plan/web-ticket-info.png) |
| Ticket: Agent | ![](../native/linux/screenshots/ticket-agent.png) | ![](docs/studio-plan/web-studio-ticket.png) |
| Ticket: Diff | ![](../native/linux/screenshots/ticket-diff.png) | (needs a worktree with changes; not captured) |
| Ticket: Tasks | ![](../native/linux/screenshots/ticket-tasks.png) | (not captured) |
| Board view | (no native screenshot yet) | ![](docs/studio-plan/web-board-legacy.png) `?view=board`, one board at a time |
| Settings: director | ![](../native/linux/screenshots/studio-settings-director.png) | ![](docs/studio-plan/web-settings.png) |
| Settings: brief | ![](../native/linux/screenshots/studio-settings-brief.png) | (path shown, no editor) |
| Settings: terminal | ![](../native/linux/screenshots/terminal-preferences.png) | (none) |
| Progress | ![](../native/linux/screenshots/progress-screen.png) | ![](docs/studio-plan/web-progress.png) |
| Labs | ![](../native/linux/screenshots/labs-screen.png) | ![](docs/studio-plan/web-labs.png) (the seed has no lab; this is the empty state) |
| Phone | Phone mockup | ![](docs/studio-plan/web-phone-studio.png) ![](docs/studio-plan/web-phone-overview.png) |

### After ticket 1 (the Studio shell)

Captured headless at 1440x900 and 390x844 from a throwaway server, with the
director's status and terminal stood in as the e2e suite does.

| Screen | Native (reference) | Web after ticket 1 |
|---|---|---|
| Studio, nothing open | ![](../native/linux/screenshots/director-flush.png) | ![](docs/studio-plan/web-shell-studio.png) |
| Studio, ticket open | ![](../native/linux/screenshots/overview-sidebar.png) | ![](docs/studio-plan/web-shell-ticket.png) |
| Director fullscreen | ![](../native/linux/screenshots/director-fullscreen.png) | ![](docs/studio-plan/web-shell-director-fullscreen.png) |
| Director hidden | (not in the repo) | ![](docs/studio-plan/web-shell-director-hidden.png) |
| Board (placeholder until ticket 3) | (no native screenshot yet) | ![](docs/studio-plan/web-shell-board.png) |
| Phone (unchanged) | Phone mockup | ![](docs/studio-plan/web-shell-phone.png) |

### After ticket 2 (director dock contents)

Captured headless at 1440×900 and 390×844 from a throwaway server (`127.0.0.1:17622`, temp data dir, stub `agy`/`claude`), with the director status and terminal stood in as the e2e suite does.

| Screen | Native (reference) | Web after ticket 2 |
|---|---|---|
| Director running + WAITING ON YOU | ![](../native/linux/screenshots/overview-sidebar.png) | ![](docs/studio-plan/web-dock-waiting.png) |
| Driver chip menu + stopped state | ![](../native/linux/screenshots/director-dropdown.png) | ![](docs/studio-plan/web-dock-driver-menu.png) |
| Phone (unchanged) | Phone mockup | ![](docs/studio-plan/web-dock-phone.png) |

### After ticket 3 (Board view)

Captured headless at 1440×900 and 390×844 from a throwaway server (temp data
dir, stub `agy`/`claude` on `PATH`) with a root director board and two project
boards (`veloverse`, `agilecbt`). Columns merge case-insensitively across
projects in native's order (`Backlog`, `Ready`, `Doing`/`In Progress`,
`Review`, other, `Done`; min width 240px) and obey the top-bar project filter.
The native Board view screenshot is still missing (no native build or `xvfb-run`
was at hand).

| Screen | Native (reference) | Web after ticket 3 |
|---|---|---|
| Board (all projects) | (no native screenshot yet) | ![](docs/studio-plan/web-board-all.png) |
| Board (filtered to one project) | (no native screenshot yet) | ![](docs/studio-plan/web-board-filtered.png) |
| Phone (unchanged) | Phone mockup | ![](docs/studio-plan/web-board-phone.png) |

### After tickets 4+5 (ticket pane & Info without a session)

Captured headless at 1440×900 and 390×844 from a throwaway server (`127.0.0.1:17645`, temp data dir, stub `agy`/`claude` on `PATH`). Opening a ticket creates no session and starts no agent; Info reads the file ticket directly for A/B stills, STATUS, WHAT CHANGED and DESCRIPTION; Tasks lists the ticket's jobs; Agent attaches with `?attach=existing` and shows the exited state + Start Session when no agent is running.

| Screen | Native (reference) | Web after tickets 4+5 |
|---|---|---|
| Ticket: Info (B latest, no session) | ![](../native/linux/screenshots/ticket-info.png) | ![](docs/studio-plan/web-ticket-pane-info-b.png) |
| Ticket: Info (A earlier, no session) | ![](../native/linux/screenshots/ticket-info-a.png) | ![](docs/studio-plan/web-ticket-pane-info-a.png) |
| Ticket: Tasks (ticket jobs) | ![](../native/linux/screenshots/ticket-tasks.png) | ![](docs/studio-plan/web-ticket-pane-tasks.png) |
| Ticket: Agent (exited) + sidebar flags | ![](../native/linux/screenshots/overview-sidebar.png) | ![](docs/studio-plan/web-ticket-pane-agent-exited.png) |
| Phone (unchanged) | Phone mockup | ![](docs/studio-plan/web-ticket-pane-phone.png) |

### After ticket 6 (Settings parity)

Captured headless at 1440x900 and 390x844 from a throwaway server (temp data
dir, stub `agy`/`claude` on `PATH`) on a board with `forbid: ["land"]`,
`worker_harness: "claude"` and a brief. Every Director control writes to the
board as it changes; the terminal font is also the UI font.

| Screen | Native (reference) | Web after ticket 6 |
|---|---|---|
| Settings: director | ![](../native/linux/screenshots/studio-settings-director.png) | ![](docs/studio-plan/web-settings-director.png) |
| Settings: brief | ![](../native/linux/screenshots/studio-settings-brief.png) | ![](docs/studio-plan/web-settings-brief.png) |
| Settings: terminal | ![](../native/linux/screenshots/terminal-preferences.png) | ![](docs/studio-plan/web-settings-terminal.png) |
| Phone | (none) | ![](docs/studio-plan/web-settings-phone.png) |

### Director shell Terminal tab

Captured headless at 1440×900 and 1440×900 (native) from a throwaway server
(`127.0.0.1:35849`, temp data dir, stub `agy`/`claude` on `PATH`), with the
director running. The dock header switches between the director agent and a
plain shell at the board's checkout; the shell runs in the board sandbox and
persists per board across tab switches.

| Screen | Native | Web |
|---|---|---|
| Director dock: Terminal tab | ![](../native/linux/screenshots/director-terminal.png) | ![](docs/studio-plan/web-director-terminal.png) |

## Native inventory mapped to web

Verdicts: **keep** (works as native does), **restyle** (right behaviour, wrong
look or place), **rewrite** (the structure has to change), **add** (missing),
**delete** (web-only and not in the Studio design).

### Shell and top bar

| Native | Web today | Verdict |
|---|---|---|
| Tabs STUDIO / PROGRESS / LABS | Same tabs in `App.tsx` | keep |
| BOARD \| TICKET switch (Ctrl+Shift+B) | None. The Board view is only reachable through `?view=board` or `#board` and shows one board at a time | add, in `App.tsx`/`Studio.tsx` |
| Project filter dropdown ("All projects") in the top bar | Filter links in the sidebar only (`StudioOverview.tsx`) | add the dropdown, keep the sidebar links (native has both) |
| Queue chip: `IDLE/RUNNING/STALLED · READY n`, red when stalled, "Nothing waiting" when idle (`/api/boards/{id}/queue`) | An "N waiting" button that counts the director board's inbox | rewrite as the queue chip |
| Settings button (Ctrl+Shift+P), modal | `AppSettings` modal | restyle (see Settings below) |
| Shortcuts: Ctrl+Shift+R refresh, Ctrl+Shift+W close ticket, Ctrl+Shift+F fullscreen, Ctrl+Shift+D hide director | `src/keys/registry.ts` has `director.fullscreen`; the others are missing | add to the registry |

### Director dock (bottom, full width)

| Native | Web today (`Studio.tsx`, `DirectorDrawer.tsx`) | Verdict |
|---|---|---|
| Docked at the bottom across the full width; drag divider, height remembered | The center column of three | rewrite the layout |
| Header: `DIRECTOR`, driver chip (Antigravity ▾: switch agent, switch board, start/pause), state text ("Running", "Stopped · 1 worker"), Fullscreen, Hide | `DIRECTOR`, a director `<select>` when there are several, attach command + Copy, Maximize/Restore | rewrite the header; drop the attach chip (it can live in Settings) |
| The terminal is the only input (`/ws/boards/{id}/director`) | Same terminal (`PtyTerminal`, `sessionId=-boardId`) | keep |
| WAITING ON YOU column to the right of the terminal: question, option buttons | "Needs you" collapsible above the terminal (`NeedsYouRow`: options, Later, free-text answer, "Tune in lab") | restyle: move it to a right-hand column and keep the row logic |
| Stopped: "DIRECTOR IS STOPPED / Start the director (agy)… / Start Director" | Stopped state with Start/Resume | restyle |
| Hide → a thin bar with state and waiting count | None | add |
| Fullscreen | Maximize | restyle and rename |
| No "Talk to the director" box on desktop | No box on desktop (only phone has one) | keep |

### Main area: Board view

| Native (`ui/board.rs`) | Web today | Verdict |
|---|---|---|
| Columns merged by name across every project board, ordered Backlog, Ready, Doing/In Progress, Review, other, Done; column min width 240 | `Board.tsx`/`Column.tsx`/`Ticket.tsx`, one board per page | rewrite as a merged `StudioBoard`; reuse `Ticket` card pieces |
| Cards carry waiting and session tags; click opens the ticket view | Cards show the session state; click opens the legacy session pane | restyle; clicking switches to TICKET and opens the pane |
| Obeys the project filter | None | add |

### Main area: Ticket view (sidebar + ticket pane)

| Native (`overview.rs`, `ticket.rs`) | Web today | Verdict |
|---|---|---|
| Sidebar: project filter links, PROJECT → column → tickets (Done hidden), flags "waiting on you", "review", "● claude", "● exited", "● idle" | `StudioOverview.tsx`: same grouping, flags only "● antigravity/● claude" | restyle and add the flags |
| Ticket header: mono tag `project · lane · column`, title, Close | `project · column`, title, "Dock below", Close | restyle; delete Dock below/right |
| Tabs AGENT / TERMINAL / DIFF / TASKS / INFO | `SessionView` `TAB_ORDER`: agent, shell, diff, tasks, plans, info | keep the order and rename shell to TERMINAL; drop PLANS in Studio (native has none) |
| Opens on Agent when a worker runs, else Info | Opens on Agent | add the rule |
| Opening a ticket never starts anything; Agent attaches with `/ws/sessions/{id}/pty?attach=existing`, else "No agent running" + Start Session; an exited agent shows its last screen and an exited state | Opening a ticket ensures a session and creates a worktree (the capture shows a worktree path right after one click); Agent offers "Start" | rewrite the session lifecycle in the pane |
| Terminal: `/ws/sessions/{id}/shell` | Same | keep |
| Diff: per-file `+/-` headers over a coloured unified diff against base | `DiffPanel.tsx` (1466 lines, richer) | keep; restyle the headers |
| Tasks: jobs for the ticket (`/api/jobs?ticket_id=`) plus task runs with state · duration | `TasksPanel.tsx`: task runs only | add the jobs |
| Info: stills A/B (B latest, A the group before), caption overlay, "A is the earlier still, B the latest", STATUS ("Agent idle · Doing"), WHAT CHANGED (latest note, author · time), description. Works without a session, from the file ticket (`/api/boards/{id}/files/{slug}`) | `InfoPanel`/`StillsSection`: stills with group buttons, status, what changed, then session/workspace detail. In Studio it says "Create a session to see its info." when there's no session | rewrite Info to read the file ticket first; keep `StillsSection` and restyle it to the A/B toggle |

### Settings

| Native (`director_prefs.rs`, `terminal_prefs.rs`) | Web `AppSettings.tsx` | Verdict |
|---|---|---|
| Director runs on Claude Code / Antigravity (`POST /director/agent`) | Same | keep |
| Workers run on Director picks / Claude / Antigravity (`director.worker_harness`) | Same three buttons, but they save the global default harness (`PATCH /api/settings` `harness`), not the director's `worker_harness` | rewrite to write `director.worker_harness` |
| "The director may": Start and stop workers / Submit jobs / Land finished tickets (`director.forbid`), Run the board on its own (`mode: operator`) | None | add |
| Brief: Edit opens an editor (`GET/PUT /director/brief`) | Shows the path only | add |
| Workers at once, Jobs per hour sliders (`PATCH /director/limits`) | Same, plus a Context limit field | keep |
| Pause / Resume | Same | keep |
| Server URL | n/a: the web app is served by its server | skip |
| Terminal: source (ghostty/kitty/builtin), colours, font, size, use terminal background | Appearance tab (theme/accent), no terminal settings | add a web Terminal section (font, size, colours) that feeds `PtyTerminal`; skip "source", which reads local config files |
| — | General, Notifications, Shortcuts, Developer tabs | keep (web-only, still useful) |

### Progress and Labs

| Native | Web | Verdict |
|---|---|---|
| Progress: title + "the same camera, every version", big still, version dropdown, v-name/title/date/slug, Prev/Next, TIMELINE slider n/N, thumbnails; spans every project (filtered) | `ProgressView.tsx`: still, dropdown, thumbnails; only `progressBoards[0]` | restyle; add Prev/Next and the timeline; feed it every project board |
| Labs: list on the left, Baseline vs Your last try, param sliders/select/checkbox, Render ("about a minute, next to the baseline") | `LabsView.tsx`: similar; only `labsBoards[0]` | restyle; feed every project board |

### Phone (< 640px)

| Native / Phone mockup | Web `PhoneStudio.tsx` | Verdict |
|---|---|---|
| Header "Director {{waiting}}", the director's last line, question "n of N", A/B still, options, Later, `>` composer | Has all of these | keep. The phone keeps its composer: the mockup has one, and the "no talk box" rule is about the desktop dock |
| — | `?view=overview` on phone renders the legacy `BoardTree` | keep until ticket 8 gives the phone a ticket list; then delete |

### Web-only code with no place in Studio

| Code | Verdict |
|---|---|
| `components/Overview/*` (PanelCanvas, BoardTree, tiles, storage, NewTicketModal) | delete in ticket 8, once Board view and phone cover it. Move `NewTicketModal` to the Board view if it is still wanted |
| `DirectorDrawer` (the drawer, not `DirectorPanel`/`useInbox`) | delete |
| `ArchivedDrawer`, `BoardSettings`, `CreateBoardModal`, `HeaderMobileMenu`, the `board` select in the header | move the reachable bits into Settings, delete the legacy header |
| `PlansPanel` | hide in Studio; delete later if nobody misses it |
| "Dock below/right" (`studio.ticket.dock`) | delete |
| `SessionCounter`, `DevToolbar` | keep (DevToolbar is dev only) |

### Bugs found on the way (not layout)

- Progress and Labs only read the first project board (`App.tsx`:
  `progressBoards[0]`, `labsBoards[0]`).
- Opening a ticket in Studio creates a session and a worktree as a side
  effect. Native creates nothing until you press Start Session.
- Both clients count waiting questions from the director board's inbox only
  (`/api/boards/{director}/inbox`; native `refresh_director_and_inbox` in
  `ui/mod.rs`). An `ask` on a project board's ticket (here,
  `veloverse/fog-bank-at-the-bridge`) shows up in neither client's waiting
  count. This is not a parity gap, but it is worth a separate server ticket
  if project-board asks are expected.

## API differences

**Used by native, not by web** (add these to `src/api/client.ts` in the
ticket that needs them):

| Endpoint | Used for | Ticket |
|---|---|---|
| `GET /api/boards/{id}/queue` | Queue chip | 1 |
| `GET /api/health` | Connection check (optional on web) | — |
| `GET/PUT /api/boards/{id}/director/brief` | Brief editor | 6 |
| `PATCH /api/boards/{id}/director/limits` with `worker_harness`, `forbid`, `mode` | Workers run on, "The director may", operator mode | 6 |
| `GET /api/jobs?ticket_id=` | Tasks tab jobs | 4 |
| `/ws/sessions/{id}/pty?attach=existing` | Attach without starting | 4 |

**Used by web, not by native:** tickets CRUD, move, merge, sync, done,
archive; `archived`; columns `archive-all`; `config`; `errors`; `fs/check`;
`harnesses`; `ports`; `push/*`; sessions `branch`, `restart`, `stop`,
`discover-tasks`, `file-diff`, `file`, `plans`, `ports`; `sessions/summary`;
`settings`; `task-runs/{id}/output`; `version`; `director/log` and
`director/send` (the phone); board `env` and `move`. All of these stay. The
ones that only serve legacy screens (`archived`, `archive-all`, board `move`)
lose their callers when ticket 8 deletes those screens. Both clients
subscribe to SSE `/api/events?boards=`.

## Refactor or fresh shell?

**A new Studio shell inside the existing app, built in steps.** Not a new app
and not a patch on the current three-column layout.

- **What gets rewritten:** the layout is wrong at the top level. The director
  is a column, not a dock, and there is no Board/Ticket switch. `Studio.tsx`
  (448 lines) and the header in `App.tsx` should be rewritten, not adjusted.
- **What stays:** everything under the layout is sound and native-shaped
  already. `api/client.ts`, `store.ts`, the react-query keys, `PtyTerminal`
  (ghostty-web) with `TerminalsRoot`, `useInbox`/`NeedsYouRow`,
  `DirectorTerminal`, `DiffPanel`, `TasksPanel`, `StillsSection`,
  `StudioOverview`, `ProgressView`, `LabsView`, `AppSettings` and
  `PhoneStudio`. Rewriting them would re-open solved PTY, SSE and teardown
  bugs (see `REGRESSIONS.md`) for no visible gain.
- **Why not a fresh app:** a separate entry point would duplicate the
  terminal portal, keybindings, settings and notifications, and the old and
  new apps would drift apart until one is deleted. Building inside the app
  keeps one build and one e2e suite, and keeps the phone working at every
  step.
- **Order:** the shell goes first. Each later ticket replaces one region
  of it. Legacy screens are deleted last, once nothing links to them.

## Child tickets

Each ticket fits one sitting, leaves `main` shippable, and keeps the phone
layout (`< 640px` → `PhoneStudio`) unchanged unless the ticket says
otherwise. Every ticket is verified with:

- `cd web && bun run typecheck && bun run lint && bun run format:check`
- `bun run test:e2e` (headless; on NixOS set `KANBAN_E2E_CHROMIUM`), plus the
  specs named in the ticket
- Headless Playwright screenshots at 1440×900 and 390×844 from a throwaway
  server (`--addr 127.0.0.1:<spare> --data-dir <tmp>`, never 7474), attached
  to the ticket next to the matching native screenshot

### 1. Studio shell: bottom director dock, BOARD|TICKET switch, top bar

- **Scope:** rewrite the desktop layout. Top bar: tabs, a BOARD|TICKET
  segmented switch, the project filter dropdown (shared with the sidebar
  links), the queue chip and Settings. Main area above, director dock below
  at full width, with a drag divider and its height in localStorage. The
  dock has Fullscreen and Hide; when hidden it becomes a thin bar with the
  state and waiting count. Shortcuts Ctrl+Shift+B/F/D/W/R. The BOARD side
  can render a placeholder until ticket 3. Remove the attach-command chip,
  Maximize and Dock below/right. Keep `DirectorPanel` as the dock body for
  now.
- **Files:** `src/App.tsx`, `src/components/Studio.tsx`,
  `src/keys/registry.ts`, `src/api/client.ts` (`queue`), new
  `src/components/studio/{TopBar,DirectorDock,QueueChip}.tsx`.
- **Verify:** update `director-pane.spec.ts` (fullscreen → Ctrl+Shift+F, hide
  and restore, divider height survives a reload); add a queue chip check with
  a stalled fixture.
- **Depends on:** nothing.

### 2. Director dock contents: driver chip, WAITING ON YOU, stopped state

- **Scope:** dock header `DIRECTOR [agent ▾] state … Fullscreen Hide`. The
  driver chip menu switches the agent, switches the director board (when
  there are several) and starts or pauses the director. Move the inbox out of
  the "Needs you" collapsible into a WAITING ON YOU column to the right of the
  terminal, keeping options, Later and the free-text answer. Restyle the
  stopped state to native's. No talk box.
- **Files:** `src/components/DirectorDrawer.tsx` (split `DirectorPanel` and
  `NeedsYouRow` into `src/components/studio/`), `DirectorDock.tsx`.
- **Verify:** `director-pane.spec.ts`: an answer posts and clears the row; a
  stopped director shows Start Director; switching boards reattaches the
  terminal.
- **Depends on:** 1.

### 3. Board view: merged columns across projects

- **Scope:** a new `StudioBoard` that merges columns by name across project
  boards in native's order (Backlog, Ready, Doing/In Progress, Review, other,
  Done; min width 240) and obeys the project filter. Cards show the project,
  a waiting tag and the session state. A click switches to TICKET with that
  ticket open. Reuse the card parts of `Ticket.tsx`. Port `merge_columns` and
  `column_rank` from `native/linux/src/ui/board.rs` with a unit test. Add the
  missing native Board view screenshot to `native/linux/screenshots/` if a
  native build is at hand (headless, Xvfb), otherwise note that it's missing.
- **Files:** new `src/components/studio/StudioBoard.tsx` and
  `boardColumns.ts`, `src/components/Ticket.tsx` (shared bits), `Studio.tsx`.
- **Verify:** a unit test for the merge and rank; an e2e test for BOARD →
  click card → TICKET opens that ticket; check a filter of one project.
- **Depends on:** 1.

### 4. Ticket pane: native tabs, sidebar flags, no side effects on open

- **Scope:** tab order AGENT / TERMINAL / DIFF / TASKS / INFO, with no PLANS
  in Studio. Open on Agent when a worker runs, otherwise on Info. Opening a
  ticket creates nothing. Agent attaches with `?attach=existing`, shows "No
  agent running" + Start Session (ensure, then start, only on click), and
  keeps an exited state. Header tag `project · lane · column`. Sidebar flags
  "waiting on you", "review", "● claude/agy", "● exited", "● idle". Tasks
  also lists the ticket's jobs (`/api/jobs?ticket_id=`).
- **Files:** `src/components/SessionView.tsx`, `TasksPanel.tsx`,
  `StudioOverview.tsx`, `Studio.tsx` (TicketPane), `src/api/client.ts`
  (`listTicketJobs`, attach flag on the PTY URL), `PtyTerminal.tsx`.
- **Verify:** extend `session-lifecycle.spec.ts`: opening a ticket makes no
  `POST /sessions` or `/start`; Start Session does; an exited agent shows the
  exited state. Read `REGRESSIONS.md` (PTY/terminal teardown, SSE) first.
- **Depends on:** 1.

### 5. Info tab without a session

- **Scope:** Info reads the file ticket (`/api/boards/{id}/files/{slug}`) so
  it works before any session exists: A/B stills toggle (B latest, A the
  group before) with a caption overlay and the "A is the earlier still, B the
  latest" hint, STATUS (`Agent idle · Doing`), WHAT CHANGED (latest note,
  author · time), then the description. Session and workspace details follow
  only when a session exists.
- **Files:** `src/components/InfoPanel.tsx`, `StillsSection.tsx`,
  `SessionView.tsx`.
- **Verify:** an e2e test opens a ticket with stills and no session and sees
  both stills and the latest note; compare against
  `native/linux/screenshots/ticket-info.png` and `ticket-info-a.png`.
- **Depends on:** 4.

### 6. Settings parity

- **Scope:** add "The director may" checkboxes (`forbid`: workers, jobs,
  land) and "Run the board on its own" (operator `mode`); a Brief editor
  (`GET/PUT /director/brief`, a textarea modal with Save/Cancel); make
  "Workers run on" write `director.worker_harness` (it writes the global
  `settings.harness` today). Add a Terminal section for web
  (font family, size, foreground/background, "use terminal background") and
  apply it in `PtyTerminal`. Move the attach command (dropped from the dock
  in ticket 1) here.
- **Files:** `src/components/AppSettings.tsx`, `src/api/client.ts`
  (`DirectorLimits` gains `forbid`, `mode`, `worker_harness`;
  `directorBrief`/`putDirectorBrief`), `PtyTerminal.tsx`.
- **Verify:** an e2e test toggles a forbid box and edits the brief, and the
  server state reflects both after a reload. Compare against
  `studio-settings-director.png`, `studio-settings-brief.png`,
  `terminal-preferences.png`. Update `docs/guide` if settings are documented
  there.
- **Depends on:** nothing (can run in parallel with 2–5).

### 7. Progress and Labs across projects

- **Scope:** feed every project board, filtered by the top-bar project, to
  `ProgressView` and `LabsView` instead of the first. Progress gains Prev/Next
  and the TIMELINE slider (`n/N`) and the v-name/title/date/slug block. Labs
  is restyled to the list | Baseline vs Your last try | params layout with
  native's Render caption.
- **Files:** `src/App.tsx`, `src/components/ProgressView.tsx`,
  `LabsView.tsx`.
- **Verify:** a seed with stills in two projects shows both in Progress; the
  slider and Prev/Next move together. Compare against
  `progress-screen.png`, `labs-screen.png`.
- **Depends on:** 1.

### 8. Retire the legacy screens; phone ticket list

- **Scope:** delete `components/Overview/*` (PanelCanvas, BoardTree, tiles),
  the `DirectorDrawer` drawer, `?view=board|overview` and `#board/#overview`,
  `HeaderMobileMenu`, the legacy board header and `studio.ticket.dock`. Move
  the reachable pieces (archived tickets, board settings, new board) into
  Settings or the Board view. On the phone, replace `?view=overview` with a
  ticket list that opens the same ticket pane full screen; keep
  `PhoneStudio` as the phone's home screen with its composer.
- **Files:** `src/App.tsx`, `src/components/Overview/`,
  `DirectorDrawer.tsx`, `ArchivedDrawer.tsx`, `BoardSettings.tsx`,
  `HeaderMobileMenu.tsx`, `PhoneStudio.tsx`, the `overview-*.spec.ts` files.
- **Verify:** delete or replace the `overview-*` specs; `overview-mobile` and
  `mobile-*` specs pass against the new phone list; `bun run build` has no
  unused exports (`lint`).
- **Depends on:** 1–7.

**Order:** 1 → (2, 3, 4, 6, 7 in any order; 6 can start right away) → 5
after 4 → 8 last.
