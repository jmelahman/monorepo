#!/usr/bin/env bash
# Rides the coast unattended and offscreen at a held power, taking screenshots with the HUD, and
# reports how far and fast it got. Usage: scripts/ride_test.sh [WATTS] [SHOTS] [START_METRES] [ARGS...]
# e.g. scripts/ride_test.sh 220 10,40,80 0 -RideTrainer=sim. Extra arguments go to the game. Shots land in OC_OUT (default shared scratch/<ticket>/ride_test).
# OC_MAP picks the level (default /Game/Coast/L_Coast). OC_TOUR=1 instead tours the menus (ARidePlayerController's -RideTour) and screenshots each.
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
UE=${UE_ROOT:?run inside vv}/Engine/Binaries/Linux
PROJECT=/workspace/ue/Veloverse/Veloverse.uproject
OUT=${OC_OUT:-$(python3 "$here/scratch.py" path ride_test)}
python3 "$here/scratch.py" prune >/dev/null 2>&1 || true
cd /workspace/ue || exit 1
# shellcheck source=/dev/null
[ -f local.env ] && . ./local.env
res=${OC_RES:-1920x1080}
ride=(-RideWatts="${1:-220}" -RideShots="${2:-10,40,80}" -RideStart="${3:-0}" -RideShotDir="$OUT")
[ -n "${OC_TOUR:-}" ] && ride=(-RideTour="$OUT")
rm -rf "$OUT" && mkdir -p "$OUT" && chmod a+rwx "$OUT"
# The engine saves the live scalability to the editor's GameUserSettings.ini as the game exits, so
# a test ride on another preset (or one the graphics suggestion stepped) would leave it for the
# next on-screen play.sh. Put the player's copy back afterwards.
gus=/workspace/ue/Veloverse/Saved/Config/LinuxEditor/GameUserSettings.ini
if [ -f "$gus" ]; then
	gus_keep=$(mktemp)
	cp -p "$gus" "$gus_keep"
	trap 'cp -p "$gus_keep" "$gus"; rm -f "$gus_keep"' EXIT
fi
cvars=${OC_CVARS:+-dpcvars=${OC_CVARS//;/,}}
# shellcheck disable=SC2024,SC2086 # the log is written as the caller; cvars is empty or one word
timeout "${OC_TIMEOUT:-900}" env UE-LocalDataCachePath=/workspace/ddc \
	"$UE/UnrealEditor" "$PROJECT" "${OC_MAP:-/Game/Coast/L_Coast}" -game -RenderOffscreen -Unattended -NoLoadingScreen \
	-windowed -ForceRes -resx="${res%x*}" -resy="${res#*x}" -nosplash -log -stdout -FullStdOutLogOutput $cvars \
	"${ride[@]}" "${@:4}" \
	>ride_test.log 2>&1 </dev/null
echo "exit $?"
grep -a -E "RIDE |Error|Fatal" ride_test.log | grep -v "LogPython" | cut -c30- | tail -30
ls "$OUT"
