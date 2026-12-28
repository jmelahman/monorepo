#!/usr/bin/env bash
# Builds, cooks and stages a standalone Linux build of the ride into out/package.
# OC_PKG_PROJECT packages another copy of the project (package_snapshot.sh's frozen one, so a
# build can cook while the editor keeps saving the live project); OC_PKG_OUT archives elsewhere.
# OC_PKG_STAGE_ONLY=1 skips the archive copy and leaves the game in the project's
# Saved/StagedBuilds/Linux, for a tight disk.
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
sound_src=${OC_SRC:-$UE_DIR/world_gen/ride_hub}
sound_field=${OC_SOUND_FIELD:-$proj/Content/Audio/sound_field.bin}
python3 "$here/make_sound_field.py" --check \
	--src "$sound_src" \
	--out "$sound_field" || exit 1
# Archive into a fresh folder: an old build's files would otherwise ship with this one.
archive=()
if [ -z "${OC_PKG_STAGE_ONLY:-}" ]; then
	rm -rf "$out" && install -d "$out" || exit 1
	archive=(-archive -archivedirectory="$out")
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
"${overlay[@]}" env "${config_env[@]}" \
	"$UE_ROOT"/Engine/Build/BatchFiles/RunUAT.sh BuildCookRun \
	-project="$proj"/Veloverse.uproject -platform=Linux -clientconfig=Development \
	-build -cook -stage -pak "${archive[@]}" -nop4 -utf8output \
	-AdditionalIoStoreOptions=-blocksize=1048576 \
	-unattended -UbtArgs=-NoUBA >"$log" 2>&1 </dev/null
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
