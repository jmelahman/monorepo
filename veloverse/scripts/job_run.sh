#!/usr/bin/env bash
# Runs a kanban job's command, then waits for everything the job started to stop (oc.py's warm
# editor, which outlives each oc.py call, and any game or commandlet the command launched), so
# the next job finds the slot free. vv runs every command through this when KANBAN_JOB_ID is set.
# Processes the job didn't start (another job's or the user's own game) are left alone.
# Usage: scripts/job_run.sh COMMAND [ARGS...]
set -u
[ -n "${KANBAN_JOB_ID:-}" ] || exec "$@"
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# A canceled or timed-out job's process group is killed, this script with it. This watcher is
# already in a session of its own by then: once this script has gone it closes the editor and
# stops anything else the job started (oc.py job-end finds them by the job's KANBAN_JOB_ID).
# (A runner that stops the job's whole systemd unit ends this watcher and the job's processes
# together, which is the newer runner's own behaviour.)
setsid python3 "$here/oc.py" job-end --after $$ --wait 30 </dev/null &
"$@"
status=$?
python3 "$here/oc.py" job-end
ended=$?
[ "$status" -ne 0 ] && exit "$status"
exit "$ended"
