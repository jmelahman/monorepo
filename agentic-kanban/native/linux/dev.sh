#!/usr/bin/env bash
# Hot-dev runner for the native Linux client.
# Builds then execs `agentic-kanban-native` directly under watchexec so restarts
# terminate the running app instead of orphaning it, and replaces any prior
# watchexec instance for this checkout so relaunches never pile up.
set -euo pipefail

script_dir="$(cd -- "$(dirname -- "$(readlink -f "${BASH_SOURCE[0]}")")" && pwd)"
server_url="${KANBAN_NATIVE_SERVER:-http://127.0.0.1:7474}"

usage() {
	cat >&2 <<EOF
Usage: $0 [--server <url>]

Watches native/linux Rust sources and rebuilds/restarts agentic-kanban-native
on changes. Automatically enters \`nix develop ./native/linux\` if cargo or
watchexec is not on PATH. Safely stops any previous watchexec runner for this
checkout before starting a new one.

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

state_key() {
	if command -v sha256sum >/dev/null 2>&1; then
		printf '%s' "$1" | sha256sum | cut -c1-16
	else
		printf '%s' "$1" | cksum | awk '{print $1 "-" $2}'
	fi
}

is_this_watchexec() {
	local pid="$1"
	[ -n "$pid" ] || return 1
	case "$pid" in *[!0-9]*) return 1 ;; esac
	[ "$pid" -ne "$$" ] && [ "$pid" -ne "${PPID:-0}" ] || return 1
	local comm="" cwd cmd
	[ -r "/proc/$pid/comm" ] || return 1
	IFS= read -r comm <"/proc/$pid/comm" 2>/dev/null || return 1
	[ "$comm" = "watchexec" ] || return 1
	cwd="$(readlink "/proc/$pid/cwd" 2>/dev/null || true)"
	[ "$cwd" = "$script_dir" ] || return 1
	cmd="$(tr '\0' ' ' <"/proc/$pid/cmdline" 2>/dev/null || true)"
	case "$cmd" in
	*agentic-kanban-native*) return 0 ;;
	*) return 1 ;;
	esac
}

is_this_debug_app() {
	local pid="$1" bin="$2"
	[ -n "$pid" ] || return 1
	case "$pid" in *[!0-9]*) return 1 ;; esac
	[ "$pid" -ne "$$" ] || return 1
	local comm="" exe cwd
	[ -r "/proc/$pid/comm" ] || return 1
	IFS= read -r comm <"/proc/$pid/comm" 2>/dev/null || return 1
	case "$comm" in
	agentic-kanban*) ;;
	*) return 1 ;;
	esac
	exe="$(readlink "/proc/$pid/exe" 2>/dev/null || true)"
	[ "$exe" = "$bin" ] || return 1
	cwd="$(readlink "/proc/$pid/cwd" 2>/dev/null || true)"
	[ "$cwd" = "$script_dir" ] || return 1
	return 0
}

stop_matching_pids() {
	local kind="$1" bin="$2"
	shift 2
	local pids=("$@")
	local alive=() pid _attempt

	for pid in "${pids[@]}"; do
		if [ "$kind" = "watchexec" ]; then
			is_this_watchexec "$pid" || continue
		else
			is_this_debug_app "$pid" "$bin" || continue
		fi
		kill -TERM "$pid" 2>/dev/null || true
		alive+=("$pid")
	done

	[ "${#alive[@]}" -gt 0 ] || return 0
	for _attempt in $(seq 1 30); do
		local still=()
		for pid in "${alive[@]}"; do
			if kill -0 "$pid" 2>/dev/null; then
				if [ "$kind" = "watchexec" ]; then
					is_this_watchexec "$pid" && still+=("$pid")
				else
					is_this_debug_app "$pid" "$bin" && still+=("$pid")
				fi
			fi
		done
		if [ "${#still[@]}" -eq 0 ]; then
			return 0
		fi
		alive=("${still[@]}")
		sleep 0.1
	done

	for pid in "${alive[@]}"; do
		if [ "$kind" = "watchexec" ]; then
			is_this_watchexec "$pid" && kill -KILL "$pid" 2>/dev/null || true
		else
			is_this_debug_app "$pid" "$bin" && kill -KILL "$pid" 2>/dev/null || true
		fi
	done
}

run_dir="${XDG_RUNTIME_DIR:-${TMPDIR:-/tmp}}"
key="$(state_key "$script_dir")"
pid_file="$run_dir/agentic-kanban-native-dev-$key.pid"
lock_file="$run_dir/agentic-kanban-native-dev-$key.lock"
debug_bin="${CARGO_TARGET_DIR:-$script_dir/target}/debug/agentic-kanban-native"

replace_previous() {
	local old_pids=() proc_dir pid old_pid
	if [ -f "$pid_file" ]; then
		old_pid="$(tr -d '[:space:]' <"$pid_file" 2>/dev/null || true)"
		if [ -n "$old_pid" ]; then
			old_pids+=("$old_pid")
		fi
	fi
	for proc_dir in /proc/[0-9]*; do
		pid="${proc_dir#/proc/}"
		if is_this_watchexec "$pid"; then
			old_pids+=("$pid")
		fi
	done
	if [ "${#old_pids[@]}" -gt 0 ]; then
		local unique_watchers=()
		mapfile -t unique_watchers < <(printf '%s\n' "${old_pids[@]}" | sort -u)
		stop_matching_pids watchexec "$debug_bin" "${unique_watchers[@]}"
	fi

	local orphan_apps=()
	for proc_dir in /proc/[0-9]*; do
		pid="${proc_dir#/proc/}"
		if is_this_debug_app "$pid" "$debug_bin"; then
			orphan_apps+=("$pid")
		fi
	done
	if [ "${#orphan_apps[@]}" -gt 0 ]; then
		stop_matching_pids app "$debug_bin" "${orphan_apps[@]}"
	fi

	# Record our PID before exec'ing watchexec (exec preserves PID).
	printf '%s\n' "$$" >"$pid_file.tmp"
	mv -f "$pid_file.tmp" "$pid_file"
}

if command -v flock >/dev/null 2>&1; then
	exec 9>"$lock_file"
	flock -x 9
	replace_previous
	exec 9>&-
else
	replace_previous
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
	-- bash -c 'bin="${CARGO_TARGET_DIR:-$2/target}/debug/agentic-kanban-native"; cargo build --quiet && exec "$bin" -- --server "$1"' _ "$server_url" "$script_dir"
