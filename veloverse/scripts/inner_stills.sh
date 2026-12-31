#!/usr/bin/env bash
# Resumable game stills. The start metre streams the nearby road; cameras are in plan metres.
set -eu
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
export OC_MAP=/Game/World_v2/L_World_v2 OC_RES=1920x1080
export OC_OUT=${OC_OUT:-/workspace/ue/scratch/1492/proof} OC_TIMEOUT=180
group=${1:?coast, upland or shot name}
shot() {
	[[ $group == "$1" || $group == "$2" ]] || return 0
	[[ ! -s "$OC_OUT/$2.png" ]] || return 0
	local route=()
	[[ $4 == coast ]] || route=(-RideRoute="$4")
	bash "$here/capture_spots.sh" "$2:$3" -- -RideQuality=1 -RideTimeOfDay=2 -RideWeather=1 \
		-RideCaveCheck "${route[@]}" -RideDrone="$5,$6,$5,$6"
}
shot coast big_sur_cliffarch 6385 coast -4700,3040,39 -4655,2970,21
shot coast under_seaarch 9464 coast -3974.65,864.53,38.3 -3963.16,836.82,41
shot coast stone_river 41957 coast 225,2808,11 205,2819,6
shot coast lakefront 1100 coast -1416,3838,10 -1455,3860,6
shot coast cay_beach 39600 coast 1670,4009,11 1643,4033,4
shot coast oasis 35700 coast 4311,3065,44 4327,3091,42
shot upland jade_falls 3215 Jade -24.66,-305.31,60.6 0,-356,88
shot upland moor_tors 145 ME 2016,-160,68 2080,-165,78
shot upland crown_summit 11690 MU 806,-2420,984 799,-2364,978
shot upland volcano_caldera 3210 NQ -1862,-4126,230 -2560,-3708,103
shot upland hot_springs 2000 Steam -2196,-4308,31 -2167,-4316,28
