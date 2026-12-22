#!/usr/bin/env bash
# Builds, cooks and stages a standalone Linux build of the ride into out/package.
# OC_PKG_PROJECT packages another copy of the project (package_snapshot.sh's frozen one, so a
# build can cook while the editor keeps saving the live project); OC_PKG_OUT archives elsewhere.
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
cd /workspace/ue || exit 1
proj=${OC_PKG_PROJECT:-/workspace/ue/Veloverse}
out=${OC_PKG_OUT:-/workspace/ue/out/package}
log=${OC_PKG_LOG:-/workspace/ue/package.log}
# Archive into a fresh folder: an old build's files (such as its launcher) would otherwise ship too.
rm -rf "$out" && install -d "$out" || exit 1
# The project's configs are symlinks into the repo. Staging copies each ini, stamps the copy with
# the link's own time and then checks it against the file's, failing ten times over when they
# differ (11 Nov), so the links take their files' times.
for link in "$proj"/Config/*.ini "$proj"/Veloverse.uproject; do
	[ -L "$link" ] && touch -h -r "$(readlink -f "$link")" "$link"
done
bash "$(dirname "$0")/source_stamp.sh" "$proj" || exit 1
# As in ue_run.sh: vv leaves ~/.config/Epic read-only, so the build tools and the cook get a private
# HOME, and a DDC that outlives it when /workspace/ddc isn't there.
ue_home=$(python3 "$here/ue_config.py") || exit 1
config_env=()
ddc=${UE_LocalDataCachePath:-/workspace/ddc}
if [ -n "$ue_home" ]; then
	config_env=("HOME=$ue_home" "XDG_CONFIG_HOME=$ue_home/.config")
	trap 'rm -rf -- "$ue_home"' EXIT
	if [ ! -w "$ddc" ]; then
		ddc="${ue_home%/*}/ddc"
		mkdir -p -- "$ddc" || exit 1
	fi
fi
# A kanban job's sandbox mounts the engine read-only, and staging writes under it (at a fixed
# path): then UAT sees the engine through a throwaway overlay, and the engine itself stays as it is.
overlay=()
if [ ! -w "$UE_ROOT"/Engine/Intermediate ]; then
	overlay=(bwrap --dev-bind / / --overlay-src "$UE_ROOT"/Engine --tmp-overlay "$UE_ROOT"/Engine --)
fi
# shellcheck disable=SC2024 # the log redirect is meant to run as the calling user
"${overlay[@]}" env "${config_env[@]}" UE_LocalDataCachePath="$ddc" \
	"$UE_ROOT"/Engine/Build/BatchFiles/RunUAT.sh BuildCookRun \
	-project="$proj"/Veloverse.uproject -platform=Linux -clientconfig=Development \
	-build -cook -stage -pak -archive -archivedirectory="$out" -nop4 -utf8output \
	-unattended -UbtArgs=-NoUBA >"$log" 2>&1 </dev/null
status=$?
grep -a -E "BUILD SUCCESSFUL|BUILD FAILED|Error:|error:" "$log" | head -20
echo "package exit $status; $(du -sh "$out" 2>/dev/null | cut -f1) in $out"
exit $status
