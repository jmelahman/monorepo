#!/usr/bin/env bash
# Stills of the Kit page: every tab, two of them on the other body, a scrolled list, the arrow
# keys, the start screen and Settings > Ride (ARidePlayerController's -RideTourKit), at each size
# asked for. Everything runs in a private home, at a level that leaves some bikes locked: the
# user's own profile is never touched.
# Usage (inside vv): scripts/kit_stills.sh [WIDTHxHEIGHT...], default 1920x1080 1280x720
# KIT_CHECK=1 sets everything up, says what it would launch, and stops before Unreal.
# Stills land in OC_OUT/WIDTHxHEIGHT (default the shared scratch's kit_stills/), the log beside them.
# Exits non-zero when the setup or the game fails, or a still is missing.
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
UE=$UE_ROOT/Engine/Binaries/Linux
PROJECT=$UE_DIR/Veloverse/Veloverse.uproject
OUT=${OC_OUT:-$(python3 "$here/scratch.py" path kit_stills)}
[ $# -gt 0 ] || set -- 1920x1080 1280x720
for size; do
	[[ $size =~ ^[0-9]+x[0-9]+$ ]] || {
		echo "kit_stills: $size is not WIDTHxHEIGHT" >&2
		exit 2
	}
done
python3 "$here/scratch.py" prune >/dev/null 2>&1 || true
ue_ddc # chosen before HOME is replaced: a private one would build every mesh again
echo "kit_stills: cache $UE_LocalDataCachePath"

# The pictures are loose files beside the project's content, as a package has them.
mkdir -p "$UE_DIR/Veloverse/Content/Menu/Kit" || exit 1
install -m 644 "$here"/../Veloverse/Kit/*.jpg "$UE_DIR/Veloverse/Content/Menu/Kit/" || exit 1

private_home() {
	rm -rf "$1" && mkdir -p "$1/.config/Veloverse" || return 1
	python3 - "$here" "$1" <<'PYEOF'
import json
import pathlib
import sys

sys.path.insert(0, sys.argv[1])
from ue_config import seed_epic

config = pathlib.Path(sys.argv[2]) / ".config"
src = pathlib.Path.home() / ".config" / "Epic"
if src.is_dir():
	seed_epic(src, config / "Epic")
# Level 13, of the 20 that unlock every bike.
(config / "Veloverse/profile.json").write_text(json.dumps({"xp": 12700, "set_up": True}) + "\n")
PYEOF
}

# The engine saves the live scalability and window size to the editor's GameUserSettings.ini as the
# game exits; put the player's copy back afterwards, as ride_test.sh does.
gus=$UE_DIR/Veloverse/Saved/Config/LinuxEditor/GameUserSettings.ini
gus_keep=
# shellcheck disable=SC2329 # run by the EXIT trap
cleanup() {
	if [ -n "$gus_keep" ]; then
		cp -p "$gus_keep" "$gus"
		rm -f -- "$gus_keep"
	fi
}
trap cleanup EXIT
if [ -f "$gus" ]; then
	gus_keep=$(mktemp)
	cp -p "$gus" "$gus_keep"
fi

failed=0
for size; do
	out=$OUT/$size
	home=$out/home
	log=$out/kit_stills.log
	rm -rf "$out" && mkdir -p "$out" && private_home "$home" || exit 1
	game=("$UE/UnrealEditor" "$PROJECT" /Game/World/L_World -game -RenderOffscreen -Unattended
		-NoLoadingScreen -windowed -ForceRes -resx="${size%x*}" -resy="${size#*x}" -nosplash -log -stdout
		-FullStdOutLogOutput -RideTrainer=sim -RideTour="$out" -RideTourSettle=30 -RideTourKit)
	if [ -n "${KIT_CHECK:-}" ]; then
		cat "$home/.config/Veloverse/profile.json"
		printf 'would launch: %s\n' "${game[*]}"
		continue
	fi
	timeout "${OC_TIMEOUT:-480}" env HOME="$home" XDG_CONFIG_HOME="$home/.config" \
		SDL_AUDIODRIVER=dummy SDL_AUDIO_DRIVER=dummy "${game[@]}" >"$log" 2>&1 </dev/null
	status=$?
	echo "$size: exit $status"
	grep -a -E "RIDE (kit|shot)|Kit/|Error|Fatal" "$log" | cut -c30-200 | tail -30
	cat "$home/.config/Veloverse/profile.json" # what the tour saved
	rm -rf "$home"
	[ "$status" -eq 0 ] || failed=1
	for shot in 00_start 01_outfits 02_helmet 03_jersey 04_bibs 05_socks 06_shoes 07_gloves 08_bike \
		09_rider 10_rider_female 11_jersey_female 12_jersey_scrolled 13_keys 14_settings_ride; do
		[ -s "$out/kit_$shot.png" ] || {
			echo "kit_stills: no $size/kit_$shot.png" >&2
			failed=1
		}
	done
done
exit "$failed"
