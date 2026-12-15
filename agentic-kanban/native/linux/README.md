# Agentic Kanban — Native Linux Client

A native Linux desktop client for [Agentic Kanban](../../README.md), built with Rust, GTK4, libadwaita, and VTE4.

It connects to a running `kanban serve` instance (local or remote) and provides a three-pane Studio workspace with native VTE terminals instead of an embedded browser:

- **Tickets sidebar (left)** — Project filter dropdown and live ticket list kept in sync via Server-Sent Events (`/api/events`).
- **Director pane (centre)** — Director board switcher, start/pause controls, **Needs You** inbox for answering open questions, and a VTE4 terminal attached to the director PTY (`/ws/boards/{id}/director`).
- **Ticket pane (right, closable)** — VTE4 terminal attached to the ticket's agent session (`/ws/sessions/{id}/pty`), plus an **Info** tab with the ticket description, session metadata, and notes.
- **Browser handoff** — Header button to open the web UI in your default browser for stills, labs, and progress views.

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
chosen_director_board_id = 1
```

## Keyboard Shortcuts

| Shortcut | Action |
| --- | --- |
| `Ctrl+Shift+P` | Open Preferences (change server URL) |
| `Ctrl+Shift+R` | Refresh / reconnect |
| `Ctrl+Shift+W` | Close selected ticket pane |

## Development

Enter the Nix development shell (provides `rustc`, `cargo`, `clippy`, `rustfmt`, `pkg-config`, GTK4, libadwaita, and VTE4):

```sh
nix develop ./native/linux
```

From `native/linux/`:

```sh
cargo run -- --server http://127.0.0.1:7474
cargo test
cargo clippy -- -D warnings
cargo fmt --check
```

### Source Layout

- `src/main.rs` — Application entrypoint, CSS styling, and `--server` / `KANBAN_NATIVE_SERVER` parsing.
- `src/config.rs` — TOML config persistence (`native.toml`) and server URL normalization.
- `src/api.rs` — HTTP API client and reconnecting SSE stream.
- `src/protocol.rs` — WebSocket URL/Origin helpers, PTY resize framing, SSE parser, and board/director grouping logic.
- `src/pty_ws.rs` — Async WebSocket bridge for director and session PTYs.
- `src/terminal.rs` — `vte4::Terminal` widget wrapper with dark palette, input forwarding, and resize tracking.
- `src/ui.rs` — GTK4/libadwaita Studio window, setup/offline views, inbox cards, and preferences dialog.
