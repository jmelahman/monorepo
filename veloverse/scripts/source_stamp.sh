#!/usr/bin/env bash
# Run before every Unreal build. The project's Intermediate and Binaries are shared by all
# worktrees, and Unreal decides what to rebuild by file time, so after another checkout's build,
# older sources here would compile against its generated headers. Touches every file in
# PROJECT/Source when another checkout (or none on record) built last; else touches nothing.
# Usage: scripts/source_stamp.sh PROJECT
#
# The stamp means "last to start a build", not "built successfully", and is written before the
# build: a failed or killed build may have left its own artifacts behind, so the next checkout
# must touch. Written only after success, the stamp would still name the previous checkout, which
# would then build on those artifacts. Clearing it until success would be safe too, but every
# compile error would cost a full rebuild.
#
# It lives in PROJECT/Intermediate, so package_snapshot.sh's copy takes it along with the
# artifacts it describes, and a build of the copy leaves the live project's stamp alone.
set -eu
proj=$1
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
# Every vv sandbox binds its checkout at /workspace; VV_WORKSPACE is its host path. Inside a
# sandbox the fallback would be /workspace for every checkout, so refuse rather than guess.
if [ -z "${VV_WORKSPACE:-}" ] && [ "${VV_SANDBOX:-}" = 1 ]; then
	echo "source_stamp: VV_SANDBOX is set but VV_WORKSPACE is not; refusing to guess the checkout" >&2
	exit 1
fi
checkout=$(realpath -m -- "${VV_WORKSPACE:-$here/../..}")
commit=$(git -C "$here" rev-parse HEAD 2>/dev/null || echo unknown)
stamp=$proj/Intermediate/source_stamp
last=$(head -n 1 "$stamp" 2>/dev/null || true)
if [ "$last" != "$checkout" ]; then
	echo "source_stamp: last build from ${last:-nowhere on record}, now $checkout: touching Source"
	# Cleared first, so a touch cut short is redone.
	rm -f -- "$stamp"
	# The trailing slash follows the live project's Source link.
	find "$proj/Source/" -type f -exec touch {} +
fi
mkdir -p -- "$proj/Intermediate"
printf '%s\n%s\n' "$checkout" "$commit" >"$stamp"
