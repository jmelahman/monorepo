#!/usr/bin/env bash
# scripts/build_editor.sh stops only its own build's process group on timeout, leaving unrelated
# processes with the same name alone. Keeps exit 124 and the log tail. No Unreal. Run by tests/run.sh.
set -eu
here=$(cd "$(dirname "$0")" && pwd -P)
scripts=$here/../scripts
tmp=$(mktemp -d)
pids_to_clean=()
cleanup() {
	for pid in "${pids_to_clean[@]:-}"; do
		[ -n "$pid" ] && kill -KILL "$pid" 2>/dev/null || true
	done
	rm -rf "$tmp"
}
trap cleanup EXIT

for name in $(env | sed -n 's/^\(OC_[A-Za-z0-9_]*\)=.*/\1/p') UE_LocalDataCachePath XDG_CACHE_HOME XDG_CONFIG_HOME; do
	unset "$name"
done

fail() {
	echo "FAIL: $*" >&2
	[ ! -f "$tmp/output" ] || sed 's/^/  | /' "$tmp/output" >&2
	exit 1
}

wait_for_file() {
	for _ in $(seq 100); do
		[ ! -s "$1" ] || return 0
		sleep 0.05
	done
	fail "timed out waiting for $1"
}

wait_gone() {
	local pid=$1
	for _ in $(seq 40); do
		kill -0 "$pid" 2>/dev/null || return 0
		sleep 0.05
	done
	return 1
}

proj=$tmp/ue/Veloverse
mkdir -p "$tmp/engine/Engine/Build/BatchFiles/Linux" "$proj/Source" \
	"$tmp/home/.config/Epic" "$tmp/ddc" "$tmp/bin"
: >"$proj/Veloverse.uproject"
echo src >"$proj/Source/Ride.cpp"

export HOME=$tmp/home UE_ROOT=$tmp/engine OC_UE_DIR=$tmp/ue OC_DDC_MIN_MB=0
export UE_LocalDataCachePath=$tmp/ddc OC_EDITOR_NAMES=no-such-editor VV_WORKSPACE=$tmp/ws

# Named clang++ so an unintended pkill -x clang++ would match the unrelated process too.
# Use the direct bash path (not /usr/bin/env) so /proc/<pid>/comm stays "clang++".
bash_bin=$(command -v bash)
cat >"$tmp/bin/clang++" <<STUB
#!$bash_bin
if [ "\${1:-}" = "ignore-term" ]; then
	trap '' TERM
	shift
	echo "\$\$" >"\$1"
	while :; do sleep 60; done
fi
echo "\$\$" >"\$1"
sleep 60
STUB
chmod +x "$tmp/bin/clang++"

# Start an unrelated clang++ in its own session.
setsid "$tmp/bin/clang++" "$tmp/other.pid" </dev/null >/dev/null 2>&1 &
other_pid=$!
pids_to_clean+=("$other_pid")
wait_for_file "$tmp/other.pid"
other_pid=$(cat "$tmp/other.pid")
[ "$(cat "/proc/$other_pid/comm" 2>/dev/null)" = "clang++" ] ||
	fail "unrelated stub comm is not clang++"

# Case 1: Build.sh starts a slow child (clang++); timeout stops the child, keeps exit 124 and log
# tail, and leaves the unrelated clang++ running.
cat >"$UE_ROOT/Engine/Build/BatchFiles/Linux/Build.sh" <<STUB
#!/usr/bin/env bash
echo "compiling slow unit"
"$tmp/bin/clang++" "$tmp/child1.pid" &
child=\$!
echo "\$child" >"$tmp/child1.started"
wait "\$child"
STUB
chmod +x "$UE_ROOT/Engine/Build/BatchFiles/Linux/Build.sh"

got=0
OC_BUILD_KILL_WAIT=2 bash "$scripts/build_editor.sh" 1 >"$tmp/output" 2>&1 || got=$?
[ "$got" = 124 ] || fail "case 1: exit $got, wanted 124"
grep -q -F "TIMEOUT after 1s; the log's tail:" "$tmp/output" || fail "case 1: missing timeout header"
grep -q -F "compiling slow unit" "$tmp/output" || fail "case 1: missing log tail"
wait_for_file "$tmp/child1.pid"
child1_pid=$(cat "$tmp/child1.pid")
pids_to_clean+=("$child1_pid")
wait_gone "$child1_pid" || fail "case 1: build child $child1_pid is still running"
kill -0 "$other_pid" 2>/dev/null || fail "case 1: unrelated clang++ $other_pid was killed"

# Case 2: Build.sh exits on SIGTERM while its child ignores SIGTERM; SIGKILL escalation stops it
# and the unrelated clang++ still survives.
rm -f "$tmp/child2.pid"
cat >"$UE_ROOT/Engine/Build/BatchFiles/Linux/Build.sh" <<STUB
#!/usr/bin/env bash
echo "compiling stubborn unit"
"$tmp/bin/clang++" ignore-term "$tmp/child2.pid" &
sleep 60
STUB
chmod +x "$UE_ROOT/Engine/Build/BatchFiles/Linux/Build.sh"

got=0
OC_BUILD_KILL_WAIT=1 bash "$scripts/build_editor.sh" 1 >"$tmp/output" 2>&1 || got=$?
[ "$got" = 124 ] || fail "case 2: exit $got, wanted 124"
grep -q -F "TIMEOUT after 1s; the log's tail:" "$tmp/output" || fail "case 2: missing timeout header"
grep -q -F "compiling stubborn unit" "$tmp/output" || fail "case 2: missing log tail"
wait_for_file "$tmp/child2.pid"
child2_pid=$(cat "$tmp/child2.pid")
pids_to_clean+=("$child2_pid")
wait_gone "$child2_pid" || fail "case 2: stubborn build child $child2_pid is still running"
kill -0 "$other_pid" 2>/dev/null || fail "case 2: unrelated clang++ $other_pid was killed"

# Clean up our unrelated clang++.
kill -KILL "$other_pid" 2>/dev/null || true
wait "$other_pid" 2>/dev/null || true
echo "build_editor: ok"
