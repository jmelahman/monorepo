#!/usr/bin/env bash
# Checks this checkout's changed Unreal C++ with the engine's own compiler and flags, without an
# Unreal job or an editor. It doesn't link, so it doesn't replace build_editor.sh.
# Usage: scripts/syntax_check.sh [--all] [--base REF] [-j N] [--keep] [FILE...]
# See syntax_check.py for what is checked. Exit 0 passed, 1 compile errors, 2 not (fully) checked.
set -eu
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
if [ "${VV_SANDBOX:-}" = 1 ]; then
	exec python3 -I "$here/syntax_check.py" "$@"
fi
# The compiler needs vv's filesystem layout. Bind this script's checkout, whatever the caller has
# set. --here keeps the current folder, so relative FILE arguments still work.
VV_WORKSPACE=$(cd -- "$here/../.." && pwd -P)
export VV_WORKSPACE
exec nix run --no-warn-dirty "$VV_WORKSPACE/veloverse#vv" -- --here bash /workspace/veloverse/scripts/syntax_check.sh "$@"
