"""Run a PowerShell script inside the Windows VM through the QEMU guest agent.

The script comes on stdin and runs as SYSTEM. Its stdout and stderr are printed, and the exit code
is its own. The VM needs the org.qemu.guest_agent.0 channel and qemu-ga, which virtio-win's guest
tools install.

qemu-ga reports a script unfinished (until TIMEOUT_S elapses) while any child process it started
still holds the stdout or stderr pipe. To launch a background process that outlives the script,
start it detached through WMI (see ps_start_detached in vm_lib.sh).

usage: vm_exec.py [TIMEOUT_S] < script.ps1    (VM_DOMAIN picks the libvirt domain; default windows)
"""

import base64
import json
import os
import subprocess
import sys
import time

DOMAIN = os.environ.get("VM_DOMAIN", "windows")
VIRSH = ["virsh", "-c", "qemu:///system", "qemu-agent-command", DOMAIN]
STATUS_RETRIES = 10
STATUS_RETRY_DELAY = 2.0


def agent(cmd: dict) -> dict:
    run = subprocess.run([*VIRSH, json.dumps(cmd)], check=False, capture_output=True, text=True)
    if run.returncode != 0:
        detail = (run.stderr or run.stdout).strip()
        raise RuntimeError(f"virsh guest agent failed ({run.returncode}): {detail}")
    return json.loads(run.stdout)["return"]


def main() -> int:
    timeout = float(sys.argv[1]) if len(sys.argv) > 1 else 120
    # -EncodedCommand takes UTF-16LE base64, so the script needs no quoting.
    encoded = base64.b64encode(sys.stdin.read().encode("utf-16-le")).decode()
    pid = agent(
        {
            "execute": "guest-exec",
            "arguments": {
                "path": "powershell.exe",
                "arg": ["-NoProfile", "-NonInteractive", "-EncodedCommand", encoded],
                "capture-output": True,
            },
        }
    )["pid"]
    deadline = time.monotonic() + timeout
    failures = 0
    while True:
        try:
            status = agent({"execute": "guest-exec-status", "arguments": {"pid": pid}})
            failures = 0
        except RuntimeError as exc:
            failures += 1
            if failures > STATUS_RETRIES or time.monotonic() > deadline:
                raise
            print(
                f"vm_exec: transient guest-exec-status error ({failures}/{STATUS_RETRIES}): {exc}",
                file=sys.stderr,
            )
            time.sleep(STATUS_RETRY_DELAY)
            continue
        if status["exited"]:
            break
        if time.monotonic() > deadline:
            print(f"TIMEOUT after {timeout:.0f}s (guest pid {pid})", file=sys.stderr)
            return 124
        time.sleep(1)
    for key, stream in (("out-data", sys.stdout), ("err-data", sys.stderr)):
        if key in status:
            stream.write(base64.b64decode(status[key]).decode("utf-8", "replace"))
    return status.get("exitcode", 0)


if __name__ == "__main__":
    sys.exit(main())
