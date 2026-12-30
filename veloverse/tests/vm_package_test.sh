#!/usr/bin/env bash
# scripts/windows/vm_package.sh against a fake virsh, vm_exec.py and df. The "guest" serves a
# folder on 127.0.0.1, so vm_fetch.py copies over real HTTP. Run by tests/run.sh.
set -eu

repo=$(cd "$(dirname "$0")/.." && pwd)
script="$repo/scripts/windows/vm_package.sh"
tmp=$(mktemp -d)
trap '[ ! -f "$tmp/server.pid" ] || kill "$(cat "$tmp/server.pid")" 2>/dev/null || true; rm -rf "$tmp"' EXIT

fail() {
	echo "FAIL: $1" >&2
	cat "$tmp/run.out" >&2
	exit 1
}

bin="$tmp/bin"
mkdir -p "$bin"
log="$tmp/calls.log"
state_file="$tmp/state"
real_python=$(command -v python3)

cat >"$bin/virsh" <<'EOF'
#!/usr/bin/env bash
set -eu
echo "virsh $*" >>"$FAKE_LOG"
shift 2
cmd=$1
shift
case "$cmd" in
domstate) cat "$FAKE_STATE" ;;
start) echo "running" >"$FAKE_STATE" ;;
shutdown) echo "shut off" >"$FAKE_STATE" ;;
qemu-agent-command)
	case "$2" in
	*'"guest-file-open"'*) echo '{"return":1}' ;;
	*) echo '{"return":{}}' ;;
	esac
	;;
*)
	echo "unexpected virsh cmd: $cmd $*" >&2
	exit 99
	;;
esac
EOF

# Free GB: FAKE_FREE, or FAKE_FREE_BUILD once the guest's build has started.
cat >"$bin/df" <<'EOF'
#!/usr/bin/env bash
echo Avail
if [ -f "$FAKE_DIR/building" ]; then echo "${FAKE_FREE_BUILD:-40}G"; else echo "${FAKE_FREE:-40}G"; fi
EOF

cat >"$bin/python3" <<EOF
#!/usr/bin/env bash
set -eu
for arg in "\$@"; do
	[[ "\$arg" == *vm_exec.py ]] || continue
	script=\$(cat)
	step=\$(sed -n 's/^# \\(guest_stop\\|prepare\\|build\\|manifest\\|serve\\|drop\\)\$/\\1/p' <<<"\$script")
	[[ "\$script" != *'guest folder removed='* ]] || step=cleanup
	echo "vm_exec:\${step:-other}" >>"\$FAKE_LOG"
	case "\$step" in
	prepare) printf 'GUEST_IP=127.0.0.1\r\nHOST_IP=127.0.0.1\r\n' ;;
	build)
		printf '%s\n' "\$script" >"\$FAKE_DIR/build.ps1.sent"
		touch "\$FAKE_DIR/building"
		# A build that lasts until guest_stop ends it.
		if [ -n "\${FAKE_BUILD_HANGS:-}" ]; then
			for _ in \$(seq 200); do
				[ -f "\$FAKE_DIR/stopped" ] && exit 1
				read -rt 0.1 <> <(:) || true
			done
			exit 98
		fi
		exit "\${FAKE_BUILD_RC:-0}"
		;;
	guest_stop)
		touch "\$FAKE_DIR/stopped"
		[ ! -f "\$FAKE_DIR/server.pid" ] || kill "\$(cat "\$FAKE_DIR/server.pid")" 2>/dev/null || true
		rm -f "\$FAKE_DIR/server.pid"
		;;
	serve)
		echo \$\$ >"\$FAKE_DIR/server.pid"
		exec "$real_python" -m http.server "\$VM_HTTP_PORT" --bind 127.0.0.1 --directory "\$FAKE_DIR/guest" >/dev/null 2>&1
		;;
	cleanup) echo "guest folder removed=True" ;;
	esac
	exit 0
done
exec "$real_python" "\$@"
EOF
chmod +x "$bin/virsh" "$bin/df" "$bin/python3"

# The package the fake guest made.
guest="$tmp/guest"
mkdir -p "$guest/Windows/Veloverse/Content/Paks" "$guest/symbols"
printf 'exe' >"$guest/Windows/Veloverse.exe"
printf 'pak data' >"$guest/Windows/Veloverse/Content/Paks/Veloverse Win.pak"
printf 'pdb' >"$guest/symbols/Veloverse.pdb"
printf 'LogIoStore: Display: Using compression block alignment 1048576\n' >"$guest/build.log"
(cd "$guest" && find Windows symbols build.log -type f | while read -r f; do
	printf '%s\t%s\t%s\r\n' "$(sha256sum "$f" | cut -d' ' -f1)" "$(stat -c %s "$f")" "$f"
done >manifest.tsv)

port=$("$real_python" -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')
out="$tmp/out"
final="$out/package_win_$(date +%Y%m%d)"

# Small fixture UE_DIR with a freshly stamped sound_field.bin so tests never depend on host Content.
ue_dir="$tmp/ue"
mkdir -p "$ue_dir/world_gen/ride_hub" "$ue_dir/Veloverse/Content/Audio"
printf '{"size": 4, "spacing": 700.0, "biome": "world"}\n' >"$ue_dir/world_gen/ride_hub/info.json"
printf '\001\200\001\200\001\200\001\200\001\200\001\200\001\200\001\200\001\200\001\200\001\200\001\200\001\200\001\200\001\200\001\200' >"$ue_dir/world_gen/ride_hub/height.r16"
printf '\211PNG\r\n\032\n\000\000\000\000IEND\256B`\202' >"$ue_dir/world_gen/ride_hub/canopy.png"
printf 'VSF1%064d' 0 >"$ue_dir/Veloverse/Content/Audio/sound_field.bin"
"$real_python" "$repo/scripts/make_sound_field.py" --record-stamp \
	--src "$ue_dir/world_gen/ride_hub" \
	--out "$ue_dir/Veloverse/Content/Audio/sound_field.bin" >/dev/null

run_vm() {
	: >"$log"
	rm -rf "$out" "$tmp/building" "$tmp/stopped"
	echo "${state:-shut off}" >"$state_file"
	set +e
	env FAKE_LOG="$log" FAKE_STATE="$state_file" FAKE_DIR="$tmp" PATH="$bin:$PATH" \
		OC_UE_DIR="$ue_dir" OC_EDITOR_NAMES=nonexistent_editor_for_test VM_MIN_MEM_GB=0 \
		VM_SHUTDOWN_TIMEOUT=2 VM_BOOT_TIMEOUT=5 VM_OUT_ROOT="$out" VM_HTTP_PORT="$port" \
		VM_POLL_S=0.2 "$@" bash "$script" HEAD >"$tmp/run.out" 2>&1
	rc=$?
	set -e
}

off() {
	[ "$(cat "$state_file")" = "shut off" ] || fail "$1: VM not shut off"
	grep -q "destroy" "$log" && fail "$1: called virsh destroy"
	return 0
}

# 1. Happy path: builds, copies every file intact, drops the guest's copy, shuts down.
run_vm
[ "$rc" -eq 0 ] || fail "happy path: exit $rc"
for f in Windows/Veloverse.exe "Windows/Veloverse/Content/Paks/Veloverse Win.pak" symbols/Veloverse.pdb build.log; do
	cmp -s "$guest/$f" "$final/$f" || fail "happy path: $f differs"
done
[ ! -e "$final/Windows/build.log" ] || fail "happy path: build.log leaked into Windows/"
grep -qF "Join-Path \$out 'build.log'" "$tmp/build.ps1.sent" || fail "happy path: build script does not retain build.log in \$out"
grep -qF "Using compression block (size|alignment)" "$tmp/build.ps1.sent" || fail "happy path: build script does not print IoStore alignment"
grep -qF '"-AdditionalIoStoreOptions=-iostorepatchpaddingalign=1048576"' "$repo/scripts/windows/build.ps1" ||
	fail "build.ps1 missing -iostorepatchpaddingalign=1048576"
grep -qF 'AdditionalIoStoreOptions=-blocksize=1048576' "$repo/scripts/windows/build.ps1" &&
	fail "build.ps1 still passes -blocksize=1048576 (clamped to 2048 by WinPlatform.Automation.cs)"
for step in prepare build manifest serve guest_stop drop cleanup; do
	grep -q "vm_exec:$step" "$log" || fail "happy path: no $step step"
done
off "happy path"

# 2. Failed build: its exit code, nothing copied, VM shut down.
run_vm FAKE_BUILD_RC=6
[ "$rc" -eq 6 ] || fail "failed build: exit $rc"
[ ! -e "$final" ] || fail "failed build: made $final"
grep -q "vm_exec:drop" "$log" && fail "failed build: dropped the guest's package"
grep -q "vm_exec:cleanup" "$log" || fail "failed build: no cleanup"
off "failed build"

# 3. A damaged file: no final folder, and the guest keeps its copy.
cp "$guest/Windows/Veloverse.exe" "$tmp/exe"
printf 'bad' >"$guest/Windows/Veloverse.exe"
run_vm
[ "$rc" -ne 0 ] || fail "damaged copy: exit 0"
[ ! -e "$final" ] || fail "damaged copy: made $final"
grep -q "vm_exec:drop" "$log" && fail "damaged copy: dropped the guest's package"
off "damaged copy"
cp "$tmp/exe" "$guest/Windows/Veloverse.exe"

# 4. Disk runs low during the build: stops it and shuts down.
run_vm FAKE_FREE_BUILD=11 FAKE_BUILD_HANGS=1
[ "$rc" -eq 7 ] || fail "disk low: exit $rc"
grep -q "vm_exec:guest_stop" "$log" || fail "disk low: build not stopped"
grep -q "vm_exec:serve" "$log" && fail "disk low: went on to copy"
off "disk low"

# 5. Too little disk to start: the VM stays off.
run_vm FAKE_FREE=20
[ "$rc" -eq 7 ] || fail "no disk: exit $rc"
grep -q " start " "$log" && fail "no disk: started VM"

# 6. VM already running: leaves it alone.
state=running run_vm
[ "$rc" -eq 3 ] || fail "already running: exit $rc"
grep -qE " (start|shutdown) " "$log" && fail "already running: touched the VM"

# 7. Fetch only: copies without building.
run_vm VM_FETCH_ONLY=1
[ "$rc" -eq 0 ] || fail "fetch only: exit $rc"
grep -q "vm_exec:build" "$log" && fail "fetch only: built"
[ -f "$final/Windows/Veloverse.exe" ] || fail "fetch only: no exe"

# 8. Stale sound_field.bin: refused with the plain message before starting the VM.
printf 'changed' >>"$ue_dir/world_gen/ride_hub/height.r16"
run_vm
[ "$rc" -eq 1 ] || fail "stale sound field: exit $rc"
grep -qF "sound_field.bin is older than the world data" "$tmp/run.out" || fail "stale sound field: missing message"
grep -qF "nix develop -c python3 scripts/make_sound_field.py" "$tmp/run.out" || fail "stale sound field: missing fix command"
grep -q " start " "$log" && fail "stale sound field: started VM"

echo "vm_package: ok"
