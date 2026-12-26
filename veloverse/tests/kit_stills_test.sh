#!/usr/bin/env bash
# kit_stills.sh only writes Kit/*.jpg into Content/Menu/Kit when missing or changed. No Unreal.
# Run by tests/run.sh.
set -eu
here=$(cd "$(dirname "$0")" && pwd -P)
scripts=$here/../scripts
tmp=$(mktemp -d)
trap 'chmod -R u+w "$tmp" 2>/dev/null || true; rm -rf "$tmp"' EXIT

fail() {
	echo "FAIL: kit_stills_test: $*" >&2
	exit 1
}

export HOME=$tmp/home UE_ROOT=$tmp/engine OC_UE_DIR=$tmp/ue OC_DDC_MIN_MB=0
export UE_LocalDataCachePath=$tmp/ddc OC_SCRATCH_ROOT=$tmp/scratch OC_SCRATCH_TICKET=kit
mkdir -p "$tmp/engine" "$tmp/ue/Veloverse" "$tmp/home/.config/Epic" "$tmp/ddc"

kit_dst=$tmp/ue/Veloverse/Content/Menu/Kit
sample=$(find "$here/../Veloverse/Kit" -maxdepth 1 -name '*.jpg' -printf '%f\n' | sort | head -n 1)
[ -n "$sample" ] || fail "no Kit/*.jpg found"

run_check() {
	KIT_CHECK=1 bash "$scripts/kit_stills.sh" 640x360 >"$tmp/out" 2>&1 ||
		{
			cat "$tmp/out" >&2
			fail "kit_stills.sh failed"
		}
}

run_check
[ -f "$kit_dst/$sample" ] || fail "first run did not copy $sample"
before=$(stat -c '%i %Y' "$kit_dst"/*.jpg)

# Read-only folder proves identical files are neither rewritten nor touched.
chmod 555 "$kit_dst"
run_check
after=$(stat -c '%i %Y' "$kit_dst"/*.jpg)
chmod 755 "$kit_dst"
[ "$before" = "$after" ] || fail "identical files were rewritten"

# A changed file is replaced; identical siblings stay untouched.
printf 'stale' >"$kit_dst/$sample"
other=$(find "$kit_dst" -maxdepth 1 -name '*.jpg' ! -name "$sample" -printf '%f\n' | sort | head -n 1)
[ -n "$other" ] || fail "expected more than one Kit jpg"
other_before=$(stat -c '%i %Y' "$kit_dst/$other")
run_check
cmp -s "$here/../Veloverse/Kit/$sample" "$kit_dst/$sample" || fail "changed $sample was not refreshed"
other_after=$(stat -c '%i %Y' "$kit_dst/$other")
[ "$other_before" = "$other_after" ] || fail "unchanged $other was rewritten"

echo "kit_stills: ok"
