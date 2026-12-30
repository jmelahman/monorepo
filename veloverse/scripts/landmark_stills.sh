#!/usr/bin/env bash
# Fixed game cameras, in Ride Hub metres. Pass road, far, or a single shot name.
set -eu
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
export OC_OUT=${OC_OUT:-$(python3 "$here/scratch.py" path landmarks)}
export OC_TIMEOUT=150
group=${1:?road, far or shot name}
shot() {
	[[ $group == "$1" || $group == "${1##*_}" ]] || return 0
	[[ ! -s "$OC_OUT/$1.png" ]] || return 0
	bash "$here/capture_spots.sh" "$1:0" -- -RideQuality=1 -RideTimeOfDay=2 \
		-RideWeather="${4:-1}" -RideDrone="$2,$3,$2,$3"
}
shot falls_road -6680.68,-3251.05,338.28 -6535,-3157,386
shot ice_road 1775.13,-5692.11,197.13 1630,-5843,224
shot arch_road 830.51,4902.81,14.57 970,4900,13
shot tors_road 5214.95,-416.75,118.97 5264,-574,151
shot basalt_road 789.59,5172.43,17.17 704,5365,16
shot tors_overcast_road 5214.95,-416.75,118.97 5264,-574,151 2
shot basalt_overcast_road 789.59,5172.43,17.17 704,5365,16 2
shot arch_bend_road 838.29,4950.05,16.28 970,4900,13
shot falls_far -6830,-3450,449 -6535,-3157,386
shot ice_far 1970,-5500,315 1615,-5858,226
shot arch_far 1350,4830,24 970,4900,13
shot tors_far 5140,-205,177 5264,-574,151
shot basalt_far 760,4960,64 704,5365,16
