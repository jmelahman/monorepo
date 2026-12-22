#!/usr/bin/env bash
# A throwaway kanban with sample data, for looking at the UI.
#
#   scripts/demo-server.sh [port]    (inside the devShell)
#
# The backend is the e2e one (web/tests/e2e/fixtures/serve.sh), so it shares
# nothing with this machine's kanban. serve.sh builds it without the UI, so
# Vite serves that, proxying /api and /ws, at the one address printed. Ctrl-C
# removes everything.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

die() {
	echo "demo-server: $*" >&2
	exit 1
}

for tool in go bun git curl jq flock pkill; do
	command -v "$tool" >/dev/null || die "$tool not found: run inside 'nix develop .#default'"
done
[ -d web/node_modules ] || die "web/node_modules is missing: run 'cd web && bun install' first"
[ $# -le 1 ] || die "usage: demo-server.sh [port]"

# 7474 is the live kanban; the rest are the dev and e2e servers' defaults.
reserved=" 7474 7475 5173 5174 17474 "

listening() {
	(exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null || (exec 3<>"/dev/tcp/::1/$1") 2>/dev/null
}

# claim <port> reserves a port against other demo servers until this one exits:
# serve.sh wipes the directory of whichever server last used its port. The
# directory it locks is in $claimed and also holds this run's files.
claim() {
	local fd
	claimed=/tmp/kanban-demo-$1
	mkdir -m 700 "$claimed" 2>/dev/null || [ -O "$claimed" ] || return 1
	exec {fd}<"$claimed" || return 1
	# -ef: the previous owner may have removed the directory we just opened.
	if ! flock -n "$fd" || ! [ "/proc/$$/fd/$fd" -ef "$claimed" ]; then
		exec {fd}<&-
		return 1
	fi
	if listening "$1"; then
		rmdir "$claimed" 2>/dev/null || true
		exec {fd}<&-
		return 1
	fi
	lock_fds+=("$fd")
}

claim_any() {
	local port
	for _ in $(seq 50); do
		port=$((20000 + RANDOM % 10000))
		if [[ $reserved != *" $port "* ]] && claim "$port"; then
			claimed_port=$port
			return
		fi
	done
	die "no free port found"
}

lock_fds=()
dirs=()
pids=()
root=

# Processes that outlive the server, such as PTY holders and their agents,
# carry its mark in their environment or its directory in their command line.
# shellcheck disable=SC2329 # called from cleanup
leftovers() {
	local f
	{
		pgrep -f "$root/" || true
		for f in /proc/[0-9]*/environ; do
			if grep -qzxF "KANBAN_DEMO_ROOT=$root" "$f" 2>/dev/null; then
				f=${f#/proc/}
				echo "${f%/environ}"
			fi
		done
	} | sort -u
}

# shellcheck disable=SC2329 # called by the trap
cleanup() {
	trap '' INT TERM HUP
	set +e
	local pid sig
	# Each job leads its own process group (set -m below).
	for pid in "${pids[@]}"; do kill -TERM -- "-$pid" 2>/dev/null; done
	if [ -n "$root" ]; then
		for sig in TERM TERM TERM KILL KILL; do
			local left
			left=$(leftovers)
			[ -n "$left" ] || break
			# shellcheck disable=SC2086
			kill -s "$sig" $left 2>/dev/null
			sleep 1
		done
	fi
	for pid in "${pids[@]}"; do kill -KILL -- "-$pid" 2>/dev/null; done
	wait 2>/dev/null
	for dir in "${dirs[@]}"; do
		chmod -R u+w "$dir" 2>/dev/null
		rm -rf "$dir"
	done
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP

if [ $# -eq 1 ]; then
	[[ $1 =~ ^[1-9][0-9]{3,4}$ ]] && [ "$1" -le 65535 ] || die "not a port from 1000 to 65535: $1"
	[[ $reserved != *" $1 "* ]] || die "port $1 is reserved"
	claim "$1" || die "port $1 is in use"
	ui_port=$1
else
	claim_any
	ui_port=$claimed_port
fi
work=/tmp/kanban-demo-$ui_port
dirs+=("$work")
claim_any
api_port=$claimed_port
dirs+=("$claimed")
# serve.sh names its directory after its port.
root=/tmp/kanban-e2e-server-$api_port
dirs+=("$root")

# The lock descriptors stay with this script, so the locks end when it does.
spawn() { # spawn <log> <command...>
	local log=$1 fd
	shift
	(
		for fd in "${lock_fds[@]}"; do exec {fd}<&-; done
		exec "$@"
	) >"$work/$log" 2>&1 </dev/null &
	pids+=($!)
}

wait_for() { # wait_for <url> <pid> <log>
	for _ in $(seq 600); do
		kill -0 "$2" 2>/dev/null || break
		curl -sf -m 2 --noproxy '*' -o /dev/null "$1" && return
		sleep 0.5
	done
	cat "$work/$3" >&2
	die "$1 did not come up"
}

set -m
echo "demo-server: building and starting..." >&2
spawn server.log env KANBAN_DEMO_ROOT="$root" web/tests/e2e/fixtures/serve.sh "$api_port" 127.0.0.1
server_pid=${pids[-1]}
wait_for "http://127.0.0.1:$api_port/api/boards" "$server_pid" server.log

api() { # api <path> <json>
	local out
	out=$(curl -sS --fail-with-body -m 60 --noproxy '*' -H 'Content-Type: application/json' \
		--data "$2" "http://127.0.0.1:$api_port/api$1") || die "POST /api$1 failed: $out"
	echo "$out"
}

# The two projects share a repo: the studio overview lists the boards of one
# repo together. It has a commit for worktrees to fork from, and each project a
# board.json, because the server takes up such a board at once and any other
# only at its next rescan.
repo=$work/repos/demo
(
	export GIT_CONFIG_GLOBAL=$root/gitconfig GIT_CONFIG_SYSTEM=/dev/null
	mkdir -p "$repo"
	git -C "$repo" init -q --initial-branch=main
	for name in shop docs; do
		mkdir -p "$repo/$name/.board"
		echo "# $name" >"$repo/$name/README.md"
		jq -n --arg n "demo-$name" '{version: 1, name: $n, columns: ["Backlog", "Ready", "Doing", "Review", "Done"]}' \
			>"$repo/$name/.board/board.json"
	done
	git -C "$repo" add .
	git -C "$repo" commit -q -m "initial commit"
)

# board <project dir> prints the id of a new board named demo-<project dir>.
board() {
	api /boards "$(jq -n --arg n "demo-$1" --arg r "$repo" --arg d "$1" '{name: $n, repo_path: $r, project_dir: $d}')" |
		jq -er .id
}

# ticket <board id> <column> <title> prints the new ticket's slug.
ticket() {
	api "/boards/$1/files" "$(jq -n --arg c "$2" --arg t "$3" '{title: $t, column: $c, as: "user"}')" |
		jq -er .slug
}

# Sessions get a private /tmp, which would hide the stand-in agents. This is the
# demo server's own user config, under its throwaway HOME.
mkdir -p "$root/home/.config/kanban"
printf '[sandbox]\nro_binds = ["%s/agents"]\n' "$root" >"$root/home/.config/kanban/config.toml"

shop=$(board shop)
docs=$(board docs)
ticket "$shop" Backlog "Add gift card checkout" >/dev/null
ticket "$shop" Backlog "Export orders as CSV" >/dev/null
ticket "$shop" Review "Show stock level on the product page" >/dev/null
ticket "$shop" Done "Fix rounding in cart totals" >/dev/null
worker=$(ticket "$shop" Backlog "Send a receipt email after payment")
ticket "$docs" Backlog "Write the quickstart guide" >/dev/null
ticket "$docs" Done "Set up the docs site" >/dev/null
question=$(ticket "$docs" Backlog "Choose a search provider")
api "/boards/$docs/files/$question/ask" \
	'{"text": "Which search should the docs use?", "options": ["Built-in", "Hosted"], "as": "director"}' >/dev/null
# Moves the ticket to Doing and leaves its stand-in agent running. A real agent's
# hooks would report that it is working; the stand-in has none.
session=$(api "/boards/$shop/run" \
	"$(jq -n --arg t "$worker" '{ticket: $t, harness: "claude", prompt: "Send the receipt email."}')" |
	jq -er .session.id)
api "/sessions/$session/activity" '{"state": "working"}' >/dev/null

spawn vite.log env -C web KANBAN_BACKEND="127.0.0.1:$api_port" KANBAN_VITE_CACHE_DIR="$work/vite" \
	bun --bun vite --host 127.0.0.1 --port "$ui_port" --strictPort
ui_pid=${pids[-1]}
wait_for "http://127.0.0.1:$ui_port/api/boards" "$ui_pid" vite.log

echo "demo-server: http://127.0.0.1:$ui_port"
echo "demo-server: logs in $work; Ctrl-C to stop and remove everything" >&2

wait -n "$server_pid" "$ui_pid" || true
cat "$work/server.log" "$work/vite.log" >&2
die "a server exited"
