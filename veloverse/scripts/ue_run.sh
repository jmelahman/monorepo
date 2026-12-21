#!/usr/bin/env bash
# Runs one of our Python scripts in the editor commandlet, passing every OC_* variable. Run it
# inside vv (the repo's flake), which sets UE_ROOT.
# Usage: scripts/ue_run.sh SCRIPT.py LOG
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
UE=${UE_ROOT:?run inside vv}/Engine/Binaries/Linux
PROJECT=/workspace/ue/Veloverse/Veloverse.uproject
# SCRIPT is relative to scripts/, or absolute (a read-only probe in out/qa).
script="$1"
[[ $script == /* ]] || script="/workspace/ue/scripts/$script"
vars=()
while IFS='=' read -r name _; do vars+=("$name=${!name}"); done < <(env | grep '^OC_')
# OC_EDITOR=1 runs the script in the whole editor, rendering offscreen, rather than the commandlet:
# a landscape's material permutations and grass maps are only made where there is a renderer. The
# script should end with unreal.SystemLibrary.quit_editor().
if [ -n "${OC_EDITOR:-}" ]; then
	run=("$UE/UnrealEditor" "$PROJECT" -RenderOffscreen -ExecutePythonScript="$script")
else
	run=("$UE/UnrealEditor-Cmd" "$PROJECT" -run=pythonscript -script="$script")
fi
# OC_UE_ARGS adds Unreal options, split on spaces, e.g. a cap on shader compilers where memory is
# short: -ini:Engine:[DevOptions.Shaders]:PercentageUnusedShaderCompilingThreads=83
read -r -a extra <<<"${OC_UE_ARGS:-}"
run+=("${extra[@]}")
# OC_START_MAP opens that level instead of the project's startup map (the coast town, which
# builds its meshes and textures for minutes on every start).
if [ -n "${OC_START_MAP:-}" ]; then
	run+=("-ini:Engine:[/Script/EngineSettings.GameMapsSettings]:EditorStartupMap=$OC_START_MAP")
fi
# UE on Linux reads $HOME/.config/Epic, even when XDG_CONFIG_HOME is set.
ue_home=$(python3 "$here/ue_config.py") || exit 1
config_env=()
# The Linux platform layer translates hyphens in BaseEngine.ini env keys to underscores.
ddc=${UE_LocalDataCachePath:-$(printenv UE-LocalDataCachePath || true)}
if [[ -z $ddc ]]; then
	ddc=/workspace/ddc
fi
if [[ -n $ue_home ]]; then
	echo "ue_run: using a private writable Epic config at $ue_home/.config/Epic"
	config_env=("HOME=$ue_home" "XDG_CONFIG_HOME=$ue_home/.config")
	trap 'rm -rf -- "$ue_home"' EXIT
	# Stock vv may not bind /workspace/ddc. Keep generated data outside the
	# temporary home so the next worker launch doesn't compile from scratch.
	if [[ $ddc == /workspace/ddc && ! -w $ddc ]]; then
		ddc="${ue_home%/*}/ddc"
		mkdir -p -- "$ddc" || exit 1
	fi
fi
# shellcheck disable=SC2024 # the log redirect is meant to run as the calling user
env "${config_env[@]}" UE_LocalDataCachePath="$ddc" "${vars[@]}" \
	"${run[@]}" -unattended -nosplash -stdout -FullStdOutLogOutput >"$2" 2>&1 </dev/null &
editor=$!
# The editor can crash tearing down ("double free or corruption") and then hang for good, holding
# its memory: a minute after its exit or teardown line, stop it. A hung editor catches TERM and
# never finishes, so a minute after that it is killed outright. A TERM
# reaches the editor, as does one to this script, e.g. from timeout.
trap 'kill "$editor" 2>/dev/null' TERM INT
exited=0
while kill -0 "$editor" 2>/dev/null; do
	# An ensure starts CrashReportClient, which logs to the same file and ends with its own
	# "LogExit: Exiting." (11 Nov: that killed a healthy build two minutes later). Count only
	# exits it doesn't account for.
	exits=$(grep -a -c "LogExit: Exiting\." "$2" 2>/dev/null)
	reports=$(grep -a -c "reason: CrashReportClientApp RequestExit" "$2" 2>/dev/null)
	if [ "${exits:-0}" -gt "${reports:-0}" ] || grep -a -q -E "Tearing down SDL|double free or corruption" "$2" 2>/dev/null; then
		exited=$((exited + 1))
		[ "$exited" -eq 13 ] && echo "ue_run: editor hung after exiting; stopping it" && kill "$editor"
		[ "$exited" -eq 25 ] && echo "ue_run: editor ignored TERM; killing it" && kill -KILL "$editor"
	fi
	sleep 5 &
	wait $!
done
wait "$editor"
status=$?
grep -E "LogPython|Error" "$2" | grep -v -E "Deprecation|LogPython: (Warning|Display)" | cut -c30- | tail -"${OC_TAIL:-40}"
exit "$status"
