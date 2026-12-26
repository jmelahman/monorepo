#!/usr/bin/env bash
# Stills of the Kit page: its top, every section reached from the sidebar, the list wheeled to its
# middle and end, the arrow keys, a shoulder button, the start screen and Settings > Ride
# (ARidePlayerController's -RideTourKit), at each size asked for. Everything runs in a private home, at a level that leaves some bikes locked: the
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
kit_dir=$UE_DIR/Veloverse/Content/Menu/Kit
[ -d "$kit_dir" ] || mkdir -p "$kit_dir" || exit 1
for jpg in "$here"/../Veloverse/Kit/*.jpg; do
	[ -e "$jpg" ] || {
		echo "kit_stills: no $here/../Veloverse/Kit/*.jpg" >&2
		exit 1
	}
	dst=$kit_dir/${jpg##*/}
	if [ ! -f "$dst" ] || ! cmp -s "$jpg" "$dst"; then
		install -m 644 "$jpg" "$dst" || exit 1
	fi
done

# Level 13, of the 20 that unlock every bike.
profile=$(mktemp) || exit 1
printf '{"xp": 12700, "set_up": true}\n' >"$profile"

# The engine saves the live scalability and window size to the editor's GameUserSettings.ini as the
# game exits; put the player's copy back afterwards, as ride_test.sh does.
gus=$UE_DIR/Veloverse/Saved/Config/LinuxEditor/GameUserSettings.ini
gus_keep=
# shellcheck disable=SC2329 # run by the EXIT trap
cleanup() {
	rm -f -- "$profile"
	if [ -n "$gus_keep" ]; then
		cp -p "$gus_keep" "$gus"
		rm -f -- "$gus_keep"
	fi
	ue_home_release
}
trap cleanup EXIT
if [ -f "$gus" ]; then
	gus_keep=$(mktemp)
	cp -p "$gus" "$gus_keep"
fi

[ -n "${KIT_CHECK:-}" ] || ue_library || exit 1
failed=0
for size; do
	out=$OUT/$size
	log=$out/kit_stills.log
	rm -rf "$out" && mkdir -p "$out" || exit 1
	ue_private_home "$here" --profile "$profile" || exit 1
	MAP=$(oc_map_level "${OC_MAP:-}") || exit 1
	game=("$UE/UnrealEditor" "$PROJECT" "$MAP" -game -RenderOffscreen -Unattended
		-NoLoadingScreen -windowed -ForceRes -resx="${size%x*}" -resy="${size#*x}" -nosplash -log -stdout
		-FullStdOutLogOutput -RideTrainer=sim -RideTour="$out" -RideTourSettle=30 -RideTourKit)
	if [ -n "${KIT_CHECK:-}" ]; then
		cat "$ue_home/.config/Veloverse/profile.json"
		printf 'would launch: %s\n' "${game[*]}"
		ue_home_release
		continue
	fi
	timeout "${OC_TIMEOUT:-480}" env HOME="$ue_home" XDG_CONFIG_HOME="$ue_home/.config" \
		SDL_AUDIODRIVER=dummy SDL_AUDIO_DRIVER=dummy "${game[@]}" >"$log" 2>&1 </dev/null
	status=$?
	echo "$size: exit $status"
	grep -a -E "RIDE (kit|shot|menu frame)|Kit/|Error|Fatal" "$log" | cut -c30-200 | tail -150
	cat "$ue_home/.config/Veloverse/profile.json" # what the tour saved
	ue_home_release
	[ "$status" -eq 0 ] || failed=1
	for shot in 00_start 01_rider 02_bike 03_outfits 04_helmet 05_jersey 06_bibs 07_socks 08_shoes \
		09_gloves 10_rider_female 11_wheel_middle 12_wheel_end 13_keys 14_shoulder 15_settings_ride; do
		[ -s "$out/kit_$shot.png" ] || {
			echo "kit_stills: no $size/kit_$shot.png" >&2
			failed=1
		}
	done
done
exit "$failed"
