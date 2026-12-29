#!/usr/bin/env bash
# Start the packaged Windows build once in the Windows VM, before it goes to Valve.
# Runs on the host (not inside vv) inside one Unreal kanban job (the VM takes 32 GiB):
#   kanban job submit --resource unreal --expect 15m -- bash scripts/windows/vm_smoke.sh
#
# Starts the VM, attaches the depot folder as a second read-only virtiofs share (--live only, so
# the VM's definition is untouched; the script diffs it to show that), mounts it as W: and runs
# W:\Veloverse\Binaries\Win64\Veloverse.exe directly, as Steam does, plus flags for an unattended
# run. Nothing is copied into the guest; the logs and screenshots the game writes there come back
# to VM_OUT and are removed. Shuts the VM down however it ends. Never calls virsh destroy.
#
# Runs, in VM_SMOKE_RUNS (default "null warp"):
#   null  -nullrhi: the DLLs load, the paks mount, the world loads and a ride runs
#   warp  software rendering (Direct3D WARP), offscreen: the start screen and menus (-RideTour)
#   ride  software rendering, offscreen: a ride with screenshots (-RideShots); not in the default,
#         as WARP is too slow for it to finish in the limit
#
# Null must exit 0; a WARP menu tour may time out if it wrote menu_0_start.png.
# The guest has no GPU: this says nothing about looks or speed, nor about opening a window.
#
# Usage: scripts/windows/vm_smoke.sh [DEPOT]    (default: <cache>/steam/depots/windows)
set -euo pipefail

here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
repo=$(cd -- "$here/../.." && pwd -P)
# shellcheck source=../ue_env.sh
. "$repo/scripts/ue_env.sh"

ref=HEAD
domain=${VM_DOMAIN:-windows}
guest=${VM_GUEST_DIR:-'C:\veloverse\smoke'}
min_mem_gb=${VM_MIN_MEM_GB:-34}
mem_wait_s=${VM_MEM_WAIT:-60}
boot_timeout_s=${VM_BOOT_TIMEOUT:-300}
shutdown_timeout_s=${VM_SHUTDOWN_TIMEOUT:-300}
min_disk_gb=${VM_MIN_DISK_GB:-6}
disk_path=${VM_DISK_PATH:-/var/lib/libvirt/images}
runs=${VM_SMOKE_RUNS:-null warp}
null_s=${VM_NULL_TIMEOUT:-180}
warp_s=${VM_WARP_TIMEOUT:-300}
ride_s=${VM_RIDE_TIMEOUT:-240}
tag=veloverse-depot
# shellcheck source=vm_lib.sh
. "$here/vm_lib.sh"

depot=${1:-$(bash "$repo/scripts/cache_dir.sh")/steam/depots/windows}
out=${VM_OUT:-${XDG_CACHE_HOME:-$HOME/.cache}/veloverse/scratch/the-windows-build-is-started-once-in-the-vm-before-it-goes-to-valve/smoke_$(date +%Y%m%d_%H%M%S)}

tmp=''
vm_started=0
guest_touched=0

# Ends a game or mount this script left in the guest.
# shellcheck disable=SC2329 # called from the EXIT trap via cleanup
guest_stop() {
	guest_ps 120 <<EOF
\$ErrorActionPreference = 'SilentlyContinue'
# guest_stop
foreach (\$name in 'game.pid', 'mount.pid') {
	\$file = Join-Path $(ps_quote "$guest") \$name
	if (Test-Path \$file) {
		taskkill.exe /T /F /PID (Get-Content \$file) 2>&1 | Out-Null
		Remove-Item -Force \$file
	}
}
exit 0
EOF
}

# shellcheck disable=SC2329 # registered with trap EXIT
cleanup() {
	local rc=$?
	set +e
	trap '' TERM INT HUP
	if [ "$vm_started" -eq 1 ]; then
		if [ "$guest_touched" -eq 1 ]; then
			guest_stop
			guest_cleanup
		fi
		if ! stop_vm; then
			rc=6
		fi
		"${virsh[@]}" dumpxml --inactive "$domain" >"$out/domain_after.xml"
		if diff "$out/domain_before.xml" "$out/domain_after.xml"; then
			say "the VM's definition is unchanged (diff of dumpxml --inactive is empty)"
		else
			say "ERROR: the VM's definition changed; see $out"
			rc=6
		fi
	fi
	if [ -n "$tmp" ]; then
		rm -rf -- "$tmp"
	fi
	say "${SECONDS}s in all; results in $out"
	exit "$rc"
}

[ -f "$depot/Veloverse/Binaries/Win64/Veloverse.exe" ] || {
	say "no Veloverse.exe under $depot"
	exit 2
}
depot=$(cd -- "$depot" && pwd -P)
vm_preflight
free=$(df --output=avail -B1G "$([ -e "$disk_path" ] && echo "$disk_path" || echo /)" | awk 'NR == 2 { print $1 + 0 }')
say "${free} GB free on the host (need ${min_disk_gb} GB)"
[ "$free" -ge "$min_disk_gb" ] || exit 7

mkdir -p -- "$out"
touch "$out/../.keep"
tmp=$(mktemp -d)
"${virsh[@]}" dumpxml --inactive "$domain" >"$out/domain_before.xml"
# The share the VM already has names the virtiofsd to use.
virtiofsd=$(sed -n "s/.*<binary path='\([^']*virtiofsd\)'.*/\1/p" "$out/domain_before.xml" | head -n 1)
python3 - "$depot" "$tag" "$virtiofsd" >"$tmp/share.xml" <<'PY'
import sys
from xml.sax.saxutils import quoteattr

depot, tag, virtiofsd = sys.argv[1:]
binary = f"<binary path={quoteattr(virtiofsd)}/>" if virtiofsd else ""
print(
    "<filesystem type='mount' accessmode='passthrough'><driver type='virtiofs' queue='1024'/>"
    f"{binary}<source dir={quoteattr(depot)}/><target dir={quoteattr(tag)}/><readonly/></filesystem>"
)
PY

trap cleanup EXIT
trap 'exit 143' TERM
trap 'exit 130' INT
trap 'exit 129' HUP

vm_boot
"${virsh[@]}" attach-device "$domain" "$tmp/share.xml" --live
say "attached $depot read-only as $tag"

gq=$(ps_quote "$guest")
guest_touched=1
guest_ps 180 <<EOF
\$ProgressPreference = 'SilentlyContinue'
\$ErrorActionPreference = 'Stop'
# mount
\$guest = $gq
if (Test-Path \$guest) { Remove-Item -Recurse -Force \$guest }
New-Item -ItemType Directory -Force -Path \$guest | Out-Null
\$service = (Get-CimInstance Win32_Service -Filter "Name='VirtioFsSvc'").PathName
if (\$service -notmatch '^"?(.+?virtiofs\.exe)') { throw "no virtiofs.exe in the service: \$service" }
$ps_start_detached
\$null = Start-Detached -CommandLine ('"{0}" -t $tag -m W:' -f \$Matches[1]) -PidFile (Join-Path \$guest 'mount.pid')
for (\$i = 0; \$i -lt 60 -and -not (Test-Path 'W:\Veloverse\Binaries\Win64\Veloverse.exe'); \$i++) { Start-Sleep 2 }
if (-not (Test-Path 'W:\Veloverse\Binaries\Win64\Veloverse.exe')) {
	throw 'W: did not mount'
}
\$files = @(Get-ChildItem -Recurse -File W:\)
"mounted W:, \$(\$files.Count) files, \$((\$files | Measure-Object Length -Sum).Sum) bytes"
try { Set-Content W:\write_test x; 'ERROR: W: is writable'; Remove-Item W:\write_test } catch { 'W: is read-only' }
\$os = Get-CimInstance Win32_OperatingSystem
"\$(\$os.Caption) build \$(\$os.BuildNumber)"
'---- VC++ x64 runtime'
\$vc = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\VisualStudio\14.0\VC\Runtimes\x64' -ErrorAction SilentlyContinue
if (\$vc) { "installed: \$(\$vc.Version) (Installed=\$(\$vc.Installed))" } else { 'not registered' }
foreach (\$dll in 'vcruntime140.dll', 'vcruntime140_1.dll', 'msvcp140.dll') {
	"System32 \$dll present=\$(Test-Path (Join-Path (Join-Path \$env:windir 'System32') \$dll))"
}
EOF

# run NAME TIMEOUT_S ARGS: the game, started from its own folder as Steam does. ARGS is its
# command line. Logs and screenshots land in <out>/NAME.
run() {
	local name=$1 limit=$2 args=$3 dir="$out/$1" file guest_rc=0 result
	mkdir -p -- "$dir" || return 1
	rm -f -- "$dir/game.log" || return 1
	# VM_OUT can be reused; never count a screenshot left by a previous run.
	[ "$name" != warp ] || rm -f -- "$dir/menu_0_start.png" || return 1
	say "run $name (limit ${limit}s): $args"
	guest_ps $((limit + 180)) >"$dir/run.txt" 2>&1 <<EOF || guest_rc=$?
\$ProgressPreference = 'SilentlyContinue'
\$ErrorActionPreference = 'Continue'
# run $name
\$guest = $gq
\$dir = Join-Path \$guest '$name'
New-Item -ItemType Directory -Force -Path \$dir | Out-Null
# SYSTEM's LocalAppData: nobody's saves. Removed again only if this run made it.
\$profileDir = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Veloverse'
\$had = Test-Path \$profileDir
\$exe = 'W:\Veloverse\Binaries\Win64\Veloverse.exe'
# -UserDir: a packaged Development build otherwise writes Saved beside the game, which is read-only.
\$line = '$args -unattended -nosplash -log -UserDir=' + (Join-Path \$dir 'user') + ' -abslog=' + (Join-Path \$dir 'game.log')
\$since = Get-Date
\$p = Start-Process -FilePath \$exe -WorkingDirectory (Split-Path \$exe) -ArgumentList \$line -PassThru
if (-not \$p) { 'RESULT start failed'; exit 1 }
\$null = \$p.Handle
\$p.Id | Set-Content (Join-Path \$guest 'game.pid')
if (\$p.WaitForExit($limit * 1000)) {
	'RESULT exit code {0} (0x{0:X8}) after {1:N0}s' -f \$p.ExitCode, ((Get-Date) - \$since).TotalSeconds
} else {
	'RESULT still running at the ${limit}s limit; stopped. CPU {0:N0}s, peak memory {1:N1} GB' -f \$p.TotalProcessorTime.TotalSeconds, (\$p.PeakWorkingSet64 / 1GB)
	taskkill.exe /T /F /PID \$p.Id | Out-Null
}
Remove-Item -Force (Join-Path \$guest 'game.pid')
Get-WinEvent -FilterHashtable @{ LogName = 'Application'; StartTime = \$since; Id = 1000, 1001, 1026 } -ErrorAction SilentlyContinue |
	Where-Object { \$_.Message -match 'Veloverse' } | Select-Object -First 3 | ForEach-Object { "EVENT \$(\$_.Id): \$(\$_.Message)" }
if (-not \$had -and (Test-Path \$profileDir)) { Remove-Item -Recurse -Force \$profileDir }
Get-ChildItem -Recurse -File \$dir | Where-Object { \$_.Extension -in '.log', '.png' -or \$_.Name -like 'CrashContext*' } |
	ForEach-Object { "FILE \$(\$_.FullName)" }
EOF
	grep -v '^FILE ' "$dir/run.txt" || true
	while IFS= read -r file; do
		file=${file%$'\r'}
		recv_file "$file" "$dir/${file##*\\}" || say "could not copy $file"
	done < <(sed -n 's/^FILE //p' "$dir/run.txt")
	if [ -f "$dir/game.log" ]; then
		say "$name: $(wc -l <"$dir/game.log") log lines; the telling ones:"
		grep -a -Ei 'LoadMap|Bringing World|RIDE (route|shot|tour|audio: loaded)|Mounted|Fatal|Critical error|Error:|read.*(error|fail)|error.*read|Selected|Chosen D3D12|Found D3D12 adapter|LogExit' "$dir/game.log" |
			cut -c31-300 | head -n 70 || true
		tail -n 8 "$dir/game.log" | cut -c31-300
	else
		say "$name: no log"
	fi
	# The guest script's status is not the game's status. A timeout or a missing RESULT
	# (e.g. when the guest agent fails) must not be mistaken for a successful null run.
	result=$(sed -n '/^RESULT /{s/\r$//;p;}' "$dir/run.txt")
	if [ "$guest_rc" -ne 0 ]; then
		say "ERROR: $name: guest script failed (exit $guest_rc); see $dir/run.txt"
		return 1
	fi
	case $name in
	null | warp)
		if [[ $result == "RESULT exit code 0 (0x00000000) after "* ]]; then
			return 0
		fi
		if [[ $name == warp && $result == "RESULT still running at the ${limit}s limit;"* &&
			-s "$dir/menu_0_start.png" ]]; then
			say "warp: timed out after writing menu_0_start.png; accepted"
			return 0
		fi
		say "ERROR: $name: ${result:-no game exit status}; see $dir/run.txt and game.log"
		if [ -f "$dir/game.log" ]; then
			grep -aiE 'Fatal|Critical error|Signal 11|crash|LastError==|read.*(error|fail)|error.*read' "$dir/game.log" |
				tail -n 20 || true
		fi
		return 1
		;;
	esac
}

warp='-warp -dx12 -RenderOffscreen -windowed -ForceRes -resx=1280 -resy=720 -RideQuality=0'
status=0
for r in $runs; do
	case $r in
	null) run null "$null_s" "-nullrhi -RideWatts=220 -RideStart=0 -RideShots=5,30 -RideShotDir=$guest\\null" || status=1 ;;
	warp) run warp "$warp_s" "$warp -RideTour=$guest\\warp -RideTourSettle=20" || status=1 ;;
	ride) run ride "$ride_s" "$warp -RideWatts=220 -RideStart=0 -RideShots=3,10 -RideShotDir=$guest\\ride" ;;
	*) say "no such run: $r" ;;
	esac
done
exit "$status"
