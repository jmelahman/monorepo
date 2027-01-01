#!/usr/bin/env bash
# The Inner Sound waterfall in its own test level (see landmarks/jade_falls.md): import the kit,
# build the level, or capture it. Run inside vv, as a job:
#   kanban job submit --resource unreal --expect 15m -- \
#     nix run --offline .#vv -- bash scripts/jade_job.sh import level stills
# Steps: import, materials (only those), level, stills [names in JADE_SHOTS], clip.
# JADE_DIR is the scratch folder holding kit/ and level/ (default: this ticket's scratch).
set -eu
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
dir=${JADE_DIR:-$(dirname -- "$(python3 "$here/scratch.py" path level)")}
map=/Game/World_v2/JadeTest/L_Test_JadeFalls
logs=$dir/qa
mkdir -p "$logs"

editor() { # SCRIPT LOG: the Python runner hides a script's own failure, so read the log for it
	rm -f "$logs/$2"
	# No fixed start-up map: the engine's empty one opens in seconds. "JADE done" comes after the
	# last save, so an editor that then hangs on its way out has still done the work.
	OC_EDITOR=1 OC_START_MAP=/Engine/Maps/Entry timeout 40m \
		bash "$here/ue_run.sh" "$here/$1" "$logs/$2" ||
		echo "jade_job: the editor for $1 ended badly; going by its log" >&2
	if ! grep -q "JADE done" "$logs/$2" || grep -q "JADE failed" "$logs/$2"; then
		echo "jade_job: $1 failed; see $logs/$2" >&2
		return 1
	fi
	grep -h "JADE " "$logs/$2" | cut -c30- || true
}

shoot() { # NAME:METRES GAME_ARGS...
	local place=$1
	shift
	[[ -z ${JADE_SHOTS:-} || " $JADE_SHOTS " == *" ${place%%:*} "* ]] || return 0
	OC_MAP=$map OC_RES=1920x1080 OC_OUT=${JADE_OUT:-$dir/stills/game} OC_TIMEOUT=300 \
		bash "$here/capture_spots.sh" "$place" -- \
		-RideQuality=1 -RideTimeOfDay=2 -RideWeather=1 "$@"
}

for step in "$@"; do
	case $step in
	import) OC_JADE_FALLS=$dir/kit editor import_jade_falls.py import.log ;;
	materials) OC_STAGE=materials OC_JADE_FALLS=$dir/kit editor import_jade_falls.py materials.log ;;
	level) OC_SRC=$dir/level OC_LEVEL=$map editor jade_test_level.py level.log ;;
	stills)
		# Start metres are along the cropped ride, whose closest point to the falls is at 1414 m.
		shoot chase_near:1385 -RideView=2
		shoot chase_approach:1290 -RideView=2
		shoot rider_near:1385
		# Standing on the road: from the junction 30 m off, and 150 m down the southern road.
		shoot junction:1385 -RideDrone=-28,-313,61,0,-362,86,-28,-313,61,0,-362,86
		shoot approach:1385 -RideDrone=-36,-208,62,-6,-366,92,-36,-208,62,-6,-366,92
		shoot wide:1385 -RideDrone=150,-60,110,20,-370,92,150,-60,110,20,-370,92
		shoot far:1385 -RideDrone="${JADE_FAR:-0,644,75,0,-356,92,0,644,75,0,-356,92}"
		;;
	# At true speed: local.env holds rides to 5 frames a second.
	clip) OC_FRAMES=300 OC_SETTLE=6 shoot clip:1330 -RideView=2 -Benchmark -FPS=30 ;;
	*)
		echo "jade_job: unknown step $step" >&2
		exit 2
		;;
	esac
done
