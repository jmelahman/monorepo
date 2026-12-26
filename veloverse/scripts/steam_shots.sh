#!/usr/bin/env bash
# Retakes the ride pictures of the Steam page (steam-release/README.md), in jobs of about 15 minutes.
#   scripts/steam_shots.sh submit              on the host: queues every job (OC_DRY_RUN=1 prints them)
#   scripts/steam_shots.sh ride SET [NAME...]  inside vv: rides these rows, or all (OC_DRY_RUN=1 checks them)
# Frames land in shared scratch, <ticket>/steam_shots/SET/NAME/ride_00.png and on, in the order of the
# row's times. SET is the last commit of the game's source, so a ride already taken on it is skipped:
# submitting again after a stopped job takes only what is missing. Nothing is copied into
# steam-release/screenshots: look at every frame at full size first.
set -u
here=$(cd -- "$(dirname -- "$0")" && pwd) && cd "$here/.." || exit 1

# NAME  metre  time-of-day  weather  shot-times  flags...
# The published frame's second is in the middle of each three (the panel's numbers change through them).
rows='
bridge     26750 1 1 10,12,14          -RideView=2 -RideCine=track,-17,0.6,4.6,3,58 -RideSunYaw=-41 -RideSunPitch=16 -RidePacer=2 -RideFogMul=0.6
greenwood  19475 2 1 12,14,16,22,24,26 -RideView=2 -RideSunPitch=34 -RideFogMul=2.6 -RideTreeCull=800
moor       62950 2 1 26,28,30          -RideView=2 -RideSunPitch=30 -RideTreeCull=900
rain       71000 3 3 22,24,26          -RideView=2 -RideWorkout=Sweet -RideWorkoutSkip=593
coast      14600 2 1 18,20,22          -RideView=2 -RideTreeCull=900
lakefront  72705 2 1 10,12,14          -RideView=2
frostholm  40265 2 3 10,12,14          -RideView=2
dusk       73200 3 1 18,20,22          -RideView=2
cp-coast   14600 2 1 12,16,20,24,28    -RideView=1 -RideTreeCull=900
cp-green   19475 2 1 11,14,18,22,26    -RideView=1 -RideSunPitch=34 -RideFogMul=2.6 -RideTreeCull=800
cp-vael    33500 2 1 10,13,16,20,24    -RideView=1
'
# bridge 02, greenwood 01 and 05 (one ride), moor 03, rain 04, coast 07, lakefront 08, frostholm 10,
# dusk 13. cp-*: the two cockpit pictures, the first from cp-coast or cp-green, the second from cp-vael.
# A ride takes about 2.5 minutes; each job also compiles the editor first if it is out of date.
jobs=("bridge greenwood moor rain" "coast lakefront frostholm dusk" "cp-coast cp-green cp-vael")

case ${1:-} in
submit)
	set_name=$(git log -1 --format=%h -- Veloverse/Source) && [ -n "$set_name" ] || exit 1
	n=0
	for names in "${jobs[@]}"; do
		n=$((n + 1))
		# shellcheck disable=SC2206 # a list of names
		cmd=(kanban job submit --resource unreal --expect 14m --timeout 45m --name "steam-shots-$n" --
			nix run --offline .#vv -- bash scripts/steam_shots.sh ride "$set_name" $names)
		if [ -n "${OC_DRY_RUN:-}" ]; then echo "${cmd[*]}"; else "${cmd[@]}" || exit 1; fi
	done
	exit 0
	;;
ride) [ -n "${2:-}" ] || {
	echo "steam_shots: ride needs a SET" >&2
	exit 2
} ;;
*)
	sed -n '2,8s/^# \{0,1\}//p' "$0" >&2
	exit 2
	;;
esac

# shellcheck source=ue_env.sh
. scripts/ue_env.sh
ue_require_vv "$0" "$@"
out=$(python3 scripts/scratch.py path steam_shots)/$2 || exit 1
shift 2
# shellcheck disable=SC2046 # the first word of every row
[ $# -gt 0 ] || set -- $(awk 'NF { print $1 }' <<<"$rows")
for name; do
	grep -q "^$name " <<<"$rows" || {
		echo "steam_shots: no row $name" >&2
		exit 2
	}
done
if [ -z "${OC_DRY_RUN:-}" ]; then
	mkdir -p "$out"
	timeout 1000 bash scripts/build_editor.sh >"$out/build.txt" 2>&1 || {
		tail -25 "$out/build.txt"
		exit 1
	}
	tail -2 "$out/build.txt"
fi
failed=0
for name; do
	read -r _ metre time weather times flags <<<"$(grep "^$name " <<<"$rows")"
	dir=$out/$name
	[ ! -s "$dir/ride.log" ] || {
		echo "$name: already taken"
		continue
	}
	# A placed camera needs the clip recorder, set here to record nothing.
	clip=()
	[[ $flags != *-RideCine=* ]] || clip=(-RideClip="$dir/clip" -RideClipStart=9999 -RideClipFrames=1 -RideClipHud=1)
	start=$SECONDS
	map=$(oc_map_level "${OC_MAP:-}") || exit 1
	# shellcheck disable=SC2086 # flags is a list
	report=$(OC_CVARS=r.VolumetricRenderTarget=0 OC_MAP=$map OC_RES=2560x1440 OC_TIMEOUT=500 OC_OUT=$dir \
		bash scripts/ride_test.sh 230 "$times" "$metre" -RideQuality=3 -RideCVars=r.ScreenPercentage=100 \
		-RideMotion=2 -RideSway -RideFtp=260 -RideTimeOfDay="$time" -RideWeather="$weather" -Benchmark -FPS=24 \
		"-ExecCmds=r.Streaming.FullyLoadUsedTextures 1,grass.CullDistanceScale 2.5" $flags "${clip[@]}" 2>&1)
	status=$?
	if [ -n "${OC_DRY_RUN:-}" ]; then
		[ $status = 0 ] || failed=1
		printf '%s: dry run exit %s\n%s\n' "$name" $status "$report"
		continue
	fi
	want=$(tr ',' '\n' <<<"$times" | wc -l)
	got=$(find "$dir" -maxdepth 1 -name 'ride_*.png' | wc -l)
	echo "$name: exit $status, $got of $want frames, $((SECONDS - start)) s"
	if [ $status = 0 ] && [ "$got" = "$want" ]; then
		cp /workspace/ue/ride_test.log "$dir/ride.log"
	else
		failed=1
		tail -8 <<<"$report"
		cp /workspace/ue/ride_test.log "$out/$name.failed.log"
	fi
done
exit $failed
