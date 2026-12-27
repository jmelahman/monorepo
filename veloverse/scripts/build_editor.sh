#!/usr/bin/env bash
# Compiles the editor's C++ (VeloverseEditor) under a hard time limit, and prints the errors and
# the result. Run it inside vv. Usage: scripts/build_editor.sh [LIMIT_SECONDS] (default 900).
# To find compile errors without a job first, use syntax_check.sh (no link, so not instead of this).
# The log is /workspace/ue/build_editor.log. Exit 124 means it hit the limit and was stopped.
#
# -NoUBA: the build accelerator's local executor crashed clang (SIGSEGV in opendir), then spent
# 46 minutes symbolizing the crashes into a 270 MB log without failing (23 Nov). Without it, an
# overlay-only change compiles in about 10 s.
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
limit=${1:-900}
log=$UE_DIR/build_editor.log
# Waits for a closing editor, then names what holds the slot.
python3 "$here/editor_slot.py" || exit 1
# UnrealBuildTool writes under ~/.config/Epic; a worker's home can be read-only, so use the
# same private seeded home as ue_run.sh.
ue_private_home "$here" || exit 1
config_env=()
if [ -n "$ue_home" ]; then
	config_env=("HOME=$ue_home" "XDG_CONFIG_HOME=$ue_home/.config")
	trap ue_home_release EXIT
fi
bash "$here/source_stamp.sh" "$UE_DIR"/Veloverse || exit 1
# Hashed before the build: an edit made while it runs then counts as not built.
source=$(python3 "$here/library_stamp.py" source "$UE_DIR"/Veloverse) || exit 1
rules=$(python3 -I "$here/syntax_check.py" --print-rules-hash "$UE_DIR"/Veloverse) || exit 1
start=$SECONDS
# Run the build in its own session so the time limit stops the whole process group (Build.sh,
# dotnet, clang++) without touching other builds.
kill_wait=${OC_BUILD_KILL_WAIT:-30}
python3 -c '
import os, signal, subprocess, sys, time

limit = float(sys.argv[1])
kill_wait = max(0.0, float(sys.argv[2]))
cwd = sys.argv[3]
pass_fd = sys.argv[4]
cmd = sys.argv[5:]

pass_fds = (int(pass_fd),) if pass_fd else ()
proc = subprocess.Popen(cmd, cwd=cwd, start_new_session=True, pass_fds=pass_fds)
pgid = proc.pid


def stop_group():
    # Reap the direct child as soon as it exits so a zombie cannot keep killpg(0) alive.
    for sig in (signal.SIGTERM, signal.SIGINT, signal.SIGHUP):
        signal.signal(sig, signal.SIG_IGN)
    for sig, wait_for in ((signal.SIGTERM, kill_wait), (signal.SIGKILL, 5.0)):
        try:
            os.killpg(pgid, sig)
        except ProcessLookupError:
            return
        deadline = time.monotonic() + wait_for
        while True:
            proc.poll()
            try:
                os.killpg(pgid, 0)
            except ProcessLookupError:
                return
            if time.monotonic() >= deadline:
                break
            time.sleep(0.05)


def on_signal(signum, _frame):
    stop_group()
    sys.exit(128 + signum)


for sig in (signal.SIGTERM, signal.SIGINT, signal.SIGHUP):
    signal.signal(sig, on_signal)

try:
    sys.exit(proc.wait(timeout=limit))
except subprocess.TimeoutExpired:
    stop_group()
    sys.exit(124)
' "$limit" "$kill_wait" "$UE_ROOT" "${ue_home_fd:-}" \
	env "${config_env[@]}" \
	Engine/Build/BatchFiles/Linux/Build.sh \
	VeloverseEditor Linux Development -project="$UE_DIR"/Veloverse/Veloverse.uproject -NoUBA \
	>"$log" 2>&1
code=$?
if [ "$code" = 124 ] || [ "$code" = 137 ]; then
	echo "TIMEOUT after ${limit}s; the log's tail:"
	tail -c 1500 "$log"
	exit 124
fi
grep -a -E ' error|Result:' "$log" | head -20
if [ "$code" = 0 ]; then
	python3 "$here/library_stamp.py" record "$UE_DIR"/Veloverse "$source" || exit 1
	python3 -I "$here/syntax_check.py" --save-rules "$UE_DIR"/Veloverse "$rules" || exit 1
fi
echo "exit $code after $((SECONDS - start))s"
exit "$code"
