#!/usr/bin/env bash
# Captures game frames with the HUD off at several places, through ride_test.sh (one run each).
# Run inside vv:
#   scripts/capture_spots.sh PLACE [PLACE...] [-- GAME_ARGS...]
# PLACE is NAME:METRES, the start along the route, e.g.
#   scripts/capture_spots.sh harbor:900 vael:33700 -- -RideTimeOfDay=2 -RideView=1
# Writes OC_OUT/NAME.png and NAME.log (default shared scratch/<ticket>/spots).
# OC_FRAMES=N takes N frames, into OC_OUT/NAME/. OC_SETTLE is the ride time in seconds before the
# shot (default 8), OC_WATTS the power (220), OC_TIMEOUT the limit of each run (400 s).
# OC_DRY_RUN=1 starts no Unreal and writes nothing: ride_test.sh checks each place's run.
# ride_test.sh's OC_RES, OC_CVARS and OC_MAP work as they do there.
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
usage() {
	echo "capture_spots: $1; usage: capture_spots.sh NAME:METRES... [-- GAME_ARGS...]" >&2
	exit 2
}
places=()
while [ $# -gt 0 ] && [ "$1" != -- ]; do
	[[ $1 =~ ^[A-Za-z0-9_-]+:[0-9]+(\.[0-9]+)?$ ]] || usage "not a place: $1"
	[[ " ${places[*]%%:*} " != *" ${1%%:*} "* ]] || usage "two places named ${1%%:*}"
	places+=("$1")
	shift
done
[ $# -eq 0 ] || shift
[ ${#places[@]} -gt 0 ] || usage "no places"
frames=${OC_FRAMES:-1}
[[ $frames =~ ^[1-9][0-9]*$ ]] || usage "OC_FRAMES is not a count: $frames"
ue_require_vv "$0" "${places[@]}" -- "$@"
out=${OC_OUT:-$(python3 "$here/scratch.py" path spots)}
[ -n "$out" ] || exit 1
# ride_test.sh runs from the project's folder, so a relative one would land there.
[[ $out == /* ]] || out=$PWD/$out
[ -n "${OC_DRY_RUN:-}" ] || mkdir -p "$out" || exit 1
failed=()
for place in "${places[@]}"; do
	name=${place%%:*}
	echo "== capture_spots: $name at ${place#*:} m"
	# ride_test.sh empties its output folder, so each place has its own. The late shot keeps
	# the ride going until the clip, which is the HUD-off capture, ends the run.
	OC_OUT=$out/$name OC_TIMEOUT=${OC_TIMEOUT:-400} bash "$here/ride_test.sh" "${OC_WATTS:-220}" 999 "${place#*:}" \
		-RideClip="$out/$name" -RideClipStart="${OC_SETTLE:-8}" -RideClipFrames="$frames" -RideClipHud=0 "$@"
	status=$?
	if [ -z "${OC_DRY_RUN:-}" ]; then
		cp -- "$UE_DIR/ride_test.log" "$out/$name.log" 2>/dev/null || true
		got=$(find "$out/$name" -name 'f_*.png' 2>/dev/null | wc -l)
		expected=()
		for ((i = 0; i < frames; i++)); do
			expected+=("$(printf '%s/%s/f_%05d.png' "$out" "$name" "$i")")
		done
		if [ "$got" -lt "$frames" ]; then
			echo "capture_spots: $name: $got of $frames frame(s)" >&2
			status=1
		elif ! frame_info=$(python3 "$here/vulkan_recovery.py" check-png "${expected[@]}"); then
			echo "capture_spots: $name: $frame_info" >&2
			status=1
		elif [ "$frames" -eq 1 ] && [ "$status" -eq 0 ]; then
			mv -f -- "$out/$name/f_00000.png" "$out/$name.png" || status=1
			# Stays when something else (a CSV profile) is in it.
			rmdir --ignore-fail-on-non-empty -- "${out:?}/${name:?}"
		fi
	fi
	[ "$status" -eq 0 ] || failed+=("$name")
done
if [ ${#failed[@]} -gt 0 ]; then
	echo "capture_spots: failed: ${failed[*]}" >&2
	exit 1
fi
[ -n "${OC_DRY_RUN:-}" ] || echo "capture_spots: frames in $out"
