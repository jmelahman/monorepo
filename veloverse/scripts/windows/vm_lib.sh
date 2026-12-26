# What vm_compile.sh and vm_package.sh share: the VM's start and stop, the guest agent, file upload
# and the guest folder. Source it with repo, ref, domain, guest, here and the *_s / *_gb limits set.
# shellcheck shell=bash disable=SC2034,SC2154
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

# recv_file GUEST_PATH LOCAL_PATH: a file out of the guest, through the guest agent (small files).
recv_file() {
	python3 - "$domain" "$1" "$2" <<'PY'
import base64, json, subprocess, sys
from pathlib import Path

domain, remote_path, local_path = sys.argv[1], sys.argv[2], Path(sys.argv[3])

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

handle = agent("guest-file-open", path=remote_path, mode="rb")
try:
    with local_path.open("wb") as out:
        while True:
            got = agent("guest-file-read", handle=handle, count=1 << 20)
            out.write(base64.b64decode(got["buf-b64"]))
            if got["eof"]:
                break
finally:
    agent("guest-file-close", handle=handle)
PY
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

# Exits, leaving the VM alone, unless the tools, the commit, the VM, the editor slot and the
# memory are all fine. Sets commit.
vm_preflight() {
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

	local state mem mem_deadline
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
}

# Starts the VM and waits for its guest agent. Sets vm_started, which the caller's trap reads.
vm_boot() {
	"${virsh[@]}" start "$domain" >/dev/null
	vm_started=1
	say "VM '$domain' started"

	local boot_deadline=$((SECONDS + boot_timeout_s))
	until agent_cmd '{"execute":"guest-ping"}' >/dev/null 2>&1; do
		if [ "$SECONDS" -ge "$boot_deadline" ]; then
			say "ERROR: guest agent did not answer within ${boot_timeout_s}s"
			exit 1
		fi
		sleep 5
	done
	say "guest agent is up"
}

# send_commit PATH...: a fresh guest folder holding those paths of the commit. Sets guest_touched.
send_commit() {
	local tgz="$tmp/src.tgz" bytes gq
	git -C "$repo" archive --format=tar.gz -o "$tgz" "$commit" -- "$@"
	say "archived ${commit:0:9} ($(du -k "$tgz" | cut -f1) KB)"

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
}

# PowerShell that starts a command detached through WMI (Win32_Process.Create) so it inherits none
# of the guest script's handles: qemu-ga waits for stdout/stderr pipes to close before reporting a
# script done. Returns the new PID, and writes it to -PidFile when given.
# shellcheck disable=SC2016 # PowerShell's dollars
ps_start_detached='function Start-Detached {
	param(
		[Parameter(Mandatory = $true)][string]$CommandLine,
		[string]$PidFile = ""
	)
	$proc = Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @{ CommandLine = $CommandLine }
	if ($proc.ReturnValue -ne 0) {
		throw "could not start detached process ($CommandLine): $($proc.ReturnValue)"
	}
	if ($PidFile) { $proc.ProcessId | Set-Content $PidFile }
	return $proc.ProcessId
}'

# PowerShell that takes UE_ROOT from the runner's .env when the machine doesn't set it.
# shellcheck disable=SC2016 # PowerShell's dollars
ps_ue_root='if (-not $env:UE_ROOT -and (Test-Path "C:\actions-runner\.env")) {
	foreach ($line in Get-Content "C:\actions-runner\.env") {
		if ($line -match "^UE_ROOT=(.+)$") { $env:UE_ROOT = $Matches[1].Trim() }
	}
}'
