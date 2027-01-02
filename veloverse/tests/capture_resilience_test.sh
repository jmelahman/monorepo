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
route_name="All coast"
for arg; do
	case "$arg" in
	-RideShotDir=*) shot_dir=${arg#*=} ;;
	-RideClip=*) clip_dir=${arg#*=} ;;
	-RideClipFrames=*) clip_frames=${arg#*=} ;;
	-RideRoute=*) route_name=${arg#*=} ;;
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
	echo "RIDE route $route_name of 21: ok"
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
	echo "RIDE route $route_name of 21: ok"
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
hang_ignore_term_clip)
	trap '' TERM
	echo "RIDE route All coast of 21: ok"
	for ((i = 0; i < clip_frames; i++)); do
		write_valid_png "$(printf '%s/f_%05d.png' "$clip_dir" "$i")"
	done
	exec sleep 30
	;;
hang_csv_with_shots)
	for ((i = 0; i < ${STUB_SHOTS:-1}; i++)); do
		write_valid_png "$(printf '%s/ride_%02d.png' "$shot_dir" "$i")"
	done
	sleep 1
	csv=$HOME/.config/Epic/Saved/Profiling/CSV/run.csv
	mkdir -p "${csv%/*}"
	echo "frame,ms" >"$csv"
	echo "LogCsvProfiler: Display: Capture Ended. Writing CSV to file : $csv"
	exit 0
	;;
ok_trunc_clip)
	echo "RIDE route All coast of 21: ok"
	write_truncated_png "$clip_dir/f_00000.png"
	exit 0
	;;
ok_short_clip)
	echo "RIDE route All coast of 21: ok"
	mkdir -p "$clip_dir"
	echo frame >"$clip_dir/f_00000.png"
	exit 0
	;;
ok_missing_second_clip)
	echo "RIDE route All coast of 21: ok"
	write_valid_png "$clip_dir/f_00000.png"
	exit 0
	;;
ok_trunc_shot)
	write_truncated_png "$shot_dir/ride_00.png"
	exit 0
	;;
ok_trunc_shot)
	write_truncated_png "$shot_dir/ride_00.png"
	exit 0
	;;
hang_write_none)
	exec sleep 30
	;;
exit0_write_none)
	exit 0
	;;
slow_rewrite_hang_clip)
	sleep 1
	for ((i = 0; i < clip_frames; i++)); do
		mkdir -p "$clip_dir"
		printf '\211PNG\r\n\032\nNEW_%05d\000\000\000\000IEND\256B`\202' "$i" >"$(printf '%s/f_%05d.png' "$clip_dir" "$i")"
	done
	exec sleep 30
	;;
assert_stale_then_rewrite_clip)
	if [ "$n" -eq 1 ]; then
		echo "Assertion failed: SyncPoint [File:./Runtime/VulkanRHI/Private/VulkanQuery.cpp] [Line: 1]"
		exit 139
	fi
	for ((i = 0; i < clip_frames; i++)); do
		mkdir -p "$clip_dir"
		printf '\211PNG\r\n\032\nRETRY_%05d\000\000\000\000IEND\256B`\202' "$i" >"$(printf '%s/f_%05d.png' "$clip_dir" "$i")"
	done
	exit 0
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

# 9. Early stop: once every expected PNG is complete, stop a hung game well before OC_TIMEOUT.
rm -f "$count"
t0=$(date +%s)
run 0 env OC_TIMEOUT=30 OC_EXIT_GRACE=0.5 OC_KILL_GRACE=0.5 STUB_COUNT="$count" \
	STUB_MODE=hang_complete_shots STUB_SHOTS=2 \
	bash "$scripts/ride_test.sh" 220 10,20 0
elapsed=$(($(date +%s) - t0))
[ "$elapsed" -lt 15 ] || fail "ride_test did not stop hung game early (took ${elapsed}s)"
[ "$(cat "$count")" = 1 ] || fail "early-stopped ride_test retried ($(cat "$count"))"
says "stopped game after all 2 asked-for frame(s) were written and complete"
grep -q "stopped game after all 2 asked-for frame(s) were written and complete" "$ue/ride_test.log" ||
	fail "ride_test.log did not record early stop"

# 10. capture_spots.sh stops a hung spot early and carries on with the next spot (including SIGKILL fallback).
spots_early=$tmp/spots_early
cat >"$tmp/plan_early" <<'PLAN'
first=hang_complete_clip
second=hang_ignore_term_clip
third=ok
PLAN
t0=$(date +%s)
run 0 env OC_OUT="$spots_early" OC_TIMEOUT=30 OC_EXIT_GRACE=0.5 OC_KILL_GRACE=0.5 \
	STUB_PLAN="$tmp/plan_early" \
	bash "$scripts/capture_spots.sh" first:100 second:200 third:300
elapsed=$(($(date +%s) - t0))
[ "$elapsed" -lt 15 ] || fail "capture_spots did not stop hung games early (took ${elapsed}s)"
[ -s "$spots_early/first.png" ] && [ -s "$spots_early/second.png" ] && [ -s "$spots_early/third.png" ] ||
	fail "capture_spots lost a frame after early stop"
[ ! -e "$spots_early/first" ] && [ ! -e "$spots_early/second" ] && [ ! -e "$spots_early/third" ] ||
	fail "capture_spots left temp folder after early stop"

# 11. Exit 0 with missing, short, or truncated PNG still fails (and capture_spots carries on).
spots_bad_ok=$tmp/spots_bad_ok
cat >"$tmp/plan_bad_ok" <<'PLAN'
trunc=ok_trunc_clip
short=ok_short_clip
good=ok
PLAN
run 1 env OC_OUT="$spots_bad_ok" STUB_PLAN="$tmp/plan_bad_ok" \
	bash "$scripts/capture_spots.sh" trunc:100 short:200 good:300
[ ! -e "$spots_bad_ok/trunc.png" ] || fail "truncated exit-0 clip was promoted"
[ ! -e "$spots_bad_ok/short.png" ] || fail "short exit-0 clip was promoted"
[ -s "$spots_bad_ok/good.png" ] || fail "capture_spots stopped before good spot"
says "capture_spots: failed: trunc short"

run 1 env OC_OUT="$spots_bad_ok" OC_FRAMES=2 STUB_MODE=ok_missing_second_clip \
	bash "$scripts/capture_spots.sh" miss2:100
says "miss2: 1 of 2 frame(s)"
says "capture_spots: failed: miss2"

run 1 env STUB_MODE=ok_trunc_shot bash "$scripts/ride_test.sh" 220 10 0
says "incomplete frames"

# 12. CSV capture is NOT stopped early when PNGs arrive before the CSV profile finishes.
rm -f "$tmp/csv_early.csv"
run 0 env OC_TIMEOUT=30 OC_EXIT_GRACE=0.2 OC_RIDE_CSV="$tmp/csv_early.csv" \
	STUB_MODE=hang_csv_with_shots STUB_SHOTS=1 \
	bash "$scripts/ride_test.sh" 220 999 0 -csvCaptureFrames=10
[ -s "$tmp/csv_early.csv" ] || fail "early stop cut off CSV capture"
not_says "stopped game after all"

# 13. inner_stills.sh stops a hung shot early and proceeds to the next shot; rejects truncated cached PNG.
inner_early=$tmp/inner_early
cat >"$tmp/plan_inner_early" <<'PLAN'
crown_summit=hang_complete_clip
volcano_caldera=ok
PLAN
t0=$(date +%s)
run 0 env OC_OUT="$inner_early" OC_EXIT_GRACE=0.5 OC_KILL_GRACE=0.5 \
	STUB_PLAN="$tmp/plan_inner_early" \
	bash "$scripts/inner_stills.sh" upland
elapsed=$(($(date +%s) - t0))
[ "$elapsed" -lt 20 ] || fail "inner_stills did not stop hung crown_summit early (took ${elapsed}s)"
[ -s "$inner_early/crown_summit.png" ] && [ -s "$inner_early/volcano_caldera.png" ] ||
	fail "inner_stills missing shot after early stop"

inner_trunc_cached=$tmp/inner_trunc_cached
mkdir -p "$inner_trunc_cached"
printf '\211PNG\r\n\032\npartial' >"$inner_trunc_cached/big_sur_cliffarch.png"
printf 'RIDE route All coast of 21: ok\n' >"$inner_trunc_cached/big_sur_cliffarch.log"
run 1 env OC_OUT="$inner_trunc_cached" STUB_MODE=ok \
	bash "$scripts/inner_stills.sh" coast
[ -s "$inner_trunc_cached/under_seaarch.png" ] || fail "truncated cached still stopped later views"
says "Incomplete still: big_sur_cliffarch"
says "inner_stills: failed: big_sur_cliffarch"

# 14. Stale complete PNGs in -RideClip=DIR outside OC_OUT must not be accepted as new frames.
# First: game writes nothing and hangs -> must wait until OC_TIMEOUT, fail 124, not delete files.
stale_clip=$tmp/external_stale_clip
mkdir -p "$stale_clip"
printf '\211PNG\r\n\032\nOLD_0\000\000\000\000IEND\256B`\202' >"$stale_clip/f_00000.png"
printf '\211PNG\r\n\032\nOLD_1\000\000\000\000IEND\256B`\202' >"$stale_clip/f_00001.png"
t0=$(date +%s)
run 124 env OC_TIMEOUT=2 OC_EXIT_GRACE=0.2 OC_KILL_GRACE=0.5 STUB_MODE=hang_write_none \
	bash "$scripts/ride_test.sh" 220 999 0 -RideClip="$stale_clip" -RideClipFrames=2
elapsed=$(($(date +%s) - t0))
[ "$elapsed" -ge 2 ] || fail "ride_test stopped early on stale frames (took ${elapsed}s)"
says "stale f_00000.png"
not_says "stopped game after all"
grep -qa "OLD_0" "$stale_clip/f_00000.png" || fail "first attempt deleted caller's existing clip file"

# 15. Stale complete PNGs + game exits 0 writing none -> must fail 1 and keep caller's files.
run 1 env STUB_MODE=exit0_write_none \
	bash "$scripts/ride_test.sh" 220 999 0 -RideClip="$stale_clip" -RideClipFrames=2
says "stale f_00000.png"
grep -qa "OLD_1" "$stale_clip/f_00001.png" || fail "exit-0 check deleted caller's existing clip file"

# 16. Stale complete PNGs + slow game that rewrites all frames then hangs -> wait for NEW frames, pass 0.
t0=$(date +%s)
run 0 env OC_TIMEOUT=30 OC_EXIT_GRACE=0.5 OC_KILL_GRACE=0.5 STUB_MODE=slow_rewrite_hang_clip \
	bash "$scripts/ride_test.sh" 220 999 0 -RideClip="$stale_clip" -RideClipFrames=2
elapsed=$(($(date +%s) - t0))
[ "$elapsed" -lt 15 ] || fail "ride_test did not stop hung game after new frames (took ${elapsed}s)"
says "stopped game after all 2 asked-for frame(s) were written and complete"
grep -qa "NEW_00000" "$stale_clip/f_00000.png" || fail "ride_test kept stale f_00000.png instead of newly written one"
grep -qa "NEW_00001" "$stale_clip/f_00001.png" || fail "ride_test kept stale f_00001.png instead of newly written one"

# 17. Stale complete PNGs + VulkanQuery exit 139 on attempt 1 (writes none) -> retry once, pass with new frames.
printf '\211PNG\r\n\032\nOLD_0\000\000\000\000IEND\256B`\202' >"$stale_clip/f_00000.png"
printf '\211PNG\r\n\032\nOLD_1\000\000\000\000IEND\256B`\202' >"$stale_clip/f_00001.png"
rm -f "$count"
run 0 env STUB_COUNT="$count" STUB_MODE=assert_stale_then_rewrite_clip \
	bash "$scripts/ride_test.sh" 220 999 0 -RideClip="$stale_clip" -RideClipFrames=2
[ "$(cat "$count")" = 2 ] || fail "exit 139 with stale frames ran $(cat "$count") times, wanted 2"
says "retrying once"
says "stale f_00000.png"
grep -qa "RETRY_00000" "$stale_clip/f_00000.png" || fail "retry did not produce new f_00000.png"
grep -qa "RETRY_00001" "$stale_clip/f_00001.png" || fail "retry did not produce new f_00001.png"

echo "capture_resilience: ok"
