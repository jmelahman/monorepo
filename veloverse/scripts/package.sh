#!/usr/bin/env bash
# Builds, cooks and stages a standalone Linux build of the ride into out/package.
# OC_PKG_PROJECT packages another copy of the project (package_snapshot.sh's frozen one, so a
# build can cook while the editor keeps saving the live project); OC_PKG_OUT archives elsewhere.
# OC_PKG_STAGE_ONLY=1 skips the archive copy and leaves the game in the project's
# Saved/StagedBuilds/Linux, for a tight disk.
# OC_PKG_INNER_SOUND=1 includes Inner Sound (v2.1) with its own chunk (11) and preview flag;
# package_snapshot.sh applies the additions to its isolated DefaultGame.ini copy.
# OC_DRY_RUN=1 prints the cook command (and preview ini diff if requested) without writing or running.
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
cd "$UE_DIR" || exit 1
ue_ddc
proj=${OC_PKG_PROJECT:-$UE_DIR/Veloverse}
out=${OC_PKG_OUT:-$UE_DIR/out/package}
log=${OC_PKG_LOG:-$UE_DIR/package.log}
inner_sound=${OC_PKG_INNER_SOUND:-0}
case "$inner_sound" in
0 | 1) ;;
*)
	echo "OC_PKG_INNER_SOUND must be 0 or 1 (got '$inner_sound')" >&2
	exit 2
	;;
esac
sound_src=${OC_SRC:-$UE_DIR/world_gen/ride_hub}
sound_field=${OC_SOUND_FIELD:-$proj/Content/Audio/sound_field.bin}
python3 "$here/make_sound_field.py" --check \
	--src "$sound_src" \
	--out "$sound_field" || exit 1
if [ "$inner_sound" = 1 ]; then
	for req in \
		"$proj/Content/World_v2/L_World_v2.umap" \
		"$proj/Content/World_v2/Ride/DA_RideTrack.uasset" \
		"$proj/Content/Menu/inner_sound.json" \
		"$proj/Content/Menu/inner_sound.jpg"; do
		[ -f "$req" ] || {
			echo "OC_PKG_INNER_SOUND=1: missing required file $req" >&2
			exit 1
		}
	done
	bash "$here/inner_sound_audio.sh" check-project "$proj" || exit 1
fi
archive=()
if [ -z "${OC_PKG_STAGE_ONLY:-}" ]; then
	archive=(-archive -archivedirectory="$out")
fi
uat_cmd=(
	"$UE_ROOT"/Engine/Build/BatchFiles/RunUAT.sh BuildCookRun
	-project="$proj"/Veloverse.uproject -platform=Linux -clientconfig=Development
	-build -cook -stage -pak "${archive[@]}" -nop4 -utf8output
	-AdditionalIoStoreOptions=-blocksize=1048576
	-unattended -UbtArgs=-NoUBA
)
if [ "${OC_DRY_RUN:-0}" = 1 ]; then
	echo "OC_DRY_RUN=1 OC_PKG_INNER_SOUND=$inner_sound"
	if [ "$inner_sound" = 1 ]; then
		echo "preview DefaultGame.ini diff:"
		python3 "$here/preview_game_ini.py" --diff "$proj/Config/DefaultGame.ini" || exit 1
	fi
	printf 'cook command:'
	printf ' %q' "${uat_cmd[@]}"
	printf '\n'
	exit 0
fi
if [ "$inner_sound" = 1 ]; then
	python3 "$here/preview_game_ini.py" --check "$proj/Config/DefaultGame.ini" || {
		echo "OC_PKG_INNER_SOUND=1: use scripts/package_snapshot.sh (or package_job.sh) so tracked DefaultGame.ini is never edited in place" >&2
		exit 1
	}
fi
# Archive into a fresh folder: an old build's files would otherwise ship with this one.
if [ -z "${OC_PKG_STAGE_ONLY:-}" ]; then
	rm -rf "$out" && install -d "$out" || exit 1
fi
# The project's configs are symlinks into the repo. Staging copies each ini, stamps the copy with
# the link's own time and then checks it against the file's, failing ten times over when they
# differ (11 Nov), so the links take their files' times.
for link in "$proj"/Config/*.ini "$proj"/Veloverse.uproject; do
	[ -L "$link" ] && touch -h -r "$(readlink -f "$link")" "$link"
done
bash "$(dirname "$0")/source_stamp.sh" "$proj" || exit 1
# As in ue_run.sh: vv leaves ~/.config/Epic read-only, so the build tools and the cook get a private
# HOME. The DDC is the shared one, outside it.
ue_private_home "$here" || exit 1
config_env=()
if [ -n "$ue_home" ]; then
	config_env=("HOME=$ue_home" "XDG_CONFIG_HOME=$ue_home/.config")
	trap ue_home_release EXIT
fi
# A kanban job's sandbox mounts the engine read-only, and staging writes under it (at a fixed
# path): then UAT sees the engine through a throwaway overlay, and the engine itself stays as it is.
overlay=()
if [ ! -w "$UE_ROOT"/Engine/Intermediate ]; then
	overlay=(bwrap --dev-bind / / --overlay-src "$UE_ROOT"/Engine --tmp-overlay "$UE_ROOT"/Engine --)
fi
# shellcheck disable=SC2024 # the log redirect is meant to run as the calling user
"${overlay[@]}" env "${config_env[@]}" "${uat_cmd[@]}" >"$log" 2>&1 </dev/null
status=$?
if [ "$status" -eq 0 ]; then
	notices_file=$out/Linux/NOTICES.txt
	[ -z "${OC_PKG_STAGE_ONLY:-}" ] || notices_file=$proj/Saved/StagedBuilds/Linux/NOTICES.txt
	notice_src=$here/unreal_notice.txt
	marker=$(tail -n 1 "$notice_src") || exit 1
	if ! { [ -f "$notices_file" ] && grep -qF -- "$marker" "$notices_file"; }; then
		# Replace rather than append: UAT hard-links NOTICES.txt from the engine.
		tmp_notices=$(mktemp "${notices_file}.XXXXXX") || exit 1
		if ! {
			{
				if [ -s "$notices_file" ]; then
					cat "$notices_file"
					printf '\n\n'
				fi
				cat "$notice_src"
			} >"$tmp_notices" && chmod 644 "$tmp_notices" && mv -f "$tmp_notices" "$notices_file"
		}; then
			rm -f "$tmp_notices"
			exit 1
		fi
	fi
fi
grep -a -E "BUILD SUCCESSFUL|BUILD FAILED|Error:|error:" "$log" | head -20
echo "package exit $status; $(du -sh "$out" 2>/dev/null | cut -f1) in $out"
exit $status
