#!/usr/bin/env bash
# Runs a kanban job's command, then waits for the editor the job started (oc.py's warm editor,
# which outlives each oc.py call) to close, so the next job finds the slot free. vv runs every
# command through this when KANBAN_JOB_ID is set. An editor the job didn't start is left alone.
# Usage: scripts/job_run.sh COMMAND [ARGS...]
set -u
[ -n "${KANBAN_JOB_ID:-}" ] || exec "$@"
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# A canceled or timed-out job's process group is killed, this script with it. This watcher is
# already in a session of its own by then: it closes the editor once this script has gone.
# (A runner that stops the job's whole systemd unit ends this watcher and the editor together.)
setsid python3 "$here/oc.py" job-end --after $$ --wait 30 </dev/null &
"$@"
status=$?
python3 "$here/oc.py" job-end
ended=$?
[ "$status" -ne 0 ] && exit "$status"
exit "$ended"
