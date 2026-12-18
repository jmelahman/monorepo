#!/usr/bin/env bash
# Hot-dev runner for the native Linux client.
# Builds then execs `agentic-kanban-native` directly under watchexec so restarts
# terminate the running app instead of orphaning it.
set -euo pipefail

script_dir="$(cd -- "$(dirname -- "$(readlink -f "${BASH_SOURCE[0]}")")" && pwd)"
server_url="${KANBAN_NATIVE_SERVER:-http://127.0.0.1:7474}"

usage() {
	cat >&2 <<EOF
Usage: $0 [--server <url>]

Watches native/linux Rust sources and rebuilds/restarts agentic-kanban-native
on changes. Automatically enters \`nix develop ./native/linux\` if cargo or
watchexec is not on PATH.

Options:
  --server <url>   Kanban server URL (default: \$KANBAN_NATIVE_SERVER or http://127.0.0.1:7474)
  -h, --help       Show this help message
EOF
	exit 2
}

orig_args=("$@")
while [ "$#" -gt 0 ]; do
	case "$1" in
	--server)
		[ "$#" -ge 2 ] || usage
		server_url="$2"
		shift 2
		;;
	--server=*)
		server_url="${1#--server=}"
		shift
		;;
	-h | --help)
		usage
		;;
	*)
		usage
		;;
	esac
done

if ! command -v watchexec >/dev/null 2>&1 || ! command -v cargo >/dev/null 2>&1; then
	if [ "${KANBAN_DEV_IN_NIX_SHELL:-0}" != "1" ] && command -v nix >/dev/null 2>&1; then
		exec env KANBAN_DEV_IN_NIX_SHELL=1 \
			nix develop "$script_dir" --command "$script_dir/dev.sh" "${orig_args[@]}"
	fi
	echo "dev.sh requires cargo and watchexec (run inside 'nix develop ./native/linux')." >&2
	exit 1
fi

cd "$script_dir"
echo "Watching $script_dir (server: $server_url)..."
# shellcheck disable=SC2016 # expansions run inside the child bash, not here
exec watchexec \
	--shell=none \
	--restart \
	--watch src \
	--watch Cargo.toml \
	--watch Cargo.lock \
	--exts rs,toml,lock \
	-- bash -c 'cargo build --quiet && { pkill -f "[t]arget/debug/agentic-kanban-native" 2>/dev/null || true; exec "${CARGO_TARGET_DIR:-target}/debug/agentic-kanban-native" -- --server "$1"; }' _ "$server_url"
