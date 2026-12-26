#!/usr/bin/env bash
# scripts/windows/vm_compile.sh against a fake virsh and fake vm_exec.py. Run by tests/run.sh.
set -eu

repo=$(cd "$(dirname "$0")/.." && pwd)
script="$repo/scripts/windows/vm_compile.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fail() {
	echo "FAIL: $1" >&2
	exit 1
}

bin="$tmp/bin"
mkdir -p "$bin"
log="$tmp/calls.log"
state_file="$tmp/state"

cat >"$bin/virsh" <<'EOF'
#!/usr/bin/env bash
set -eu
echo "virsh $*" >>"$FAKE_LOG"
# Drop -c qemu:///system
shift 2
cmd=$1
shift
case "$cmd" in
domstate)
	cat "$FAKE_STATE"
	;;
start)
	echo "running" >"$FAKE_STATE"
	;;
shutdown)
	if [ "${FAKE_REFUSE_SHUTDOWN:-0}" = 1 ]; then
		exit 0
	fi
	echo "shut off" >"$FAKE_STATE"
	echo "Domain 'windows' is being shutdown"
	;;
qemu-agent-command)
	shift # domain
	payload=$1
	if [[ "$payload" == *'"guest-ping"'* ]]; then
		echo '{"return":{}}'
	elif [[ "$payload" == *'"guest-file-open"'* ]]; then
		echo '{"return":1}'
	elif [[ "$payload" == *'"guest-file-write"'* ]]; then
		echo '{"return":{"count":1,"eof":false}}'
	elif [[ "$payload" == *'"guest-file-close"'* ]]; then
		echo '{"return":{}}'
	else
		echo "unexpected agent cmd: $payload" >&2
		exit 1
	fi
	;;
destroy)
	echo "FORBIDDEN virsh destroy called" >&2
	exit 99
	;;
*)
	echo "unexpected virsh cmd: $cmd $*" >&2
	exit 1
	;;
esac
EOF
chmod +x "$bin/virsh"

# Wrapper vm_exec is invoked with python3 -I "$here/vm_exec.py"; stub python3 only for vm_exec.py.
real_python=$(command -v python3)
cat >"$bin/python3" <<EOF
#!/usr/bin/env bash
set -eu
for arg in "\$@"; do
	if [[ "\$arg" == *vm_exec.py ]]; then
		script=\$(cat)
		echo "vm_exec" >>"\$FAKE_LOG"
		if [[ "\$script" == *'build.ps1'* ]]; then
			echo "vm_exec:build" >>"\$FAKE_LOG"
			echo "exit \${FAKE_BUILD_RC:-0}"
			exit "\${FAKE_BUILD_RC:-0}"
		elif [[ "\$script" == *'Remove-Item -Recurse -Force \$guest -ErrorAction SilentlyContinue'* ]]; then
			echo "vm_exec:cleanup" >>"\$FAKE_LOG"
			echo "guest folder removed=True"
			exit 0
		fi
		exit 0
	fi
done
exec "$real_python" "\$@"
EOF
chmod +x "$bin/python3"

run_vm() {
	: >"$log"
	FAKE_LOG="$log" FAKE_STATE="$state_file" PATH="$bin:$PATH" \
		OC_EDITOR_NAMES=nonexistent_editor_for_test \
		VM_MIN_MEM_GB=0 VM_SHUTDOWN_TIMEOUT=2 VM_BOOT_TIMEOUT=5 \
		bash "$script" "$@"
}

# 1. Happy path: starts VM, builds, cleans up, shuts down, exits 0.
echo "shut off" >"$state_file"
run_vm HEAD >/dev/null || fail "happy path failed"
grep -q "virsh -c qemu:///system start windows" "$log" || fail "happy path: did not start VM"
grep -q "vm_exec:build" "$log" || fail "happy path: did not build"
grep -q "vm_exec:cleanup" "$log" || fail "happy path: did not remove guest dir"
grep -q "virsh -c qemu:///system shutdown windows --mode agent" "$log" || fail "happy path: did not shut down"
[ "$(cat "$state_file")" = "shut off" ] || fail "happy path: VM not shut off"

# 2. Failed build: exits non-zero, still removes guest dir and shuts VM down cleanly.
echo "shut off" >"$state_file"
set +e
FAKE_BUILD_RC=6 run_vm HEAD >/dev/null 2>&1
rc=$?
set -e
[ "$rc" -eq 6 ] || fail "failed build: expected exit 6, got $rc"
grep -q "vm_exec:cleanup" "$log" || fail "failed build: did not remove guest dir"
grep -q "virsh -c qemu:///system shutdown windows --mode agent" "$log" || fail "failed build: did not shut down"
[ "$(cat "$state_file")" = "shut off" ] || fail "failed build: VM not shut off"

# 3. VM already running: refuses to start or shut it down.
echo "running" >"$state_file"
set +e
run_vm HEAD >/dev/null 2>&1
rc=$?
set -e
[ "$rc" -eq 3 ] || fail "already running: expected exit 3, got $rc"
grep -q "shutdown" "$log" && fail "already running: tried to shut down VM"
grep -q "start" "$log" && fail "already running: tried to start VM"

# 4. VM refuses shutdown: exits non-zero and NEVER calls virsh destroy.
echo "shut off" >"$state_file"
set +e
FAKE_REFUSE_SHUTDOWN=1 run_vm HEAD >/dev/null 2>&1
rc=$?
set -e
[ "$rc" -eq 6 ] || fail "refused shutdown: expected exit 6, got $rc"
grep -q "destroy" "$log" && fail "refused shutdown: called virsh destroy"

# 5. Bad ref: fails before touching the VM.
echo "shut off" >"$state_file"
set +e
run_vm no-such-commit-for-test >/dev/null 2>&1
rc=$?
set -e
[ "$rc" -eq 2 ] || fail "bad ref: expected exit 2, got $rc"
grep -q "start" "$log" && fail "bad ref: started VM"

# 6. Low memory: fails before touching the VM.
echo "shut off" >"$state_file"
set +e
FAKE_LOG="$log" FAKE_STATE="$state_file" PATH="$bin:$PATH" \
	OC_EDITOR_NAMES=nonexistent_editor_for_test \
	VM_MIN_MEM_GB=999999 VM_MEM_WAIT=0 \
	bash "$script" HEAD >/dev/null 2>&1
rc=$?
set -e
[ "$rc" -eq 5 ] || fail "low mem: expected exit 5, got $rc"
grep -q "start" "$log" && fail "low mem: started VM"

echo "vm_compile: ok"
