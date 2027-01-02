#!/usr/bin/env bash
# Editor script exit/error/done-marker handling tests for ue_run.sh against stub binaries (no Unreal):
# - success marker + no Python error + hang -> stopped after grace period, warning, exit 0
# - success marker + ignores TERM -> killed after kill grace, warning, exit 0
# - success marker + exit crash (139, 134, allocator abort) -> warning, exit 0
# - active LogSavePackage writes are not cut off mid-save
# - missing success marker -> fails on crash (even clean SDL teardown) and on exit 0
# - Python exception (LogPython: Error or raw Traceback) ALWAYS fails, even with marker or exit 0
# - marker appearing only inside LogPython: Error does not count as success
# - warning mentioning Traceback is not a Python error
# - built-in default markers (import_jade_falls.py -> JADE done, road_probe.py -> PROBE done:)
# - OC_RETRY_DEVICE_LOST does not retry after marker success or Python error
# Run by tests/run.sh.
set -eu
here=$(cd "$(dirname "$0")" && pwd -P)
scripts=$here/../scripts
tmp=$(mktemp -d)
trap 'chmod -R u+w "$tmp" 2>/dev/null || true; rm -rf "$tmp"' EXIT

for name in $(env | sed -n 's/^\(OC_[A-Za-z0-9_]*\)=.*/\1/p') UE_ROOT UE_LocalDataCachePath XDG_CACHE_HOME XDG_CONFIG_HOME; do
	unset "$name"
done

fail() {
	echo "FAIL: ue_run_exit_test: $*" >&2
	[ ! -f "$tmp/output" ] || sed 's/^/  | /' "$tmp/output" >&2
	exit 1
}
run() {
	local want=$1 got=0
	shift
	"$@" >"$tmp/output" 2>&1 || got=$?
	[ "$got" = "$want" ] || fail "exit $got, wanted $want: $*"
}
says() { grep -q -F -- "$1" "$tmp/output" || fail "did not say: $1"; }
not_says() { ! grep -q -F -- "$1" "$tmp/output" || fail "unexpectedly said: $1"; }

ue=$tmp/workspace/ue
mkdir -p "$tmp/engine/Engine/Binaries/Linux" "$ue/Veloverse/Source" "$ue/Veloverse/Binaries/Linux" \
	"$tmp/home/.config/Epic" "$tmp/home/.cache/veloverse/unreal/ddc"
export HOME=$tmp/home UE_ROOT=$tmp/engine OC_UE_DIR=$ue OC_DDC_MIN_MB=1
head -c 2000000 /dev/zero >"$HOME/.cache/veloverse/unreal/ddc/data"
: >"$ue/Veloverse/Veloverse.uproject"
: >"$ue/Veloverse/Binaries/Linux/libUnrealEditor-Veloverse.so"
python3 "$scripts/library_stamp.py" record "$ue/Veloverse" \
	"$(python3 "$scripts/library_stamp.py" source "$ue/Veloverse")"

cat >"$tmp/stub_editor" <<'STUB'
#!/usr/bin/env bash
set -u
if [ -n "${STUB_COUNT:-}" ]; then
	n=$(cat "$STUB_COUNT" 2>/dev/null || echo 0)
	echo $((n + 1)) >"$STUB_COUNT"
fi
case "${STUB_MODE:-ok}" in
marker_hang)
	echo "LogPython: Display: ${STUB_MARKER:-MY_DONE}"
	echo "LogExit: Exiting."
	exec sleep 30
	;;
marker_hang_no_exit_line)
	echo "LogPython: Display: ${STUB_MARKER:-MY_DONE}"
	exec sleep 30
	;;
marker_ignore_term)
	trap '' TERM
	echo "LogPython: Display: ${STUB_MARKER:-MY_DONE}"
	echo "LogExit: Exiting."
	exec sleep 30
	;;
marker_exit_139)
	echo "LogPython: Display: ${STUB_MARKER:-MY_DONE}"
	echo "LogExit: Exiting."
	echo "LogInit: Tearing down SDL."
	exit 139
	;;
marker_exit_134_abort)
	echo "LogPython: Display: ${STUB_MARKER:-MY_DONE}"
	echo "LogExit: Exiting."
	echo "free(): invalid pointer"
	exit 134
	;;
marker_device_lost)
	echo "LogPython: Display: ${STUB_MARKER:-MY_DONE}"
	echo "LogVulkanRHI: Error: vkQueueSubmit failed, VkResult=-4"
	exit 134
	;;
marker_with_save_activity)
	echo "LogPython: Display: ${STUB_MARKER:-MY_DONE}"
	echo "LogSavePackage: Saving /Game/World/A"
	sleep 0.5
	echo "LogSavePackage: Moving output files for package: /Game/World/A"
	sleep 0.5
	echo "LogSavePackage: Display: Finished SavePackage /Game/World/A.uasset"
	echo "LogExit: Exiting."
	[ -z "${STUB_SAVED_FLAG:-}" ] || : >"$STUB_SAVED_FLAG"
	exit 0
	;;
no_marker_exit_0)
	echo "LogPython: Display: still working"
	echo "LogExit: Exiting."
	exit 0
	;;
no_marker_sdl_crash)
	echo "LogExit: Exiting."
	echo "LogInit: Tearing down SDL."
	echo "Signal 11 caught."
	exit 139
	;;
py_error_exit_0)
	echo "LogPython: Error: Traceback (most recent call last):"
	echo "LogPython: Error:   File \"job.py\", line 4, in <module>"
	echo "LogPython: Error: AttributeError: 'StaticMesh' object has no attribute 'get_num_verts'"
	echo "LogExit: Exiting."
	exit 0
	;;
py_error_with_marker_exit_0)
	echo "LogPython: Display: ${STUB_MARKER:-MY_DONE}"
	echo "LogPython: Error: AttributeError: boom"
	echo "LogExit: Exiting."
	exit 0
	;;
py_error_with_sdl_crash)
	echo "LogPython: Error: RuntimeError: boom"
	echo "LogExit: Exiting."
	echo "LogInit: Tearing down SDL."
	echo "Signal 11 caught."
	exit 139
	;;
py_error_with_device_lost)
	echo "LogPython: Error: RuntimeError: bad script"
	echo "LogVulkanRHI: Error: vkQueueSubmit failed, VkResult=-4"
	exit 134
	;;
raw_traceback_exit_0)
	echo "Traceback (most recent call last):"
	echo "ValueError: uncaught"
	echo "LogExit: Exiting."
	exit 0
	;;
marker_only_in_error)
	echo "LogPython: Error: ${STUB_MARKER:-MY_DONE}"
	echo "LogExit: Exiting."
	exit 0
	;;
warning_mentions_traceback)
	echo "LogPython: Warning: ignored text Traceback (most recent call last):"
	echo "LogPython: Display: ${STUB_MARKER:-MY_DONE}"
	echo "LogExit: Exiting."
	exit 0
	;;
*)
	echo "unknown stub mode: ${STUB_MODE:-}" >&2
	exit 99
	;;
esac
STUB
chmod +x "$tmp/stub_editor"
cp "$tmp/stub_editor" "$tmp/engine/Engine/Binaries/Linux/UnrealEditor"
cp "$tmp/stub_editor" "$tmp/engine/Engine/Binaries/Linux/UnrealEditor-Cmd"

cat >"$tmp/generic.py" <<'PY'
print("generic")
PY
cat >"$tmp/import_jade_falls.py" <<'PY'
print("jade")
PY
cat >"$tmp/road_probe.py" <<'PY'
print("probe")
PY

count=$tmp/count

# 1. Marker seen + no Python error + hang -> stops after short grace, warns, exit 0.
t0=$(date +%s)
run 0 env OC_DONE_MARKER=MY_DONE OC_EXIT_GRACE=0.5 OC_KILL_GRACE=0.5 \
	STUB_MODE=marker_hang bash "$scripts/ue_run.sh" "$tmp/generic.py" "$tmp/log1.log"
[ $(($(date +%s) - t0)) -lt 10 ] || fail "ue_run did not stop hung editor promptly"
says "editor hung after success marker 'MY_DONE'; stopping it"
says "WARNING: editor exited 143 after success marker 'MY_DONE'"

# 2. Marker seen without LogExit line + hang -> stops after short grace, warns, exit 0.
t0=$(date +%s)
run 0 env OC_DONE_MARKER=MY_DONE OC_EXIT_GRACE=0.5 OC_KILL_GRACE=0.5 \
	STUB_MODE=marker_hang_no_exit_line bash "$scripts/ue_run.sh" "$tmp/generic.py" "$tmp/log2.log"
[ $(($(date +%s) - t0)) -lt 10 ] || fail "ue_run did not stop hung editor without LogExit"
says "WARNING: editor"

# 3. Marker seen + editor ignores TERM -> SIGKILL after kill grace, warns, exit 0.
t0=$(date +%s)
run 0 env OC_DONE_MARKER=MY_DONE OC_EXIT_GRACE=0.5 OC_KILL_GRACE=0.5 \
	STUB_MODE=marker_ignore_term bash "$scripts/ue_run.sh" "$tmp/generic.py" "$tmp/log3.log"
[ $(($(date +%s) - t0)) -lt 10 ] || fail "ue_run did not SIGKILL TERM-ignoring editor"
says "editor ignored TERM; killing it"
says "WARNING: editor exited"

# 4. Marker seen + exit 139 / exit 134 abort -> warning, exit 0.
run 0 env OC_DONE_MARKER=MY_DONE STUB_MODE=marker_exit_139 \
	bash "$scripts/ue_run.sh" "$tmp/generic.py" "$tmp/log4.log"
says "WARNING: editor exited 139 after success marker 'MY_DONE'"

run 0 env OC_DONE_MARKER=MY_DONE STUB_MODE=marker_exit_134_abort \
	bash "$scripts/ue_run.sh" "$tmp/generic.py" "$tmp/log5.log"
says "WARNING: editor exited 134 after success marker 'MY_DONE'"

# 5. Active LogSavePackage writes are NOT cut off mid-write even when OC_EXIT_GRACE is tiny.
saved_flag=$tmp/saved_flag
rm -f "$saved_flag"
run 0 env OC_DONE_MARKER=MY_DONE OC_EXIT_GRACE=0.2 OC_SAVE_GRACE=3 \
	STUB_MODE=marker_with_save_activity STUB_SAVED_FLAG="$saved_flag" \
	bash "$scripts/ue_run.sh" "$tmp/generic.py" "$tmp/log6.log"
[ -e "$saved_flag" ] || fail "ue_run cut off active LogSavePackage writes"
not_says "editor hung after success marker"

# 6. Missing marker fails (exit 0 without marker -> 1; crash without marker -> 139 even with SDL teardown).
run 1 env OC_DONE_MARKER=MY_DONE STUB_MODE=no_marker_exit_0 \
	bash "$scripts/ue_run.sh" "$tmp/generic.py" "$tmp/log7.log"
says "without success marker 'MY_DONE'"

run 139 env OC_DONE_MARKER=MY_DONE STUB_MODE=no_marker_sdl_crash \
	bash "$scripts/ue_run.sh" "$tmp/generic.py" "$tmp/log8.log"

# 7. Python exception ALWAYS fails (exit 0, with marker, with clean SDL teardown, raw traceback, marker inside error).
run 1 env STUB_MODE=py_error_exit_0 \
	bash "$scripts/ue_run.sh" "$tmp/generic.py" "$tmp/log9.log"
says "Python error logged"

run 1 env OC_DONE_MARKER=MY_DONE STUB_MODE=py_error_with_marker_exit_0 \
	bash "$scripts/ue_run.sh" "$tmp/generic.py" "$tmp/log10.log"
says "Python error logged"

run 139 env STUB_MODE=py_error_with_sdl_crash \
	bash "$scripts/ue_run.sh" "$tmp/generic.py" "$tmp/log11.log"
says "Python error logged"

run 1 env STUB_MODE=raw_traceback_exit_0 \
	bash "$scripts/ue_run.sh" "$tmp/generic.py" "$tmp/log12.log"
says "Python error logged"

run 1 env OC_DONE_MARKER=MY_DONE STUB_MODE=marker_only_in_error \
	bash "$scripts/ue_run.sh" "$tmp/generic.py" "$tmp/log13.log"
says "Python error logged"

# 8. Warning line mentioning Traceback is NOT a Python error.
run 0 env OC_DONE_MARKER=MY_DONE STUB_MODE=warning_mentions_traceback \
	bash "$scripts/ue_run.sh" "$tmp/generic.py" "$tmp/log14.log"

# 9. Built-in default markers work without caller setting OC_DONE_MARKER.
run 0 env OC_EDITOR=1 OC_EXIT_GRACE=0.5 OC_KILL_GRACE=0.5 \
	STUB_MODE=marker_hang STUB_MARKER="JADE done" \
	bash "$scripts/ue_run.sh" "$tmp/import_jade_falls.py" "$tmp/log15.log"
says "WARNING: editor"
says "JADE done"

run 0 env OC_EDITOR=1 STUB_MODE=marker_exit_134_abort STUB_MARKER="PROBE done: 10 components, 5 meshes" \
	bash "$scripts/ue_run.sh" "$tmp/road_probe.py" "$tmp/log16.log"
says "WARNING: editor exited 134 after success marker 'PROBE done:'"

# 10. OC_RETRY_DEVICE_LOST=1 does NOT retry after marker success or Python error.
rm -f "$count"
run 0 env OC_DONE_MARKER=MY_DONE OC_RETRY_DEVICE_LOST=1 STUB_COUNT="$count" \
	STUB_MODE=marker_device_lost bash "$scripts/ue_run.sh" "$tmp/generic.py" "$tmp/log17.log"
[ "$(cat "$count")" = 1 ] || fail "retried despite success marker ($(cat "$count"))"

rm -f "$count"
run 134 env OC_RETRY_DEVICE_LOST=1 STUB_COUNT="$count" \
	STUB_MODE=py_error_with_device_lost bash "$scripts/ue_run.sh" "$tmp/generic.py" "$tmp/log18.log"
[ "$(cat "$count")" = 1 ] || fail "retried despite Python error ($(cat "$count"))"

echo "ue_run_exit: ok"
