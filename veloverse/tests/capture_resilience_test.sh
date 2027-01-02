#!/usr/bin/env bash
# Capture resilience tests against a stub editor (no Unreal):
# - exit 124 (timeout) passes when every asked-for frame is present and complete, and fails otherwise
# - capture_spots.sh does not promote a truncated frame from a failed run
# - inner_stills.sh keeps going after a failed view, exits non-zero, and lists failures
# - inner_stills.sh defaults to a longer OC_SETTLE (>8 s) and honours OC_SETTLE overrides
# Run by tests/run.sh.
set -eu
here=$(cd "$(dirname "$0")" && pwd -P)
scripts=$here/../scripts
tmp=$(mktemp -d)
trap 'chmod -R u+w "$tmp" 2>/dev/null || true; rm -rf "$tmp"' EXIT

for name in $(env | sed -n 's/^\(OC_[A-Za-z0-9_]*\)=.*/\1/p') UE_ROOT UE_LocalDataCachePath XDG_CACHE_HOME XDG_CONFIG_HOME; do
	unset "$name"
done

fail() {
	echo "FAIL: capture_resilience_test: $*" >&2
	[ ! -f "$tmp/output" ] || sed 's/^/  | /' "$tmp/output" >&2
	exit 1
}
run() {
	local want=$1 got=0
	shift
	"$@" >"$tmp/output" 2>&1 || got=$?
	[ "$got" = "$want" ] || fail "exit $got, wanted $want: $*"
}
says() { grep -q -F -- "$1" "$tmp/output" || fail "did not say: $1"; }
not_says() { ! grep -q -F -- "$1" "$tmp/output" || fail "unexpectedly said: $1"; }

ue=$tmp/workspace/ue
mkdir -p "$tmp/engine/Engine/Binaries/Linux" "$ue/Veloverse/Source" "$ue/Veloverse/Binaries/Linux" \
	"$tmp/home/.config/Epic" "$tmp/home/.config/Veloverse" "$tmp/home/.cache/veloverse/unreal/ddc"
export HOME=$tmp/home UE_ROOT=$tmp/engine OC_UE_DIR=$ue OC_DDC_MIN_MB=1
export OC_SCRATCH_ROOT=$tmp/scratch OC_SCRATCH_TICKET=resilience
head -c 2000000 /dev/zero >"$HOME/.cache/veloverse/unreal/ddc/data"
: >"$ue/Veloverse/Veloverse.uproject"
: >"$ue/Veloverse/Binaries/Linux/libUnrealEditor-Veloverse.so"
python3 "$scripts/library_stamp.py" record "$ue/Veloverse" \
	"$(python3 "$scripts/library_stamp.py" source "$ue/Veloverse")"

cat >"$tmp/engine/Engine/Binaries/Linux/UnrealEditor" <<'STUB'
#!/usr/bin/env bash
set -u
shot_dir=
clip_dir=
clip_frames=1
for arg; do
	case "$arg" in
	-RideShotDir=*) shot_dir=${arg#*=} ;;
	-RideClip=*) clip_dir=${arg#*=} ;;
	-RideClipFrames=*) clip_frames=${arg#*=} ;;
	esac
done

n=1
if [ -n "${STUB_COUNT:-}" ]; then
	n=$(cat "$STUB_COUNT" 2>/dev/null || echo 0)
	n=$((n + 1))
	echo "$n" >"$STUB_COUNT"
fi

write_valid_png() {
	mkdir -p "$(dirname -- "$1")"
	printf '\211PNG\r\n\032\n\000\000\000\000IEND\256B`\202' >"$1"
}
write_truncated_png() {
	mkdir -p "$(dirname -- "$1")"
	printf '\211PNG\r\n\032\npartial' >"$1"
}

mode=${STUB_MODE:-ok}
if [ -n "${STUB_PLAN:-}" ] && [ -n "$clip_dir" ]; then
	spot=$(basename -- "$clip_dir")
	entry=$(awk -F= -v k="$spot" '$1 == k { print $2; exit }' "$STUB_PLAN")
	[ -z "$entry" ] || mode=$entry
fi

case "$mode" in
ok)
	echo "RIDE route All coast of 21: ok"
	if [ -n "$clip_dir" ]; then
		for ((i = 0; i < clip_frames; i++)); do
			write_valid_png "$(printf '%s/f_%05d.png' "$clip_dir" "$i")"
		done
	fi
	exit 0
	;;
hang_complete_shots)
	for ((i = 0; i < ${STUB_SHOTS:-1}; i++)); do
		write_valid_png "$(printf '%s/ride_%02d.png' "$shot_dir" "$i")"
	done
	exec sleep 30
	;;
hang_missing_shot)
	write_valid_png "$shot_dir/ride_00.png"
	exec sleep 30
	;;
hang_trunc_shot)
	write_truncated_png "$shot_dir/ride_00.png"
	exec sleep 30
	;;
hang_complete_clip)
	echo "RIDE route All coast of 21: ok"
	for ((i = 0; i < clip_frames; i++)); do
		write_valid_png "$(printf '%s/f_%05d.png' "$clip_dir" "$i")"
	done
	exec sleep 30
	;;
hang_missing_clip)
	echo "RIDE route All coast of 21: ok"
	exec sleep 30
	;;
hang_trunc_clip)
	echo "RIDE route All coast of 21: ok"
	write_truncated_png "$clip_dir/f_00000.png"
	exec sleep 30
	;;
exit124_complete_clip)
	echo "RIDE route All coast of 21: ok"
	write_valid_png "$clip_dir/f_00000.png"
	exit 124
	;;
exit124_trunc_clip)
	echo "RIDE route All coast of 21: ok"
	write_truncated_png "$clip_dir/f_00000.png"
	exit 124
	;;
exit124_missing_clip)
	echo "RIDE route All coast of 21: ok"
	exit 124
	;;
wrong_route_ok)
	echo "RIDE route Wrong route of 21: oops"
	write_valid_png "$clip_dir/f_00000.png"
	exit 0
	;;
*)
	echo "unknown stub mode: $mode" >&2
	exit 99
	;;
esac
STUB
chmod +x "$tmp/engine/Engine/Binaries/Linux/UnrealEditor"

count=$tmp/run_count

# 1. ride_test.sh: real timeout (exit 124) with all asked-for frames complete -> pass, no retry.
rm -f "$count"
run 0 env OC_TIMEOUT=1 STUB_COUNT="$count" STUB_MODE=hang_complete_shots STUB_SHOTS=2 \
	bash "$scripts/ride_test.sh" 220 10,20 0
[ "$(cat "$count")" = 1 ] || fail "exit 124 with complete shots retried ($(cat "$count"))"
says "exit 124"
says "after all 2 asked-for frame(s) were written and complete"
grep -q "exit 124" "$ue/ride_test.log" || fail "ride_test.log did not record exit 124 pass"
grep -q "after all 2 asked-for frame(s) were written and complete" "$ue/ride_test.log" ||
	fail "ride_test.log did not record complete frame count"

# 2. capture_spots.sh: real timeout (exit 124) with complete clip frame -> pass and promote PNG.
spots=$tmp/spots_ok
rm -f "$count"
run 0 env OC_OUT="$spots" OC_TIMEOUT=1 STUB_COUNT="$count" STUB_MODE=hang_complete_clip \
	bash "$scripts/capture_spots.sh" late_ok:100
[ "$(cat "$count")" = 1 ] || fail "capture_spots exit 124 with complete frame retried"
[ -s "$spots/late_ok.png" ] && [ ! -e "$spots/late_ok" ] || fail "complete exit 124 clip not promoted"
grep -q "exit 124" "$spots/late_ok.log" || fail "spot log did not record exit 124 pass"

# 3. ride_test.sh: exit 124 with missing frame -> fail (124), no retry.
rm -f "$count"
run 124 env OC_TIMEOUT=1 STUB_COUNT="$count" STUB_MODE=hang_missing_shot \
	bash "$scripts/ride_test.sh" 220 10,20 0
[ "$(cat "$count")" = 1 ] || fail "exit 124 with missing frame retried ($(cat "$count"))"
says "missing ride_01.png"
says "stopped at its 1 s limit"

# 4. ride_test.sh: exit 124 with truncated frame -> fail (124), no retry.
rm -f "$count"
run 124 env OC_TIMEOUT=1 STUB_COUNT="$count" STUB_MODE=hang_trunc_shot \
	bash "$scripts/ride_test.sh" 220 10 0
[ "$(cat "$count")" = 1 ] || fail "exit 124 with truncated frame retried ($(cat "$count"))"
says "incomplete ride_00.png"
says "stopped at its 1 s limit"

# 5. capture_spots.sh: exit 124 with missing or truncated frame -> fail, truncated PNG not promoted.
spots_bad=$tmp/spots_bad
run 1 env OC_OUT="$spots_bad" OC_TIMEOUT=1 STUB_MODE=hang_missing_clip \
	bash "$scripts/capture_spots.sh" late_miss:100
says "late_miss: 0 of 1 frame(s)"
says "capture_spots: failed: late_miss"
[ ! -e "$spots_bad/late_miss.png" ] || fail "missing clip produced PNG"

run 1 env OC_OUT="$spots_bad" OC_TIMEOUT=1 STUB_MODE=hang_trunc_clip \
	bash "$scripts/capture_spots.sh" late_trunc:100
says "incomplete f_00000.png"
says "capture_spots: failed: late_trunc"
[ ! -e "$spots_bad/late_trunc.png" ] || fail "truncated clip from failed run was promoted to .png"

# 6. inner_stills.sh: late exit with complete frame passes; a failed view does not stop later views.
inner_out=$tmp/inner_out
cat >"$tmp/plan" <<'PLAN'
big_sur_cliffarch=exit124_trunc_clip
under_seaarch=exit124_complete_clip
stone_river=wrong_route_ok
lakefront=ok
cay_beach=ok
oasis=ok
PLAN
run 1 env OC_OUT="$inner_out" STUB_PLAN="$tmp/plan" \
	bash "$scripts/inner_stills.sh" coast
[ ! -e "$inner_out/big_sur_cliffarch.png" ] || fail "truncated view was promoted"
[ -s "$inner_out/under_seaarch.png" ] || fail "inner_stills stopped before under_seaarch"
[ -s "$inner_out/lakefront.png" ] || fail "inner_stills stopped before lakefront after bad route log"
[ -s "$inner_out/cay_beach.png" ] || fail "inner_stills stopped before cay_beach"
[ -s "$inner_out/oasis.png" ] || fail "inner_stills stopped before oasis"
says "Expected All coast of 21"
grep -qxF "inner_stills: failed: big_sur_cliffarch stone_river" "$tmp/output" ||
	fail "unexpected failure list"

# 7. inner_stills.sh: unverified pre-existing still still runs later views and reports the failure.
inner_unverified=$tmp/inner_unverified
mkdir -p "$inner_unverified"
printf '\211PNG\r\n\032\n\000\000\000\000IEND\256B`\202' >"$inner_unverified/big_sur_cliffarch.png"
printf 'no route header here\n' >"$inner_unverified/big_sur_cliffarch.log"
run 1 env OC_OUT="$inner_unverified" STUB_MODE=ok \
	bash "$scripts/inner_stills.sh" coast
[ -s "$inner_unverified/under_seaarch.png" ] || fail "unverified still stopped later views"
says "Unverified still: big_sur_cliffarch"
says "inner_stills: failed: big_sur_cliffarch"

# 8. inner_stills.sh: default OC_SETTLE is longer than 8 s and still overridable.
run 0 env OC_DRY_RUN=1 OC_OUT="$tmp/inner_dry" \
	bash "$scripts/inner_stills.sh" big_sur_cliffarch
settle=$(grep -o -- '-RideClipStart=[0-9.]*' "$tmp/output" | head -1 | cut -d= -f2)
[ -n "$settle" ] || fail "dry run did not print -RideClipStart"
awk -v s="$settle" 'BEGIN { exit !(s + 0 > 8) }' || fail "default OC_SETTLE ($settle) is not longer than 8 s"

run 0 env OC_DRY_RUN=1 OC_OUT="$tmp/inner_dry" OC_SETTLE=15 \
	bash "$scripts/inner_stills.sh" big_sur_cliffarch
says "-RideClipStart=15"

echo "capture_resilience: ok"
