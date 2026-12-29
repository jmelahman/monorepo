#!/usr/bin/env bash
# Hot-dev runner for the native Linux client.
# Builds then execs `agentic-kanban-native` directly under watchexec so restarts
# terminate the running app instead of orphaning it. Keeps an exclusive flock
# held across `exec watchexec` and tags owned processes via KANBAN_DEV_OWNER so
# relaunches safely replace only this checkout's runner without ever touching
# unrelated watchexec jobs or manually launched debug binaries.
set -euo pipefail

script_dir="$(cd -- "$(dirname -- "$(readlink -f "${BASH_SOURCE[0]}")")" && pwd -P)"
server_url="${KANBAN_NATIVE_SERVER:-http://127.0.0.1:7474}"

usage() {
	cat >&2 <<EOF
Usage: $0 [--server <url>]

Watches native/linux Rust sources and rebuilds/restarts agentic-kanban-native
on changes. Automatically enters \`nix develop ./native/linux\` if cargo or
watchexec is not on PATH. Safely stops any previous dev.sh runner for this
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

command -v flock >/dev/null 2>&1 || {
	echo "dev.sh requires flock for single-instance locking." >&2
	exit 1
}

state_key() {
	if command -v sha256sum >/dev/null 2>&1; then
		printf '%s' "$1" | sha256sum | cut -c1-16
	else
		printf '%s' "$1" | cksum | awk '{print $1 "-" $2}'
	fi
}

ensure_private_dir() {
	local dir="$1"
	if [ -e "$dir" ] || [ -L "$dir" ]; then
		if [ -L "$dir" ] || [ ! -d "$dir" ] || [ ! -O "$dir" ]; then
			echo "Refusing to use unsafe runtime directory: $dir" >&2
			exit 1
		fi
		chmod 700 "$dir"
	else
		mkdir -m 700 "$dir"
	fi
}

proc_starttime() {
	local pid="$1" stat_line=""
	[ -r "/proc/$pid/stat" ] || return 1
	IFS= read -r stat_line <"/proc/$pid/stat" 2>/dev/null || return 1
	local after_comm="${stat_line##*) }"
	local fields=()
	read -r -a fields <<<"$after_comm"
	[ "${#fields[@]}" -ge 20 ] || return 1
	printf '%s\n' "${fields[19]}"
}

has_env_entry() {
	local pid="$1" needle="$2"
	[ -r "/proc/$pid/environ" ] || return 1
	grep -qzFx -- "$needle" "/proc/$pid/environ" 2>/dev/null
}

is_owned_process() {
	local pid="$1" owner_entry="$2"
	case "$pid" in "" | *[!0-9]*) return 1 ;; esac
	[ "$pid" -ne "$$" ] && [ "$pid" -ne "${PPID:-0}" ] || return 1
	has_env_entry "$pid" "$owner_entry"
}

is_recorded_runner() {
	local pid="$1" expected_start="$2" owner_entry="$3" instance_entry="$4"
	case "$pid" in "" | *[!0-9]*) return 1 ;; esac
	[ "$pid" -ne "$$" ] && [ "$pid" -ne "${PPID:-0}" ] || return 1
	local actual_start=""
	actual_start="$(proc_starttime "$pid" 2>/dev/null || true)"
	[ -n "$expected_start" ] && [ "$actual_start" = "$expected_start" ] || return 1
	if has_env_entry "$pid" "$owner_entry"; then
		if [ -z "$instance_entry" ] || has_env_entry "$pid" "$instance_entry"; then
			return 0
		fi
	fi
	# Cover the narrow window between writing the pidfile and `exec watchexec`
	# updating /proc/<pid>/environ.
	local cmd=""
	cmd="$(tr '\0' ' ' <"/proc/$pid/cmdline" 2>/dev/null || true)"
	case "$cmd" in
	*"$script_dir/dev.sh"*) return 0 ;;
	*) return 1 ;;
	esac
}

list_owned_pids() {
	local owner_entry="$1" proc_dir pid comm=""
	for proc_dir in /proc/[0-9]*; do
		pid="${proc_dir#/proc/}"
		case "$pid" in *[!0-9]*) continue ;; esac
		[ "$pid" -ne "$$" ] && [ "$pid" -ne "${PPID:-0}" ] || continue
		[ -r "$proc_dir/comm" ] || continue
		IFS= read -r comm <"$proc_dir/comm" 2>/dev/null || continue
		case "$comm" in
		watchexec | agentic-kanban* | bash) ;;
		*) continue ;;
		esac
		if is_owned_process "$pid" "$owner_entry"; then
			printf '%s\n' "$pid"
		fi
	done
}

send_and_wait_owned() {
	local owner_entry="$1"
	shift
	local pids=("$@")
	local alive=() pid _attempt
	for pid in "${pids[@]}"; do
		is_owned_process "$pid" "$owner_entry" || continue
		kill -TERM "$pid" 2>/dev/null || true
		alive+=("$pid")
	done
	[ "${#alive[@]}" -gt 0 ] || return 0
	for _attempt in $(seq 1 30); do
		local still=()
		for pid in "${alive[@]}"; do
			if kill -0 "$pid" 2>/dev/null && is_owned_process "$pid" "$owner_entry"; then
				still+=("$pid")
			fi
		done
		[ "${#still[@]}" -eq 0 ] && return 0
		alive=("${still[@]}")
		sleep 0.1
	done
	for pid in "${alive[@]}"; do
		is_owned_process "$pid" "$owner_entry" && kill -KILL "$pid" 2>/dev/null || true
	done
}

key="$(state_key "$script_dir")"
owner_marker="agentic-kanban-native-dev:$key"
owner_entry="KANBAN_DEV_OWNER=$owner_marker"

if [ -n "${XDG_RUNTIME_DIR:-}" ] && [ -d "$XDG_RUNTIME_DIR" ] && [ ! -L "$XDG_RUNTIME_DIR" ] && [ -O "$XDG_RUNTIME_DIR" ]; then
	run_base="$XDG_RUNTIME_DIR/agentic-kanban-native-dev"
else
	run_base="${TMPDIR:-/tmp}/agentic-kanban-native-dev-$(id -u)"
fi
ensure_private_dir "$run_base"
state_dir="$run_base/$key"
ensure_private_dir "$state_dir"

handoff_lock="$state_dir/handoff.lock"
instance_lock="$state_dir/instance.lock"
pid_file="$state_dir/instance.pid"
tmp_pid=""
cleanup() {
	if [ -n "$tmp_pid" ]; then
		rm -f "$tmp_pid"
	fi
}
trap cleanup EXIT

instance_token="$$-$(date +%s%N)-$RANDOM"

# Serialize competing launchers with FD 8 (handoff lock), while holding FD 9
# (instance lock) open across `exec watchexec` for the watcher's full lifetime.
exec 8>"$handoff_lock"
flock -x 8

exec 9>"$instance_lock"
if ! flock -n 9; then
	old_pid=""
	old_start=""
	old_instance=""
	if [ -f "$pid_file" ] && [ ! -L "$pid_file" ]; then
		while IFS='=' read -r k v; do
			case "$k" in
			pid) old_pid="$v" ;;
			starttime) old_start="$v" ;;
			instance) old_instance="$v" ;;
			esac
		done <"$pid_file"
	fi
	instance_entry=""
	if [ -n "$old_instance" ]; then
		instance_entry="KANBAN_DEV_INSTANCE=$old_instance"
	fi

	if [ -n "$old_pid" ] && is_recorded_runner "$old_pid" "$old_start" "$owner_entry" "$instance_entry"; then
		kill -TERM "$old_pid" 2>/dev/null || true
	fi
	if ! flock -x -w 3 9; then
		if [ -n "$old_pid" ] && is_recorded_runner "$old_pid" "$old_start" "$owner_entry" "$instance_entry"; then
			kill -KILL "$old_pid" 2>/dev/null || true
		fi
		# Clean up any owned straggler still holding the lock.
		mapfile -t owned < <(list_owned_pids "$owner_entry")
		if [ "${#owned[@]}" -gt 0 ]; then
			send_and_wait_owned "$owner_entry" "${owned[@]}"
		fi
		flock -x -w 3 9
	fi
fi

# Stop any orphaned owned child left behind after a prior SIGKILL'd watcher.
mapfile -t orphan_owned < <(list_owned_pids "$owner_entry")
if [ "${#orphan_owned[@]}" -gt 0 ]; then
	send_and_wait_owned "$owner_entry" "${orphan_owned[@]}"
fi

tmp_pid="$(mktemp "$state_dir/instance.pid.XXXXXX")"
{
	printf 'pid=%s\n' "$$"
	printf 'starttime=%s\n' "$(proc_starttime "$$" 2>/dev/null || true)"
	printf 'instance=%s\n' "$instance_token"
} >"$tmp_pid"
mv -Tf "$tmp_pid" "$pid_file"
tmp_pid=""

# Release only the handoff lock; FD 9 stays open across `exec watchexec`.
exec 8>&-

export KANBAN_DEV_OWNER="$owner_marker"
export KANBAN_DEV_INSTANCE="$instance_token"

cd "$script_dir"
echo "Watching $script_dir (server: $server_url)..."
# Close FD 9 inside the spawned child so an orphaned app can never keep holding
# the watcher's instance lock.
# shellcheck disable=SC2016 # expansions run inside the child bash, not here
exec watchexec \
	--shell=none \
	--restart \
	--stop-signal SIGTERM \
	--stop-timeout 2s \
	--watch src \
	--watch Cargo.toml \
	--watch Cargo.lock \
	--exts rs,toml,lock \
	-- bash -c 'exec 9>&-; bin="${CARGO_TARGET_DIR:-$2/target}/debug/agentic-kanban-native"; cargo build --quiet && exec "$bin" -- --server "$1"' _ "$server_url" "$script_dir"
