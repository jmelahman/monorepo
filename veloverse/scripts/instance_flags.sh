#!/usr/bin/env bash
# Fails when a material drawn on instances or a Nanite mesh lacks its usage flag
# (instance_flags.py). Run inside vv:
#   scripts/instance_flags.sh [LOG]
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
log=${1:-$(python3 "$here/scratch.py" path instance_flags.log)}
mkdir -p "$(dirname -- "$log")" || exit 1
OC_TAIL=30 timeout "${OC_TIMEOUT:-1200}" bash "$here/ue_run.sh" "$here/instance_flags.py" "$log" || exit 1
# The commandlet exits 0 even when the script raises: only its own ok line passes.
if ! grep -a -q "OC instance flags: ok" "$log"; then
	echo "instance_flags: failed (see $log)" >&2
	grep -a -E "OC instance flags|Traceback|Error:" "$log" | cut -c30- | tail -30 >&2
	exit 1
fi
