#!/usr/bin/env bash
# Inside a vv Unreal job, build this checkout before each batch:
# scripts/grass_qa.sh before bench cliffs moor greenwood harbor sunset
# Repeat with "after". Bench and switch runs are uncapped; PNG readback distorts frame time.
set -euo pipefail
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
tag=${1:?expected a run tag}
shift
out=$(python3 scripts/scratch.py path grass_qa "$tag")
OC_MAP=$(oc_map_level "${OC_MAP:-}")
export OC_MAP OC_TIMEOUT=300
scripts/build_editor.sh
mkdir -p "$out"
python3 scripts/editor_slot.py
for scene in "$@"; do
	sun=2
	case $scene in
	cliffs | bench | switch) start=68000 ;;
	sunset)
		start=68000
		sun=3
		;;
	moor | moor_switch) start=55500 ;;
	greenwood) start=21600 ;;
	harbor) start=900 ;;
	*)
		echo "Unknown scene: $scene" >&2
		exit 2
		;;
	esac
	presets=${OC_PRESETS:-0 1 2 3}
	# Probe both directions even when recapturing only the higher preset clips.
	if [[ $scene == moor_switch ]]; then
		presets="0 1 2 3"
	fi
	for q in $presets; do
		base=$out/${scene}_q$q
		export OC_OUT=$base.frames
		args=(-RideQuality="$q" -RideGrassLog -RideTimeOfDay="$sun" -RideWeather=1 -RideView=1)
		if [[ $scene == bench || $scene == *switch ]]; then
			export OC_RIDE_CSV=$base.csv
			args+=(-csvCaptureFrames=800 -ExitAfterCsvProfiling -csvGpuStats '-ExecCmds=t.MaxFPS 0,r.VSync 0')
			if [[ $scene == *switch ]]; then
				args+=("-RideSwitchQuality=$((3 - q))")
			fi
		else
			unset OC_RIDE_CSV
			args+=(-Benchmark -FPS=24 -RideClip="$OC_OUT" -RideClipStart=10 -RideClipFrames=72 -RideClipHud=0)
		fi
		echo "Grass QA $base $(date -Is)"
		scripts/ride_test.sh 400 999 "$start" "${args[@]}"
		cp "$UE_DIR/ride_test.log" "$base.log"
		grep -a 'RIDE grass ' "$base.log" | tail -2
		if [[ $scene == bench || $scene == *switch ]]; then
			python3 scripts/bench_summary.py --table "$base.csv"
		else
			test -s "$OC_OUT/f_00071.png"
			cp "$OC_OUT/f_00036.png" "$base.png"
			ffmpeg -nostdin -loglevel error -y -framerate 24 -i "$OC_OUT/f_%05d.png" \
				-c:v libx264 -preset fast -crf 15 -pix_fmt yuv420p "$base.mp4"
			rm -- "$OC_OUT"/f_*.png
		fi
	done
done
