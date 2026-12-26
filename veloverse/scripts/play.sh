#!/usr/bin/env bash
# Rides the shipped level in the editor's -game mode, windowed on the host's Wayland display (as editor.sh).
# Extra arguments pass through, e.g. -RideStart=1200 -RideWatts=220. OC_MAP picks another level
# (default /Game/World/L_World, the whole world: make_world_level.py).
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
MAP=$(oc_map_level "${OC_MAP:-}") || exit 1
# World Partition streams about 256 m round the rider by default; the world is 57 km wide, so
# widen the loading range (cm) to keep the landscape whole to the horizon.
WP=(-ExecCmds="wp.Runtime.OverrideRuntimeSpatialHashLoadingRange -grid=0 -range=${OC_RANGE:-400000}")
cd "$UE_DIR" || exit 1
ue_ddc
ue_library || exit 1
# shellcheck disable=SC2024 # the log redirect is meant to run as the calling user
env XDG_RUNTIME_DIR="$XDG_RUNTIME_DIR" \
	WAYLAND_DISPLAY="$WAYLAND_DISPLAY" SDL_VIDEO_DRIVER=wayland \
	setsid nohup "$UE_ROOT"/Engine/Binaries/Linux/UnrealEditor \
	"$UE_DIR"/Veloverse/Veloverse.uproject "$MAP" -game -windowed -resx=1280 -resy=720 \
	-log "${WP[@]}" "$@" >play.log 2>&1 </dev/null &
echo "ride starting; log in $UE_DIR/play.log"
