#!/usr/bin/env bash
# Resumable game stills. The start metre streams the nearby road; cameras are in plan metres.
set -eu
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
export OC_MAP=/Game/World_v2/L_World_v2 OC_RES=1920x1080
export OC_OUT=${OC_OUT:-$(python3 "$here/scratch.py" path inner_stills)} OC_TIMEOUT=180
# Default settle gives Medium's Lumen probes time to light (friction #636).
export OC_SETTLE=${OC_SETTLE:-30}
failed=()
group=${1:?coast, upland, baths or shot name}
[[ $group != hot_springs ]] || group=hot_springs_forward
shot() {
	# Keep the historic SN survey available under its actual landmark, never as bath proof.
	if [[ $2 == hot_springs ]]; then set -- "$1" black_strand "${@:3}"; fi
	[[ $group == "$1" || $group == "$2" || ($group == upland && $1 == baths) ]] || return 0
	local route=()
	[[ $4 == coast ]] || route=(-RideRoute="$4")
	local title=$4
	[[ $title != coast ]] || title="All coast"
	if [[ -s "$OC_OUT/$2.png" ]]; then
		if ! python3 "$here/vulkan_recovery.py" check-png "$OC_OUT/$2.png" >/dev/null; then
			echo "Incomplete still: $2; use a fresh OC_OUT" >&2
			failed+=("$2")
			return 0
		fi
		grep -Fq "RIDE route $title of 21:" "$OC_OUT/$2.log" || {
			echo "Unverified still: $2; use a fresh OC_OUT" >&2
			failed+=("$2")
			return 0
		}
		return 0
	fi
	if ! bash "$here/capture_spots.sh" "$2:$3" -- -RideQuality=1 -RideTimeOfDay=2 -RideWeather=1 \
		-RideCaveCheck "${route[@]}" -RideDrone="$5,$6,$5,$6"; then
		failed+=("$2")
		return 0
	fi
	if [[ -z ${OC_DRY_RUN:-} ]] && ! grep -Fq "RIDE route $title of 21:" "$OC_OUT/$2.log"; then
		echo "Expected $title of 21; check $OC_OUT/$2.log" >&2
		failed+=("$2")
		return 0
	fi
}
shot coast big_sur_cliffarch 6385 coast -4700,3040,39 -4655,2970,21
shot coast under_seaarch 9464 coast -3974.65,864.53,38.3 -3963.16,836.82,41
shot coast stone_river 41957 coast 225,2808,11 205,2819,6
shot coast lakefront 1100 coast -1416,3838,10 -1455,3860,6
shot coast cay_beach 39600 coast 1670,4009,11 1643,4033,4
shot coast oasis 33547 coast 3741,1833,45.4 3710,1832,43
# NS: fixed eyes 1.375 m above the centreline, then the whole shelf from the north.
shot baths hot_springs_forward 7532 Steam -2576.874,-3173.293,30.120 -2608.87,-3167,28.9
shot baths hot_springs_reverse 7596 Steam -2640.786,-3175.616,29.827 -2608.87,-3168,28.8
shot baths hot_springs_overview 7564 Steam -2604,-3203,66 -2609,-3161,28.4
shot upland jade_falls 3215 Jade -24.66,-305.31,60.6 0,-356,88
shot upland moor_tors 14813 "Olive steps" 2016,-160,68 2080,-165,78
shot upland crown_summit 11690 "Crown Summit" 806,-2420,984 799,-2364,978
shot upland volcano_caldera 3210 "Caldera Rim" -1862,-4126,230 -2560,-3708,103
shot upland hot_springs 2000 Steam -2196,-4308,31 -2167,-4316,28
# Matched rider-eye pairs on the fitted decks and Steam, 1.55 m above the line.
shot clearance cliff_forward 6365 coast -4649.30,3059.60,30.02 -4654.84,3025.11,29.69
shot clearance cliff_reverse 6510 coast -4651.38,2915.68,28.68 -4654.52,2950.27,29.00
shot clearance steam_forward 2000 Steam -2196.40,-4308.37,28.33 -2162.46,-4316.88,28.74
shot clearance steam_reverse 2060 Steam -2138.41,-4323.72,29.02 -2172.12,-4314.32,28.62
if [ ${#failed[@]} -gt 0 ]; then
	echo "inner_stills: failed: ${failed[*]}" >&2
	exit 1
fi
