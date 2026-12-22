#!/usr/bin/env bash
# Starts two scripts/demo-server.sh at once, reads their APIs, stops them and
# checks that neither left a process or a folder behind.
#
#   scripts/demo-server_test.sh    (inside the devShell)
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."
out=$(mktemp -d)
pids=()
finish() {
	local pid
	for pid in "${pids[@]}"; do kill -TERM "$pid" 2>/dev/null || true; done
	wait
	rm -rf "$out"
}
trap finish EXIT

fail() {
	echo "FAIL: $*" >&2
	tail -n 40 "$out"/*.log >&2 || true
	exit 1
}

get() { curl -sSf -m 10 --noproxy '*' "$1"; }

for port in 7474 80 nonsense; do
	! scripts/demo-server.sh "$port" >"$out/refused.log" 2>&1 || fail "port $port was accepted"
done

# Job control, or background jobs would ignore SIGINT and could not trap it.
set -m
for n in 0 1; do
	scripts/demo-server.sh >"$out/$n.log" 2>&1 &
	pids+=($!)
done

urls=() roots=() works=()
for n in 0 1; do
	url=
	for _ in $(seq 600); do
		url=$(sed -n 's/^demo-server: \(http:.*\)/\1/p' "$out/$n.log")
		[ -z "$url" ] || break
		kill -0 "${pids[n]}" 2>/dev/null || fail "server $n exited"
		sleep 0.5
	done
	[ -n "$url" ] || fail "server $n printed no address"
	urls+=("$url")

	boards=$(get "$url/api/boards")
	[ "$(jq -c '[.[].name]' <<<"$boards")" = '["demo-shop","demo-docs"]' ] || fail "boards: $boards"
	inbox=$(get "$url/api/inbox")
	[ "$(jq length <<<"$inbox")" = 1 ] || fail "inbox: $inbox"
	shop=$(jq '.[0].id' <<<"$boards")
	sessions=$(get "$url/api/boards/$shop/sessions")
	[ "$(jq -c '[.[] | [.agent_running, .status]]' <<<"$sessions")" = '[[true,"working"]]' ] ||
		fail "sessions: $sessions"
	get "$url/" | grep -q '<div id="root">' || fail "no UI at $url"

	work=$(jq -r '.[0].repo_path' <<<"$boards")
	works+=("${work%/repos/demo}")
	root=$(get "$url/api/boards/$shop/state" | jq -r '.sessions[0].worktree_path')
	roots+=("${root%/data/worktrees/*}")
done
[ "${urls[0]}" != "${urls[1]}" ] || fail "both servers use ${urls[0]}"

busy=${urls[0]##*:}
! scripts/demo-server.sh "$busy" >"$out/refused.log" 2>&1 || fail "busy port $busy was accepted"
get "${urls[0]}/api/boards" >/dev/null || fail "the refused start broke server 0"

# gone <n> checks that nothing of server n is left.
gone() {
	local root=${roots[$1]} work=${works[$1]} ui=${urls[$1]##*:} dir f
	for dir in "$root" "$work" "/tmp/kanban-demo-${root##*-}"; do
		[ ! -e "$dir" ] || fail "left $dir"
	done
	! pgrep -af "$root/|$work/|vite .*--port $ui " || fail "server $1 left processes"
	for f in /proc/[0-9]*/environ; do
		! grep -qzxF "KANBAN_DEMO_ROOT=$root" "$f" 2>/dev/null || fail "server $1 left ${f%/environ}"
	done
}

kill -INT "${pids[0]}"
wait "${pids[0]}" || true
gone 0
get "${urls[1]}/api/inbox" >/dev/null || fail "stopping server 0 broke server 1"
kill -TERM "${pids[1]}"
wait "${pids[1]}" || true
gone 1
pids=()

echo PASS
