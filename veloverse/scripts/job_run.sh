#!/usr/bin/env bash
# Runs a kanban job's command, then waits for everything the job started to stop (oc.py's warm
# editor, which outlives each oc.py call, and any game or commandlet the command launched), so
# the next job finds the slot free. vv runs every command through this when KANBAN_JOB_ID is set.
# Processes the job didn't start (another job's or the user's own game) are left alone.
# Usage: scripts/job_run.sh COMMAND [ARGS...]
set -u
[ -n "${KANBAN_JOB_ID:-}" ] || exec "$@"
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# No core dumps from anything a job starts.
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
# One marker for this invocation's command only: KANBAN_JOB_ID is shared by the whole job
# (several vv calls, a tee, the job's host script), so matching it would kill siblings. Nested
# job_run.sh invocations get their own marker; the inner watcher cleans the inner command when an
# outer cancel kills the nested job_run.sh too.
run="${KANBAN_JOB_ID}.$$.$(cat /proc/sys/kernel/random/uuid 2>/dev/null || printf '%s%s' "$RANDOM" "$RANDOM")"
# A canceled or timed-out job's process group is killed, this script with it. This watcher is
# already in a session of its own by then and carries no run marker of its own: once this script
# has gone it closes the editor and stops the command's processes by their marker. (A runner that
# stops the job's whole systemd unit ends this watcher and the job's processes together.)
setsid env -u VV_JOB_RUN python3 "$here/oc.py" job-end --run "$run" --after $$ --wait 30 \
	</dev/null &
VV_JOB_RUN="$run" "$@"
status=$?
env -u VV_JOB_RUN python3 "$here/oc.py" job-end --run "$run"
ended=$?
[ "$status" -ne 0 ] && exit "$status"
exit "$ended"
