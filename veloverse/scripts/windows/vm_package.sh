#!/usr/bin/env bash
# Package a commit for Windows inside the Windows VM and copy the game to the host.
# Runs on the host (not inside vv) inside one Unreal kanban job (the VM takes 32 GiB):
#   kanban job submit --resource unreal --expect 45m -- bash scripts/windows/vm_package.sh COMMIT
#
# Sends the commit's project to the guest, runs build.ps1 -Mode package in the warm workspace
# (C:\veloverse\Veloverse, Content mirrored from the read-only share V:), serves the result over
# HTTP on the guest's libvirt NAT address for the length of the copy, checks every hash, removes
# the guest's copy, trims C: and shuts the VM down. The game ends up in
# <cache>/out/package_win_<date>/Windows, for steam-release/make_depot.py. Stops if the host's
# free disk falls below VM_MIN_DISK_GB (12). Never calls virsh destroy and adds no share.
#
# VM_FETCH_ONLY=1 skips the build and copies a package this commit already made in the VM (after
# a failed copy, which leaves it there).
#
# Usage: scripts/windows/vm_package.sh [COMMIT]    (default: HEAD)
set -euo pipefail

here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
repo=$(cd -- "$here/../.." && pwd -P)
# shellcheck source=../ue_env.sh
. "$repo/scripts/ue_env.sh"

ref=${1:-HEAD}
domain=${VM_DOMAIN:-windows}
guest=${VM_GUEST_DIR:-'C:\veloverse\vm-package'}
work=${VM_WORK:-'C:\veloverse'}
version=${VM_VERSION:-1.1.0}
min_mem_gb=${VM_MIN_MEM_GB:-34}
mem_wait_s=${VM_MEM_WAIT:-60}
boot_timeout_s=${VM_BOOT_TIMEOUT:-300}
package_timeout_s=${VM_PACKAGE_TIMEOUT:-14400}
shutdown_timeout_s=${VM_SHUTDOWN_TIMEOUT:-300}
min_disk_gb=${VM_MIN_DISK_GB:-12}
start_disk_gb=${VM_START_DISK_GB:-25}
disk_path=${VM_DISK_PATH:-/var/lib/libvirt/images}
poll_s=${VM_POLL_S:-15}
port=${VM_HTTP_PORT:-8765}
fetch_only=${VM_FETCH_ONLY:-0}
rule=veloverse-package-copy
# shellcheck source=vm_lib.sh
. "$here/vm_lib.sh"

out_root=${VM_OUT_ROOT:-$(bash "$repo/scripts/cache_dir.sh")/out}
final="$out_root/package_win_$(date +%Y%m%d)"
partial="$final.partial"

# Whole GB free where the VM's disk and the package land: the smaller of the two.
free_gb() {
	local path
	for path in "$disk_path" "$out_root"; do
		[ -e "$path" ] || path=/
		df --output=avail -B1G "$path" | awk 'NR == 2 { print $1 + 0 }'
	done | sort -n | head -n 1
}

# Ends the guest's build and file server and drops the firewall rule.
guest_stop() {
	guest_ps 120 <<EOF
\$ErrorActionPreference = 'SilentlyContinue'
# guest_stop
\$pidfile = Join-Path $(ps_quote "$guest") 'build.pid'
if (Test-Path \$pidfile) {
	taskkill.exe /T /F /PID (Get-Content \$pidfile) 2>&1 | Out-Null
	Remove-Item -Force \$pidfile
}
Get-NetTCPConnection -State Listen -LocalPort $port | ForEach-Object { Stop-Process -Force -Id \$_.OwningProcess }
Remove-NetFirewallRule -DisplayName '$rule'
exit 0
EOF
}

# run_watched TIMEOUT OUTPUT < script: a guest script, stopped if the host's disk runs low.
run_watched() {
	local timeout=$1 output=$2 script pid free rc=0 beat=$SECONDS
	script=$(cat)
	guest_ps "$timeout" <<<"$script" >"$output" 2>&1 &
	pid=$!
	while kill -0 "$pid" 2>/dev/null; do
		free=$(free_gb)
		if [ "$free" -lt "$min_disk_gb" ]; then
			say "ERROR: ${free} GB free on the host (floor ${min_disk_gb} GB); stopping the guest build"
			guest_stop || say "warning: could not stop the guest build"
			wait "$pid" || true
			cat "$output"
			return 7
		fi
		if [ $((SECONDS - beat)) -ge 300 ]; then
			say "still building; ${free} GB free on the host"
			beat=$SECONDS
		fi
		sleep "$poll_s"
	done
	wait "$pid" || rc=$?
	cat "$output"
	return "$rc"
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
			guest_stop
			guest_cleanup
		fi
		if ! stop_vm; then
			rc=6
		fi
	fi
	if [ -n "$tmp" ]; then
		rm -rf -- "$tmp"
	fi
	say "${SECONDS}s in all; $(free_gb) GB free on the host"
	exit "$rc"
}

if [ -e "$final" ]; then
	say "$final already exists; move it away first"
	exit 2
fi
if [ "$fetch_only" != 1 ]; then
	ue_host=${OC_UE_DIR:-$(bash "$repo/scripts/cache_dir.sh")}
	sound_src=${OC_SRC:-$ue_host/world_gen/ride_hub}
	sound_field=${OC_SOUND_FIELD:-$ue_host/Veloverse/Content/Audio/sound_field.bin}
	python3 "$repo/scripts/make_sound_field.py" --check \
		--src "$sound_src" \
		--out "$sound_field" || exit 1
fi
vm_preflight
mkdir -p -- "$out_root"
free=$(free_gb)
say "${free} GB free on the host (need ${start_disk_gb} GB to start)"
if [ "$free" -lt "$start_disk_gb" ]; then
	exit 7
fi

tmp=$(mktemp -d)
trap cleanup EXIT
trap 'exit 143' TERM
trap 'exit 130' INT
trap 'exit 129' HUP

vm_boot
send_commit \
	Veloverse/Source \
	Veloverse/Config \
	Veloverse/Veloverse.uproject \
	Veloverse/Build \
	Veloverse/Cursors \
	Veloverse/Kit \
	Veloverse/Fonts \
	Veloverse/Content/Audio \
	Veloverse/Content/Charts \
	scripts/windows/build.ps1 \
	scripts/unreal_notice.txt \
	.ai/release-notes.md

gq=$(ps_quote "$guest")
wq=$(ps_quote "$work")
oq=$(ps_quote "$work\\out\\$version")

# The runner starts with Windows and would take any queued GitHub job beside this build, so its
# service is stopped until the next boot, after any job it has already started. Then what the
# build and the copy need is checked, before the hours of building.
guest_ps 1500 >"$tmp/prepare" <<EOF || {
\$ProgressPreference = 'SilentlyContinue'
\$ErrorActionPreference = 'Stop'
# prepare
if (Get-Service 'actions.runner.*' -ErrorAction SilentlyContinue) {
	for (\$i = 0; \$i -lt 12 -and (Get-Service 'actions.runner.*').Status -ne 'Running'; \$i++) { Start-Sleep 5 }
	for (\$i = 0; \$i -lt 240 -and (Get-Process Runner.Worker -ErrorAction SilentlyContinue); \$i++) { Start-Sleep 5 }
	Get-Service 'actions.runner.*' | Stop-Service -Force
	'runner service stopped until the next boot'
}
$ps_ue_root
\$py = Join-Path \$env:UE_ROOT 'Engine\Binaries\ThirdParty\Python3\Win64\python.exe'
if (-not (Test-Path \$py)) { throw "no python at \$py" }
for (\$i = 0; \$i -lt 24 -and -not (Test-Path 'V:\World'); \$i++) { Start-Sleep 5 }
if (-not (Test-Path 'V:\World')) { throw 'the Content share V: is not mounted' }
Remove-NetFirewallRule -DisplayName '$rule' -ErrorAction SilentlyContinue
\$route = Get-NetRoute -DestinationPrefix '0.0.0.0/0' | Select-Object -First 1
\$ip = (Get-NetIPAddress -InterfaceIndex \$route.InterfaceIndex -AddressFamily IPv4 | Select-Object -First 1).IPAddress
"GUEST_IP=\$ip"
"HOST_IP=\$(\$route.NextHop)"
# Why did an earlier package leave no exe? Show what is there.
\$old = Join-Path $wq 'out\1.0.0'
if (Test-Path \$old) {
	'---- out\1.0.0'
	Get-ChildItem -Recurse -Depth 1 \$old |
		ForEach-Object { "\$(\$_.LastWriteTime.ToString('yyyy-MM-dd HH:mm')) \$(\$_.FullName) \$(\$_.Length)" }
}
EOF
	cat "$tmp/prepare"
	say "the guest isn't ready"
	exit 1
}
cat "$tmp/prepare"
guest_ip=$(sed -n 's/^GUEST_IP=\([0-9.]*\).*/\1/p' "$tmp/prepare")
host_ip=$(sed -n 's/^HOST_IP=\([0-9.]*\).*/\1/p' "$tmp/prepare")
if [ -z "$guest_ip" ] || [ -z "$host_ip" ]; then
	say "the guest reported no NAT address"
	exit 1
fi

if [ "$fetch_only" != 1 ]; then
	build_start=$SECONDS
	rc=0
	run_watched "$package_timeout_s" "$tmp/build.out" <<EOF || rc=$?
\$ProgressPreference = 'SilentlyContinue'
\$ErrorActionPreference = 'Continue'
# build
\$guest = $gq
\$out = $oq
\$PID | Set-Content (Join-Path \$guest 'build.pid')
$ps_ue_root
\$env:VELOVERSE_WORK = $wq
# Sources newer than anything the warm Intermediate built, whatever the commit's date.
\$now = Get-Date
Get-ChildItem -Recurse -File (Join-Path \$guest 'Veloverse\Source') | ForEach-Object { \$_.LastWriteTime = \$now }
\$log = Join-Path \$guest 'build.log'
\$script = Join-Path \$guest 'scripts\windows\build.ps1'
& powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File \$script -Mode package -Version $(ps_quote "$version") *> \$log
\$c = \$LASTEXITCODE
"exit \$c"
if (\$c -ne 0) {
	'---- errors'
	Get-Content \$log | Select-String -Pattern 'error\b|fatal|unresolved external|LNK\d+|failed|cannot open|Exception' |
		Select-Object -First 80 | ForEach-Object { \$_.Line }
}
'---- iostore'
Get-Content \$log | Select-String -Pattern 'Using compression block (size|alignment)' |
	ForEach-Object { \$_.Line }
'---- tail'
Get-Content \$log | Select-Object -Last 30
if (\$c -eq 0) {
	Set-Content (Join-Path \$out 'commit.txt') '$commit'
	\$utf8 = New-Object System.Text.UTF8Encoding \$false
	[IO.File]::WriteAllLines((Join-Path \$out 'build.log'), [IO.File]::ReadLines(\$log), \$utf8)
}
exit \$c
EOF
	say "package exit $rc after $((SECONDS - build_start))s; $(free_gb) GB free on the host"
	[ "$rc" -eq 0 ] || exit "$rc"
fi

guest_ps 1800 <<EOF
\$ProgressPreference = 'SilentlyContinue'
\$ErrorActionPreference = 'Stop'
# manifest
\$out = $oq
\$made = Get-Content (Join-Path \$out 'commit.txt') -ErrorAction SilentlyContinue
if (\$made -ne '$commit') { throw "\$out was made from '\$made', not $commit" }
if (-not (Test-Path (Join-Path \$out 'Windows\Veloverse.exe'))) { throw "no Veloverse.exe in \$out\Windows" }
\$lines = Get-ChildItem -Recurse -File \$out | Where-Object { \$_.Name -ne 'manifest.tsv' } | ForEach-Object {
	\$rel = \$_.FullName.Substring(\$out.Length + 1).Replace('\', '/')
	"\$((Get-FileHash -Algorithm SHA256 -LiteralPath \$_.FullName).Hash)\`t\$(\$_.Length)\`t\$rel"
}
[IO.File]::WriteAllLines((Join-Path \$out 'manifest.tsv'), [string[]] \$lines)
"hashed \$(@(\$lines).Count) files"
EOF

# Serve the package on the NAT address, to the host only, until the copy is done.
guest_ps 3600 >"$tmp/serve.out" 2>&1 <<EOF &
\$ProgressPreference = 'SilentlyContinue'
\$ErrorActionPreference = 'Stop'
# serve
$ps_ue_root
\$py = Join-Path \$env:UE_ROOT 'Engine\Binaries\ThirdParty\Python3\Win64\python.exe'
New-NetFirewallRule -DisplayName '$rule' -Direction Inbound -Action Allow -Protocol TCP -LocalPort $port -LocalAddress '$guest_ip' -RemoteAddress '$host_ip' | Out-Null
try {
	\$ErrorActionPreference = 'Continue'
	& \$py -m http.server $port --bind '$guest_ip' --directory $oq *> (Join-Path $gq 'http.log')
} finally {
	Remove-NetFirewallRule -DisplayName '$rule'
}
EOF
serve_pid=$!

url="http://$guest_ip:$port"
deadline=$((SECONDS + 90))
until python3 -c 'import sys,urllib.request as u
u.build_opener(u.ProxyHandler({})).open(sys.argv[1], timeout=5).read()' "$url/manifest.tsv" 2>/dev/null; do
	if ! kill -0 "$serve_pid" 2>/dev/null || [ "$SECONDS" -ge "$deadline" ]; then
		cat "$tmp/serve.out"
		say "ERROR: no answer from $url; the package stays in the VM (VM_FETCH_ONLY=1 retries)"
		exit 1
	fi
	sleep 2
done

copy_start=$SECONDS
rc=0
python3 "$here/vm_fetch.py" "$url" "$partial" --min-free-gb "$min_disk_gb" || rc=$?
guest_stop || say "warning: could not stop the guest's file server"
wait "$serve_pid" || true
if [ "$rc" -ne 0 ]; then
	say "ERROR: copy failed ($rc); the package stays in the VM (VM_FETCH_ONLY=1 retries)"
	exit "$rc"
fi
mv -- "$partial" "$final"
say "copied in $((SECONDS - copy_start))s: $final/Windows ($(du -sh "$final/Windows" | cut -f1))"

# The host has it: the guest's copies go. The cooked files stay warm.
guest_ps 600 <<EOF || say "warning: could not remove the guest's copy of the package"
\$ErrorActionPreference = 'Continue'
# drop
Remove-Item -Recurse -Force $oq
Remove-Item -Recurse -Force -ErrorAction SilentlyContinue (Join-Path $wq 'Veloverse\Saved\StagedBuilds')
EOF

# Also trims C:.
guest_cleanup
