#!/usr/bin/env bash
# Run the custom-workout deletion tour at both UI resolutions, with a fresh demo profile each time.
# Inside vv: OC_DRY_RUN=1 bash scripts/workout_delete_stills.sh to check without building/launching.
set -eu
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
editor=$UE_ROOT/Engine/Binaries/Linux/UnrealEditor
project=$UE_DIR/Veloverse/Veloverse.uproject
map=$(oc_map_level "${OC_MAP:-}")
out=${OC_OUT:-$(python3 "$here/scratch.py" path workout_delete_stills)}
[ -x "$editor" ] && [ -r "$project" ] || {
	echo "Missing editor or project" >&2
	exit 1
}

if [ -n "${OC_DRY_RUN:-}" ]; then
	echo "Would run $editor $project $map at 1920x1080 and 1280x720; Medium / 67%, isolated profiles, output $out"
	exit 0
fi

ue_ddc
python3 "$here/editor_slot.py"
ue_library
mkdir -p "$out"
demo=$(mktemp -d)
cleanup() {
	ue_home_release
	rm -rf -- "$demo"
}
trap cleanup EXIT
printf '%s\n' '{"set_up":true,"view":2}' >"$demo/profile.json"

for res in 1920x1080 1280x720; do
	dest=$out/$res
	mkdir -p "$dest"
	rm -f "$dest"/workout-{list,confirm,after}.png
	ue_private_home "$here" --profile "$demo/profile.json"
	config=$ue_home/.config/Veloverse
	# The rider applies device settings after the engine reads GameUserSettings.
	printf '%s\n' '{"graphics_quality":1,"upscaling":2,"tune_graphics":false}' >"$config/device.json"
	mkdir -p "$config/Workouts"
	cat >"$config/Workouts/demo.zwo" <<'ZWO'
<workout_file>
  <name>Harbour Endurance</name>
  <description>A steady aerobic ride with an easy warm-up and cool-down.</description>
  <workout>
    <Warmup Duration="300" PowerLow="0.40" PowerHigh="0.65"/>
    <SteadyState Duration="1800" Power="0.67"/>
    <Cooldown Duration="300" PowerLow="0.60" PowerHigh="0.40"/>
  </workout>
</workout_file>
ZWO
	cp "$config/Workouts/demo.zwo" "$config/Workouts/demo.zwo.bak"
	# Seed GameUserSettings in the demo home so no shared editor settings are changed.
	settings=$ue_home/GameUserSettings.ini
	cat >"$settings" <<'INI'
[ScalabilityGroups]
sg.ResolutionQuality=67
sg.ViewDistanceQuality=1
sg.AntiAliasingQuality=1
sg.ShadowQuality=1
sg.GlobalIlluminationQuality=1
sg.ReflectionQuality=1
sg.PostProcessQuality=1
sg.TextureQuality=1
sg.EffectsQuality=1
sg.FoliageQuality=1
sg.ShadingQuality=1

[/Script/Engine.GameUserSettings]
Version=5
INI
	log=$dest/workout_delete.log
	status=0
	timeout "${OC_TIMEOUT:-240}" env HOME="$ue_home" XDG_CONFIG_HOME="$ue_home/.config" \
		SDL_AUDIODRIVER=dummy SDL_AUDIO_DRIVER=dummy \
		"$editor" "$project" "$map" -game -RenderOffscreen -Unattended -NoLoadingScreen \
		-windowed -ForceRes -resx="${res%x*}" -resy="${res#*x}" -nosplash -log -stdout -FullStdOutLogOutput \
		-GameUserSettingsINI="$settings" -ExecCmds="r.ScreenPercentage 67" -RideTrainer=sim \
		-RideTour="$dest" -RideTourDeleteWorkout -RideTourSettle=20 >"$log" 2>&1 </dev/null || status=$?
	echo "$res: editor exit $status"
	tail -35 "$log"
	[ "$status" -eq 0 ] || exit "$status"
	for check in 'blocked while riding' 'Cancel focused' 'Escape closed modal' \
		'controller Cancel closed modal' 'cleared queued workout'; do
		grep -aF "RIDE workout delete $check: 1" "$log" || exit 1
	done
	[ ! -e "$config/Workouts/demo.zwo" ] && [ -f "$config/Workouts/demo.zwo.bak" ] ||
		{
			echo "Wrong file state after deletion" >&2
			exit 1
		}
	for shot in list confirm after; do
		[ -s "$dest/workout-$shot.png" ] || {
			echo "Missing $res $shot" >&2
			exit 1
		}
	done
	ue_home_release
done
