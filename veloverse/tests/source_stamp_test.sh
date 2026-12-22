#!/usr/bin/env bash
# scripts/source_stamp.sh on a throwaway project, without Unreal. Run by tests/run.sh.
set -eu
script=$(cd "$(dirname "$0")/.." && pwd)/scripts/source_stamp.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
proj=$tmp/proj
src=$tmp/source/Veloverse/Ride.h
stamp=$proj/Intermediate/source_stamp
mkdir -p "$proj" "${src%/*}"
touch "$src"
ln -s "$tmp/source" "$proj/Source" # a link, as in the live project

fail() {
	echo "FAIL: $1" >&2
	exit 1
}
age() { touch -d 2000-01-01 "$src"; }
touched() { [ "$(stat -c %Y "$src")" -gt "$(date -d 2001-01-01 +%s)" ]; }
run() { VV_WORKSPACE=$tmp/$1 bash "$script" "${2:-$proj}" >/dev/null; }
owner() { head -n 1 "$stamp"; }

age && run a
touched || fail "no stamp: touched"
[ "$(owner)" = "$tmp/a" ] || fail "no stamp: stamp written"

age && run a
touched && fail "same checkout: untouched"

age && run b
touched || fail "different checkout: touched"
[ "$(owner)" = "$tmp/b" ] || fail "different checkout: stamp updated"

# A build killed after the stamp: the next checkout still sees it, the same one stays incremental.
age
VV_WORKSPACE=$tmp/a bash -c 'bash "$1" "$2" >/dev/null && kill -KILL $$' _ "$script" "$proj" &
wait $! 2>/dev/null && fail "interrupted build: was not killed"
age && run a
touched && fail "interrupted build, same checkout: untouched"
age && run b
touched || fail "interrupted build, other checkout: touched"

# Killed during the touch: no stamp is left to claim it was done.
mkdir "$tmp/bin"
printf '#!/bin/sh\nexit 1\n' >"$tmp/bin/touch"
chmod +x "$tmp/bin/touch"
PATH=$tmp/bin:$PATH run a 2>/dev/null && fail "failed touch: reported success"
[ ! -e "$stamp" ] || fail "failed touch: stamp left"

# Inside a sandbox without VV_WORKSPACE every checkout would look like /workspace: refuse.
env -u VV_WORKSPACE VV_SANDBOX=1 bash "$script" "$proj" >/dev/null 2>&1 && fail "sandbox without VV_WORKSPACE: ran"

# A snapshot's copy takes the stamp along and leaves the live project's alone.
run a
cp -rL "$proj" "$tmp/snap"
run b "$tmp/snap"
[ "$(owner)" = "$tmp/a" ] || fail "snapshot build changed the live stamp"
echo "source_stamp: ok"
