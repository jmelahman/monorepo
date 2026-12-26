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
# shellcheck source=vm_lib.sh
. "$here/vm_lib.sh"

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

vm_preflight

tmp=$(mktemp -d)
trap cleanup EXIT
trap 'exit 143' TERM
trap 'exit 130' INT
trap 'exit 129' HUP

vm_boot
gq=$(ps_quote "$guest")
send_commit \
	Veloverse/Source \
	Veloverse/Config \
	Veloverse/Veloverse.uproject \
	scripts/windows/build.ps1

build_start=$SECONDS
set +e
guest_ps "$compile_timeout_s" <<EOF
\$ProgressPreference = 'SilentlyContinue'
\$ErrorActionPreference = 'Continue'
\$guest = $gq
$ps_ue_root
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
