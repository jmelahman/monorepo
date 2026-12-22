#!/usr/bin/env bash
# The e2e backend, cut off from the machine it runs on: its own HOME, data
# directory, git config and agent CLIs, so the developer's Claude usage,
# global git hooks and live kanban never reach a spec. Not --in-memory, which
# skips file sync and leaves hand-written .board tickets without a database id.
#
#   serve.sh <port> [listen host]    (from the project root)
#
# scripts/demo-server.sh runs this too.
set -euo pipefail

port=$1
host=${2:-}
# Short and outside $TMPDIR: the PTY holders' Unix socket paths live under it.
# Fixed per port, so each launch clears what the last one left.
root=/tmp/kanban-e2e-server-$port
# Only the previous launch's PTY holders, which outlive their server.
pkill -f "$root/data/ptys/" || true
rm -rf "$root"
mkdir -p "$root/home" "$root/data" "$root/agents"

# Build before HOME moves, or Go would start from an empty module cache.
go build -o "$root/kanban" .

# Stand-ins for the harness CLIs: a terminal that stays open, and no quota.
for name in claude codex agy opencode; do
	cat >"$root/agents/$name" <<'STUB'
#!/bin/sh
case "${1:-}" in
--version) echo "0.0.0-e2e" ;;
usage | stats) exit 1 ;;
*)
	echo "e2e stand-in agent"
	exec cat
	;;
esac
STUB
	chmod +x "$root/agents/$name"
done

cat >"$root/gitconfig" <<'GIT'
[user]
	name = kanban e2e
	email = e2e@example.com
GIT

# The caller may itself be a kanban worker or an agent session.
while IFS= read -r v; do unset "$v"; done < <(env | sed -nE 's/^((KANBAN|CLAUDE|ANTHROPIC|CODEX|OPENCODE|XDG)_[A-Za-z0-9_]*)=.*/\1/p')

# No ssh agent: tests don't push, and its socket may not be bindable.
exec env HOME="$root/home" XDG_DATA_HOME="$root/home/.local/share" \
	CLAUDE_CONFIG_DIR="$root/home/.claude" \
	KANBAN_AGENTS_BIN="$root/agents" SSH_AUTH_SOCK= \
	GIT_CONFIG_GLOBAL="$root/gitconfig" GIT_CONFIG_SYSTEM=/dev/null \
	"$root/kanban" serve --addr="$host:$port" --data-dir="$root/data"
