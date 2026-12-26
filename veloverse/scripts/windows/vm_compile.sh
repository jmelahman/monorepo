#!/usr/bin/env bash
# Check that a commit's game module compiles and links for Win64 inside the Windows VM.
# Runs on the host (not inside vv) inside one Unreal kanban job (the VM takes 32 GiB):
#   kanban job submit --resource unreal --expect 8m -- bash scripts/windows/vm_compile.sh
#
# Starts the libvirt domain (VM_DOMAIN, default "windows"), copies the commit's Source, Config,
# Veloverse.uproject and build.ps1 in via the QEMU guest agent, runs build.ps1 -Mode compile,
# prints errors/warnings and the log tail, removes its guest folder and trims C: (even on failure),
# and shuts the VM down cleanly. Never calls virsh destroy.
#
# Usage: scripts/windows/vm_compile.sh [COMMIT]    (default: HEAD)
set -euo pipefail

here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
repo=$(cd -- "$here/../.." && pwd -P)
# shellcheck source=../ue_env.sh
. "$repo/scripts/ue_env.sh"

ref=${1:-HEAD}
domain=${VM_DOMAIN:-windows}
guest=${VM_GUEST_DIR:-'C:\veloverse\vm-compile'}
min_mem_gb=${VM_MIN_MEM_GB:-34}
mem_wait_s=${VM_MEM_WAIT:-60}
boot_timeout_s=${VM_BOOT_TIMEOUT:-300}
compile_timeout_s=${VM_COMPILE_TIMEOUT:-1800}
shutdown_timeout_s=${VM_SHUTDOWN_TIMEOUT:-300}
virsh=(virsh -c qemu:///system)
vm_exec="$here/vm_exec.py"

say() { printf '[%s] %s\n' "$(date +%H:%M:%S)" "$*"; }

ps_quote() {
	printf "'%s'" "${1//\'/\'\'}"
}

domstate() {
	"${virsh[@]}" domstate "$domain"
}

agent_cmd() {
	python3 - "$domain" "$1" <<'PY'
import json, subprocess, sys
domain, payload = sys.argv[1], sys.argv[2]
run = subprocess.run(
    ["virsh", "-c", "qemu:///system", "qemu-agent-command", domain, payload],
    check=True,
    capture_output=True,
    text=True,
    timeout=60,
)
print(json.dumps(json.loads(run.stdout)["return"]))
PY
}

guest_ps() {
	local timeout=$1
	VM_DOMAIN="$domain" python3 -I "$vm_exec" "$timeout"
}

avail_gb() {
	awk '/^MemAvailable:/ { printf "%d\n", $2 / 1048576 }' /proc/meminfo
}

send_file() {
	local local_path=$1 remote_path=$2
	python3 - "$domain" "$local_path" "$remote_path" <<'PY'
import base64, json, subprocess, sys
from pathlib import Path

domain, local_path, remote_path = sys.argv[1], Path(sys.argv[2]), sys.argv[3]

def agent(execute: str, **arguments):
    payload = json.dumps({"execute": execute, "arguments": arguments})
    run = subprocess.run(
        ["virsh", "-c", "qemu:///system", "qemu-agent-command", domain, payload],
        check=True,
        capture_output=True,
        text=True,
        timeout=60,
    )
    return json.loads(run.stdout)["return"]

data = local_path.read_bytes()
handle = agent("guest-file-open", path=remote_path, mode="wb")
try:
    chunk = 48000
    for off in range(0, len(data), chunk):
        encoded = base64.b64encode(data[off : off + chunk]).decode()
        agent("guest-file-write", handle=handle, **{"buf-b64": encoded})
finally:
    agent("guest-file-close", handle=handle)
print(len(data))
PY
}

guest_cleanup() {
	[ "$guest_touched" -eq 1 ] || return 0
	local gq
	gq=$(ps_quote "$guest")
	say "removing $guest"
	if guest_ps 240 <<EOF
\$ProgressPreference = 'SilentlyContinue'
\$ErrorActionPreference = 'Continue'
\$guest = $gq
if (Test-Path \$guest) {
	Remove-Item -Recurse -Force \$guest -ErrorAction SilentlyContinue
}
\$left = Test-Path \$guest
if (-not \$left) {
	Optimize-Volume -DriveLetter C -ReTrim -ErrorAction SilentlyContinue | Out-Null
}
"guest folder removed=\$(-not \$left)"
"free on C: {0:N1} GB" -f ((Get-PSDrive C).Free / 1GB)
if (\$left) { exit 1 }
EOF
	then
		guest_touched=0
	else
		say "warning: could not fully remove $guest"
	fi
}

# shellcheck disable=SC2329 # called from cleanup trap
stop_vm() {
	local deadline=$((SECONDS + shutdown_timeout_s)) i=0 state out
	say "shutting the VM down"
	while :; do
		state=$(domstate 2>/dev/null || true)
		if [ "$state" = "shut off" ]; then
			say "VM is off"
			return 0
		fi
		if [ "$SECONDS" -ge "$deadline" ]; then
			say "ERROR: VM '$domain' is still '$state' after ${shutdown_timeout_s}s (refusing virsh destroy)"
			return 1
		fi
		if [ $((i % 12)) -eq 0 ]; then
			out=$("${virsh[@]}" shutdown "$domain" --mode agent 2>&1 || true)
			[ -z "$out" ] || say "$out"
		fi
		i=$((i + 1))
		sleep 5
	done
}

tmp=''
vm_started=0
guest_touched=0
# shellcheck disable=SC2329 # registered with trap EXIT
cleanup() {
	local rc=$?
	set +e
	trap '' TERM INT HUP
	if [ "$vm_started" -eq 1 ]; then
		if [ "$guest_touched" -eq 1 ]; then
			guest_cleanup
		fi
		if ! stop_vm; then
			rc=6
		fi
	fi
	if [ -n "$tmp" ]; then
		rm -rf -- "$tmp"
	fi
	exit "$rc"
}

command -v virsh >/dev/null || {
	say "virsh not found"
	exit 2
}
command -v python3 >/dev/null || {
	say "python3 not found"
	exit 2
}
[ -f "$vm_exec" ] || {
	say "missing $vm_exec"
	exit 2
}

commit=$(git -C "$repo" rev-parse --verify "${ref}^{commit}") || {
	say "bad commit ref: $ref"
	exit 2
}

state=$(domstate) || {
	say "failed to query domain '$domain'"
	exit 2
}
if [ "$state" != "shut off" ]; then
	say "VM '$domain' is already '$state'; leaving it alone"
	exit 3
fi

if ! python3 "$repo/scripts/editor_slot.py"; then
	exit 4
fi

mem_deadline=$((SECONDS + mem_wait_s))
while :; do
	mem=$(avail_gb)
	[ "$mem" -ge "$min_mem_gb" ] && break
	[ "$SECONDS" -ge "$mem_deadline" ] && break
	sleep 5
done
say "${mem} GiB of memory available (need ${min_mem_gb} GiB)"
if [ "$mem" -lt "$min_mem_gb" ]; then
	say "not enough free memory to start VM '$domain'"
	exit 5
fi

tmp=$(mktemp -d)
trap cleanup EXIT
trap 'exit 143' TERM
trap 'exit 130' INT
trap 'exit 129' HUP

tgz="$tmp/src.tgz"
git -C "$repo" archive --format=tar.gz -o "$tgz" "$commit" -- \
	Veloverse/Source \
	Veloverse/Config \
	Veloverse/Veloverse.uproject \
	scripts/windows/build.ps1
short_commit=${commit:0:9}
say "archived $short_commit ($(du -k "$tgz" | cut -f1) KB)"

"${virsh[@]}" start "$domain" >/dev/null
vm_started=1
say "VM '$domain' started"

boot_deadline=$((SECONDS + boot_timeout_s))
until agent_cmd '{"execute":"guest-ping"}' >/dev/null 2>&1; do
	if [ "$SECONDS" -ge "$boot_deadline" ]; then
		say "ERROR: guest agent did not answer within ${boot_timeout_s}s"
		exit 1
	fi
	sleep 5
done
say "guest agent is up"

gq=$(ps_quote "$guest")
guest_ps 60 <<EOF
\$ProgressPreference = 'SilentlyContinue'
\$ErrorActionPreference = 'Stop'
\$guest = $gq
if (Test-Path \$guest) { Remove-Item -Recurse -Force \$guest }
New-Item -ItemType Directory -Force -Path \$guest | Out-Null
EOF
guest_touched=1

bytes=$(send_file "$tgz" "$guest\\src.tgz")
say "copied $((bytes / 1024)) KB to $guest\\src.tgz"

guest_ps 120 <<EOF
\$ProgressPreference = 'SilentlyContinue'
\$ErrorActionPreference = 'Continue'
Set-Location $gq
tar.exe -xzf src.tgz
\$c = \$LASTEXITCODE
Remove-Item -Force -ErrorAction SilentlyContinue src.tgz
if (\$c -ne 0) { Write-Error "tar.exe exited \$c" }
exit \$c
EOF

build_start=$SECONDS
set +e
guest_ps "$compile_timeout_s" <<EOF
\$ProgressPreference = 'SilentlyContinue'
\$ErrorActionPreference = 'Continue'
\$guest = $gq
if (-not \$env:UE_ROOT -and (Test-Path 'C:\actions-runner\.env')) {
	foreach (\$line in Get-Content 'C:\actions-runner\.env') {
		if (\$line -match '^UE_ROOT=(.+)\$') { \$env:UE_ROOT = \$Matches[1].Trim() }
	}
}
\$log = Join-Path \$guest 'build.log'
\$script = Join-Path \$guest 'scripts\windows\build.ps1'
& powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File \$script -Mode compile *> \$log
\$c = \$LASTEXITCODE
"exit \$c"
\$lines = Get-Content \$log -ErrorAction SilentlyContinue
if (\$lines) {
	if (\$c -ne 0) {
		'---- errors/warnings'
		\$lines | Select-String -Pattern 'error\b|fatal error|fatal:|unresolved external|LINK :|LNK\d+|warning C\d+|failed|cannot open|Exception' |
			Select-Object -First 120 | ForEach-Object { \$_.Line }
		'---- tail'
		\$lines | Select-Object -Last 40
	} else {
		\$warns = @(\$lines | Select-String -Pattern 'warning C\d+' | Select-Object -First 40)
		if (\$warns.Count -gt 0) {
			'---- warnings'
			\$warns | ForEach-Object { \$_.Line }
		}
		'---- tail'
		\$lines | Select-Object -Last 20
		'---- made'
		Get-ChildItem (Join-Path \$guest 'Veloverse\Binaries\Win64') -ErrorAction SilentlyContinue |
			ForEach-Object { "\$(\$_.Name) \$(\$_.Length)" }
	}
} else {
	'no build log produced'
}
"free on C: {0:N1} GB" -f ((Get-PSDrive C).Free / 1GB)
exit \$c
EOF
build_rc=$?
set -e
say "compile exit $build_rc after $((SECONDS - build_start))s"

guest_cleanup
exit "$build_rc"
