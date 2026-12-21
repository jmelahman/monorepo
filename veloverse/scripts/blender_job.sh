#!/usr/bin/env bash
# Run a long Blender build in its own session, detached from the calling shell, so a
# background-shell timeout or exit (for example Codex's exit 143) does not kill the render.
#
#     scripts/blender_job.sh NAME -- blender -b -P bike/build_bike.py -- --quick
#     scripts/blender_job.sh status NAME
#     scripts/blender_job.sh wait NAME [TIMEOUT_SECONDS]
#     scripts/blender_job.sh tail NAME [LINES]
#
# NAME is a job label ([A-Za-z0-9._-]). The log is out/jobs/NAME.log; the PID file is
# out/jobs/NAME.pid while the job runs, and out/jobs/NAME.exit holds its exit status when it
# ends. Set VV_BLENDER_JOB_DIR to keep the files elsewhere. The job inherits this shell's
# environment, so run it from the veloverse dev shell to get the wrapped Blender.
set -u

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
dir=${VV_BLENDER_JOB_DIR:-$root/out/jobs}

usage() {
	cat >&2 <<'EOF'
usage: scripts/blender_job.sh NAME -- COMMAND [ARGS...]
       scripts/blender_job.sh status NAME
       scripts/blender_job.sh wait NAME [TIMEOUT_SECONDS]
       scripts/blender_job.sh tail NAME [LINES]
EOF
	exit 2
}

valid_name() {
	[[ $1 =~ ^[A-Za-z0-9._-]+$ ]]
}

pid_alive() {
	local pid
	pid=$(cat "$1" 2>/dev/null || true)
	[[ $pid =~ ^[0-9]+$ ]] && kill -0 "$pid" 2>/dev/null
}

case "${1:-}" in
status)
	name=${2:-}
	valid_name "$name" || usage
	pidfile="$dir/$name.pid"
	exitfile="$dir/$name.exit"
	if pid_alive "$pidfile"; then
		echo "$name: running (pid $(cat "$pidfile"))"
		echo "log: $dir/$name.log"
	elif [ -f "$exitfile" ]; then
		echo "$name: exited $(cat "$exitfile")"
		echo "log: $dir/$name.log"
		exit "$(cat "$exitfile")"
	else
		echo "$name: not running"
		exit 1
	fi
	;;
wait)
	name=${2:-}
	valid_name "$name" || usage
	limit=${3:-0}
	pidfile="$dir/$name.pid"
	exitfile="$dir/$name.exit"
	start=$SECONDS
	while pid_alive "$pidfile"; do
		if [ "$limit" -gt 0 ] && [ $((SECONDS - start)) -ge "$limit" ]; then
			echo "$name: still running after ${limit}s" >&2
			exit 124
		fi
		sleep 2
	done
	if [ -f "$exitfile" ]; then
		code=$(cat "$exitfile")
		echo "$name: exited $code"
		exit "$code"
	fi
	echo "$name: not running and no exit status in $exitfile" >&2
	exit 1
	;;
tail)
	name=${2:-}
	valid_name "$name" || usage
	lines=${3:-50}
	tail -n "$lines" "$dir/$name.log"
	;;
"")
	usage
	;;
*)
	name=$1
	valid_name "$name" || usage
	shift
	[ "${1:-}" = "--" ] || usage
	shift
	[ $# -gt 0 ] || usage

	mkdir -p "$dir"
	log="$dir/$name.log"
	pidfile="$dir/$name.pid"
	exitfile="$dir/$name.exit"
	if pid_alive "$pidfile"; then
		echo "$name: already running (pid $(cat "$pidfile")); log: $log" >&2
		exit 1
	fi
	rm -f "$pidfile" "$exitfile"
	# shellcheck disable=SC2016 # expanded by the inner bash
	setsid bash -c '
		pidfile=$1 exitfile=$2
		shift 2
		echo $$ >"$pidfile"
		"$@"
		status=$?
		printf "%s\n" "$status" >"$exitfile"
		rm -f "$pidfile"
		exit "$status"
	' bash "$pidfile" "$exitfile" "$@" </dev/null >"$log" 2>&1 &
	disown "$!" 2>/dev/null || true
	for _ in 1 2 3 4 5 6 7 8 9 10; do
		[ -s "$pidfile" ] || [ -f "$exitfile" ] && break
		sleep 0.1
	done
	if [ -f "$exitfile" ]; then
		code=$(cat "$exitfile")
		echo "$name: finished (exit $code); log: $log"
		exit "$code"
	fi
	if ! pid_alive "$pidfile"; then
		echo "$name: failed to start; log: $log" >&2
		tail -n 20 "$log" >&2 || true
		exit 1
	fi
	echo "$name: started (pid $(cat "$pidfile")); log: $log"
	;;
esac
