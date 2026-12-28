#!/usr/bin/env bash
# QA only: render Stats cards inside an isolated demo home. Run via the Unreal queue.
set -eu
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
batch=${1:-full}
case $batch in
review | look | perf | builder_review | builder_stage3_large | builder_stage3_small)
	case $batch in
	review) set -- full small empty single broken ;;
	look) set -- full small single ;;
	perf) set -- bench_off bench_on ;;
	builder_review) set -- builder_large builder_small builder_flow ;;
	builder_stage3_*)
		size=${batch##*_}
		set -- "builder_$size" "builder_live_$size" "builder_empty_$size" "builder_nomatch_$size" "builder_bench_$size"
		;;
	esac
	for part in "$@"; do
		bash "$here/chart_stills.sh" "$part"
	done
	exit
	;;
full | small | single | empty | broken | bench_on | bench_off | builder_large | builder_small | builder_flow | builder_live_* | builder_empty_* | builder_nomatch_* | builder_bench_*) ;;
*)
	echo "unknown Stats capture batch: $batch" >&2
	exit 2
	;;
esac
out=$(python3 "$here/scratch.py" path "charts/$batch")
map=$(oc_map_level "${OC_MAP:-}")
x=1920 y=1080
if [[ $batch == small || $batch == builder_*small ]]; then x=1280 y=720; fi
if [[ -n ${OC_DRY_RUN:-} ]]; then
	ue_ddc
	printf 'Chart tour: %s (%sx%s), %s, isolated demo HOME, output %s\n' "$batch" "$x" "$y" "$map" "$out"
	exit
fi
mkdir -p -- "$out"
ue_ddc
ue_library
demo=$(mktemp -d)
gus=$UE_DIR/Veloverse/Saved/Config/LinuxEditor/GameUserSettings.ini
if [ -f "$gus" ]; then cp -p "$gus" "$demo/GameUserSettings.ini"; fi
cleanup() {
	if [ -f "$demo/GameUserSettings.ini" ]; then cp -p "$demo/GameUserSettings.ini" "$gus"; fi
	rm -rf -- "$demo"
	ue_home_release
}
trap cleanup EXIT
python3 "$here/make_demo_rides.py" "$demo"
mode=demo
case $batch in
single | empty) mode=$batch ;;
builder_empty_*) mode=empty ;;
builder_nomatch_*) mode=single ;;
bench_* | builder_bench_*) mode=thousand ;;
esac
python3 "$here/chart_qa_fixture.py" "$demo" "$mode"
conf=$demo/.config/Veloverse
ue_private_home "$here" --profile "$conf/profile.json" --rides-dir "$conf/Rides"
cp "$conf/segments.json" "$ue_home/.config/Veloverse/"
if [ "$batch" = broken ]; then
	mkdir -p "$ue_home/.config/Veloverse/Charts"
	printf '{"version":1,"title":"Broken example","data":[}\n' >"$ue_home/.config/Veloverse/Charts/broken.chart.json"
fi
if [[ $batch == builder_* ]]; then
	charts=$ue_home/.config/Veloverse/Charts
	mkdir -p "$charts"
	cat >"$charts/weekly_fixture.chart.json" <<'JSON'
{"version":1,"title":"Weekly distance on the Harbour Isle coast and the long routes over the hills","data":[{"id":"history","from":"rides","scope":90,"steps":[["formula","period",["week",["day","$start"]]],["group",["period"],[["value","sum","metres"]]]]}],"views":[{"x":["time","day","Week of"],"y":["linear","distance","Distance"],"layers":[{"data":"history","mark":"line","x":"period","y":"value","style":"markers"}]}]}
JSON
	cat >"$charts/bad_example.chart.json" <<'JSON'
{
  "version": 1,
  "title": "Weekly climbing",
  "data": [{"id":"history","from":"rides","scope":90}],
  "views": [{"x":["time","day","Ride date"],"y":["linear","height","Climbing"],"layers":[
    {"data":"history","mark":"point","x":"start","y":"clmbed_m"}]}]
}
JSON
	sed 's/"id":"history"/"id":"rides"/; s/"title": "Weekly climbing"/"title": "Reserved data name"/' \
		"$charts/bad_example.chart.json" >"$charts/reserved.chart.json"
	printf '%s' veloverse-private-chart-tour >"$charts/.chart-tour"
	printf '%s\n' '{"version":1,"order":["local:weekly_fixture.chart.json","shipped:histogram"],"hidden":["shipped:histogram"]}' >"$charts/layout.json"
fi

launch_tour() {
	local tour=$1
	timeout "${OC_TIMEOUT:-360}" env HOME="$ue_home" XDG_CONFIG_HOME="$ue_home/.config" \
		SDL_AUDIODRIVER=dummy SDL_AUDIO_DRIVER=dummy \
		"$UE_ROOT/Engine/Binaries/Linux/UnrealEditor" "$UE_DIR/Veloverse/Veloverse.uproject" "$map" \
		-game -RenderOffscreen -Unattended -NoLoadingScreen -windowed -ForceRes "-resx=$x" "-resy=$y" \
		-nosplash -log -stdout -FullStdOutLogOutput -RideTrainer=sim \
		"-RideTour=$out" "-RideTourCharts=$tour" "-RideChartFixture=${charts:-}" -RideChartPreviewTiming -RideTourSettle=25 >"$out/$tour.log" 2>&1 </dev/null
	grep -aE 'RIDE shot|RIDE graph tour|RIDE graph preview|RIDE graph editor bench|RIDE Stats bench|Stats chart:' "$out/$tour.log"
	if [[ $tour == builder_* ]]; then grep -q "RIDE graph tour $tour passed" "$out/$tour.log"; fi
}

# Cover all QA launches, including the empty fixture, without opening any real profile.
ride_hashes() {
	find "$ue_home/.config/Veloverse/Rides" -type f -print0 | sort -z | xargs -0r sha256sum
}
if [[ $batch == builder_* ]]; then ride_hashes >"$demo/rides.before"; fi
check_rides() {
	ride_hashes >"$demo/rides.after"
	cmp "$demo/rides.before" "$demo/rides.after"
}

if [[ $batch == builder_flow ]]; then
	[ -s "$demo/rides.before" ]
	launch_tour builder_create
	graph=training_load_by_ride.chart.json
	cp "$charts/$graph" "$demo/created.chart.json"
	launch_tour builder_resume
	[ ! -e "$charts/$graph" ]
	cmp "$demo/created.chart.json" "$charts/Deleted/$graph"
	check_rides
	[ -s "$charts/layout.json" ]
	if grep -q 'training_load_by_ride' "$charts/layout.json"; then
		echo 'Deleted graph still has a layout entry.' >&2
		exit 1
	fi
	echo 'Graph workflow passed: input, save, reorder, restart, discard, undo, restore and archive; rides unchanged.'
	exit
fi

find "$out" -maxdepth 1 -type f -name '*.png' -delete
launch_tour "$batch"
if [[ $batch == builder_* ]]; then check_rides; fi
if [[ $batch == builder_live_* ]]; then
	[ ! -e "$charts/weekly_fixture.chart.json" ]
	grep -q '"Outside edit"' "$charts/outside.chart.json"
	grep -q '"Unsaved graph"' "$charts/unsaved_graph.chart.json"
fi
case $batch in
full) need=9 ;;
small) need=8 ;;
builder_large | builder_small) need=10 ;;
builder_live_* | builder_empty_*) need=3 ;;
bench_*) need=0 ;;
*) need=1 ;;
esac
if [ "$need" -gt 0 ]; then
	shopt -s nullglob
	frames=("$out"/*.png)
	[ "${#frames[@]}" = "$need" ]
fi
