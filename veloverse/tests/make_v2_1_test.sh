#!/usr/bin/env bash
# Generates Inner Sound offline into a private temp folder and runs make_v2_1.py's full review.
# Preserves the generator's own resource guard (no skipping or bypassing). No Unreal.
# Run by tests/run.sh.
set -eu
here=$(cd "$(dirname "$0")" && pwd -P)
tmp=$(mktemp -d)
child=
cleanup() {
	if [ -n "$child" ]; then
		kill -TERM "$child" 2>/dev/null || true
		wait "$child" 2>/dev/null || true
		child=
	fi
	rm -rf -- "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# Guarantee an absolute, private, non-symlink output directory even if TMPDIR is relative.
out=$(cd "$tmp" && pwd -P)/out
scratch=$(cd "$tmp" && pwd -P)/scratch

OC_V2_OUT="$out" OC_SCRATCH_ROOT="$scratch" OC_SCRATCH_TICKET=v2_1 \
	python3 "$here/../scripts/make_v2_1.py" &
child=$!
status=0
wait "$child" || status=$?
child=
if [ "$status" -ne 0 ]; then
	echo "FAIL: make_v2_1_test: make_v2_1.py exited $status" >&2
	exit "$status"
fi
echo "make_v2_1: ok"
