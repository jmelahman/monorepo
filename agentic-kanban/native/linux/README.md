# Agentic Kanban — Native Linux Client

A native Linux desktop client for [Agentic Kanban](../../README.md), built with Rust, GTK4, libadwaita, and VTE4.

It connects to a running `kanban serve` instance (local or remote) and provides a Studio workspace with native VTE terminals instead of an embedded browser:

- **Top bar** — `STUDIO` / `PROGRESS` / `INSIGHTS` / `RESEARCH` tabs, the project filter (one project or all; stays put across tabs), the waiting-on-you counter, and Settings.
- **PROGRESS tab** — every camera (stills sharing a caption) as one card in a scrollable grid: its first version as **BEFORE** beside its latest as **AFTER**, both letterboxed into the same 16:9 box so neither is cropped or zoomed relative to the other. A camera with one still shows *only one version* on the BEFORE side. A left sidebar, styled like Research's, lists **All cameras** (the grid, selected on landing) and then each camera with a thumbnail of its latest still and its version count; the selected entry is highlighted. Click a camera in the sidebar or a card in the grid to open that camera large, with its whole timeline (scrubber, Prev/Next, thumbnails); the sidebar stays beside it, and **All cameras** goes back to the grid.
- **RESEARCH tab** — markdown reports from each board's `.board/research/<slug>.md`, written by the researcher staff agent: a narrow, collapsible per-board topic list beside a document view (styled headers, readable paragraphs/lists, **bold**, *italic*, inline `code` chips, links opened in the browser, bare URLs, GFM pipe tables with aligned columns, monospace code fences). The sidebar also has an **Ask project staff** composer for the selected project's staff agent, showing whether it is available. Unsent questions stay in the box until the server acknowledges delivery, failed sends offer **Retry**, and the report list refreshes after delivery. It refreshes on connect, when the tab is selected, and while open so new reports appear.
- **Main section** — opens on the board:
  - **Board view** — the boards' columns in workflow order (Backlog, Ready, Doing or In Progress, Review, any other column, then Done; only columns some board has) with a card per ticket, merged across the selected project or all projects, with the same *waiting on you* and session tags as the sidebar. Clicking a card opens that ticket in a floating overlay drawer docked on the right edge of the board, without squeezing or reflowing the board columns behind it; clicking another visible card swaps the drawer's ticket, and the board stays visible and interactive. Drag the drawer's left-edge handle to resize it (clamped live so the board stays usable); the width is remembered in `native.toml` (`ticket_sidebar_width`). Close it with **Close**, `Esc` (when focus is not inside a terminal) or `Ctrl+Shift+W`, or press **Maximize ticket** in its header to open the ticket beside the list. **Restore ticket** returns it to the sidebar with the board scroll intact; **Close** returns to the board without a ticket.
  - **Sidebar + ticket view** — the ticket list on the left, live via Server-Sent Events (`/api/events`), and the selected ticket on the right. Its header is a mono tag (project · lane · column) above the title, with five tabs:
    - **Agent** — the worker's own terminal under a `driver · worktree` line. You type into it directly; there is no separate composer. It attaches with `/ws/sessions/{id}/pty?attach=existing`, so opening a ticket never starts an agent: with no agent running the tab says so and offers **Start Session**, the only control in the pane that starts one. A ticket opens on Agent when its worker is running, otherwise on Info.
    - **Terminal** — a plain shell in the ticket's worktree (`/ws/sessions/{id}/shell`), while its session is running.
    - **Info** — the ticket's stills with an **A/B** toggle (B is the latest still, A the one before), or *No stills yet*; then **Status** and **What changed** (the latest notes), then the description.
- **API version banner** — on connect the app asks the server's `/api/version`. If the server speaks an older or newer API than the app was built for, a banner under the top bar says so (*Server is older than this app … deploy master*) instead of letting missing endpoints fail silently. See [API versions](../../docs/guide/api-versions.md).
- **Director (bottom, full width)** — the dock header switches between **DIRECTOR** (the director agent's terminal, `/ws/boards/{id}/director`) and **TERMINAL** (a plain shell at the board's checkout, `/ws/boards/{id}/shell`). The director stays routed to the repo-root director board while staff tabs follow the selected project's configured staff agents. The shell inherits the ticket terminal's PTY plumbing, styling and sandbox policy (`[sandbox]` config, or host when disabled), and stays alive per board across tab switches until it exits or the server stops. The driver chip holds the director harness switch and start/stop controls, and open questions appear in a **Waiting on you** column beside the terminal. Drag the divider to resize it; the height is remembered. **Fullscreen** (`Ctrl+Shift+F`) expands the director to fill the Studio area (toggling back with **Restore** restores the split height), and **Hide** (`Ctrl+Shift+D`) collapses it to a thin bar that still shows the director's state and waiting count.

| Board view | Sidebar + ticket view |
|---|---|
| ![Board view](screenshots/studio-board.png) | ![Sidebar + ticket view](screenshots/studio-ticket.png) |
| **Floating ticket sidebar over the Board view** | **Sidebar swapped to another ticket** |
| ![Board view with a ticket in a floating overlay drawer on the right](screenshots/ticket-sidebar-overlay.png) | ![The sidebar now showing a different ticket](screenshots/ticket-sidebar-swapped.png) |
| **Director hidden** | **Settings: Terminal section** |
| ![Director hidden](screenshots/studio-director-hidden.png) | ![Settings with the Terminal section](screenshots/studio-settings-terminal.png) |
| **Settings: Director section** | **Editing the brief** |
| ![Settings with the Director section](screenshots/studio-settings-director.png) | ![The brief editor over Settings](screenshots/studio-settings-brief.png) |
| **Director: Terminal tab** | |
| ![Terminal tab with a shell at the board checkout](screenshots/director-terminal.png) | |

| Ticket: Agent | Ticket: Terminal |
|---|---|
| ![Agent tab attached to the worker's terminal](screenshots/ticket-agent.png) | ![Terminal tab with a shell in the worktree](screenshots/ticket-terminal.png) |
| **Ticket: Info, still B** | **Ticket: Info, still A** |
| ![Info tab showing still B](screenshots/ticket-info.png) | ![Info tab showing still A](screenshots/ticket-info-a.png) |
| **Done ticket: no agent running** | **Done ticket: no stills yet** |
| ![Agent tab on a Done ticket, no agent started](screenshots/ticket-done-agent.png) | ![Info tab with no stills](screenshots/ticket-done-info.png) |
| **Ticket: Diff** | **Ticket: Tasks** |
| ![Diff tab: per-file +/- counts over a colored unified diff against master](screenshots/ticket-diff.png) | ![Tasks tab: the ticket's jobs and task runs with state and duration](screenshots/ticket-tasks.png) |
| **Agent exited** | **Server older than the app** |
| ![Agent tab when the worker's agent has exited](screenshots/ticket-exited-agent.png) | ![Banner: the server is older than this app, deploy master](screenshots/api-version-banner.png) |
| **Visual polish: before (Agent)** | **Visual polish: after (Agent)** |
| ![Before: smaller sans chrome, monochrome nav/selection/tabs, padded ticket terminal](screenshots/polish-before-ticket-agent.png) | ![After: larger UI text in the terminal font, sky accent chrome, flush ticket terminal](screenshots/polish-after-ticket-agent.png) |
| **Visual polish: before (Terminal)** | **Visual polish: after (Terminal)** |
| ![Before: padded ticket shell terminal](screenshots/polish-before-ticket-terminal.png) | ![After: flush ticket shell terminal with accented active tab](screenshots/polish-after-ticket-terminal.png) |
| **Visual polish: after (Settings)** | |
| ![After: Settings overlay with larger terminal-font text and sky accents](screenshots/polish-after-settings.png) | |

## Build & Run (Nix)

Build the package without creating a `result` symlink:

```sh
nix build ./native/linux --no-link
```

Or run it directly:

```sh
nix run ./native/linux
```

Pass a server URL for a single launch without modifying saved config:

```sh
nix run ./native/linux -- --server http://127.0.0.1:7474
# or
KANBAN_NATIVE_SERVER=http://127.0.0.1:7474 nix run ./native/linux
```

## Stable Release Install & Naming Split

Build and install a release binary of the native desktop client without touching `~/.local/bin/kanban` or `~/.local/bin/kanban-server`:

```sh
./native/linux/install.sh
```

This builds `agentic-kanban-native` with `cargo build --release --locked` (auto-entering `nix develop ./native/linux` if `cargo` is missing), installs it atomically to `~/.local/bin/kanban-desktop`, and writes `~/.local/share/applications/kanban-desktop.desktop` from `kanban-desktop.desktop.in` (`Name=Kanban`, `StartupWMClass=dev.jmelahman.AgenticKanban`).

Options:

- `--bin-dir <dir>` (or `KANBAN_BIN_DIR=<dir>`) — install into a custom directory instead of `~/.local/bin`.
- `--name <name>` — installed binary and `.desktop` basename (default `kanban-desktop`; refuses `kanban` and `kanban-server`).
- `--nix` — build via `nix build ./native/linux` with a GC root under `${XDG_DATA_HOME:-~/.local/share}/agentic-kanban/native-desktop-result`.
- `--no-desktop` — skip installing the `.desktop` entry.
- `--uninstall` — remove the installed binary, GC root (if any), and `.desktop` entry.

### Proposed Naming Split (no symlink migration performed)

| Name | Role | Current state |
| --- | --- | --- |
| `kanban` | CLI client (`kanban ticket`, `kanban files`, `kanban friction`, git signing) | Unchanged symlink to `kanban-server` |
| `kanban-server` | Go backend (`kanban-server serve`, systemd service) | Unchanged |
| `kanban-desktop` (`"Kanban"` app) | Native GTK4/VTE release desktop client | Installed independently by `./native/linux/install.sh` |

Keeping `kanban` dedicated to the CLI/server avoids surprising worker sessions, scripts, or systemd units that call `kanban`. The older dispatcher installer below (`./scripts/install-native.sh`) is left intact pending explicit approval before any `~/.local/bin/kanban` symlink migration.

## Install (`kanban` Launcher — legacy dispatcher)

Install the native client alongside the `kanban` CLI/server using the installer script from the repository root:

```sh
./scripts/install-native.sh
```

This builds `agentic-kanban-native` via Nix (with a GC root under `${XDG_DATA_HOME:-~/.local/share}/agentic-kanban/native-result`), migrates an existing `~/.local/bin/kanban` Go binary to `~/.local/bin/kanban-server` atomically, symlinks `~/.local/bin/agentic-kanban-native`, and installs the `native/linux/bin/kanban` dispatcher at `~/.local/bin/kanban`.

With the dispatcher installed:

- `kanban` or `kanban --server <url>` (also `--server=<url>`) launches `agentic-kanban-native`.
- `kanban <subcommand> ...` (including `kanban serve`, `kanban ticket`, `kanban files`, `--help`, `--version`, and git SSH signing `-Y`) execs `kanban-server`.

Options:

- `--bin-dir <dir>` (or `KANBAN_BIN_DIR=<dir>`) — install into a custom directory instead of `~/.local/bin`.
- `--native-bin <path>` — symlink an already-built `agentic-kanban-native` binary instead of running `nix build`.
- `--uninstall` — remove the dispatcher and native symlink, restoring `kanban-server` back to `kanban`.

The dispatcher looks for sibling `agentic-kanban-native` and `kanban-server` binaries next to itself first, then falls back to `PATH` (or `KANBAN_NATIVE_BIN` / `KANBAN_SERVER_BIN` overrides).

## Configuration

On first launch (when no server URL is configured or passed via CLI/env), the client shows a setup screen to enter your kanban server URL (`http://` or `https://`).

Settings are stored as TOML at:

```text
${XDG_CONFIG_HOME:-~/.config}/agentic-kanban/native.toml
```

Set `KANBAN_NATIVE_CONFIG` to override the config file path.

Example `native.toml`:

```toml
server_url = "http://127.0.0.1:7474"
director_height = 320  # bottom director pane height, saved when you drag its divider
ticket_sidebar_width = 560  # floating ticket sidebar width over the Board view, saved when you drag its left-edge handle
```

### Director Settings

The **Director** tab of **Settings** (`Ctrl+Shift+P`) controls
the director board. Every control writes through the
server, so the change lands in that board's `.board/board.json` (or
`.board/director.md`) and other clients see it:

- **Director runs on** — Claude Code, Antigravity or OpenCode (`POST /director/agent`).
  The director restarts on the new agent if it was running.
- **Workers run on** — *Director picks*, Claude Code, Antigravity or OpenCode
  (`director.worker_harness`); a fixed choice applies to every worker it starts.
- **The director may** — start and stop workers, submit jobs, land finished
  tickets (each unchecked one goes in `director.forbid`, and the server refuses
  the director that action), and **Run the board on its own** (operator mode,
  applied when it next starts).
- **Brief** — **Edit** opens `.board/director.md` in an editor over Settings;
  **Save** writes it (`PUT /director/brief`). `Esc` closes the editor first.
- **Workers at once** and **Jobs per hour** — `director.max_sessions` and
  `director.max_jobs_per_hour`, sent once the slider rests.
- **Pause everything** — stops all directors, blocks new worker starts and
  auto-review across every board, and resumes everything when turned off.

![Paused, with landing allowed and five workers at once](screenshots/studio-settings-paused.png)

### Terminal Colors & Font

The director and ticket terminals use the colors and font from your terminal
emulator's config:

1. **Ghostty** — `${XDG_CONFIG_HOME:-~/.config}/ghostty/config`: `foreground`,
   `background`, `cursor-color`, `cursor-text`, `selection-foreground`,
   `selection-background`, `palette = N=#hex`, `font-family`, `font-size`.
   `theme = <name>` is looked up in `~/.config/ghostty/themes`, then the
   install's `share/ghostty/themes`; keys in the config override the theme.
2. **kitty** — `kitty.conf`: `foreground`, `background`, `cursor`,
   `selection_foreground`, `selection_background`, `color0`–`color15`,
   `font_family`, `font_size`.
3. **Built-in** Studio palette (IBM Plex Mono 13px on black).

Unsupported keys are ignored and a broken config never stops the client. The
Studio black background is kept unless you turn on **Use the terminal's
background**.

The **Terminal** tab of **Settings** (`Ctrl+Shift+P`) picks the source (defaulting to
whichever config is found), overrides the text color, font family and size,
and applies changes live (including updating the UI chrome's font family live so
chrome and terminals match). The **Appearance** tab holds the accent color
presets. Settings remembers the last tab while the app is running and focuses
the first field of the shown tab. They are saved under `[terminal]` in `native.toml`:

```toml
[terminal]
source = "ghostty"        # "ghostty", "kitty" or "builtin"
foreground = "#ff0000"
font_family = "JetBrains Mono"
font_size = 12.0
use_terminal_background = false
```

Point the client at other config files with `KANBAN_NATIVE_GHOSTTY_CONFIG`,
`KANBAN_NATIVE_GHOSTTY_THEMES` (an extra themes directory, searched first) and
`KANBAN_NATIVE_KITTY_CONFIG`. `KANBAN_NATIVE_APP_ID` changes the GTK
application id, so a second instance (for example under `xvfb-run`) does not
hand off to an already running one.

## Keyboard Shortcuts

Settings → **Shortcuts** lists these bindings and lets you change **Command palette**.
Enter an unused chord and press Enter to save; leave it blank to reset. Bare-letter
shortcuts (`N`, `B`, `A`) only fire outside terminals and text fields.

| Shortcut | Action |
| --- | --- |
| `Ctrl+Alt+PageDown` | Next tab |
| `Ctrl+Alt+PageUp` | Previous tab |
| `Ctrl+Shift+F` | Toggle director fullscreen |
| `Ctrl+Shift+D` | Hide or show the director |
| `Ctrl+Shift+B` | Maximize or restore the open ticket |
| `Ctrl+K` | Command palette (outside terminals, text fields, and dialogs) |
| `Ctrl+Shift+W` | Close the open ticket |
| `Ctrl+Shift+R` | Refresh everything from the server |
| `Ctrl+Shift+P` | Open Settings on its last tab (server URL, director, terminal colors and font, appearance, shortcuts) |
| `B` | New board |
| `N` | New ticket |
| `A` | Archive ticket |
| `Esc` | Close the ticket sidebar or dialog (sidebar only when focus is not inside a terminal) |
| `Ctrl+Shift+C` | Copy terminal selection to clipboard |
| `Ctrl+C` | Copy terminal selection to clipboard (or send `SIGINT` when nothing is selected) |
| `Ctrl+Shift+V` | Paste from clipboard into terminal |

### Terminal Selection & Copy

- **Mouse drag** selects text in the director and ticket terminals and copies it to `PRIMARY` for middle-click paste.
- **`Shift+drag`** (and `Shift` + double/triple-click) forces local text selection even when an agent or director TUI enables terminal mouse reporting.
- **Right-click** opens the **Copy / Paste** context menu without altering the current selection (even when mouse reporting is active).
- **Copies made inside a session** reach the desktop clipboard: the client honors OSC 52 clipboard writes, which is how Claude Code copies its own drag selection (when it enables mouse reporting) and how sandboxed tools such as `kanban` copy. Clipboard reads (OSC 52 queries) are never answered.

## Development

Enter the Nix development shell (provides `rustc`, `cargo`, `clippy`, `rustfmt`, `pkg-config`, `watchexec`, `xvfb-run`, GTK4, libadwaita, and VTE4):

```sh
nix develop ./native/linux
```

### Hot-Dev Runner

Build output goes to `native/linux/target` in each checkout. Kanban worker sessions leave `CARGO_TARGET_DIR` unset, so parallel builds in different worktrees don't share a lock or a binary.

Use `dev.sh` to automatically rebuild and restart the native client against a running server whenever Rust or Cargo files change:

```sh
./native/linux/dev.sh
# or target a different server URL:
./native/linux/dev.sh --server http://127.0.0.1:7474
```

`dev.sh` watches `src/`, `Cargo.toml`, and `Cargo.lock` with `watchexec --restart`. If `cargo` or `watchexec` is not already on `PATH`, it automatically re-execs inside `nix develop ./native/linux`.

From `native/linux/`:

```sh
cargo run -- --server http://127.0.0.1:7474
./scripts/test.sh          # runs cargo test under xvfb-run with KANBAN_REQUIRE_DISPLAY=1
cargo test                 # plain run; skips real-window GTK tests when no display is set
cargo clippy -- -D warnings
cargo fmt --check
```

`./scripts/test.sh` passes extra arguments straight to `cargo test` (for example `./scripts/test.sh live_updates_keep_real_gtk_scroll_and_focus` or `./scripts/test.sh -- --nocapture`), auto-enters `nix develop ./native/linux` if `cargo` or `xvfb-run` is missing, and fails instead of skipping if no display is available.

### Screenshots

The screenshots above are taken headless, against a scratch `kanban serve
--addr 127.0.0.1:<free port> --data-dir <temp dir>` with a stub `claude`/`agy`
script first on `PATH`, never the live server or your desktop:

```sh
unset WAYLAND_DISPLAY DISPLAY
Xvfb :91 -screen 0 1600x1000x24 -nolisten tcp &
DISPLAY=:91 GDK_BACKEND=x11 GSK_RENDERER=cairo KANBAN_NATIVE_CONFIG=/tmp/shots/native.toml \
  cargo run -- --server http://127.0.0.1:<port> --app-id dev.scratch.shots --non-unique &
DISPLAY=:91 xdotool mousemove <x> <y> click 1     # open a ticket / tab
DISPLAY=:91 import -window "$(DISPLAY=:91 xdotool search --name 'Agentic Kanban' | head -1)" shot.png
```

`Xvfb`, `xdotool` and `import` come from `nix shell nixpkgs#xorg.xorgserver
nixpkgs#xdotool nixpkgs#imagemagick`. `GSK_RENDERER=cairo` gives a
non-blank capture on Xvfb, which has no GPU. Open each PNG to check it before
committing. PNGs are git-ignored by default, so add them with `git add -f`.

### Source Layout

- `bin/kanban` — Lightweight POSIX dispatcher routing bare `kanban` / `--server <url>` to `agentic-kanban-native` and all other invocations to `kanban-server`.
- `dev.sh` — `watchexec` hot-reload runner for local Rust/GTK development.
- `scripts/test.sh` — runs `cargo test` under `xvfb-run` with `KANBAN_REQUIRE_DISPLAY=1` so real-window GTK tests always execute instead of skipping.
- `src/main.rs` — Application entrypoint, CSS styling, and `--server` / `KANBAN_NATIVE_SERVER` parsing.
- `src/config.rs` — TOML config persistence (`native.toml`) and server URL normalization.
- `src/api.rs` — HTTP API client and reconnecting SSE stream.
- `src/protocol.rs` — WebSocket URL/Origin helpers, PTY resize framing, SSE parser, and board/director grouping logic.
- `src/pty_ws.rs` — Async WebSocket bridge for director and session PTYs.
- `src/term_theme.rs` — Ghostty/kitty config parsing and terminal color/font resolution.
- `src/terminal.rs` — `vte4::Terminal` widget wrapper with styling, input forwarding, and resize tracking.
- `src/ui/mod.rs` — Studio window: top bar, main-section stack, director divider, actions and shortcuts.
- `src/ui/board.rs` — Board view: columns merged across projects, ticket cards.
- `src/ui/overview.rs` — Sidebar ticket list and the project / director dropdowns.
- `src/ui/insights.rs` — Insights screen: throughput, spend, quality loop, workforce, reliability over 24h or 7d.
- `src/ui/ticket.rs` — Ticket pane (header, Agent / Terminal / Diff / Tasks / Info tabs; attaches only to a running agent).
- `src/ticket_view.rs` — Pure helpers for the ticket pane (header tag, A/B still pairing, status, latest notes).
- `src/ui/director.rs` — Bottom director pane, hidden-state bar, and waiting-on-you inbox.
- `src/ui/dialogs.rs` — Setup, offline, placeholder, and Settings views.
- `src/ui/director_prefs.rs` — the Settings overlay's Director section and the brief editor.
- `src/ui/terminal_prefs.rs` — the Settings overlay's Terminal section.
- `src/shortcuts.rs` — the shared shortcut action table (Settings, accels, README).
- `src/ui/form_modal.rs` — the new-ticket / new-board forms behind `N` and `B`.
- `src/theme.rs`, `src/studio.css` — Studio black flat theme.
