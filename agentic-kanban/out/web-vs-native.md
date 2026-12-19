# Web vs Native Linux — Web-Only Features Audit

**Date:** 2026-12-19
**Branch:** `kanban/agentic-kanban/audit-list-web-studio-features-the-native-app-does-not-have-read-only-report`
**Scope:** Compare `web/` (React/Vite) with `native/linux/` (Rust/GTK4), list every
feature or UI surface present in the web app that the native Linux client does not
have, list native-only surfaces for a later “web matches native” pass, record
layout/label differences, and propose worker-sized removal tickets so the web
client can be brought to 1:1 parity with native.
**Mode:** Read-only report. No source files were changed. No server endpoints are
proposed for removal; server-consumer checks are recorded per row.

## How this was produced

- Read the web app shell (`web/src/App.tsx`), Studio/Director/ticket/settings
  components, supporting hooks, API modules (`web/src/api/*.ts`), styles
  (`web/src/index.css`), and tests under `web/tests/`.
- Read the native Linux README (`native/linux/README.md`), GTK sources under
  `native/linux/src/ui/` (ticket, director `view.rs`/`build.rs`, overview/board,
  modals/form_modal, dialogs, `director_prefs.rs`, `usage_rings.rs`,
  terminal_prefs, insights, labs, progress, research),
  `native/linux/src/{ticket_view,protocol,theme,shortcuts,config,term_theme}.rs`,
  and `native/linux/src/api/`.
- Verified reachability in the web app. Two surfaces exist in source but are
  unreachable from the current `App.tsx` shell (`Studio` is the only caller of
  `SessionView`, and it always passes `studioMode`). They are listed separately
  and marked **unreachable**.
- Checked server route registrations in `internal/api/api.go`, handler
  implementations, Go client methods (`internal/client/*.go`), CLI callers
  (`cmd/server/*.go`), and native client methods
  (`native/linux/src/api/client/client_impl.rs`) before writing removal notes.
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
- **Director dock (core parity; not full parity):** DIRECTOR/TERMINAL tabs,
  driver chip harness switch/start/stop, workers/jobs limits, permissions,
  operator mode, pause everything, brief editor, fullscreen and hide/fold,
  waiting count, waiting question cards with options, recommended option,
  free-text answer, title opens the ticket. **Exception — W-28:** web adds a
  driver-chip `Board` / `Director board` selector (`withDirector`/`onChoose`,
  persisted `studio.director.board`); native has no chooser and auto-picks via
  `pick_director_board` (repo-root board else first) in
  `native/linux/src/protocol.rs`. **Native-only:** native staff terminal tabs
  and header usage rings are listed in §2.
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
  and `native/linux/src/ui/modals.rs`). New ticket is **not** parity: see W-15
  and W-16.
- **Settings pieces that match native:** Director driver/worker harness,
  permissions/operator, brief, workers/jobs, pause (native's Settings Director
  also displays the current director board name label in `director_prefs.rs`;
  web `DirectorSettings.tsx` lacks it — native-only §2); terminal text color,
  font family, font size, `Use the terminal's background`; accent swatches as
  a concept; read-only Shortcuts table (content differs because web bindings
  are editable and web `keys/registry.ts` has 10 matching actions vs native's
  14 — see W-06 and §2).

---

## 1. Web-only features and UI surfaces (required removal inventory)

Legend: **Live** = rendered by the current web app shell. **Unreachable** =
source exists in `web/src` but has no reachable caller in the current shell.
Severity is a removal-cost hint: **S** = small/local, **M** = one component +
wiring, **L** = cross-cutting or large subsystem. All removal notes assume the
Go server endpoints are kept unless a separate server-cleanup audit says
otherwise; `keep server endpoint` notes identify observed client/CLI/native/test
consumers.

### 1.1 App shell, phone, platform

| Web feature (live/size) | Web files/components | Native equivalent (file) or MISSING | Removal notes (API client methods, routes, tests, CSS it would orphan; Go server endpoint usage) |
|---|---|---|---|
| **W-01** Phone layout (`<=639px`), phone app screens, and mobile terminal keyboard code (Live, M) | `web/src/App.tsx` (`useMediaQuery("(max-width: 639px)")`, `isMobile`, `PhoneApp` branch, `useVisualViewportHeight()` import/call), `web/src/components/PhoneApp.tsx`, `PhoneStudio.tsx`, `PhoneTickets.tsx`, `web/src/hooks/useVisualViewportHeight.ts` (soft-keyboard `--app-height`), `web/src/terminalInput.ts` (`attachSoftKeyboardInput` Android/phone composition+beforeinput+keyCode 229 handling), `web/src/components/PtyTerminal.tsx` phone-keyboard integration (`attachSoftKeyboardInput` import/call/cleanup at lines 7, 178–180, 234; phone keyboard `autocapitalize`/`autocorrect`/`spellcheck` at lines 91–95; mobile-soft-keyboard resize/focus rationale at lines 124–126, 136–139), phone `--app-height` modal layout in `web/src/components/Modal.tsx:137–143`, phone-only deep-link handling in `push.ts` (R-02) and `TicketView.tsx` phone comment | **MISSING.** Native is a desktop GTK app only; no responsive/phone mode, separate phone home/ticket list, visual-viewport/soft-keyboard sizing, or mobile terminal composition input handlers. | Remove `isMobile` branch and always render desktop TopBar/Studio; delete Phone* components and helpers they alone use. Remove mobile terminal keyboard code: delete `web/src/terminalInput.ts`, remove `PtyTerminal.tsx`'s `attachSoftKeyboardInput` import/call/cleanup and phone-keyboard-only attributes/mobile-soft-keyboard adjustments/branches (keep desktop hardware-keyboard terminal input and ghostty `onData`), and remove `useVisualViewportHeight` import/call and hook. `PhoneStudio.tsx` is the only web caller of `api.sendDirector` (`POST /api/boards/{id}/director/send`), `api.directorLog` (`GET /api/boards/{id}/director/log`), `queryKeys.directorLog`, and `useAutoGrow`; after phone removal remove those web client methods/query key/hook/exports if no other web caller remains, but keep the server/CLI director send/log routes behavior untouched (CLI `cmd/server/director_cli.go` uses `SendDirector`). No phone-specific API endpoint; depends on push/deep-link code removed in R-02. Tests: delete `web/tests/e2e/mobile-install.spec.ts`, `mobile-keyboard.spec.ts`, `overview-mobile.spec.ts`, `pages/PhonePage.ts`, `pages/SoftKeyboard.ts`, and phone-composer case in `director-pane.spec.ts` (`"the phone composer..."`); update `pages/StudioPage.ts`/`AppSettingsPage.ts` only if phone helpers remain imported; keep terminal typing tests (e.g. desktop terminal PTY cases) passing without soft-keyboard shims. CSS orphans: `web/src/index.css` `#root` visual-viewport `height: var(--app-height, 100%)` and `env(safe-area-inset-*)` padding rules (lines ~261–273); update `Modal.tsx` off `--app-height` to normal viewport height so dialogs still size correctly after the variable is removed; phone layout otherwise uses Tailwind utilities. Server: no phone-specific endpoint. |
| **W-02** Web Push notifications (Live, M) | `web/src/components/NotificationSettings.tsx`, `web/src/push.ts`, `web/src/api/push.ts`, `web/public/sw.js`, Settings → Notifications tab in `AppSettings.tsx`, `installPush()` in `web/src/main.tsx` | **MISSING.** Native GTK client has no Web Push/VAPID subscription UI, service worker, or Notification settings tab. | Remove Notification settings tab/props and `NotificationSettings`; delete `api/push.ts` client methods `getVapidKey` (`GET /api/push/vapid-key`), `putPushSubscription` (`PUT /api/push/subscription`), `deletePushSubscription` (`DELETE /api/push/subscription`), and `testPush` (`POST /api/push/test`) and remove client exports; remove `installPush()` and service-worker registration, notification click/deep-link routing, stale-subscription renewal logic. Tests: `mobile-install.spec.ts` (settings per-device notifications, notification link opens ticket), `AppSettingsPage.ts` `notifications` locators/groups; update `settings-director.spec.ts` if it opens Settings tabs; remove push-related mocks in fixtures if only used there. CSS: none in `index.css` beyond generic components (Tailwind); no push icon assets if only manifest/SW use them. Server check: keep all `/api/push/*` routes (`internal/api/push.go`) and `internal/push` service/tests (`internal/api/push_test.go`); they are backend push infrastructure, not removed by this web-client ticket. |
| **W-03** PWA / installable standalone surface (Live, S) | `web/public/manifest.webmanifest`, `web/public/sw.js` (shared with W-02), `web/src/push.ts` (`display-mode: standalone`, iOS standalone check, `/?board=…&ticket=…` deep-link consumption), `web/index.html` manifest/SW metadata | **MISSING.** Native is not a PWA and has no manifest, service worker, standalone detection, or URL deep-link routing. | Remove manifest link/icons/meta and service-worker registration; delete `public/manifest.webmanifest` and `public/sw.js` once W-02 removes notifications; remove standalone/iOS checks and deep-link query consumption from `push.ts`/shell. No API client; no server consumer for manifest/SW. Tests: `mobile-install.spec.ts` manifest/icons/active service worker case and notification deep-link case; `pages/AppSettingsPage.ts` manifest/SW helpers if present. CSS: none specific; standalone/safe-area CSS covered in W-01. Server: none. |
| **W-04** DevToolbar overlay and Settings → Developer tab (Live, M) | `web/src/components/devToolbar/DevToolbar.tsx`, `metrics.ts`, `preferences.ts`, `web/src/hooks/useDevToolbarEnabled.ts`, App mount in `web/src/App.tsx`, Settings → Developer branch in `AppSettings.tsx` | **MISSING.** Native has no floating developer metrics overlay, FPS/heap/DOM/SSE/fetch overlay, or Developer settings tab. | Delete `components/devToolbar/*`, `useDevToolbarEnabled`, overlay mount, Developer tab branch (checkbox `Show developer toolbar` + copy), localStorage prefs via `makePreferenceHook` (`devToolbar` preferences blob), and status-prop plumbing used only by toolbar. API client: `useDevToolbarEnabled` calls `api.getConfig("effective")`; remove this web toggle usage only, keep `web/src/api/settings.ts` `getConfig` if other code uses config (otherwise trim client method carefully). Server check: keep `GET /api/config` and `PATCH /api/config` (used by `internal/client/config.go` and server config handling); keep `dev_toolbar.enabled` config key handling on server, web simply ignores it. Tests: no dedicated unit test found; run e2e/typecheck and remove any fixture references to `dev_toolbar`. CSS: none in `index.css` (Tailwind utility classes); localStorage key/prefs only. |
| **W-05** Global ErrorBoundary fallback + runtime error reporting (Live, S) | `web/src/components/ErrorBoundary.tsx`, `web/src/instrumentation/runtimeReport.ts`, `web/src/main.tsx` (`installRuntimeReporting`, `QueryCache`/`MutationCache` reporting, `postError`), `web/src/api/errors.ts` (`postError`) | **MISSING.** Native GTK has no “Something went wrong” HTML-style fallback or automatic web runtime/query/long-task error ingestion path. | Remove fallback screen (`Something went wrong`, Try again/Reload), window error/unhandled-rejection/long-task instrumentation, React Query/Mutation error reporting, and `postError` calls; delete instrumentation modules and API `errors.ts` client helper if unused. Route/API: `POST /api/errors` from `web/src/api/errors.ts`. Tests: no dedicated web unit test found; check `ws-reconnect`/other e2e for fallback assertions, and remove instrumentation setup from entry tests. CSS: none in `index.css` (utility classes). Server check: keep `POST /api/errors` and `internal/errreport` + `internal/api/errreport_*` / `errreport_test.go`; server error ingestion is intentionally backend-owned, and `UpdateTicket` used by errreport persists server-side. Treat R-19 as optional/accepted-divergence decision. |
### 1.2 Settings

| Web feature (live/size) | Web files/components | Native equivalent (file) or MISSING | Removal notes (API client methods, routes, tests, CSS it would orphan; Go server endpoint usage) |
|---|---|---|---|
| **W-06** Editable keybindings in Settings → Shortcuts (Live, M) | `web/src/components/KeybindingsSettings.tsx`, `web/src/keys/registry.ts`, `storage.ts`, `serialize.ts`, `useKeybindings.ts`, `dispatcher.ts`, `types.ts`, `web/src/components/AppSettings.tsx` Shortcuts tab | **MISSING read-write.** Native `native/linux/src/ui/dialogs.rs` Shortcuts page is explicitly read-only (`"Read-only for now; shortcuts use the web app's default bindings."`) and shows shared action labels/bindings. | Replace form with read-only table of shared defaults (action label + binding); remove recording capture, Backspace clear, conflict warnings, per-action reset/reset-all, localStorage override storage (`kanban.keybindings`), capture hooks, and any reset buttons. API: none (all client-side); server: none. Tests: search/remove editable-binding assertions; `web/tests/unit/settings.test.ts` doesn't test keybindings directly, but add/update a read-only Shortcuts test matching native labels; run e2e settings tab test updates from R-05. CSS: none in `index.css`; keep dispatcher/registry/formatter for app shortcuts (TopBar `formatBinding`, DirectorDock hints). |
| **W-07** Settings → General tab (server + local config) (Live, M) | `web/src/components/AppSettings.tsx` General tab, `web/src/api/settings.ts`, `web/src/hooks/useTerminalOrientation.ts` | **MISSING.** Native Settings tabs are SERVER, DIRECTOR, TERMINAL, APPEARANCE, SHORTCUTS; native has no General form for harness/worktrees/sign-commits or terminal position (native config is `native.toml`). | Remove General tab and form fields: Agent harness, Worktrees directory (lock/resolved hint), Terminal position, Sign commits, Save/Cancel form-row behavior exclusive to General, `useTerminalOrientation` hook/local storage key, and settings fetch/mutation usage in `AppSettings.tsx`. API client methods involved: `getSettings` (`GET /api/settings`), `updateSettings` (`PATCH /api/settings`), `listHarnesses` (`GET /api/harnesses`), `fsCheck` (`GET /api/fs/check?path=…`) if only General calls it; keep methods in `api/settings.ts` only if another component still uses them, otherwise remove client calls (not server routes). Server check: keep all routes/handlers. `GET /api/harnesses` is used by CLI `cmd/server/harness_select.go` via `internal/client.ListHarnesses`; `GET/PATCH /api/settings` and `/api/fs/check` are server configuration endpoints for other clients/CLI/tests and must remain. Tests: `web/tests/unit/settings.test.ts` covers director permissions/pause/terminal prefs, not General form; update e2e `settings-director.spec.ts` if tab order assumptions change; remove General-specific assertions from `AppSettingsPage.ts`. CSS: none in `index.css`. |
| **W-08** Settings → Boards tab (Live, S) | `web/src/components/settings/BoardsSettings.tsx`, wired in `AppSettings.tsx` (`boards`, `onNewBoard`, `onOpenBoardSettings`, `onOpenArchived` props) | **MISSING.** Native has no Settings → Boards tab or per-board action list; new board is via `B` shortcut modal and there is no board edit/archive-list UI. | Remove Boards tab, board list/New board/Archived/Settings action rows, and App callback props (`onNewBoard`, `onOpenBoardSettings`, `onOpenArchived`) if only used here; if New board modal is opened elsewhere by shortcut keep its trigger wiring. API: `BoardsSettings` itself uses board list; `deleteBoard`/`moveBoard` are removed with R-09, `listArchivedTickets` with R-10, `createBoard` remains for shared New board modal. Tests: `web/tests/e2e/settings-boards.spec.ts` (opens New board, Board settings, Archived from Settings) is removed/replaced by shortcut-based New board coverage if needed; update `pages/AppSettingsPage.ts` `boards` section and `settings-director.spec.ts`. CSS: none in `index.css`. Server check: keep `GET/POST /api/boards` and board update/delete/env/archived routes; CLI uses board create/update/delete/env/archive list (`cmd/server/cli_board.go`, `cli_env.go`, `ticket_picker.go` via `internal/client/boards.go`). |
| **W-09** Appearance theme mode + high contrast + different accent set (Live, M) | `web/src/App.tsx` (`useThemeMode()`/`useContrast()` imports at lines 32, 35 and calls at lines 69–70), `web/src/components/AppSettings.tsx` Appearance, `web/src/hooks/useThemeMode.ts`, `useContrast.ts`, `useAccent.ts` (`APPEARANCE_EVENT` imported from `useThemeMode.ts` at line 2), `web/src/index.css` (`data-theme`, `data-contrast`, accent variables) | **PARTIAL/MISSING.** Native `native/linux/src/theme.rs` + `dialogs.rs` is dark-only (no System/Light/high-contrast controls) and has six presets: Sky default, Red, Orange, Amber, Green, Violet. Web adds Light/Dark/System, High contrast, and nine presets (`red, orange, amber, green, teal, blue, indigo, purple, pink`; `blue` default) with `Red`…`Pink` labels. | Remove Theme mode toggle (`System`/`Light`/`Dark`) and High contrast checkbox; remove `useThemeMode`, `useContrast`, appearance event hooks, localStorage keys (`kanban.themeMode`, contrast), and light/high-contrast CSS paths. **Build-dependency cleanup required:** remove `useThemeMode`/`useContrast` imports and calls from `web/src/App.tsx:32,35,69–70` (keep `useAccent()` call at line 71); update `DiffPanel.tsx` imports/use of `useThemeMode`/`useContrast` for its Shiki theme/HC variant (coordinate with R-17: fixed dark or land R-17 first); for `APPEARANCE_EVENT`, preserve/move the event export (e.g. into a surviving appearance module/hook that remaining accent changes dispatch) and update `PtyTerminal.tsx` plus `web/src/hooks/useAccent.ts:2` imports to that module, so `useAccent.ts` still dispatches the event after `useThemeMode.ts` is removed. Update `web/index.html` inline boot script, which currently reads `kanban.themeMode`/`kanban.contrast` and defaults `kanban.accent` to `blue`, so it renders dark-only with no contrast key and defaults accent to `sky`. Reduce accents to native six (`sky` default with label `Sky`, `red`, `orange`, `amber`, `green`, `violet`) updating `useAccent.ts` + `ACCENT_LABELS`; migrate/ignore old stored values (`kanban.accent`). CSS orphans in `web/src/index.css`: `[data-theme="light"]` block and light accent overrides, `[data-theme="dark"][data-contrast="high"]`, `[data-theme="light"][data-contrast="high"]`, light/high-contrast harness color blocks, and accent blocks `teal`, `blue`, `indigo`, `purple`, `pink` (replace with `sky`/native six; keep harness accent rules only if used in dark). Tests: `web/tests/unit/settings.test.ts` “defaults to blue and accepts every known accent preset” must update to `sky` default/native six; check e2e settings tests for accent labels. Server: none. |
| **W-10** Terminal custom background color picker (Live, S) | `web/src/components/settings/TerminalSettings.tsx` (“Background color”), `web/src/terminalStyle.ts` (`background` parsing), `web/src/hooks/useTerminalPrefs.ts` | **MISSING.** Native `native/linux/src/ui/terminal_prefs.rs` derives background from selected source and only offers `Use the terminal's background`; no arbitrary background color picker (native has a source selector web lacks). | Remove Background color row/input and ENABLED logic tied to it; drop `background` from `TerminalPrefs` parse/serialize and `localStorage` key `kanban.terminal`; keep text color + Reset, font family, font size, `Use the terminal's background` with default/theme background fallback. API: none (local prefs only). Tests: `web/tests/unit/settings.test.ts` “background override applies only when turned on” and parse tests; `settings-director.spec.ts` terminal UI font test should still pass. CSS: none in `index.css` (inline color picker utilities). Server: none. |
| **W-11** Director settings extras: auto-compact tokens field + “Attach from a shell” row (Live, S) | `web/src/components/settings/DirectorSettings.tsx` (`AutocompactField`, `Row title="Attach from a shell"`, `attachCommand`, copy/copied state) | **MISSING.** Native `native/linux/src/ui/director_prefs.rs` has board/driver/worker harness, permissions/operator, brief, workers/jobs, pause — no autocompact token field and no attach-from-shell command row. | Remove `AutocompactField` UI and `autocompact_tokens` limit patch from this form; remove Attach row, copy button, `attachCommand` helper usage, and `useCopyFeedback` if only used there. API: continue using existing `setDirectorAgent` (`POST /api/boards/{id}/director/agent`) and `setDirectorLimits` (`PATCH /api/boards/{id}/director/limits`) for retained controls; do not remove `autocompact_tokens` server support if other clients use it. Tests: `web/tests/unit/settings.test.ts` `"attach command names the board"` remove; `settings-director.spec.ts` keep forbid/brief and terminal font tests. CSS: none in `index.css`. Server check: keep director routes (`internal/api` director handlers); native also uses `/api/boards/{id}/director/*`. |
| **W-12** Settings footer server version (Live, S) | `web/src/components/AppSettings.tsx` footer (`versionQ`, `api.getVersion`) | **MISSING.** Native Settings overlay has no footer version display (only the API mismatch banner). | Remove `<footer>` version query/string and `versionQ`; remove `getVersion` import/usage from AppSettings. API: `getVersion` (`GET /api/version`) stays in `api/settings.ts` only if used elsewhere; server route definitely kept for native `server_info` (`native/linux/src/api/client/client_impl.rs:39`) and API-version handling (`web/src/api/apiVersion.ts` uses fetch). Tests: no unit footer test; update `pages/AppSettingsPage.ts` if it asserts footer text; check `apiVersion.test.ts` remains about banner not footer. CSS: footer Tailwind classes removed with markup. Server: keep `/api/version`. |
### 1.3 Boards, tickets, and creation flows

| Web feature (live/size) | Web files/components | Native equivalent (file) or MISSING | Removal notes (API client methods, routes, tests, CSS it would orphan; Go server endpoint usage) |
|---|---|---|---|
| **W-13** BoardSettings modal (general/director/git/env/danger) (Live, M) | `web/src/components/BoardSettings.tsx`, `web/src/hooks/useBoardForm.ts`, wiring in `web/src/App.tsx` (`boardSettingsId`, `boardSettingsBoard`, `onOpenBoardSettings`, `onDeleted`) | **MISSING.** Native has no board edit/settings modal, env-var editor, or delete-board UI; native API usage is read/create/archive only. | Delete `BoardSettings`, `useBoardForm` if unused by `CreateBoardForm` (check shared-field usage; keep shared form state for New board), modal state/callbacks in App, and board settings buttons from Settings Boards (R-05/R-09). API client methods used: `updateBoard` (`PATCH /api/boards/{id}`), `deleteBoard` (`DELETE /api/boards/{id}`), `listBoardEnv` (`GET /api/boards/{id}/env`), and `patchBoardEnv` (`PATCH /api/boards/{id}/env`); remove web calls/client methods only when unused elsewhere. Separate cleanup: `moveBoard` (`PATCH /api/boards/{id}/move`) has **no web caller at all** (client export only), so remove that client export with R-09 while keeping the server route. Tests: `settings-boards.spec.ts` Board settings case, any `useBoardForm` unit tests, update `App.tsx`/`Studio` callbacks; no dedicated BoardSettings unit test found. CSS: none in `index.css` (Tailwind). Server check: **keep** all board endpoints. CLI consumes `UpdateBoard`, `DeleteBoard`, `ListBoardEnv`, `PatchBoardEnv` in `cmd/server/cli_board.go`/`cli_env.go`; `MoveBoard` route/handler stays server-side; board store/filesync also use updates. |
| **W-14** Archived tickets drawer (Live, M) | `web/src/components/ArchivedDrawer.tsx`, App state (`archivedBoardId`, `archivedBoard`, `onOpenArchived`) in `web/src/App.tsx` | **MISSING.** Native has only archive ticket (bare `A` shortcut → `archive_ticket`); no archived-ticket list, unarchive, or delete UI. | Delete drawer and App modal wiring; remove restore/unarchive/delete single/all actions, toasts, and archive action links from BoardsSettings if not already removed (R-09). API client methods involved: `listArchivedTickets` (`GET /api/boards/{id}/archived`), `unarchiveTicket` (`POST /api/tickets/{id}/unarchive`), `deleteTicket` (`DELETE /api/tickets/{id}`), `deleteAllArchived` (`DELETE /api/boards/{id}/archived`); remove client usage/exports if no other UI after R-18 (note legacy `deleteTicket` may also be referenced by mutation hook; coordinate). Keep `archiveTicket`/`archiveColumnTickets` server routes. Tests: `settings-boards.spec.ts` Archived tickets case, AppSettingsPage `boards` helper; add/keep archive shortcut test. CSS: none in `index.css`; drawer uses Tailwind/modal animation shared (`dialog-drawer-in` keep if other drawers/modals use it). Server check: **keep** archived/unarchive/delete/delete-all routes. CLI consumes `ListArchived` (`cmd/server/cli_board.go`/`ticket_picker.go`), `UnarchiveTicket`/`DeleteTicket` (`cmd/server/cli_ticket.go`, `cli_ticket_actions.go`); internal client `DeleteArchived`; server store/filesync/insights/ticket_view use archived queries. |
| **W-15** New ticket: board + column selectors (Live, S) | `web/src/components/NewTicketModal.tsx` (Board `<select>`, Column `<select>`, dynamic column reload) | **MISSING.** Native `native/linux/src/ui/modals.rs` New ticket form has only `TITLE` (placeholder `ticket title`, submit `Create`) and auto-selects target board (selected project filter/director board/first project) + first non-Untriaged column by position, falling back to first column. | Remove Board and Column `<select>` fields, their labels/options/state, and per-board column fetching used only to populate selectors; auto-target using native logic: active selected project/board, director board, or first project board; first non-Untriaged column by position else first column. Keep title input and disabled-on-empty validation. API client: `createTicket` (`POST /api/boards/{boardId}/tickets`) stays; `listBoards`/`boardState` remain app-wide. Tests: check e2e `pages/StudioPage.ts` New ticket helper and any test selecting board/column in modal; remove selector assertions, retain title-only creation. CSS: none in `index.css` beyond shared modal/FormField; native uses uppercase `TITLE` label styling if aligning labels in a later pass. Server: keep `POST /api/boards/{id}/tickets` (CLI/native/filesync use). |
| **W-16** Visible “New ticket” buttons in Studio (Live, S) | `web/src/components/studio/StudioBoard.tsx`, `web/src/components/StudioOverview.tsx`, `web/src/components/Studio.tsx` (`onNewTicket`), `web/src/components/PhoneTickets.tsx` (deleted by R-01) | **MISSING.** Native opens New ticket only from `N` shortcut (`modals.rs` doc: form used by new-ticket/new-board shortcuts); no visible New ticket button in board/overview. | Remove New ticket buttons and `onNewTicket` prop plumbing from Studio/StudioBoard/StudioOverview (and phone list via R-01); keep `ticket.create`/`N` shortcut opening the modal (R-11). Coordinate with W-30/R-22, which removes the full StudioBoard header strip that hosts the board button. API: none removed (`createTicket` kept). Tests: `web/tests/e2e/pages/StudioPage.ts` `newTicketButton`/New ticket locator, `overview-mobile.spec.ts` new ticket button case removed with R-01, check `studio-board.spec.ts` uses; update `studioShell.test.ts` only if it asserts button; keep shortcut/new-ticket modal tests by triggering shortcut. CSS: none in `index.css` (button Tailwind classes). Server: none. |
| **W-30** Web-only 40px `Board` header strip above merged board columns (Live, S) | `web/src/components/studio/StudioBoard.tsx:134–149` (first child of the board wrapper: `div.flex.h-10…` with uppercase `Board` label and right-aligned action area that renders the `New ticket` button when `onNewTicket` is passed, from W-16) | **MISSING.** Native `native/linux/src/ui/board.rs::build_board_view` (lines 160–190) builds the root `pane-board` box and appends only the horizontal `ScrolledWindow`/columns box; there is no header row, `Board` label, or header action area above the columns. | Remove the entire header row (`StudioBoard.tsx:134–149`) including its `Board` label and right-side action container; coordinate with W-16/R-11, which removes the `New ticket` button and `onNewTicket` prop plumbing (if this removal lands first, delete the then-empty action wrapper with the row). Keep the `<section aria-label="Board">` columns region and `No projects yet.` empty state. Removal ticket: R-22. API: none; CSS: Tailwind utilities only (`h-10`, `border-b`, `px-4`) removed with markup, no `index.css` rule; Server: none. Tests: `web/tests/e2e/pages/StudioPage.ts:43` targets the `region` named `Board`, so `boardView` locators keep working; check `studio-board.spec.ts`/`studioShell.test.ts` for `Board` header-label or header-button assertions and remove them; keep column/ticket assertions. |
### 1.4 Ticket Info, stills, director inbox, tasks, diff

| Web feature (live/size) | Web files/components | Native equivalent (file) or MISSING | Removal notes (API client methods, routes, tests, CSS it would orphan; Go server endpoint usage) |
|---|---|---|---|
| **W-17** Info: editable Markdown description + copy + rich GFM rendering (Live, S) | `web/src/components/InfoPanel.tsx` `DescriptionSection` (`api.updateTicket`, textarea autosize, Cmd/Ctrl+Enter save, Esc cancel, edit icon, copy button, `ReactMarkdown` + `remarkGfm` with `MARKDOWN_COMPONENTS`) | **MISSING.** Native `native/linux/src/ui/ticket/render.rs` shows `DESCRIPTION` as a read-only plain `gtk4::Label` (`body_text`); no edit, copy, or Markdown rendering. | Remove edit icon/textarea/save mutation, copy-description button, `DescriptionSection` edit state, and Markdown/GFM rendering; render plain wrapped/selectable read-only description matching native. API client: `updateTicket` (`PATCH /api/tickets/{id}`) is used here for editing; remove from InfoPanel (and remove client export only if no other web caller after R-13/R-18). Dependencies: `react-markdown` and `remark-gfm` become orphaned once `PlansPanel` is removed by R-18 (only `InfoPanel.tsx` + `PlansPanel.tsx` use them), and `web/src/components/markdownComponents.tsx` (`MARKDOWN_COMPONENTS`) is imported only by those two files so it becomes orphaned too; update `web/package.json`, lockfile, and Nix fixed hashes if applicable, and delete `markdownComponents.tsx` in whichever of R-12/R-18 lands last. Tests: update `web/tests/unit/ticketPane.test.ts` if it tests Info helpers, e2e `session-lifecycle.spec.ts` Info assertions, and any description-edit/markdown e2e; check fixtures for markdown description content. CSS: Tailwind prose/utility classes in component; no dedicated `index.css` markdown rules found. Server check: **keep** `PATCH /api/tickets/{id}`. CLI `cmd/server/cli_ticket.go`/`cli_ticket_actions.go` uses `UpdateTicket`, and server `internal/filesync`/`internal/errreport` call store update; native does not edit via API but server remains shared. |
| **W-18** Info: Session metadata section (Live, S) | `web/src/components/InfoPanel.tsx` `Section title="Session"` (Status, Session ID, Claude session, Started/Stopped times, cleanup note) | **MISSING.** Native Info has stills, STATUS, WHAT CHANGED, DESCRIPTION, REPORTED BY, LABELS; no Session metadata section. | Remove Session section markup/fields and their display helpers only used there; keep shared `statusText` / session-live helpers if used by STATUS/sidebar/agent. API: reads session data already supplied with ticket/session queries; no client method or server route removed. Tests: update `web/tests/unit/ticketPane.test.ts` `statusText`/Info helpers if they assert Session fields; e2e `session-lifecycle.spec.ts` Info section assertions; ensure Status/What changed/Description/Reported by/Labels remain covered. CSS: none in `index.css`; row/label Tailwind classes shared with other Info rows. Server: none. |
| **W-19** Info: Workspace section with branch repoint + worktree copy (Live, S) | `web/src/components/InfoPanel.tsx` `Section title="Workspace"`, `BranchRow`, copyable worktree path, `api.repointSessionBranch` | **MISSING.** Native Info has no Workspace/Branch/Worktree section and no branch re-point UI. | Remove Workspace section, Branch row/edit control, worktree copy row, related mutation/copy feedback/state, and helpers used only there. API client: `repointSessionBranch` (`PATCH /api/sessions/{id}/branch`) — no native client method found; remove web usage/client export if unused after removal. Tests: update `web/tests/unit/ticketPane.test.ts`/e2e `session-lifecycle.spec.ts` for Info sections; check no other component uses branch-row helpers. CSS: none in `index.css` (Tailwind rows). Server check: **keep** `PATCH /api/sessions/{id}/branch` route/handler (`internal/api/handlers_sessions.go`); no CLI/native client consumer found in Go client scan, so if server cleanup is ever desired it needs a separate audit, not this web ticket. |
| **W-20** Info: Pull request details section (Live, M) | `web/src/components/InfoPanel.tsx` `PRSection`, `ReviewValue`, `ChecksValue`, `CopyPRLink`, polling while checks run, `api.prDetail`/`queryKeys.prDetail` | **PARTIAL.** Native Info has no PR section; instead native **Tasks** includes PR checks via `native/linux/src/ticket_view.rs::build_task_rows` from `PRDetail` (failing check rows plus `PR checks` passed/running rows). Web `TasksPanel.tsx` currently never calls `api.prDetail`; PR checks live only in Info `PRSection`. | Remove Info PR section, review/checks display, polling query, Slack-link copy, helper components, and PR-specific copy feedback. **Retain `api.prDetail` (`GET /api/sessions/{id}/pr-detail`) and `queryKeys.prDetail`** and wire native-parity PR-check rows into Tasks when `session.pr_number` exists (see W-24/R-16; add tests for failed/passed/running checks and no-request when no PR number). If the Tasks wiring is deferred, add “PR checks in Tasks” to §2's native-gap list instead of silently dropping PR checks. Tests: update `web/tests/unit/ticketPane.test.ts`/e2e `session-lifecycle.spec.ts` for Info PR removal while retaining/moving PR-detail mocks to Tasks coverage. CSS: none in `index.css`; Tailwind classes. Server check: **keep** `GET /api/sessions/{id}/pr-detail` (`internal/api/handlers_diff.go`/route in `api.go`); native client has method and server integration tests exist. |
| **W-21** Info: Ports section with forwarded links (Live, S) | `web/src/components/InfoPanel.tsx` `Section title="Ports"`, `web/src/forwardedPort.ts`, `api.listPorts` | **MISSING.** Native Info has no Ports/forwarded-links section. | Remove Ports section, forwarded-port link generation, polling query, and `forwardedPort.ts` if only used here (check TasksPanel port links in R-16 first). API client: `listPorts` (`GET /api/sessions/{id}/ports`) used by InfoPanel; `createPort`/`deletePort` (`POST /api/sessions/{id}/ports`, `DELETE /api/ports/{id}`) may be used by TasksPanel/R-16 — remove only when both consumers are gone. Tests: update `web/tests/unit/ticketPane.test.ts`/e2e `session-lifecycle.spec.ts` for Info sections; check Tasks tests for port links. CSS: none in `index.css`. Server check: **keep** all ports routes. CLI `cmd/server/ticket_info.go` uses `ListPorts`; `ticket_tasks.go` uses `ListPorts`/`CreatePort`; `internal/client/sessions.go` exposes them; backend lifecycle uses ports. |
| **W-22** Stills extras: pin notes, click-to-answer, inline “Tune it” lab (Live, M) | `web/src/components/StillsSection.tsx` (`draftPin`/`addFileNote`, pinned notes, click still → `answerQuestion` when `asking`, `InlineTuneLab`/`runLab` params/A-B toggle/notes), `InfoPanel.tsx` props (`asking`, `labs`, `initialLabOpen`), `Studio.tsx` `openLab` plumbing (coordinate R-15) | **MISSING.** Native `ticket/render.rs` Info stills only show image(s) with A/B toggle (`still_toggle`, “A is the earlier still, B the latest”) and latest WHAT CHANGED notes; no pin notes, click-to-answer, or inline lab. | Keep native-parity A/B still display/toggle and labels (`A is the earlier still, B the latest`, empty state). Remove coordinate pin draft/add-note, pinned-notes list, `asking` click-to-answer mutation, `InlineTuneLab` parameter form/run action/A-B lab toggle, and `InfoPanel` `asking`/`labs`/`initialLabOpen` props if only stills use them. API client methods involved: `addFileNote` (`POST /api/boards/{id}/files/{slug}/note`), `answerQuestion` (`POST /api/boards/{id}/files/{slug}/answer`), `runLab` (`POST /api/boards/{id}/labs/{name}/run`); remove web client calls/exports only if unused after R-14 (other UI like Director inbox/files/labs may use them — check). Tests: update `web/tests/unit/ticketPane.test.ts` stills pairing (`pickStills`) and e2e `session-lifecycle.spec.ts` Stills/Info assertions; `progressLabs.test.ts` Labs helpers remain. CSS: none in `index.css`; still overlay/pin Tailwind classes component-local. Server check: **keep** file note/answer endpoints (CLI `cmd/server/files_cli_note.go` uses `AddFileNote`/`AnswerQuestion`; native client has `answer_question`; files UI also uses) and lab run (native Labs uses `run_lab`/route; CLI/tests). |
| **W-23** Director WaitingOnYou extras: Later defer + Tune in lab link (Live, S) | `web/src/components/studio/WaitingOnYou.tsx` (`onDefer`/`deferred`, `Later`, `hasLabs` + `Tune in lab` → `onFocusTicket(..., { openLab: true })`), `DirectorBody.tsx`, `Studio.tsx` (`hasLabs`, `openLab`) | **MISSING.** Native `director/view.rs` renders title link, question, option buttons with `(Recommended)`, and free-text answer form only — no Later/defer and no Tune-in-lab link. | Keep question cards, title link opens ticket Info, option buttons with `(Recommended)`, free-text answer form (`Answer`). Remove `Later` button, `deferred` local state/filtering, `deferred` prop plumbing, `Tune in lab` button + `hasStills`/`openLab` request plumbing, and `hasLabs`/`listLabs` + `getFileTicket` queries used solely for Tune-in-lab; coordinate `Studio.tsx` `openLab` removal with R-14. API: existing inbox query (`/api/boards/{id}/inbox`) and answer (`/api/boards/{id}/files/{slug}/answer`) stay; no new endpoint. Tests: `web/tests/e2e/director-pane.spec.ts` answering WAITING ON YOU case remains/updated; remove any Later/Tune-in-lab assertions; `web/tests/unit/studioShell.test.ts` director helpers unaffected. CSS: none in `index.css` (Tailwind). Server: keep inbox/answer routes (`internal/api`, native director uses). |
| **W-24** Tasks panel extras: detected tasks, run controls, live output, port links, richer runs; missing PR-check rows (Live, M) | `web/src/components/TasksPanel.tsx` (`runTask`, `startTaskRun`, `stopTaskRun`, detected tasks, forwarded port links, `EventSource("/api/task-runs/{id}/output")` live output, hide/output, copy output, stop/copy/meta/tone richer Runs rows; no `api.prDetail` query/PR-check rows) | **MISSING extras + MISSING PR checks.** Native Tasks tab (`native/linux/src/ui/ticket/render.rs` `render_ticket_tasks`, `native/linux/src/ticket_view.rs::build_task_rows`) is a read-only flat row list (title + state/duration) for jobs, task runs, and PR checks with loading/empty/error cards; no detected tasks, run/stop/copy, output stream, or port links. Native PR rows: failing check name + `failed`, plus `PR checks` `passed · success/total` or `running · success/total passed`. | Render jobs/task runs/PR checks as native-parity simple read-only rows (`formatJobRows`/`formatRunMeta` helpers), keeping loading/error/empty states. **Add PR-check rows** from retained `api.prDetail`/`queryKeys.prDetail` when `session.pr_number` exists (enabled/polling only with a PR; coordinate R-13 which keeps these exports), matching `build_task_rows` failing and passed/running rows; keep the no-PR case request-free. Remove detected `.vscode/tasks.json`/`launch.json` tasks section and run buttons, start/stop mutations, output `EventSource` streaming, hide/output toggle, copy-output, and forwarded-port link markup/actions. API client methods involved: `discoverTasks` (`GET /api/sessions/{id}/discover-tasks`), `listTaskRuns` (`GET /api/sessions/{id}/task-runs`), `startTaskRun` (`POST /api/sessions/{id}/task-runs`), `stopTaskRun` (`DELETE /api/task-runs/{id}`), task output SSE (`/api/task-runs/{id}/output`), and ports (`listPorts`/`createPort`/`deletePort`) if only Tasks/Info used; `listBoardJobs`/`listTicketJobs` (`GET /api/jobs?...`) stay for read-only Jobs rows and `prDetail` stays for PR checks. Remove web client methods only when no web caller remains after R-13/R-16; server routes stay. Tests: `web/tests/unit/ticketPane.test.ts` Tasks formatting (`formatDurationSecs`, `formatJobRows`, `formatRunMeta`) keep/update and add PR-check row tests; e2e `session-lifecycle.spec.ts` Tasks assertions remove run/output controls and cover PR checks when a session has `pr_number`; add no-output-stream assertion if desired. CSS: none in `index.css` (Tailwind). Server check: **keep** all task/run/discovery/output/PR-detail routes; CLI `cmd/server/ticket_tasks.go`/`ticket_tasks_view.go` uses `DiscoverTasks`, `ListTaskRuns`, `StartTaskRun`, `StopTaskRun`; `internal/client/taskruns.go` and native `list_task_runs` use task-runs; ports used by CLI/lifecycle; `/pr-detail` is used by native Tasks and server tests. |
| **W-25** Diff tab review layer (Live, L) | `web/src/components/DiffPanel.tsx`, `DiffReview.tsx`, `DiffStack.tsx`, `DiffFileTree.tsx`, `FileBlob.tsx`, `InlineCommentBox.tsx`, `diffPanelShared.ts` (`DIFF_UNSAFE_CSS`), `session/diffPanel.ts` (helpers) | **MISSING.** Native Diff tab (`native/linux/src/ui/ticket/render.rs` `render_ticket_diff`, `ticket/build.rs` `build_diff_file_code`) renders each file's path and +/- counts over a single read-only colored unified diff text view; no sidebar/tree, syntax highlighting, blob view, Viewed state, context expansion, comments, or copy-review. | Replace review layer with per-file path + `+additions`/`-deletions` header over colored unified diff (hunk/add/delete/context/meta lines), keeping loading/no-diff/error empty states matching native. Remove file-tree sidebar/collapse/scroll-spy, Shiki syntax highlighting, `@pierre/diffs` integration, full-file “View file” blob fetch/render, “Viewed” persistence/auto-unmark/collapse, collapsed-context expand separators, inline review comments (create/edit/delete, gutter click/drag range, localStorage), and “Copy review”. API client: `getSessionFile` (`GET /api/sessions/{id}/file?path=…`) and `getSessionFileDiff` (`GET /api/sessions/{id}/file-diff?…`) are used by this review layer; remove web calls/exports if unused after removal; keep `getSessionDiff` (`GET /api/sessions/{id}/diff`) for native-parity per-file diff. Dependencies: `@pierre/diffs` only these Diff review components (confirmed); remove from `package.json`/lockfile and Nix hashes if applicable (Shiki may be transitive). Tests: check e2e `session-lifecycle.spec.ts`/`monorepo-project-dir.spec.ts` for Diff review actions (Viewed/View file/Copy review/comments), update to assert per-file unified diff; no dedicated diff unit test found. CSS orphans: remove review-layer classes/`DIFF_UNSAFE_CSS` in `diffPanelShared.ts` and any `index.css` diff rules; keep generic modal/skeleton keyframes. Server check: **keep** `GET /api/sessions/{id}/diff`, `/file`, `/file-diff`; file endpoints have no Go client/CLI/native consumers found, only server integration tests/web, so leave server endpoints untouched here and consider a separate dead-endpoint audit only if tests confirm unused. |
### 1.5 Director dock extras

| Web feature (live/size) | Web files/components | Native equivalent (file) or MISSING | Removal notes (API client methods, routes, tests, CSS it would orphan; Go server endpoint usage) |
|---|---|---|---|
| **W-28** Director board selector in driver chip (Live, S) | `web/src/components/studio/DriverChip.tsx` (popover `Board` label + `<select id="director-board-select" aria-label="Director board">`, `withDirector`/`onChoose` props), props threaded through `director/DirectorDock.tsx` and `Studio.tsx`; `web/src/App.tsx` (`chosenDirector`/`onChooseDirector` state, `DIRECTOR_BOARD_KEY = "studio.director.board"`, `withDirector`/`directorBoard`), `web/src/components/Studio.tsx` (`DIRECTOR_BOARD_KEY`, `localChosen`/`setChosen`, localStorage read/write of `studio.director.board`), `studioHelpers.ts` (`directors`, chosen-aware `directorBoard`), e2e `web/tests/e2e/director-pane.spec.ts` `"switching director boards via the driver chip reattaches the terminal"` | **MISSING chooser.** Native has no director-board dropdown: `native/linux/src/protocol.rs::pick_director_board` auto-picks the repo-root board (`project_dir().is_empty()`) else first director board; README documents the director stays routed to the repo-root director board (while native staff tabs follow the selected project board — §2). | Remove the `Board` label/`Director board` `<select>` from `DriverChip` and its `withDirector`/`onChoose` props, then the same props from `DirectorDock`/`Studio` and `chosenDirector`/`onChooseDirector` App state/wiring. Delete `DIRECTOR_BOARD_KEY` and reading/writing `studio.director.board` in both `App.tsx` and `Studio.tsx`; drop `localChosen`/`setChosen` and simplify `directorBoard`/`directors` to native auto-pick (repo-root board else first) while keeping the director id flowing to terminal/inbox/settings/director queries. Remove/update the e2e test case that selects `Director board` via the driver chip; keep driver-chip harness switch/start/stop tests. API: no client method or server endpoint removed; existing `api.director`, inbox, queue, and `/ws/boards/{id}/director` simply use the auto-picked director id. CSS: none specific in `index.css` (Tailwind utilities). Server check: keep all director routes; native never calls a board-choice endpoint. |
| **W-29** Waiting count written into browser tab title (`(N) Title`) (Live, S) | `web/src/components/studio/DirectorDock.tsx` (`waiting` from `useInbox(director.id, true)` at line 61; `useEffect` at lines 104–110 strips a leading `(\d+) ` prefix from `document.title` and writes `(${waiting}) ${base}` when `waiting > 0`, restoring `base` on cleanup) | **MISSING.** Native `native/linux/src/ui/mod.rs:584–590` builds the main window with a static `.title("Agentic Kanban")`; there is no equivalent that reflects the waiting/inbox count in the window title or app chrome. | Remove the `document.title` `useEffect` (`DirectorDock.tsx:104–110`); keep the in-dock folded waiting count and `WAITING ON YOU` header plus the inbox query. Removal ticket: R-21. The page title then stays static from `web/index.html:14` (`<title>Studio</title>`); for label parity with native's static window title, set it to `Agentic Kanban` (or record the static title copy difference in §3). API: no client method or route removed; keep `useInbox` and server inbox route (native director uses `/api/boards/{id}/inbox`). CSS: none; localStorage: none. Server: none. Tests: no test currently asserts `document.title`; optionally assert the tab title has no `(N)` prefix while waiting count still displays in the dock. |

### 1.6 Unreachable legacy web code (not currently live surfaces)

These components/branches exist in the web source but are not reachable from the
current app shell. They are recorded because strict web↔native code parity also
requires removing or retiring dead web-only UI, and because branch-local source
can otherwise look like a live feature difference.

| Web feature (live/size) | Web files/components | Native equivalent (file) or MISSING | Removal notes (API client methods, routes, tests, CSS it would orphan; Go server endpoint usage) |
|---|---|---|---|
| **W-26** Legacy non-Studio `SessionView` header/actions (Unreachable, M) | `web/src/components/SessionView.tsx` (`studioMode = false` branch; only caller `TicketView.tsx` always passes `studioMode`), `web/src/components/session/SessionHeader.tsx` non-studio branch, `web/src/components/session/useSessionMutations.ts`, `web/src/components/session/useSessionTabs.ts` legacy tab persistence, `SessionTabPanels.tsx` legacy branches, `sessionTabs.ts` (`TAB_ORDER`/`loadInitialTab`/`writeSessionTab`), `web/src/storage.ts` session tab helpers | **MISSING.** Native has no header action row, PR chip, stop/restart/sync/merge/done controls, or legacy per-session tab persistence; header is close/expand only, idle pane has Start Session only, archive is shortcut-only. | Remove dead non-Studio branches rather than keeping dual behavior: delete legacy header action row (create session, start, stop, restart container, sync/merge strategy menus, archive, done), PR number/state chip, compact/ghost title measurement/responsive title logic, old “Start the session” banners, and legacy per-session tab persistence/tab-order machinery not used by Studio; delete `useSessionMutations` dead handlers (create/stop/restart/sync/merge/done) while keeping any mutation still used by live Studio (verify Studio’s Start Session path before deleting). Keep live Studio ticket header (meta tag/title + close/expand), Agent/Terminal/Diff/Tasks/Info tabs, idle **Start Session**, `A` archive shortcut, and retained tab-next/prev shortcuts. API client methods referenced by this legacy code: `ensureSession` (`POST /api/tickets/{ticketId}/session`), `startSession` (`POST /api/sessions/{id}/start`), `stopSession` (`POST /api/sessions/{id}/stop`), `restartSession` (`POST /api/sessions/{id}/restart`), `syncTicket` (`POST /api/tickets/{id}/sync`), `mergeTicket` (`POST /api/tickets/{id}/merge`), `doneTicket` (`POST /api/tickets/{id}/done`); keep methods/exports if Studio, e2e fixtures, or other surfaces still call (for example e2e fixtures use `ensureSession` and native uses `ensure_session`), remove unreachable call sites only. Tests: `web/tests/e2e/session-lifecycle.spec.ts` and `multiple-sessions.spec.ts` exercise Studio paths — keep/update, remove legacy assertions; `web/tests/unit/ticketPane.test.ts` session lifecycle helpers (`sessionIsLive`, `agentAttachable`, `defaultTicketTab`, `sessionPtyWsPath`) still parity and should stay. CSS: remove any legacy header/PR-chip utility classes if only used in removed JSX; `index.css` dialog/skeleton animations remain. Server check: **keep** all session/ticket action routes; CLI `cmd/server/cli_session.go` uses Start/Stop/Restart, `cli_ticket_actions.go` uses Restart/Sync/Merge/Update/Delete, `cli_ticket.go` uses Done/Unarchive/Delete, native creates session (`ensure_session`) and starts it. |
| **W-27** Plans tab/sidebar panel (`PlansPanel`) (Unreachable, S) | `web/src/components/PlansPanel.tsx`, `web/src/components/session/sessionTabs.ts` (`TAB_ORDER` includes `"plans"`/`loadInitialTab`), `useSessionTabs.ts` (`listSessionPlans` query `enabled: !studioMode`, `hasPlans = !studioMode && ...`), `SessionTabBar.tsx`/`SessionTabPanels.tsx` `"plans"` branches; comment in `useSessionTabs.ts`: “Studio has no Plans tab.” | **MISSING.** Native ticket tabs are AGENT/TERMINAL/DIFF/TASKS/INFO only; no plans tab, plans API usage, or plans sidebar. | Delete `PlansPanel`, plans tab/order/query/sidebar branches, persisted sidebar collapsed state, and plan Markdown rendering; ensure `Plans` never appears in tab order or queries. API client methods: `listSessionPlans` (`GET /api/sessions/{id}/plans`) and `getSessionPlan` (`GET /api/sessions/{id}/plans/{name}` in `web/src/api/sessionFiles.ts`); remove web calls/exports once unused. Dependencies: `react-markdown`/`remark-gfm` are shared with Info description (W-17); remove from `package.json`/lockfile only after both R-12 and R-18 land and no usage remains. Tests: no plans-specific unit/e2e test found; update `ticketPane.test.ts`/`session-lifecycle.spec.ts` tab assertions if `Plans` appears in legacy coverage; keep Studio tab order Agent/Terminal/Diff/Tasks/Info. CSS: none in `index.css` specific to plans; Markdown component Tailwind classes removed. Server check: **keep** plans routes (`GET /api/sessions/{id}/plans`, `/plans/{name}`) in `internal/api/api.go`; only web client and server tests consume them, so leave untouched in this audit and treat any server dead-route cleanup as separate. |

---

## 2. Native features web lacks (for a later “web matches native” pass)

These are **not** removal targets for this audit. They are listed so a later
bidirectional parity pass can add them to the web client instead, with source
evidence.

| Native feature | Native evidence | Current web gap / status | Later web-parity note |
|---|---|---|---|
| **Research tab** | `native/linux/src/ui/research/{report,sidebar,staff,markdown,mod}.rs`; top bar tab `RESEARCH` (`native/linux/src/ui/mod.rs:602`); per-board `.board/research/<slug>.md` reports listed in collapsible sidebar with markdown renderer (headers/paragraphs/lists/bold/italic/code/links/GFM pipe tables/code fences); `Ask project staff` composer with staff availability (`Not configured on this project`, `Could not check availability`), draft retained until acknowledged, `Retry`, report list refresh; native client methods/routes `GET /api/boards/{id}/research`, `GET /api/boards/{id}/research/{slug}`, `POST /api/boards/{id}/staff/{name}/send`, `GET /api/boards/{id}/staff/{name}/screen`, `GET /api/boards/{id}/staff/{name}/log` (`client_impl.rs:216–280,446–465`) | Web has no Research tab in `TopBar.tsx` (`TopView` only studio/progress/labs/insights), no research components/API client methods, and no staff composer. Existing web `staff` references are only board filter reporter classification. | Would need new API client methods, Research view + markdown/GFM renderer (could reuse `react-markdown` before R-17/R-18 removal if desired), staff composer/availability/retry/handoff UX, and TopBar tab + tests. |
| **Classic Insights sections and charts** | `native/linux/src/ui/insights/{page,mod,sections}.rs`: KPI cards (`LANDED TICKETS`, `WORKER HOURS`, `FIRST-PASS LGTM`, `CHANGES NEEDED`, `MEDIAN CYCLE`), `TRENDS`, `THROUGHPUT`, `SPEND`, `QUALITY LOOP` / auto-review outcomes, `EFFICIENCY`, `WORKFORCE`, `RELIABILITY`, `Insights` header/subtitle, report window dropdown 24 hours–90 days; native also renders model comparisons (`insights/model.rs`, `MODEL EFFICIENCY & TURNAROUND`) | Web `ModelInsightsView.tsx` only renders the model slice (`Insights / Worker evidence`) via model comparisons; no classic sections/charts, KPI cards, or report-window selector UI found. | Later web parity needs classic Insights data presentation alongside model comparisons, likely over the same insights API (`/api/insights`); confirm payload fields/sections match `sections.rs`. |
| **Terminal “Colors and font from” source selector** | `native/linux/src/ui/terminal_prefs.rs`: row `Colors and font from` with Ghostty / kitty / Built-in dropdown (marks missing configs `(not found)`), source subtitle/config path note, config-derived text color/font family/font size/background; `native/linux/src/term_theme.rs` parses Ghostty/kitty configs (`parse_ghostty`, `parse_kitty`, `TerminalSource::{Ghostty,Kitty,BuiltIn}`), env overrides `KANBAN_NATIVE_GHOSTTY_CONFIG`, `KANBAN_NATIVE_GHOSTTY_THEMES`, `KANBAN_NATIVE_KITTY_CONFIG`; README Documents Ghostty/kitty config keys | Web `TerminalSettings.tsx` comment explicitly says “There is no ‘colors and font from’ source: a browser can't read Ghostty or kitty's config”; web only offers text color picker/reset, font family/size, background toggle + custom background color (W-10); prefs stored in localStorage, no config location note. | Browser cannot read host emulator configs directly; a later parity design would need server-side config reading or an import/paste path plus matching labels/subtitles. |
| **Server setup/connect screen and Settings → SERVER URL tab** | `native/linux/src/ui/dialogs.rs`: `build_setup_page` (`Connect to Agentic Kanban`, description, URL entry, `Local (127.0.0.1:7474)`/`Tailnet (amber…:8443)` chips, `Connect`), root stack setup/offline/studio, Settings tabs `SERVER`, `DIRECTOR`, `TERMINAL`, `APPEARANCE`, `SHORTCUTS`, Server tab `SERVER URL`, local/tailnet quick buttons, `Open in Browser`, `Save & Connect`; `native/linux/src/config.rs` URL normalization/server URL persistence | Web is served by the kanban server itself and has no setup/connect screen, no Settings `SERVER URL` tab or server switch action, and no `Save & Connect` flow (it only displays server version/mismatch in shell and connects same-origin). | Native-only by deployment model; later web parity could add a server URL display/connection info tab if desired, but a browser client cannot change its origin without navigating. |
| **Native local config persistence (`native.toml`)** | `native/linux/src/config.rs`: config path `${XDG_CONFIG_HOME:-~/.config}/agentic-kanban/native.toml`, `KANBAN_NATIVE_CONFIG` override; keys `server_url`, `accent`, `director_height`, `ticket_sidebar_width`, `progress_thumb_zoom`, `[terminal]` (`source`, `foreground`, `font_family`, `font_size`, `use_terminal_background`); README documents example and env/path overrides | Web persists UI prefs in browser `localStorage` keys (e.g. `kanban.accent`, `kanban.terminal`, `kanban.themeMode`, keybindings, progress zoom, sidebar/director sizes, diff state), not a portable `native.toml`; no file path/env override concept in browser. | Later parity could align preference names/export-import if cross-client config portability is desired; browser storage remains necessary. |
| **Director staff terminal tabs** | `native/linux/src/ui/director/view.rs::sync_staff_tabs`, `native/linux/src/ui/director/build.rs::build_staff_pane`: staff tabs for each name in the selected project board's `staff` list (after DIRECTOR/TERMINAL), uppercase name button + tooltip `{name}'s terminal`, per-staff terminal WS `/ws/boards/{id}/staff/{name}` (`staff_ws_path` in `native/linux/src/api/director.rs`), placeholder `{NAME} · NOT RUNNING` + `The staff agent isn't running. Start the director to attach here.`, composer `Message {name}…`/`Send`; client APIs `POST /api/boards/{id}/staff/{name}/send`, `GET /api/boards/{id}/staff/{name}/screen`, `GET /api/boards/{id}/staff/{name}/log` (`native/linux/src/api/client/client_impl.rs:216–280`). README: staff tabs follow selected project while director stays repo-root; Research `Ask project staff` shares staff APIs. | Web has no staff terminal tabs and no staff API client methods/WS path; web `staff` references are only `Board.staff` typing and reporter-classification filter in `StudioBoard.tsx`/`boardFilter.ts`. | Later web parity would add selected-project staff tabs, live terminal WS + running/not-running placeholder, message composer, and availability/screen/log handling; server staff endpoints already exist. |
| **Header harness usage rings** | `native/linux/src/ui/usage_rings.rs::UsageRingsWidget` (`harness_rings`, `HEADER_HARNESS_IDS`, 16px logo + ring arcs per harness with session/weekly/monthly window fractions, dim/warning near-full rings) appended inside the top-bar queue chip (`native/linux/src/ui/mod.rs:704–718`, tooltip `Agent status and usage`), updated on usage polls. | Web `web/src/components/studio/QueueChip.tsx` renders only textual compact usage (`usageCompactSummary`, `queueChipLabel`) and popover per-harness text (`usageHarnessTooltip`); no inline harness logos or usage-ring graphics. | Later web parity can add an accessible inline ring/legend component over the existing `api.usage` data if visual parity is wanted. |
| **Settings Director current board-name label** | `native/linux/src/ui/director_prefs.rs` `board_label` (`settings-board-name`, `text-dim mono`) at top of Director settings; `render_director_settings` sets it to the current `director_board` name and hides it when empty. | `web/src/components/settings/DirectorSettings.tsx` has no equivalent board-name label and receives only `boardId`; there is no displayed current director board name in the settings form. | Later web parity can display the current director board name from the director/board query at the top of Director settings. |
| **Native shortcut handling/interactions beyond shared table** | `native/linux/src/shortcuts.rs` has 14 `ACTIONS`: 10 matching web `web/src/keys/registry.ts` (`tab.next`, `tab.prev`, `director.fullscreen`, `director.hide`, `studio.mainView`, `studio.closeTicket`, `app.refresh`, `board.create`, `ticket.create`, `ticket.archive`) plus native-only `app.settings` (`Ctrl+Shift+P`), `studio.escape`, `terminal.copy` (`Ctrl+Shift+C`), `terminal.paste` (`Ctrl+Shift+V`). `bare_shortcut_allowed(FocusKind)` guards bare keys outside terminal/text input; `classify_focus` distinguishes terminal vs text input; README documents terminal mouse drag/Shift+drag/right-click Copy/Paste context menu and OSC 52 copies; Settings reopens last tab and focuses first field. | Web `keys/registry.ts` defines the 10 matching actions; only some native-only actions exist ad hoc in web (Settings open button/Settings behavior, local Esc handlers, browser terminal clipboard) rather than shared registry entries. Web has editable keybindings (W-06), browser-level focus/shortcut handling (no native VTE focus classification or GTK accelerators), and no native terminal selection/context-menu/OSC52 behavior documented; Settings resets tab on open (see layout differences). Confirm ad hoc web Esc/clipboard/settings handling during R-04/R-05 and record the four native-only actions as §2 gaps. | Shared 10 default labels/bindings match native README table; later web parity could address the four native-only actions, align shortcut groups/read-only table, Esc focus guards, and terminal clipboard UX where browser supports it. |

---

## 3. Layout and label differences (evidence-backed)

These are presentation/copy differences that remain even after the feature
removals above, or that explain how to align labels during the same work.

| Area | Web evidence | Native evidence | Assessment / follow-up |
|---|---|---|---|
| **Top shell tabs** | `web/src/components/studio/TopBar.tsx`: `TABS` = `Studio`, `Progress`, `Labs`, `Insights`; CSS class `uppercase tracking-[0.08em]` visually uppercases title-case strings; label/aria button text remains title-case; only 4 tabs; `ViewTab` has no Research. | `native/linux/src/ui/mod.rs:602`: `underline_tabs(["STUDIO", "PROGRESS", "LABS", "INSIGHTS", "RESEARCH"])`; 5 tabs with literal uppercase labels. | Layout difference: web lacks Research tab (native-only §2). Labels should be compared/styled if 1:1 literal casing matters (web currently uppercase visually but source/accessible name title-case). |
| **Top bar filter** | Web `FilterMenu` shows summary button `Filters · N` (`filterSummaryLabel`) and popover rows captions `Project`, `Label`, `Reporter` (CSS uppercase), selects `All projects`/`All labels`/`All reporters`; uses dialog popover with `aria-label="Filters"`. | Native `ui/mod.rs` uses one `MenuButton` labeled `filter_summary_label(n)` with popover grid captions `PROJECT`, `LABEL`, `REPORTER` and dropdown defaults `All projects`, `All labels`, `All reporters`; tooltip `Filter by project, label and reporter`. | Same filter capability; button label/caption casing and popover markup differ. Align copy if strict parity needed (not in web-only removal matrix because capability is parity). |
| **Queue chip / usage display** | `QueueChip.tsx` renders queue label/title plus textual compact usage (`usageCompactSummary`) and popover per-harness text (`usageHarnessTooltip`); no inline logos/rings. | `native/linux/src/ui/mod.rs:704–718` + `usage_rings.rs` append harness logo + usage-ring widgets directly in the queue chip; tooltip `Agent status and usage`, then queue details in popover. | Data capability is shared (same usage API), but native's inline usage rings are a native-only visual surface (§2); later web parity if visual alignment is wanted. |
| **Ticket tabs** | `web/src/components/session/SessionTabBar.tsx`: title-case labels `Agent`, `Terminal`, `Diff`, `Tasks`, `Info`; unreachable `Plans`; `Tab` component styling; nav `aria-label="Ticket views"`. | `native/linux/src/ui/ticket/build.rs`: literal uppercase `AGENT`, `TERMINAL`, `DIFF`, `TASKS`, `INFO`; tooltips e.g. `The worker's terminal...`, `Unified diff...`, `Ticket jobs, task runs, and checks`. | Remove `Plans` in R-18; keep 5 tabs; consider uppercase literal labels/tooltips/accessibility names in later label pass. |
| **Ticket header / idle** | `SessionHeader.tsx` Studio branch: meta tag + title + close/expand controls (`Close ticket (Ctrl+Shift+W)`, `Close ticket`/`Close session` legacy); `StudioIdleState.tsx`: title/description + `Start Session` button when idle; no native-style expand/close icon text distinction? Verify Studio branch intact. | `ui/ticket/build.rs`: mono meta tag above title, expand icon tooltip `Open the full-width ticket view` (`Expand` accessible), close icon tooltip `Close ticket (Ctrl+Shift+W)` (`Close` accessible); idle title `NO AGENT RUNNING`, description, `Start Session` button. | Core live behavior is parity; web still has legacy header branches removed by R-18. Idle title casing/copy differs if needed. |
| **Settings tabs and behavior** | `web/src/components/AppSettings.tsx`: tabs `director` (only with director), `general`, `boards`, `terminal`, `appearance`, `notifications`, `shortcuts`, `developer` (gated); labels lowercase and rendered via `Tab`; opens on `director` or `general` and resets to that each open; `Modal` title `Settings`; form footer has Cancel/`Save changes` only for General; footer version string. | `native/linux/src/ui/dialogs.rs`: tabs literal uppercase `SERVER`, `DIRECTOR`, `TERMINAL`, `APPEARANCE`, `SHORTCUTS`; Settings remembers last tab while running and focuses first field; title `Settings`; close tooltip `Close (Esc)`; controls save immediately (server writes); no footer version. | R-05 removes extra tabs/footer; R-06/R-07 etc. align controls. Remaining label/casing differences: web lowercase labels vs native uppercase; native remembers last tab, web resets; web has no Server tab (native-only §2). |
| **Appearance controls** | Web Appearance: `Theme` (`System`/`Light`/`Dark`), checkbox `High contrast`, `Accent` with label + 9 swatches labels `Red`...`Blue`...`Pink`, default `blue` (`useAccent.ts`, `AppSettings.tsx`). | Native `theme.rs`/`dialogs.rs`: no theme/contrast controls, six swatches with labels `Sky` default, `Red`, `Orange`, `Amber`, `Green`, `Violet`; dark-only. | Covered by removal ticket R-06 (W-09). If keeping labels aligned, use native six names/default. |
| **Terminal settings** | Web `TerminalSettings.tsx`: rows `Text color` (note `Custom`/`From the theme`, `Reset` tooltip `Use the theme's text color`), `Font family` placeholder IBM Plex Mono + helper text, `Font size` +/- buttons, `Use the terminal's background` checkbox tooltip `Off keeps the Studio black background`, extra `Background color` row; no source selector; prefs localStorage. | Native `ui/terminal_prefs.rs`: `Colors and font from` dropdown Ghostty/kitty/Built-in + config-path/source subtitle, `Text color` (config-derived note + Reset tooltip `Use the terminal config's text color`), `Font family` (Enter applies live to terminals/UI), `Font size` spinbutton 6–48 step 0.5, `Use the terminal's background` switch; no background picker; config persists in `native.toml`. | R-07 removes background picker; web still lacks source selector (native-only §2) and uses different helper copy/storage. Align labels/copy in parity pass. |
| **Director dock labels** | `web/src/components/studio/DirectorDock.tsx`: folded strip title `Director` (CSS uppercase), `Show`; header tabs `Director`/`Terminal`; fullscreen button tooltip `Fullscreen the director` / `Restore the split view`, aria-label `Fullscreen`/`Restore`; hide tooltip `Hide the director`, aria-label `Hide`; Settings Director groups `Director runs on`, `Workers run on`, `The director may`, `Brief`, `Workers at once`, `Jobs per hour`, `Pause everything`, extra `Context limit (auto-compact)` and `Attach from a shell` (R-08 removes extras); ARIA `Director view`, `Drag to resize the director`; driver popover includes web-only `Board`/`Director board` selector (W-28); no staff tabs or Settings board-name label. | Native `ui/director/build.rs`/`director/model.rs`/`director_prefs.rs`/README: header tabs `DIRECTOR`/`TERMINAL` plus per-project staff tabs (uppercase names, `{name}'s terminal` tooltip, `Message {name}…`/`Send` placeholder/composer — §2), folded strip `DIRECTOR` + `Show`, tooltips `Fullscreen the director (Ctrl+Shift+F)` / `Restore split view (Ctrl+Shift+F)` / `Hide the director (Ctrl+Shift+D)`, `WAITING ON YOU` header, Settings Director board-name `settings-board-name` label (shows current director board name; §2), labels match core web labels per README (`Director runs on`, `Workers run on`, `The director may`, `Brief`, `Workers at once`, `Jobs per hour`, `Pause everything`). | Core labels match; casing literal difference is CSS vs native literal uppercase. R-08 removes the two web-only rows; W-28/R-20 removes selector. Native-only staff tabs and board-name label are §2 gaps for the later web-parity pass. |
| **Waiting on you cards** | `WaitingOnYou.tsx`: heading `Waiting on you` (CSS uppercase) + count; card title link opens ticket Info; extra `Later`; options show `${opt} (Recommended)`; optional `Tune in lab`; free-text form placeholder `Type your answer…`, button `Answer`, aria `Answer: <title>`; hasLabs/hasStills extra queries. | Native `ui/director/view.rs` + README: `WAITING ON YOU` header + count; title link, question, option buttons with `(Recommended)`, free-text answer form; no Later/Tune-in-lab; title opens ticket Info. | R-15 removes Later/Tune-in-lab; remaining labels mostly match (casing/literal heading difference). |
| **Progress / stills labels** | `ProgressView.tsx`: compare controls labeled `A`/`B`, `Swap A and B`, compare modes/Difference style/Amplify difference/Wipe position, timeline `Timeline`; camera grid heading uses group label; README/helpers labels `All cameras`; Info still toggle labels? `StillsSection` A/B labels. | Native `ui/progress/render.rs`: card sides `BEFORE`/`AFTER`, sidebar `All cameras`, compare buttons `← B`/`B →`/`Prev`/`Next →`/delete labels `Delete still` vs pairing; README says Info stills A/B toggle with `A is the earlier still, B the latest`. | Core Progress experience parity (model/zoom/wipe/delete); label casing/specific compare-mode names differ; Info still helper copy should mention native wording if strict 1:1 needed. |
| **Board view header strip** | `StudioBoard.tsx:134–149` renders a 40px (`h-10`) row with uppercase `Board` label and a right-aligned action area containing the `New ticket` button; above the `aria-label="Board"` columns section. | Native `native/linux/src/ui/board.rs::build_board_view` (lines 160–190) appends the horizontal scrolled columns box directly to the `pane-board` root; no header row, `Board` label, or header action area. | Web-only surface W-30 removed by R-22 (coordinate W-16/R-11 for the New ticket button/prop). After removal the board begins directly with columns. |
| **Window/document title** | `web/index.html:14` sets static `<title>Studio</title>`, but `DirectorDock.tsx:104–110` rewrites `document.title` to `(N) Title` while waiting items exist and restores the base on cleanup. | Native `native/linux/src/ui/mod.rs:584–590` builds the window with static `.title("Agentic Kanban")`; no waiting-count title updates. | Remove the dynamic `document.title` effect (W-29/R-21); optionally align `web/index.html` static title to `Agentic Kanban` for literal title parity. |
| **New ticket / New board forms** | `NewTicketModal.tsx`: modal title `New ticket`, fields `Title` (placeholder `ticket title`), extra `Board`/`Column` selects; submit/button behavior Studio-specific. `CreateBoardForm.tsx`: fields corresponding to Name/Repository path/Project directory (title-case labels); New board entry via Settings Boards (R-09 removes, native uses `B` shortcut). | Native `ui/modals.rs`/`ui/form_modal.rs`: `New ticket` with field label `TITLE` (placeholder `ticket title`), submit `Create`, `Cancel`; `New board` fields `NAME`, `REPOSITORY PATH`, `PROJECT DIRECTORY (OPTIONAL)`, submit `Create`, `Cancel`; opened by `N`/`B` shortcuts, auto-target board/column. | R-11 makes New ticket title-only; remove board/column selectors and visible New ticket buttons (W-16); New board field set is parity (shortcut entry still exists; label uppercase vs web title-case is a casing difference if aligning). |
| **Tasks and Diff presentation** | Tasks `TasksPanel.tsx`: Jobs + Runs with richer rows, run/stop/copy/output stream, detected tasks, port links; Diff review layer with tree/sidebar/copy-review/Viewed/comments/View file. | Native `ticket/render.rs`: Tasks flat read-only rows (title + state/duration) with loading/empty/error cards; Diff per-file path + +/- counts over single colored unified diff text view (`render_ticket_diff`, `build_diff_file_code`). | Behavioral differences are removal tickets R-16/R-17; after removal keep native-style row/header labels and empty-state copy. |
| **Server setup/offline pages and native Settings tile** | Web shell always renders same-origin TopBar/Studio once loaded; no setup URL screen; Settings has no Server URL tab. | Native `ui/dialogs.rs`: setup page `Connect to Agentic Kanban`, `Enter your kanban server URL to get started.`, `Connect`, quick chips `Local (127.0.0.1:7474)`/`Tailnet (amber…:8443)`, offline page, Settings `SERVER` tab `SERVER URL` + `Local :7474`/`Tailnet :8443`/`Open in Browser`/`Save & Connect`. | Native-only §2; mention in later parity pass if web needs connection info UI. |

---

## 4. Removal tickets (web → native 1:1 parity)

Each ticket is scoped for one worker and assumes existing frontend
typecheck/lint/unit/e2e docs are updated in the implementing change. These are
proposals only; no source was modified. **Do not remove Go server endpoints** in
these tickets — the server-consumer notes above identify CLI, director, native,
or server-test usage.

### R-01 — Remove phone layout and mobile-only screens (W-01)

**Scope:** `web/src/App.tsx`, `web/src/components/PhoneApp.tsx`,
`PhoneStudio.tsx`, `PhoneTickets.tsx`, `web/src/hooks/useVisualViewportHeight.ts`,
`web/src/terminalInput.ts`, `web/src/components/PtyTerminal.tsx` mobile
soft-keyboard integration, `web/src/components/Modal.tsx` `--app-height`
layout, phone deep-link handling (coordinate with R-02), and phone-only API
usage `api.sendDirector`, `api.directorLog`, `queryKeys.directorLog`,
`useAutoGrow` (`web/src/api/director.ts`, `web/src/api/keys.ts`,
`web/src/hooks/useAutoGrow.ts`) once no other web caller remains.
**Change:** Remove the `isMobile` media-query branch and always render the
desktop TopBar/Studio shell. Delete phone components/home director composer/
ticket list/drill-in screens and any mobile-only routing/state. Remove mobile
terminal keyboard code: delete `web/src/terminalInput.ts`; remove its
`attachSoftKeyboardInput` import, call, and cleanup from `PtyTerminal.tsx`, and
remove phone-keyboard-only `autocapitalize`/`autocorrect`/`spellcheck`
attributes plus mobile-soft-keyboard resize/focus branches/comments (keep
desktop terminal typing, ghostty `onData`, and normal focus behavior). Remove
`useVisualViewportHeight` import/call from `App.tsx` and delete the hook.
Remove `PhoneStudio.tsx`'s use of `api.sendDirector` (`POST
/api/boards/{id}/director/send`) and `api.directorLog` (`GET
/api/boards/{id}/director/log`); delete those client methods, `queryKeys.directorLog`,
and `useAutoGrow` if no other web caller remains, but keep server routes and
CLI director `SendDirector` behavior untouched. Remove phone-specific
notification deep-link routing. Remove mobile CSS orphaned from `index.css`
(`--app-height`/safe-area padding) and update `Modal.tsx:137–143` off
`--app-height` so dialogs use normal viewport height.
**Acceptance:** Narrow viewports render the desktop shell (no PhoneApp screens
or 639px switch); no imports of Phone* components remain; `terminalInput.ts` is
deleted and no soft-keyboard composition/phone-keyboard handling or import
remains in `PtyTerminal.tsx`; desktop terminal typing still works; mobile e2e
specs are removed/updated; no orphaned mobile viewport hook/root CSS or
`--app-height` modal dependency; unused phone-only
`sendDirector`/`directorLog`/`queryKeys.directorLog`/`useAutoGrow` web code is
removed while server/CLI director send/log endpoints remain unchanged.

### R-02 — Remove Web Push and PWA install surface (W-02, W-03)

**Scope:** `NotificationSettings.tsx`, `web/src/push.ts`, `web/src/api/push.ts`
(and client exports), `web/public/sw.js`, `web/public/manifest.webmanifest`,
manifest/service-worker links in `web/index.html`, `installPush()` in
`web/src/main.tsx`, Settings Notifications tab props in `AppSettings.tsx`,
notification deep-link handling in `PhoneApp.tsx`/`Studio.tsx` if left after
R-01, push icon assets only used by manifest/SW, tests
`mobile-install.spec.ts`/`AppSettingsPage.ts` notification helpers.
**Change:** Remove push subscription/event/test UI and client calls:
`getVapidKey` (`GET /api/push/vapid-key`), `putPushSubscription` (`PUT
/api/push/subscription`), `deletePushSubscription` (`DELETE
/api/push/subscription`), and `testPush` (`POST /api/push/test`), plus service
worker registration/click handling, stale-subscription renewal, and PWA
manifest/standalone detection/install metadata/deep-link query consumption.
Keep server `/api/push/*` routes and `internal/push` untouched.
**Acceptance:** No `/api/push/*` calls, service worker registration, manifest
link, standalone checks, or Notifications settings tab; removing the manifest/SW
assets leaves no build references; tests updated; server push service/tests
unchanged.

### R-03 — Remove DevToolbar overlay and Developer settings tab (W-04)

**Scope:** `web/src/components/devToolbar/*`, `web/src/hooks/useDevToolbarEnabled.ts`,
App mount in `web/src/App.tsx`, Settings Developer branch in `AppSettings.tsx`,
localStorage dev-toolbar preferences, related tests/fixtures.
**Change:** Delete the floating metrics overlay (FPS/heap/asset/DOM/React Query/
SSE/fetch metrics), corner/section preferences, overlay mount, and Developer tab
(`Show developer toolbar` checkbox/copy). Stop reading `dev_toolbar.enabled` in
the web client; keep `/api/config` server route/client helper untouched.
**Acceptance:** No toolbar renders regardless of server config; Settings has no
Developer tab; no dev-toolbar localStorage or getConfig call from web shell;
metrics code/preferences gone.

### R-04 — Replace editable keybindings with native read-only Shortcuts (W-06)

**Scope:** `web/src/components/KeybindingsSettings.tsx`, `web/src/keys/storage.ts`
override read/write and capture/clear/reset paths in `useKeybindings.ts`; keep
default registry/dispatcher/serialize `formatBinding` needed by app;
`AppSettings.tsx` Shortcuts tab; tests.
**Change:** Render the shared default shortcut table read-only like native
`dialogs.rs` (action label + default binding/group), using the 10 matching
actions in `web/src/keys/registry.ts` (native's four additional actions —
`app.settings`, `studio.escape`, `terminal.copy`, `terminal.paste` — are §2
gaps, not web registry entries). Remove click-to-record, Backspace clear,
conflict warnings, per-action reset/reset-all, and localStorage
`kanban.keybindings` overrides; ignore old stored overrides. Adapt native
read-only explanatory note for web defaults.
**Acceptance:** Shortcuts cannot be remapped or cleared; no localStorage
keybinding override read/written; displayed labels/bindings match shared web
defaults (10 matching actions; native-only 4 documented in §2); app shortcuts
still dispatch from defaults.

### R-05 — Trim Settings to native tabs and remove General/Boards/Notifications/Developer/footer (W-07, W-08, W-12; coordinates W-02/W-03/W-04/R-09)

**Scope:** `web/src/components/AppSettings.tsx` tabs `general`, `boards`,
`notifications`, `developer`, footer version query; `useTerminalOrientation.ts`;
Boards/New board/Archived props (`boards`, `onNewBoard`,
`onOpenBoardSettings`, `onOpenArchived`) if only used here; General form
settings queries/mutations (`getSettings`, `updateSettings`, `listHarnesses`,
`fsCheck` usage); App wiring in `App.tsx`; tests/`AppSettingsPage.ts`.
**Change:** Remove General (Agent harness, Worktrees directory, Terminal
position, Sign commits, Save/Cancel General-only footer behavior), Boards,
Notifications, Developer tabs and footer version string. Keep native-parity tabs
Director, Terminal, Appearance, Shortcuts (web has no Server tab; native-only
gap). Opening Settings should default to an existing retained tab (Director when
present, else next retained tab) and remove dead props/callbacks. Keep server
`GET/PATCH /api/settings`, `GET /api/harnesses`, `GET /api/fs/check`,
`GET /api/version` untouched.
**Acceptance:** Settings renders only retained native-parity sections; no
General/Boards/Notifications/Developer tabs or footer version; no
settings/harness/fs-check/version calls from Settings except retained needs;
App no longer passes removed board/settings props; tests updated.

### R-06 — Align Appearance to native dark-only + six accents (W-09)

**Scope:** `web/src/components/AppSettings.tsx` Appearance,
`ThemeModeToggle`, `AccentSwatches`/`ACCENT_LABELS`, `web/src/hooks/useThemeMode.ts`,
`useContrast.ts`, `useAccent.ts`, `web/src/index.css`, `web/index.html` inline
boot script, `web/src/App.tsx` (`useThemeMode`/`useContrast` imports and calls
at lines 32, 35, 69–70), appearance-hook consumers
`web/src/components/DiffPanel.tsx` (imports `useThemeMode`/`useContrast`) and
`web/src/components/PtyTerminal.tsx` (imports `APPEARANCE_EVENT` from
`useThemeMode.ts`), tests.
**Change:** Remove System/Light/Dark toggle and High contrast checkbox plus
light/high-contrast CSS paths and theme/contrast localStorage keys; make web
render dark Studio palette. **Do not leave broken appearance imports:** remove
`useThemeMode`/`useContrast` imports and calls from `App.tsx` (keep
`useAccent()`); update `DiffPanel.tsx` to fixed dark/no-contrast Shiki theme (or
coordinate/land R-17 first); preserve/move `APPEARANCE_EVENT` (e.g. into a
surviving appearance module/hook that remaining accent changes dispatch) and
update both `PtyTerminal.tsx` and `web/src/hooks/useAccent.ts`'s
`APPEARANCE_EVENT` import (`useAccent.ts:2`) to the surviving module so accents
still trigger terminal repaint without importing a deleted `useThemeMode` hook.
Update `web/index.html`'s inline boot script to stop reading
`kanban.themeMode`/`kanban.contrast`, render dark with no contrast dataset, and
default `kanban.accent` to `sky` instead of `blue`. Reduce accents to native
six (`sky` default label `Sky`, `red`, `orange`, `amber`, `green`, `violet`)
with matching names/default; drop `teal`, `blue`, `indigo`, `purple`, `pink`
swatches and light/high-contrast accent overrides; migrate/ignore old stored
accent values.
**Acceptance:** Appearance shows only native six accent swatches; web renders
dark palette; no System/Light/Dark or High contrast UI or persisted keys
consumed (including boot script); `App.tsx`, `DiffPanel.tsx`, `PtyTerminal.tsx`,
and `useAccent.ts` typecheck and run without removed hooks/imports, with
`App.tsx` no longer importing/calling `useThemeMode`/`useContrast` and
`useAccent.ts` importing `APPEARANCE_EVENT` from the surviving module; labels/
default match `native/linux/src/theme.rs`; `settings.test.ts` updated; no
orphaned theme/contrast CSS blocks.

### R-07 — Remove custom terminal background color picker (W-10)

**Scope:** `web/src/components/settings/TerminalSettings.tsx` Background color
row, `web/src/terminalStyle.ts` (`background` field/parse/serialize),
`useTerminalPrefs.ts` consumers, tests.
**Change:** Remove arbitrary `#rrggbb` background picker, the stored
`background` pref, and enabling logic tied to it. Retain native-parity controls:
Text color + Reset, Font family (applies live to terminals/UI), Font size,
`Use the terminal's background` (use Studio/terminal theme default background
when on; web has no source selector).
**Acceptance:** Terminal settings no longer show Background color; enabling
`Use the terminal's background` uses default/theme background only; no
`background` pref read/written; `settings.test.ts` parse/background override
tests updated; native source selector not added here.

### R-08 — Remove Director settings autocompact and attach-command extras (W-11)

**Scope:** `web/src/components/settings/DirectorSettings.tsx`
(`AutocompactField`, `Row title="Attach from a shell"`, attach command/copy
state, `attachCommand` helper usage), related payload/tests.
**Change:** Remove `Context limit (auto-compact)` field and `autocompact_tokens`
patch from this UI; remove `Attach from a shell` row/copy button/helper. Keep
director agent, worker harness, permissions/operator, brief, workers at once,
jobs per hour, pause everything matching native `director_prefs.rs`. Keep
server `/api/boards/{id}/director/limits` endpoint untouched.
**Acceptance:** Director settings has no autocompact field and no shell attach
command row; no `autocompact_tokens` patch from this UI; remaining controls
match native; unit/e2e tests updated (including removing attach command test).

### R-09 — Remove BoardSettings modal and Boards-tab board-action wiring (W-13, W-08)

**Scope:** `web/src/components/BoardSettings.tsx`,
`web/src/components/settings/BoardsSettings.tsx` (if not removed by R-05),
`web/src/hooks/useBoardForm.ts` (keep shared field logic if
`CreateBoardForm` still uses it), App state/modals in `web/src/App.tsx`,
tests/fixtures.
**Change:** Remove BoardSettings modal (general/director/git/env/danger tabs,
env var editor, delete board confirmation) and board settings/archived action
links from Settings. Keep shared New board creation modal with native-parity
NAME/REPOSITORY PATH/PROJECT DIRECTORY fields (still reachable by `B` shortcut);
remove web calls/client methods `updateBoard` (`PATCH /api/boards/{id}`),
`deleteBoard` (`DELETE /api/boards/{id}`), `listBoardEnv`/`patchBoardEnv`
(`/api/boards/{id}/env`), and the currently callerless `moveBoard` client
export (`PATCH /api/boards/{id}/move`) if still unused by any live UI. Keep all
server board routes.
**Acceptance:** No board edit/env/delete UI is reachable; no board
settings/delete/env/move API calls from web; New board creation still works
with native-parity fields; tests `settings-boards.spec.ts`/AppSettingsPage
updated; server routes untouched.

### R-10 — Remove Archived tickets drawer actions (W-14)

**Scope:** `web/src/components/ArchivedDrawer.tsx`, App modal/state wiring in
`web/src/App.tsx`, API client usage/exports for `listArchivedTickets`,
`unarchiveTicket`, `deleteTicket`, `deleteAllArchived` if unused after
R-14/R-18, tests/helpers.
**Change:** Remove archived-ticket list with timestamps, Restore/unarchive,
delete single/all confirmations and toasts. Keep ticket archive action (`A`
shortcut / `archiveTicket` / `archiveColumnTickets`) matching native. Keep
server archived/unarchive/delete/delete-all endpoints and CLI/native usage
untouched.
**Acceptance:** No UI lists/restores/deletes archived tickets; archiving a
ticket still works; no archived API calls from this surface; tests
`settings-boards.spec.ts` archived case and helpers updated/removed; server
routes untouched.

### R-11 — Make New ticket title-only and remove visible New ticket buttons (W-15, W-16)

**Scope:** `web/src/components/NewTicketModal.tsx`,
`web/src/components/studio/StudioBoard.tsx`,
`web/src/components/StudioOverview.tsx`, `web/src/components/Studio.tsx`
(`onNewTicket` wiring), `web/src/components/PhoneTickets.tsx` (deleted by R-01),
related tests/helpers (`StudioPage.ts`, e2e modal/button assertions).
**Change:** Reduce modal to title-only (`Title` field, placeholder
`ticket title`, submit disabled on empty) and auto-select target board/column
like native `modals.rs`: selected project filter board, else director board,
else first project board; first non-Untriaged column by position else first
column. Remove Board/Column `<select>` fields, labels, options, and column
reload fetch used only for them. Remove visible `New ticket` buttons from
Studio board/overview headers; keep `N` / `ticket.create` shortcut opening the
modal targeting active context board. Keep `createTicket` API + server route.
**Acceptance:** New ticket modal has only title input and creates in
native-equivalent auto-target board/column; no New ticket button in Studio
board/sidebar; shortcut still opens modal/creates ticket; tests updated.

### R-12 — Info: read-only plain description (remove edit, copy, Markdown rendering) (W-17)

**Scope:** `web/src/components/InfoPanel.tsx` `DescriptionSection`,
`ReactMarkdown`/`remarkGfm` usage for description, `api.updateTicket` usage from
this component, tests. Coordinate dependency removal with R-18 (`PlansPanel`
also uses Markdown and is the only other importer of
`web/src/components/markdownComponents.tsx`).
**Change:** Render description as read-only plain text (wrapped/selectable like
native `ticket/render.rs` `body_text`), remove edit icon/textarea/autosize/
Cmd-Ctrl-Enter save/Esc cancel/copy-description button, and remove Markdown/GFM
rendering components here. Keep native-parity layout (stills, status, latest
notes/What changed, description, reporter, labels). Remove `updateTicket` call
from InfoPanel (and client export only if no other web caller after R-13/R-18).
Once R-18 also removes `PlansPanel`, remove `react-markdown` + `remark-gfm` from
`web/package.json`, lockfile, and Nix hashes if applicable, and delete the
orphaned `web/src/components/markdownComponents.tsx` (only `InfoPanel.tsx` and
`PlansPanel.tsx` import it — whichever of R-12/R-18 lands last deletes it).
**Acceptance:** No edit/copy controls or Markdown rendering for description;
description cannot be PATCHed from web Info; plain read-only text matches
native; `PATCH /api/tickets/{id}` server route remains untouched (CLI/server
still use it); tests updated.

### R-13 — Info: remove Session, Workspace, Pull request, and Ports sections (W-18, W-19, W-20, W-21)

**Scope:** `web/src/components/InfoPanel.tsx` Session, Workspace/`BranchRow`,
PR/`ReviewValue`/`ChecksValue`/`CopyPRLink`, Ports sections plus supporting
queries/mutations/copy helpers; `web/src/forwardedPort.ts` if only used here;
API client usage/exports for `repointSessionBranch` (`PATCH
/api/sessions/{id}/branch`) and `listPorts` (`GET /api/sessions/{id}/ports`)
if unused after R-16; **keep `api.prDetail`/`queryKeys.prDetail`** for R-16's
Tasks PR-check rows (do not remove these exports); tests.
**Change:** Remove Session metadata (Status/Session ID/Claude session/
Started/Stopped/cleanup), Workspace (Worktree/Branch repoint), Pull request
(number/title/state/review/checks/Slack link/polling), and Ports
(forwarded links/polling) sections and their supporting state/actions. Keep
native Info essentials: A/B stills, Status, What changed/latest notes,
Description, Reported by, Labels editor (add/remove/suggestions). Keep server
routes `/sessions/{id}/branch`, `/pr-detail`, `/ports`,
`/task-runs`/discovery untouched. PR-check data remains queried in Tasks by
R-16 when `session.pr_number` exists.
**Acceptance:** Info tab shows only native-parity sections; no PR-detail/ports/
branch-repoint requests from Info; labels/reporter/stills remain; `api.prDetail`
and `queryKeys.prDetail` remain exported and available for R-16 Tasks PR checks;
tests `ticketPane.test.ts`/`session-lifecycle.spec.ts` updated for Info sections
removed while PR-detail mocks move/remain for Tasks checks.

### R-14 — Stills: remove pin notes, click-to-answer, and inline Tune-it lab (W-22)

**Scope:** `web/src/components/StillsSection.tsx`,
`web/src/components/InfoPanel.tsx` props (`asking`, `labs`,
`initialLabOpen` if only used for stills/lab), `Studio.tsx`/`TicketView.tsx`
`requestedTab.openLab` plumbing (coordinate R-15), tests.
**Change:** Keep only native-parity A/B still display/toggle/images and labels
(`A is the earlier still, B the latest`, empty state). Remove coordinate pin
draft/add-note (`addFileNote`), pinned-notes list, `asking` click-to-answer
(`answerQuestion`), and `InlineTuneLab` parameter form/`runLab` action/A-B lab
toggle/notes. Labs remain available on top-level Labs tab. Remove web calls to
`addFileNote`/`answerQuestion`/`runLab` from stills only if no other UI uses
them (Director inbox/files top-level Labs keep server endpoints).
**Acceptance:** Clicking a still no longer adds a note or answers a question;
Info stills show A/B toggle/images only; no `addFileNote`/`answerQuestion`/
`runLab` calls from stills; Info props simplified; tests updated; server
file-note/answer/labs endpoints untouched.

### R-15 — WaitingOnYou: remove Later defer and Tune-in-lab link (W-23)

**Scope:** `web/src/components/studio/WaitingOnYou.tsx`,
`DirectorBody.tsx`, `Studio.tsx` (`hasLabs` prop query if only used for this,
`openLab` request plumbing), tests.
**Change:** Keep native-parity question cards: title link opens ticket Info,
option buttons with `(Recommended)` styling, free-text answer form (`Answer`).
Remove `Later` button, local `deferred` state/filtering/prop plumbing, and
`Tune in lab` button plus `hasStills`/`openLab` request plumbing and
`hasLabs`/`listLabs`/`getFileTicket` queries used only for it; coordinate
`openLab` removal with R-14. Keep inbox query and answer API/server endpoints
untouched.
**Acceptance:** No Later/defer state or Tune-in-lab button; questions stay
visible until answered; answering and recommended option still work; no
hasLabs/listLabs/getFileTicket queries from WaitingOnYou; tests updated.

### R-16 — Tasks: reduce to native read-only flat row list (W-24)

**Scope:** `web/src/components/TasksPanel.tsx`, API usage/exports for
`discoverTasks` (`GET /api/sessions/{id}/discover-tasks`), task runs
`listTaskRuns`/`startTaskRun`/`stopTaskRun` (`/api/sessions/{id}/task-runs`,
`DELETE /api/task-runs/{id}`), task output EventSource
(`/api/task-runs/{id}/output`), port helpers (`createPort`/`deletePort`/port
links) if unused after R-13, retained `api.prDetail`/`queryKeys.prDetail`
(`GET /api/sessions/{id}/pr-detail`) for PR-check rows, `Studio.tsx`/
`TicketView.tsx` plumbing, tests.
**Change:** Render jobs, task runs, and PR checks as simple read-only row list
(title + state tone + duration/meta) matching native `build_task_rows` output,
with loading/error/empty states equivalent to native cards. Keep job queries
(`listBoardJobs`/`listTicketJobs`, `/api/jobs?...`) for read-only rows. **Add
PR-check rows in Tasks** using `api.prDetail`/`queryKeys.prDetail` when
`session.pr_number` exists (enabled/polling only with a PR), matching native
`build_task_rows`: each failing check name with `failed`, plus `PR checks`
`passed · success/total` when no failures/pending or `running · success/total
passed` while pending; do not fetch pr-detail when there is no PR number. Keep
`prDetail` client export/query key (coordinated with R-13) and keep server
`/pr-detail` route/native Tasks usage untouched. Remove detected
`.vscode/tasks.json`/`launch.json` tasks and port links, Run buttons, start/stop
task-run mutations, output `EventSource` streaming, hide/output toggle, and
copy-output control. Remove other web client methods once no web caller remains;
keep server task/discovery/run/output/port routes.
**Acceptance:** Tasks tab is read-only; no run/stop/copy/output requests or
EventSource; rows match native row content including PR-check failing/passed/
running rows when `session.pr_number` exists; no pr-detail request without a PR
number; no detected-tasks UI or port links; loading/empty/error states remain;
tests updated (`ticketPane.test.ts` helper formatting retained + PR-check row
coverage, e2e Tasks coverage updated/moved for PR checks).

### R-17 — Diff: replace review layer with native-style per-file unified diff (W-25)

**Scope:** `web/src/components/DiffPanel.tsx`, `session/diffPanel.ts`, remove
`DiffReview.tsx`, `DiffStack.tsx`, `DiffFileTree.tsx`, `FileBlob.tsx`,
`InlineCommentBox.tsx`, reduce `diffPanelShared.ts`/remove `DIFF_UNSAFE_CSS`;
remove Shiki/`@pierre/diffs` integration and review-comment/viewed/localStorage
helpers; API usage/exports for `getSessionFile` (`GET /api/sessions/{id}/file`)
and `getSessionFileDiff` (`GET /api/sessions/{id}/file-diff`); coordinate with
R-06 because `DiffPanel.tsx` imports `useThemeMode`/`useContrast` (R-06 updates
those imports to dark-only or R-17 removes them); update
dependencies/locks/Nix hashes, CSS/tests.
**Change:** Render each changed file as file path + `+additions`/`-deletions`
header over a colored unified diff (hunk/add/delete/context/meta lines, base
label if needed, “no diff yet”/loading/error empty states), matching native
`render_ticket_diff`/`build_diff_file_code`. Keep `getSessionDiff`
(`GET /api/sessions/{id}/diff`) for the diff data. Remove file-tree sidebar and
collapse/scroll-spy, syntax highlighting, full-file “View file” blob fetch/
render, “Viewed” persistence/auto-unmark/collapse, collapsed-context expand
separators, inline review comments (create/edit/delete/persist), and “Copy
review”. Remove `@pierre/diffs` (and transitive Shiki if dead) from
`web/package.json`/lockfile and update Nix hashes if applicable.
**Acceptance:** Diff tab shows per-file headers and colored unified diff only;
no Shiki/`@pierre/diffs` import or blob/file-diff fetch; no sidebar/tree, viewed
state, context-expand controls, or comment/review UI/localStorage; no Copy
review; loading/no-diff/error states remain; tests/e2e updated; server `/diff`,
`/file`, `/file-diff` routes untouched.

### R-18 — Delete unreachable legacy non-Studio SessionView and PlansPanel code (W-26, W-27)

**Scope:** `web/src/components/SessionView.tsx`,
`session/SessionHeader.tsx`, `session/SessionTabBar.tsx`,
`session/SessionTabPanels.tsx`, `session/sessionTabs.ts`,
`session/useSessionTabs.ts`, `session/useSessionMutations.ts`,
`web/src/components/PlansPanel.tsx`,
`web/src/components/SessionCounter.tsx` (unreferenced in `web/src`/`web/tests`
— remove dead file), `web/src/components/markdownComponents.tsx` (orphaned
after R-12/R-18), `web/src/storage.ts` session tab helpers if only legacy,
`StudioIdleState.tsx` usage, tests.
**Change:** Since `TicketView` always passes `studioMode`, remove dead
non-Studio branches rather than keeping dual behavior: remove `studioMode` prop
branching that produces unreachable UI; delete legacy header action row/PR
chip/compact-ghost measurement/old Start-session banners; remove dead
`ensureSession` (`POST /api/tickets/{ticketId}/session`)/stop/restart/sync/merge/
done mutation handlers and strategy menu UI not used by Studio (verify live
Studio Start Session path and keep any hook/client method it or e2e fixtures
still use — e.g. `ensureSession` export/session start path must remain working);
delete `PlansPanel`, `plans` tab/order/query/sidebar branches and legacy
per-session tab persistence/`TAB_ORDER` machinery not used by Studio. Delete
unreferenced `SessionCounter.tsx`. Keep live behaviors: Studio ticket header
(meta tag + title + close/expand), Agent/Terminal/Diff/Tasks/Info tabs, idle
**Start Session**, `A` archive shortcut, and retained tab-next/prev shortcuts.
Remove Markdown deps only after R-12 also lands (coordinate
`react-markdown`/`remark-gfm` lock/Nix updates) and delete
`markdownComponents.tsx` once neither `InfoPanel` nor `PlansPanel` imports it.
**Acceptance:** No unreachable `studioMode=false` or Plans code remains; `Plans`
never appears in tab order/queries; `SessionCounter.tsx` and orphaned
`markdownComponents.tsx` are deleted; Studio ticket header has only close/expand
(no action row/PR chip); idle Start Session and archive shortcut still work;
typecheck and tests updated; server endpoints for session/ticket/plans actions
untouched.

### R-19 — Remove web-only app-shell error reporting fallback (optional/app-shell) (W-05)

**Scope:** `web/src/components/ErrorBoundary.tsx`,
`web/src/instrumentation/runtimeReport.ts`, `web/src/main.tsx` reporting
wiring, `postError` calls and `web/src/api/errors.ts` helper, tests.
**Change:** If strict 1:1 includes web app-shell diagnostics, remove the
“Something went wrong” fallback UI and automatic window/React-query/long-task
error reporting `POST /api/errors`. **Note:** this is not a Studio visual
surface and the backend may intentionally ingest web runtime errors; keep
`POST /api/errors`, `internal/errreport`, and server tests untouched in this
ticket and confirm with server owners before removing the client reporting.
**Acceptance:** If executed: web has no ErrorBoundary fallback screen and no
automatic runtime-error POSTs; if deferred: record it as an explicit accepted
divergence in this report/issue tracker; server error-ingest routes/tests
remain unchanged either way.

### R-20 — Remove Director board selector and persisted choice (W-28)

**Scope:** `web/src/components/studio/DriverChip.tsx` (`Board` label /
`Director board` `<select>`, `withDirector`/`onChoose` props),
`web/src/components/studio/DirectorDock.tsx` prop threading,
`web/src/components/Studio.tsx` (`chosenDirector`/`onChooseDirector` props,
`localChosen`/`setChosen`, `DIRECTOR_BOARD_KEY`/`studio.director.board`
localStorage read/write, `withDirector` plumbing),
`web/src/App.tsx` (`chosenDirector`/`onChooseDirector`, `DIRECTOR_BOARD_KEY`,
`withDirector`, `directorBoard`), `web/src/components/studioHelpers.ts` if
chosen fallback simplifies, e2e `web/tests/e2e/director-pane.spec.ts`, tests.
**Change:** Remove the web-only director board chooser from the driver chip and
its prop/state/localStorage plumbing. Auto-select the director like native
`native/linux/src/protocol.rs::pick_director_board`: the repo-root director
board (`!project_dir`) else first director board; keep the selected id flowing
to the director terminal/inbox/settings/director queries. Keep driver-chip
harness switch/start/stop and other Director dock behavior intact (do not
remove native-core dock content). Remove/update the e2e test that switches
boards via the `Director board` combobox; keep terminal/answer tests for the
auto-selected director.
**Acceptance:** Driver chip popover has no Board label/`Director board` select
and no `withDirector`/`onChoose`/`onChooseDirector` plumbing remains; nothing
reads/writes `studio.director.board`; Studio uses the repo-root-else-first
director automatically; typecheck/lint/unit/e2e updated; server director routes
untouched.

### R-21 — Stop writing waiting count into browser tab title (W-29)

**Scope:** `web/src/components/studio/DirectorDock.tsx` `document.title`
`useEffect` (lines 104–110), optional `web/index.html` static `<title>`, tests.
**Change:** Delete the `useEffect` that normalizes `document.title` and
prefixes `(${waiting}) ` when waiting items exist; keep the folded dock waiting
count, `WAITING ON YOU` header, and `useInbox` query unchanged. The page title
is then static from `web/index.html` (`<title>Studio</title>`); set it to
`Agentic Kanban` to match native's static window title (`ui/mod.rs:586`), or
leave it static and record the copy difference in §3.
**Acceptance:** `DirectorDock` never reads or writes `document.title`; changing
waiting counts does not produce a `(N)` tab-title prefix or mutate the title;
the static page title matches the chosen native-aligned copy; waiting count
still renders in the dock/header; no API/CSS/server changes; typecheck/lint/
tests updated.

### R-22 — Remove web-only Board header strip (W-30)

**Scope:** `web/src/components/studio/StudioBoard.tsx:134–149` header row,
`onNewTicket` prop coordination with W-16/R-11, tests.
**Change:** Delete the `h-10` header `div` containing the uppercase `Board`
label and right-aligned action area (including the `New ticket` button if still
present), leaving the `<section aria-label="Board">` columns region and empty
state as the board view root to match native `build_board_view` (root box +
scrolled columns only). Coordinate with R-11: if R-11 has already removed the
`New ticket` button/`onNewTicket` prop, delete the empty action wrapper with
the header row; keep the `N` shortcut/new-ticket modal.
**Acceptance:** Studio board renders columns without the 40px `Board` header
strip, header label, or header action row; the `Board` columns region and
`No projects yet.` empty state still work; no visible New ticket button in the
board header; no API/CSS/server changes; tests updated (`StudioPage.ts`
`boardView` region assertions retained, header assertions removed).

---

## 5. Suggested sequencing

1. **Isolated deletions first:** R-01 phone, R-02 push/PWA, R-03 dev toolbar,
   R-10 archived drawer, R-18 dead legacy code/Plans (coordinate R-12/R-18
   Markdown dependency cleanup), R-20 director board selector, R-21 tab-title
   waiting prefix.
2. **Settings alignment:** R-04 keybindings, R-05 tabs/footer, R-06 appearance,
   R-07 terminal bg, R-08 director extras, R-09 board settings.
3. **Create flows:** R-11 new-ticket title-only/buttons and R-22 Board header
   strip (coordinate R-11/R-22 on the StudioBoard `New ticket` button and
   `onNewTicket` prop).
4. **Ticket Info/stills/inbox:** R-12 description, R-13 extra sections, R-14
   stills extras, R-15 inbox extras.
5. **Heaviest parity work last:** R-16 Tasks simplification/PR-check rows and
   R-17 Diff review-layer replacement; these remove the largest frontend
   dependencies (`@pierre/diffs`/Shiki; Markdown deps already handled by
   R-12/R-18) and should include lockfile/Nix hash updates where applicable.
   Coordinate R-16 with R-13 (retain `prDetail`/`queryKeys.prDetail`) and R-17
   with R-06 (DiffPanel appearance imports). Run frontend
   typecheck/lint/format/unit/e2e and Go tests after dependency/server-adjacent
   changes even though server endpoints stay untouched.
6. Decide R-19 explicitly as either removal or documented accepted divergence.
7. Separately plan the **native features web lacks** pass (§2) — Research tab
   and director staff terminal tabs, header harness usage rings, Settings
   Director board-name label, classic Insights sections/charts, terminal source
   selector (requires a browser/server design), server setup/Server URL tab,
   native config portability, and remaining shortcut/clipboard UX differences
   (including the four native-only shortcut actions).

## 6. Explicitly not listed as removals

- **Native-only features** in §2 (Research tab, director staff terminal tabs,
  header harness usage rings, Settings Director board-name label, classic
  Insights sections/charts, terminal “Colors and font from” source selector,
  server setup/connect + Settings Server URL, `native.toml` persistence, native
  shortcut focus/clipboard interactions and four native-only shortcut actions).
  Removing native code or adding these to web is out of scope for this removal
  pass; they are gaps for the later “web matches native” direction.
- **Shared behaviors verified as native parity:** Progress compare/wipe/zoom/
  delete/pairs/sidebar, Labs workspace, model-efficiency insights,
  board/overview/queue-chip/filter behavior (including all/project filter and
  label/reporter filters), director dock driver/harness/limits/pause/brief/
  waiting answers (except W-28 web-only board selector and the native-only staff
  tabs/rings/board-name label above), ticket tabs Agent/Terminal/Diff/Tasks/
  Info core (Tasks PR-check rows are a removal-pass requirement in R-16, not a
  deferred gap), stills A/B display, Info status/notes/reporter/labels,
  new-board fields, floating ticket drawer + drag persistence, and the idle
  Start Session flow.
- **Go server endpoints:** none are proposed for removal. Required rows identify
  server consumers (CLI, internal client, director/director-adjacent services,
  native client, server tests, filesync/errreport) so web-only tickets remove
  only UI/client usage and leave shared server behavior intact.
