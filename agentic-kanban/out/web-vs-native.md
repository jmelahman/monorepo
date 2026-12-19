# Web vs Native Linux — Web-Only Features Audit

**Date:** 2026-12-19
**Scope:** Compare `web/` (React/Vite) with `native/linux/` (Rust/GTK4) and list every
feature or UI surface present in the web app that the native Linux client does not
have, with source evidence and removal tickets so the web app can be brought to
1:1 parity with native.
**Mode:** Read-only report. No source files were changed.

## How this was produced

- Read the web app shell (`web/src/App.tsx`), all Studio/Director/ticket/settings
  components, and the supporting hooks/API modules under `web/src/`.
- Read the native Linux client README (`native/linux/README.md`) and the relevant
  GTK sources under `native/linux/src/ui/` (ticket, director, overview/board,
  modals/form_modal, dialogs, director_prefs, terminal_prefs, insights, labs,
  progress, research) plus settings/api call sites.
- Verified reachability in the web app. Two surfaces exist in source but are
  unreachable from the current `App.tsx` shell (`Studio` is the only caller of
  `SessionView`, and it always passes `studioMode`). They are listed separately
  and marked **unreachable** so they are not mistaken for live web features.
- Did not run or modify the live server, system services, or installed binaries.

## Parity baseline (verified, not web-only)

These were checked and are already native parity (or native has an equivalent):

- **App shell:** Studio / Progress / Labs / Insights tabs, project filter
  (all/project), Board | Ticket main-view switch, queue chip, Settings button,
  API version banner, offline handling.
- **Board + sidebar:** merged columns across projects, workflow ordering,
  Untriaged omitted from Done, label/reporter filters, waiting/session status
  tags, floating ticket sidebar over the board, resizable sidebar and director
  dock, Esc behavior.
- **Director dock:** DIRECTOR/TERMINAL tabs, driver chip (harness switch,
  start/stop), workers/jobs limits, permissions, operator mode, pause
  everything, brief editor, fullscreen and hide/fold, waiting count, waiting
  question cards with options, recommended option, free-text answer, title
  opens the ticket.
- **Ticket tabs:** Agent / Terminal / Diff / Tasks / Info. Agent shows
  `driver · worktree` and the worker PTY; idle offers **Start Session** (the
  web Studio uses the same idle behavior via `StudioIdleState`). Terminal is a
  shell in the worktree. Info has stills A/B, status, latest notes, description,
  reporter, and the labels editor with add/remove/suggestions.
- **Progress:** camera grid/sidebar, A/B compare, wipe, zoom, delete with
  confirmation, version stepping, changed/turnaround readout, drag wipe.
- **Labs:** lab list, param controls, baseline/last-try images, Render action,
  latest job status, empty state.
- **Insights:** native already wires model efficiency comparisons
  (`native/linux/src/ui/insights/model.rs`, called from `insights/page.rs`) with
  category dropdown, supporting-ticket expander, and changed/turnaround metrics,
  in addition to native's classic Insights sections. The web
  `ModelInsightsView.tsx` is the model slice only, so model insights is **not**
  web-only.
- **Forms:** New board has the same NAME / REPOSITORY PATH / PROJECT DIRECTORY
  (optional) fields in both clients (`web/src/components/CreateBoardForm.tsx`
  and `native/linux/src/ui/modals.rs`). New ticket is **not** parity: see W-16.
- **Settings pieces that match native:** Director board/driver/worker harness,
  permissions/operator, brief, workers/jobs, pause; terminal text color,
  font family, font size, `Use the terminal's background`; accent swatches as a
  concept; read-only Shortcuts table (content differs because web bindings are
  editable — see W-06).

## Native-only surfaces (out of scope for removal)

These exist in native but not in the web app. They are **not** findings against
the web app and are not removal targets for this audit:

- Research tab (`.board/research/` reports and project staff composer).
- Classic Insights sections and charts (throughput, review outcomes, efficiency,
  spend, workforce, reliability) alongside model comparisons.
- Terminal "Colors and font from" source selector (Ghostty / kitty / Built-in)
  with config-file resolution.
- Server setup/connect screen and Settings → Server URL tab
  (`native/linux/src/ui/dialogs.rs`).
- Native-only config persistence (`native.toml`) and native-specific shortcuts
  (`B`/`N`/`A` bare keys, etc.); both clients use the shared defaults table for
  the web-compatible actions.

---

## 1. Web-only features and UI surfaces

Legend: **Live** = rendered by the current web app shell. **Unreachable** =
source exists in `web/src` but has no reachable caller in the current shell.
Severity is a removal-cost hint, not a product judgement:
**S** = small/local, **M** = one component + wiring, **L** = cross-cutting or
large subsystem.

### 1.1 App shell, phone, platform

| ID | Surface | Web location | What web has | Native status / evidence | Live? | Size |
|----|---------|--------------|--------------|--------------------------|-------|------|
| W-01 | Phone layout (`<=639px`) | `web/src/App.tsx` (`useMediaQuery("(max-width: 639px)")`, `isMobile`, `PhoneApp` branch), `web/src/components/PhoneApp.tsx`, `PhoneStudio.tsx`, `PhoneTickets.tsx` | Separate phone app: director home screen with still/answer composer, deferred questions, director log, Tickets list with project tabs and New ticket, notification deep-link routing, full-screen ticket drill-in; desktop TopBar/Studio/DevToolbar not rendered on phone | Native is desktop GTK only; no responsive/phone mode | Live | M |
| W-02 | Web Push notifications | `web/src/components/NotificationSettings.tsx`, `web/src/push.ts`, `web/src/api/push.ts`, `web/public/sw.js`, Settings → Notifications tab in `AppSettings.tsx`, `installPush()` in `web/src/main.tsx` | Per-device VAPID subscription via service worker; enable/disable for this device; event toggles `awaiting_perm`/`finished`/`error`; test push with stale-subscription renewal; environment messages (desktop app/Electron, insecure, iOS home-screen install, unsupported) | Native has no Web Push, service worker, or notification settings; GTK desktop app has its own native behavior | Live | M |
| W-03 | PWA / installable standalone surface | `web/public/manifest.webmanifest`, `web/public/sw.js`, `web/src/push.ts` (`display-mode: standalone`, iOS standalone check, `/?board=…&ticket=…` deep link consumption), `web/index.html` | Installable standalone app manifest (name, icons, theme/background, scope), service worker clients claim, notification click focus/open window and deep-link routing | Native is not a PWA; no manifest/service worker/deep-link URL handling | Live | S |
| W-04 | DevToolbar overlay + Developer settings tab | `web/src/components/devToolbar/DevToolbar.tsx`, `metrics.ts`, `preferences.ts`, `web/src/hooks/useDevToolbarEnabled.ts`, App mount, Settings → Developer in `AppSettings.tsx` | Floating opt-in corner overlay showing FPS/worst frame, JS heap, asset footprint, DOM node delta, React Query cache count/fetching, SSE status, in-flight requests; cycle corner, choose visible sections, persistence; Developer tab toggle; gated by server `dev_toolbar.enabled` setting | Native has no developer toolbar, metrics overlay, or developer settings tab | Live | M |
| W-05 | Global error boundary fallback + runtime error reporting | `web/src/components/ErrorBoundary.tsx`, `web/src/instrumentation/runtimeReport.ts`, `web/src/main.tsx` (`installRuntimeReporting`, `QueryCache`/`MutationCache` reporting, `postError`) | "Something went wrong" fallback screen with Try again/Reload; captures window errors, unhandled rejections, long tasks, React render/query/mutation errors and posts fingerprints to the server | Native GTK has no equivalent HTML-style error fallback or web runtime error ingestion path | Live | S |

### 1.2 Settings

| ID | Surface | Web location | What web has | Native status / evidence | Live? | Size |
|----|---------|--------------|--------------|--------------------------|-------|------|
| W-06 | Editable keybindings | `web/src/components/KeybindingsSettings.tsx`, `web/src/keys/*` (`registry.ts`, `storage.ts`, `serialize.ts`, `useKeybindings.ts`, `dispatcher.ts`, `types.ts`), Settings → Shortcuts | Click a shortcut and record a new key combination; Backspace clears; conflict warnings; per-action reset and reset all to defaults; bindings persisted in `localStorage` | Native `dialogs.rs` Shortcuts page is explicitly read-only (`"Read-only for now; shortcuts use the web app's default bindings."`), showing the shared action table labels/bindings | Live | M |
| W-07 | Settings → General tab (server + local config) | `web/src/components/AppSettings.tsx` General tab, `web/src/api/settings.ts`, `web/src/hooks/useTerminalOrientation.ts` | Form saving Agent harness, Worktrees directory (with lock/resolved hint), Sign commits to server config; local "Terminal position" right/bottom select (stored locally; no current consumer outside Settings) | Native Settings tabs are SERVER (URL connect), DIRECTOR, TERMINAL, APPEARANCE, SHORTCUTS. Native has no General settings form for harness/worktrees/sign-commits or terminal position | Live | M |
| W-08 | Settings → Boards tab | `web/src/components/settings/BoardsSettings.tsx`, wired in `AppSettings.tsx` | Board list with New board, Archived, and Settings actions per board; entry point to `BoardSettings` and `ArchivedDrawer` | Native has no Settings → Boards tab or board-action list; new board is via the `B` shortcut modal and there is no board edit/archive-list UI | Live | S |
| W-09 | Appearance theme mode + high contrast + different accent set | `web/src/components/AppSettings.tsx` Appearance, `web/src/hooks/useThemeMode.ts`, `useContrast.ts`, `useAccent.ts`, `web/src/index.css` (`data-theme`, `data-contrast`, accent variables) | System/Light/Dark theme toggle, High contrast checkbox, light/dark CSS themes, 9 accents: red/orange/amber/green/teal/blue/indigo/purple/pink (`blue` default) | Native Appearance is dark-only (no system/light/high-contrast controls) and has six presets: sky default, red, orange, amber, green, violet (`native/linux/src/theme.rs`, `dialogs.rs`) | Live | M |
| W-10 | Terminal custom background color picker | `web/src/components/settings/TerminalSettings.tsx` ("Background color"), `web/src/terminalStyle.ts` (`background`), `web/src/hooks/useTerminalPrefs.ts` | Arbitrary `#rrggbb` background color picker, enabled when `Use the terminal's background` is on, persisted in `localStorage` and applied to terminals | Native `terminal_prefs.rs` derives background from the chosen source and only offers the `Use the terminal's background` switch; no independent background color picker (native has a source selector web lacks) | Live | S |
| W-11 | Director settings extras: auto-compact tokens field + "Attach from a shell" row | `web/src/components/settings/DirectorSettings.tsx` (`AutocompactField`, `Row title="Attach from a shell"` with copyable command) | Numeric Context limit (auto-compact tokens) with helper text; displays and copies the shell attach command | Native `director_prefs.rs` has board/driver/worker harness, permissions/operator, brief, workers/jobs, pause — no autocompact token field and no attach-from-shell command row | Live | S |
| W-12 | Settings footer server version | `web/src/components/AppSettings.tsx` footer (`versionQ`, `api.getVersion`) | Footer bar showing server version string from `/api/version` | Native Settings overlay has no footer version display (native shows the API mismatch banner only) | Live | S |

### 1.3 Boards, tickets, and creation flows

| ID | Surface | Web location | What web has | Native status / evidence | Live? | Size |
|----|---------|--------------|--------------|--------------------------|-------|------|
| W-13 | BoardSettings modal (general/director/git/env/danger) | `web/src/components/BoardSettings.tsx`, `web/src/hooks/useBoardForm.ts`, `web/src/components/settings/BoardSettings` wiring in `App.tsx` | Edit board name, mount path, repository path, project directory, base branch, worktree root, branch prefix, git author name/email; Director tab; write-only per-board environment variables editor (list keys/add/delete); Delete board with confirmation and consequence text | Native has no board edit/settings modal, env-var editor, or delete-board UI (`api` usage is read/create/archive only) | Live | M |
| W-14 | Archived tickets drawer | `web/src/components/ArchivedDrawer.tsx`, opened from Settings → Boards | Lists archived tickets with archived timestamps; Restore/unarchive action; Delete single archived ticket confirmation; Delete all archived confirmation; success toasts | Native only has archive ticket (bare `A` shortcut → `archive_ticket`); no archived-ticket list, unarchive, or delete UI | Live | M |
| W-15 | New ticket: board + column selectors | `web/src/components/NewTicketModal.tsx` | Title input plus Board `<select>` and Column `<select>` (defaults first non-Untriaged column; dynamically reloads the selected board's columns) | Native `modals.rs` New ticket form has only TITLE and auto-selects the default board/column (first non-Untriaged) | Live | S |
| W-16 | Visible "New ticket" buttons in Studio | `web/src/components/studio/StudioBoard.tsx`, `web/src/components/StudioOverview.tsx`, `web/src/components/Studio.tsx` (`onNewTicket`), `web/src/components/PhoneTickets.tsx` | Explicit New ticket button in board view header and sidebar/overview, plus phone ticket list | Native opens New ticket only from the `N` shortcut (`modals.rs` doc: form used by new-ticket/new-board shortcuts); no visible New ticket button in board/overview | Live | S |

### 1.4 Ticket Info, stills, director inbox, tasks, diff

| ID | Surface | Web location | What web has | Native status / evidence | Live? | Size |
|----|---------|--------------|--------------|--------------------------|-------|------|
| W-17 | Info: editable Markdown description + copy + rich GFM rendering | `web/src/components/InfoPanel.tsx` `DescriptionSection` (`api.updateTicket`, textarea edit/autosize, Cmd/Ctrl+Enter save, Esc cancel, copy button, `ReactMarkdown` + `remarkGfm` with `MARKDOWN_COMPONENTS`) | Description is rendered as GFM Markdown, has an edit icon/save path that PATCHes the ticket body, and a copy-description button | Native `ticket/render.rs` shows DESCRIPTION as a read-only plain `gtk4::Label` (`text_str`); no edit, copy, or Markdown rendering | Live | S |
| W-18 | Info: Session metadata section | `web/src/components/InfoPanel.tsx` `Section title="Session"` | Session ID, copyable Claude session ID, Started/Stopped times, status with cleanup note (`worktree_cleaned_at`), session liveness styling | Native Info has stills, STATUS, WHAT CHANGED, DESCRIPTION, REPORTED BY, LABELS; no Session metadata section | Live | S |
| W-19 | Info: Workspace section with branch repoint + worktree copy | `web/src/components/InfoPanel.tsx` `Section title="Workspace"`, `BranchRow`, `api.repointSessionBranch` | Shows tracked branch with edit/re-point (PATCHes `sessions.branch_name` and clears PR cache) and copyable worktree path | Native Info has no Workspace/Branch/Worktree section and no branch re-point UI | Live | S |
| W-20 | Info: Pull request details section | `web/src/components/InfoPanel.tsx` `PRSection`, `ReviewValue`, `ChecksValue`, `CopyPRLink`, `api.prDetail` | PR number/title/state link, review decision badge, checks pass/fail/pending summary with failing names, polling while running, "copy link for Slack" with PR stats | Native Info has no PR section; native `api` has a `pr_detail` client method but no UI uses it for ticket Info | Live | M |
| W-21 | Info: Ports section with forwarded links | `web/src/components/InfoPanel.tsx` `Section title="Ports"`, `web/src/forwardedPort.ts`, `api.listPorts` | Lists forwarded container→host ports with clickable forwarded-port URLs, polled while session is live | Native Info has no Ports/forwarded-links section | Live | S |
| W-22 | Stills extras: pin notes, answer-by-click, inline "Tune it" lab | `web/src/components/StillsSection.tsx` (`draftPin`/`addFileNote`, pinned notes list, click still → `answerQuestion` when `asking`, `InlineTuneLab`/`runLab` with lab params, A/B toggle/notes), `InfoPanel.tsx` passing `asking`/`labs`/`initialLabOpen` | Click still to pin a coordinate note (adds file note, shows pinned notes); when ticket is waiting (`asking`) clicking the still answers the question; "Tune it" opens inline lab form with params and runs `runLab` | Native `ticket/render.rs` Info stills only show the still image(s) with A/B toggle (`still_toggle`, "A is the earlier still, B the latest") and notes are only the latest WHAT CHANGED; no pin notes, click-to-answer, or inline lab | Live | M |
| W-23 | Director WaitingOnYou extras: Later defer + Tune in lab link | `web/src/components/studio/WaitingOnYou.tsx` (`onDefer`/`deferred`, "Later" button, `hasLabs` + "Tune in lab" button → `onFocusTicket(..., { openLab: true })`), `DirectorBody.tsx`, `Studio.tsx` (`hasLabs`, `openLab`) | Each open question can be deferred ("Later") in local state; when the ticket has stills and the board has labs, shows "Tune in lab" to open the ticket Info with the lab open | Native `director/view.rs` renders title link, question, option buttons with "(Recommended)", and free-text answer form only — no Later/defer and no Tune-in-lab link | Live | S |
| W-24 | Tasks panel extras: detected tasks, run controls, live output, port links | `web/src/components/TasksPanel.tsx` (`runTask`, `startTaskRun`, `stopTaskRun`, detected `.vscode/tasks.json`/`launch.json` task list, forwarded port links, `EventSource("/api/task-runs/{id}/output")` live output, hide/output, copy output, stop running run, richer Runs rows with meta/tone) | Shows Jobs + Runs with per-run output/stop/copy controls; lists detected editor tasks with run buttons and forwarded-port links; live-streams task output | Native Tasks tab (`ticket/render.rs` `render_ticket_tasks`, `build_task_rows`) is a read-only flat row list (title + state/duration) for jobs, task runs, and PR checks with empty/loading/error cards; no detected tasks, no run/stop/copy, no output stream, no port links | Live | M |
| W-25 | Diff tab review layer | `web/src/components/DiffPanel.tsx`, `DiffReview.tsx`, `DiffStack.tsx`, `DiffFileTree.tsx`, `FileBlob.tsx`, `InlineCommentBox.tsx`, `diffPanelShared.ts` | Shiki syntax highlighting; collapsible file-tree sidebar with scroll-spy active file and copy-review count; "View file" whole-file blob view; GitHub-style "Viewed" checkbox persisted per session with auto-unmark on change and body collapse; expandable collapsed-context separators; inline review comments anchored by gutter click/drag range, create/edit/delete, persisted per-session in localStorage, and Copy review as a plaintext block; binary/metadata notice and loading/error blob states | Native Diff tab (`ticket/render.rs` `render_ticket_diff`, `ticket/build.rs` `build_diff_file_code`) renders each file's path and +/- counts over a single read-only colored unified diff text view; no sidebar/tree, syntax highlighting, blob view, Viewed state, context expansion, comments, or copy-review | Live | L |

### 1.5 Unreachable legacy web code (not currently live surfaces)

These components/branches exist in the web source but are not reachable from the
current app shell. They are recorded because strict web↔native code parity also
requires removing or retiring dead web-only UI, and because the branch-local
source can otherwise look like a live feature difference.

| ID | Surface | Web location | What web has | Native status / evidence | Live? | Size |
|----|---------|--------------|--------------|--------------------------|-------|------|
| W-26 | Legacy non-Studio `SessionView` header/actions | `web/src/components/SessionView.tsx` (`studioMode = false` branch), `web/src/components/session/SessionHeader.tsx` (non-studio branch), `useSessionMutations.ts`, `useSessionTabs.ts` (legacy tab persistence), `SessionTabPanels.tsx` legacy branches, `TAB_ORDER`/`loadInitialTab`/`writeSessionTab` in `sessionTabs.ts` | When `studioMode` is false: full header action row (create session, start, stop, restart container, sync with strategy menu, merge with strategy menu, archive, done), PR number/state chip, compact/ghost responsive title measurement, "Start the session" legacy idle banners, and per-session tab persistence; `useSessionMutations` also wires stop/restart/sync/merge/done/create handlers and a Start error banner. **Only caller of `SessionView` is `TicketView.tsx`, which always passes `studioMode`**, so none of this is reachable in the current app. In Studio, only idle **Start Session** (`StudioIdleState`) and the `A` archive shortcut are live (matching native's idle Start Session and archive shortcut). | Native has no header action row, PR chip, stop/restart/sync/merge/done controls, or legacy tab persistence; header is close/expand only, idle pane has Start Session only, archive is shortcut-only | Unreachable | M |
| W-27 | Plans tab/sidebar panel (`PlansPanel`) | `web/src/components/PlansPanel.tsx`, `web/src/components/session/sessionTabs.ts` (`TAB_ORDER` includes `"plans"`, `loadInitialTab`), `useSessionTabs.ts` (plans query explicitly `enabled: !studioMode`, `hasPlans = !studioMode && ...`), `SessionTabBar.tsx`/`SessionTabPanels.tsx` `"plans"` branches | Reads session plan `.md` files (`listSessionPlans`/`getSessionPlan`), shows collapsible Plans sidebar list and Markdown plan content, persisted sidebar collapsed state. Comment in `useSessionTabs.ts`: "Studio has no Plans tab." Because `Studio` always uses `studioMode`, the Plans tab is never rendered in the current app. | Native ticket tabs are AGENT/TERMINAL/DIFF/TASKS/INFO only; no plans tab, plans API usage, or plans sidebar | Unreachable | S |

---

## 2. Removal tickets (web → native 1:1 parity)

Tickets are written so each can become an issue/PR. Acceptance assumes existing
frontend tests/typecheck/lint and docs references are updated in the
implementing change. These are proposals only; no source was modified.

### R-01 — Remove phone layout and mobile-only screens (W-01)

**Scope:** `web/src/App.tsx`, `web/src/components/PhoneApp.tsx`, `PhoneStudio.tsx`,
`PhoneTickets.tsx`, and phone-only deep-link handling in `push.ts` (covered with
R-02) and `TicketView.tsx` phone comment.
**Change:** Remove the `isMobile` media-query branch and always render the
desktop TopBar/Studio shell. Delete phone components and phone-only helpers they
alone use. Remove phone-specific notification deep-link routing.
**Acceptance:** Narrow viewports still render the desktop shell (no PhoneApp
home/tickets screens or 639px switch); no imports of Phone* components remain.

### R-02 — Remove Web Push, service worker, and PWA install surface (W-02, W-03)

**Scope:** `web/src/components/NotificationSettings.tsx`, `web/src/push.ts`,
`web/src/api/push.ts` (and client exports), `web/public/sw.js`,
`web/public/manifest.webmanifest` and manifest/service-worker links in
`web/index.html`, `installPush()` in `web/src/main.tsx`, Settings →
Notifications tab and props in `AppSettings.tsx`, notification deep-link
handling in `PhoneApp.tsx`/`Studio.tsx` if left, and push icon assets if only
used by the manifest/SW.
**Change:** Remove push subscription UI/events/test push, the service worker
registration and click/deep-link flow, and the PWA manifest/standalone install
surface. Keep server push endpoints untouched (this is a web-client removal).
**Acceptance:** No `/api/push/*` calls, no service worker registration, no
Notifications settings tab, no standalone manifest link; settings tabs contain no
notification/push section.

### R-03 — Remove DevToolbar overlay and Developer settings tab (W-04)

**Scope:** `web/src/components/devToolbar/*`, `web/src/hooks/useDevToolbarEnabled.ts`,
App mount in `web/src/App.tsx`, Settings → Developer branch in
`web/src/components/AppSettings.tsx`, related CSS/tests/preferences.
**Change:** Delete the metrics overlay and its preferences/persistence, remove
the Developer tab and overlay mount. Ignore/rely on no server
`dev_toolbar.enabled` flag in the web client.
**Acceptance:** No toolbar renders regardless of server setting; Settings has
no Developer tab; FPS/heap/DOM/SSE/fetching metrics code is gone.

### R-04 — Replace editable keybindings with native read-only Shortcuts (W-06)

**Scope:** `web/src/components/KeybindingsSettings.tsx`, `web/src/keys/*`
(`storage.ts`, `serialize.ts`, `useKeybindings.ts` capture/reset paths; keep the
default registry/dispatcher needed by the app), `web/src/components/AppSettings.tsx`
Shortcuts tab.
**Change:** Show the shared default shortcut table read-only like native
`dialogs.rs` (action label + default binding), and remove recording, clearing,
conflict state, per-action reset/reset-all, and localStorage overrides. Defaults
remain the same as native. Add the native explanatory note ("Read-only...")
wording adapted to web defaults.
**Acceptance:** Shortcuts cannot be remapped or cleared; no `localStorage`
keybinding override is read/written; displayed bindings match the shared default
table.

### R-05 — Trim Settings to native tabs and remove General/Boards/Developer/footer extras (W-07, W-08, W-12)

**Scope:** `web/src/components/AppSettings.tsx` tabs for `general`, `boards`,
`notifications`, `developer`, footer version query, props/callbacks for Boards
tab (`onNewBoard`/`onOpenBoardSettings`/`onOpenArchived` if only used there),
`web/src/hooks/useTerminalOrientation.ts` if unused afterward, server settings
queries/mutations (`getSettings`/`updateSettings`/`listHarnesses` usage from
this component).
**Change:** Remove General (harness/worktrees/sign-commits/terminal position),
Boards, Notifications (also R-02), and Developer (also R-03) tabs, and the
footer version bar. Keep tabs that correspond to native: Director, Terminal,
Appearance, Shortcuts. (A web Server-URL tab is native-only and not part of this
removal.)
**Acceptance:** Settings renders only the native-parity sections; no server
settings form/footer version; opening Settings defaults to an existing retained
tab.

### R-06 — Align Appearance to native dark-only + six accents (W-09)

**Scope:** `web/src/components/AppSettings.tsx` Appearance,
`web/src/hooks/useThemeMode.ts`, `useContrast.ts`, `useAccent.ts`, `web/src/index.css`,
`web/src/components/AppSettings.tsx` `ThemeModeToggle`/`AccentSwatches`.
**Change:** Remove System/Light/Dark theme toggle and High contrast control plus
light/high-contrast CSS paths. Reduce accent presets to native's six
(`sky` default, `red`, `orange`, `amber`, `green`, `violet`) with matching names
and default; migrate/ignore old stored values.
**Acceptance:** Appearance settings show only accent swatches; web renders the
dark Studio palette; no system/light/high-contrast UI or persisted theme keys
consumed; accent list/labels match `native/linux/src/theme.rs`.

### R-07 — Remove custom terminal background color picker (W-10)

**Scope:** `web/src/components/settings/TerminalSettings.tsx` Background color
row, `web/src/terminalStyle.ts` (`background` field/parse), `useTerminalPrefs.ts`
consumers, tests.
**Change:** Remove the arbitrary background color picker and stored
`background` value. Retain native-parity controls: text color + reset, font
family, font size, `Use the terminal's background` checkbox (native derives the
background from its source; web has no source selector). Ensure terminals fall
back to Studio/terminal theme background when the toggle is on.
**Acceptance:** Terminal settings no longer show Background color; enabling
`Use the terminal's background` uses the existing theme/default background
only; no `background` pref read/written.

### R-08 — Remove Director settings autocompact and attach-command extras (W-11)

**Scope:** `web/src/components/settings/DirectorSettings.tsx`
(`AutocompactField`, `Row title="Attach from a shell"` and attach command
copy/copied state), related payload fields/tests.
**Change:** Remove the Context limit (auto-compact tokens) field and the
"Attach from a shell" command/copy row. Keep director driver/workers,
permissions/operator, brief, workers/jobs, pause matching native.
**Acceptance:** Director settings has no autocompact field and no shell attach
command row; no `autocompact_tokens` patch sent from this UI; remaining controls
match `native/linux/src/ui/director_prefs.rs`.

### R-09 — Remove BoardSettings modal and Boards-tab board-action wiring (W-13, W-08)

**Scope:** `web/src/components/BoardSettings.tsx`,
`web/src/components/settings/BoardsSettings.tsx` (if not already removed by
R-05), `web/src/hooks/useBoardForm.ts`, App state/modals in `web/src/App.tsx`,
tests.
**Change:** Remove the BoardSettings modal (general/director/git/env/danger
tabs, env var editor, delete board confirm) and board-settings/archived entry
buttons from Settings. Boards creation remains via the shared New board modal
opened by the shortcuted flow, with the existing NAME/REPO/PROJECT fields.
**Acceptance:** No board edit/env/delete UI is reachable; no board settings
PATCH/delete/env API calls from the web; new board creation still works with
native-parity fields.

### R-10 — Remove Archived tickets drawer actions (W-14)

**Scope:** `web/src/components/ArchivedDrawer.tsx`, App modal/state wiring in
`web/src/App.tsx`, API client unarchive/delete-all usage if unused by other UI.
**Change:** Remove archived-ticket list/unarchive/delete/delete-all drawer.
Keep the ticket archive action and shortcut (`A`), matching native.
**Acceptance:** No UI to view/unarchive/delete archived tickets; archiving a
ticket still works; backend endpoints remain untouched.

### R-11 — Make New ticket title-only and remove visible New ticket buttons (W-15, W-16)

**Scope:** `web/src/components/NewTicketModal.tsx`,
`web/src/components/studio/StudioBoard.tsx`,
`web/src/components/StudioOverview.tsx`, `web/src/components/Studio.tsx`
(`onNewTicket` wiring), `web/src/components/PhoneTickets.tsx` (deleted by R-01),
related tests/helpers (`userDefaultColumn` if only selector uses).
**Change:** Reduce the modal to a TITLE field (Submit disabled on empty) and
auto-select the target board/column the same way native `modals.rs` does
(default board/context and first non-Untriaged column, falling back to first
column). Remove board/column `<select>` elements and their structure fetch.
Remove visible New ticket buttons from board/overview headers; keep the `N` /
`ticket.create` shortcut opening the modal and targeting the active context
board.
**Acceptance:** New ticket modal has only the title input and creates the
ticket in the native-equivalent default board/column; no New ticket button in
Studio board/sidebar; shortcut still works.

### R-12 — Info: read-only plain description (remove edit, copy, Markdown rendering) (W-17)

**Scope:** `web/src/components/InfoPanel.tsx` `DescriptionSection`, markdown
component usage for description, `api.updateTicket` usage if no longer used
elsewhere, tests.
**Change:** Render the description as read-only plain text (wrapping/selectable),
remove the edit icon/textarea/save mutation and copy-description button, and
remove GFM/Markdown rendering from this section. Keep native-parity layout
(stills, status, latest notes, description, reporter, labels).
**Acceptance:** No edit/copy controls for description; description cannot be
PATCHed from web Info; rendered as plain read-only text matching native.

### R-13 — Info: remove Session, Workspace, Pull request, and Ports sections (W-18, W-19, W-20, W-21)

**Scope:** `web/src/components/InfoPanel.tsx` (`Session` section, `Workspace`/
`BranchRow`, `PRSection`/`ReviewValue`/`ChecksValue`/`CopyPRLink`, `Ports`
section, supporting `useQuery`/`useMutation` and copy/branch helpers),
`web/src/forwardedPort.ts` if only used here, API client usage
(`prDetail`/`repointSessionBranch`/`listPorts` if only used here) and tests.
**Change:** Remove these four sections and their queries/polling/actions
(including PR Slack-link copy, review/checks display, branch re-point,
worktree copy, forwarded port links). Keep the native Info essentials: A/B
stills, status, what changed, description, reporter, labels.
**Acceptance:** Info tab shows only native-parity sections; no requests to PR
detail/ports/branch repoint; labels/reporter editing still work; stills remain.

### R-14 — Stills: remove pin notes, click-to-answer, and inline Tune-it lab (W-22)

**Scope:** `web/src/components/StillsSection.tsx`,
`web/src/components/InfoPanel.tsx` props (`asking`, `labs`, `initialLabOpen` if
only used for stills/lab), `Studio.tsx`/`TicketView.tsx` plumbing for
`requestedTab.openLab` (coordinate with R-15), tests.
**Change:** Keep only the native-parity A/B still display/toggle and labels
("A is the earlier still, B the latest", empty state). Remove coordinate pin
draft/add-note/pinned-notes list, the `asking` click-to-answer mutation, and
the `InlineTuneLab` parameter form/runLab action. Labs remain available on the
top-level Labs tab.
**Acceptance:** Clicking a still no longer adds a note or answers a question;
Info stills show A/B toggle and images only; no `addFileNote`/`answerQuestion`/
`runLab` calls from stills; Info props simplified.

### R-15 — WaitingOnYou: remove Later defer and Tune-in-lab link (W-23)

**Scope:** `web/src/components/studio/WaitingOnYou.tsx`,
`web/src/components/studio/DirectorBody.tsx`,
`web/src/components/Studio.tsx` (`hasLabs` prop query if only used for this),
tests.
**Change:** Keep native-parity question cards: title link opens ticket Info,
option buttons with "(Recommended)" styling, free-text answer form. Remove the
"Later" defer button and local deferred list, and remove the stills/labs
"Tune in lab" button and `openLab` request plumbing if unused after R-14.
**Acceptance:** No Later/defer state or Tune-in-lab button; questions cannot be
hidden until page reload; answering and recommended options still work.

### R-16 — Tasks: reduce to native read-only flat row list (W-24)

**Scope:** `web/src/components/TasksPanel.tsx`, `web/src/api/jobs.ts` web-only
run/start/stop methods if unused elsewhere, `Studio.tsx`/`TicketView.tsx`
plumbing if needed, tests.
**Change:** Render jobs/task runs/PR checks as a simple read-only row list
(title + state tone + duration/meta) matching native `build_task_rows` output,
with loading/error/empty states equivalent to native cards. Remove detected
`.vscode/tasks.json`/`launch.json` tasks and port links, the Run buttons,
task-run start/stop mutations, output `EventSource` streaming, hide/output
toggle, and copy-output control.
**Acceptance:** Tasks tab is read-only; no run/stop/copy/output requests or
EventSource; rows match native row content; no detected-tasks UI or port links;
empty/loading/error states remain.

### R-17 — Diff: replace review layer with native-style per-file unified diff (W-25)

**Scope:** `web/src/components/DiffPanel.tsx`, `session/diffPanel.ts`, remove
`DiffReview.tsx`, `DiffStack.tsx`, `DiffFileTree.tsx`, `FileBlob.tsx`,
`InlineCommentBox.tsx`, reduce `diffPanelShared.ts` as needed; remove Shiki /
`@pierre/diffs` integration and review-comment/viewed localStorage helpers;
update `web/src/index.css` diff styles, dependencies/locks, and tests.
**Change:** Render each changed file as a file path + `+additions`/`-deletions`
header over a colored unified diff (hunk/add/delete/context/meta lines), with a
"no diff yet"/loading/error empty state and base label if needed, matching
native `render_ticket_diff`/`build_diff_file_code`. Remove file-tree sidebar
and collapse/scroll-spy, syntax highlighting, full-file "View file" blob
fetch/render, "Viewed" persistence/auto-unmark/collapse, collapsed-context
expand separators, inline review comments (create/edit/delete/persist), and
"Copy review".
**Acceptance:** Diff tab shows per-file headers and colored unified diff only;
no Shiki import or blob fetch; no sidebar/tree, viewed state, context-expand
controls, or comment/review UI/localStorage; no `Copy review`; loading/no-diff/
error cards remain; dependencies dead-code removed or noted.

### R-18 — Delete unreachable legacy non-Studio SessionView and PlansPanel code (W-26, W-27)

**Scope:** `web/src/components/SessionView.tsx`, `session/SessionHeader.tsx`,
`session/SessionTabBar.tsx`, `session/SessionTabPanels.tsx`,
`session/sessionTabs.ts`, `session/useSessionTabs.ts`,
`session/useSessionMutations.ts`, `web/src/components/PlansPanel.tsx`,
`web/src/storage.ts` (session tab helpers if only used by legacy path),
`web/src/components/StudioIdleState.tsx` usage, tests.
**Change:** Since `TicketView` always uses Studio mode, remove the dead
non-Studio branches rather than keeping dual behavior: remove the
`studioMode` prop branching where it produces unreachable UI; delete the legacy
header action row/PR chip/compact ghost measurement and old "start session"
banner; remove dead create-session/stop/restart/sync/merge/done mutation
handlers and strategy menu UI not used by Studio; delete `PlansPanel`, the
`plans` tab/order/query/sidebar branches, and legacy per-session tab
persistence/`TAB_ORDER` machinery not used by Studio. Keep live behaviors:
Studio ticket header (meta + title + close/expand), Agent/Terminal/Diff/Tasks/
Info tabs, idle **Start Session**, `A` archive shortcut, and tab-next/prev
shortcuts where retained by native parity.
**Acceptance:** No unreachable `studioMode=false` or Plans code remains; `Plans`
never appears in tab order or queries; Studio ticket header has only close/
expand (no action row/PR chip); idle Start Session and archive shortcut still
work; typecheck and tests updated.

### R-19 — Remove web-only app-shell error reporting fallback (W-05) — optional/app-shell

**Scope:** `web/src/components/ErrorBoundary.tsx`,
`web/src/instrumentation/runtimeReport.ts`, `web/src/main.tsx` reporting
wiring, `postError` calls, tests.
**Change:** If strict 1:1 includes app-shell diagnostics, remove the
"Something went wrong" fallback UI and automatic window/React-query/long-task
error reporting from the web client. **Note:** this is not a Studio visual
surface and the backend may intentionally ingest web runtime errors; confirm
before removing if the server error-ingest feature is still desired.
**Acceptance:** Web has no ErrorBoundary fallback screen and no automatic
runtime-error POSTs; if this ticket is deferred, record it as an explicit
accepted divergence.

---

## 3. Suggested sequencing

1. **Isolated deletions first:** R-01 phone, R-02 push/PWA, R-03 dev toolbar,
   R-10 archived drawer, R-18 dead legacy code/Plans.
2. **Settings alignment:** R-04 keybindings, R-05 tabs/footer, R-06 appearance,
   R-07 terminal bg, R-08 director extras, R-09 board settings.
3. **Create flows:** R-11 new-ticket title-only/buttons.
4. **Ticket Info/stills/inbox:** R-12 description, R-13 extra sections, R-14
   stills extras, R-15 inbox extras.
5. **Heaviest parity work last:** R-16 Tasks simplification and R-17 Diff
   review-layer replacement; these also remove the largest frontend
   dependencies and should include lockfile/nix hash updates where applicable.
6. Decide R-19 explicitly as either removal or documented accepted divergence.

## 4. Explicitly not listed as removals

- **Native-only features** in the section above (Research, classic Insights,
  terminal source selector, server URL tab, native-only shortcut handling,
  native config persistence). Removing them from the web is a non-goal here;
  they are gaps to solve in the other direction if full bidirectional parity is
  ever required.
- **Shared behaviors that were verified as native parity:** Progress compare/
  wipe/zoom/delete/pairs/sidebar, Labs workspace, model-efficiency insights,
  board/overview/queue-chip/filter behavior, director dock driver/limits/pause/
  brief/waiting answers, ticket tabs Agent/Terminal/Diff/Tasks/Info core,
  stills A/B display, Info status/notes/reporter/labels, new-board fields,
  floating ticket drawer + drag persistence, and the idle Start Session flow.
