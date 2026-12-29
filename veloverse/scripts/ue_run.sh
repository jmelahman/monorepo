#!/usr/bin/env bash
# Runs one of our Python scripts in the editor commandlet, passing every OC_* variable. Run it
# inside vv (the repo's flake), which sets UE_ROOT.
# Usage: scripts/ue_run.sh SCRIPT.py LOG
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
# SCRIPT is relative to scripts/, or absolute (a read-only probe in out/qa).
script="$1"
[[ $script == /* ]] || script="$UE_DIR/scripts/$script"
# StaticMeshEditorSubsystem is None in the -run=pythonscript commandlet; refuse before DDC,
# library rebuild, or Unreal start when the script uses it without OC_EDITOR=1.
if [ -z "${OC_EDITOR:-}" ] && [ -r "$script" ]; then
	if python3 - "$script" <<'PY'
import ast
import sys

try:
    with open(sys.argv[1], encoding="utf-8", errors="replace") as f:
        tree = ast.parse(f.read(), sys.argv[1])
except SyntaxError:
    sys.exit(1)
doc_ids = set()
for node in ast.walk(tree):
    if (
        isinstance(node, (ast.Module, ast.ClassDef, ast.FunctionDef, ast.AsyncFunctionDef))
        and node.body
        and isinstance(node.body[0], ast.Expr)
        and isinstance(node.body[0].value, ast.Constant)
        and isinstance(node.body[0].value.value, str)
    ):
        doc_ids.add(id(node.body[0].value))
for node in ast.walk(tree):
    if isinstance(node, ast.Attribute) and node.attr == "StaticMeshEditorSubsystem":
        sys.exit(0)
    if isinstance(node, ast.Name) and node.id == "StaticMeshEditorSubsystem":
        sys.exit(0)
    if (
        isinstance(node, ast.Constant)
        and node.value == "StaticMeshEditorSubsystem"
        and id(node) not in doc_ids
    ):
        sys.exit(0)
sys.exit(1)
PY
	then
		echo "ue_run: $script uses StaticMeshEditorSubsystem, which is None in the commandlet; rerun with OC_EDITOR=1" >&2
		exit 2
	fi
fi
ue_ddc
ue_library || exit 1
UE=$UE_ROOT/Engine/Binaries/Linux
PROJECT=$UE_DIR/Veloverse/Veloverse.uproject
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
ue_private_home "$here" || exit 1
first_log=
# shellcheck disable=SC2329 # run by the EXIT trap
cleanup() {
	[ -z "$first_log" ] || rm -f -- "$first_log"
	[ -z "${ue_home:-}" ] || ue_home_release
}
trap cleanup EXIT
config_env=()
if [[ -n $ue_home ]]; then
	echo "ue_run: using a private writable Epic config at $ue_home/.config/Epic"
	config_env=("HOME=$ue_home" "XDG_CONFIG_HOME=$ue_home/.config")
fi
run_once() {
	local log=$1
	# shellcheck disable=SC2024 # the log redirect is meant to run as the calling user
	env "${config_env[@]}" "${vars[@]}" \
		"${run[@]}" -unattended -nosplash -stdout -FullStdOutLogOutput >"$log" 2>&1 </dev/null &
	editor=$!
	# The editor can crash tearing down ("double free or corruption") and then hang for good, holding
	# its memory: a minute after its exit or teardown line, stop it. A hung editor catches TERM and
	# never finishes, so a minute after that it is killed outright. A TERM
	# reaches the editor, as does one to this script, e.g. from timeout.
	trap 'kill "$editor" 2>/dev/null' TERM INT
	local exited=0 exits reports
	while kill -0 "$editor" 2>/dev/null; do
		# An ensure starts CrashReportClient, which logs to the same file and ends with its own
		# "LogExit: Exiting." (11 Nov: that killed a healthy build two minutes later). Count only
		# exits it doesn't account for.
		exits=$(grep -a -c "LogExit: Exiting\." "$log" 2>/dev/null)
		reports=$(grep -a -c "reason: CrashReportClientApp RequestExit" "$log" 2>/dev/null)
		if [ "${exits:-0}" -gt "${reports:-0}" ] || grep -a -q -E "Tearing down SDL|double free or corruption" "$log" 2>/dev/null; then
			exited=$((exited + 1))
			[ "$exited" -eq 13 ] && echo "ue_run: editor hung after exiting; stopping it" && kill "$editor"
			[ "$exited" -eq 25 ] && echo "ue_run: editor ignored TERM; killing it" && kill -KILL "$editor"
		fi
		sleep 5 &
		wait $!
	done
	wait "$editor"
}
# A crash reporter can write its own LogExit. Only accept Signal 11 when the editor
# itself shut down cleanly and teardown was underway before the first crash marker.
sdl_exit_crash() {
	LC_ALL=C awk '
		/reason: CrashReportClientApp RequestExit/ { reports++ }
		/LogExit: Exiting\.[[:space:]]*$/ { exits++ }
		/Tearing down SDL/ && exits > reports { teardown = 1 }
		/Signal 11([^[:digit:]]|$)/ { clean = teardown && exits > reports; exit }
		/Signal [0-9]+|Fatal error:|Critical error:|double free or corruption/ { exit }
		END { exit !clean }
	' "$1"
}
attempt=1
retried=0
first_status=0
while true; do
	run_once "$2"
	status=$?
	if [ "$status" -ne 0 ] && sdl_exit_crash "$2"; then
		echo "ue_run: Signal 11 during SDL teardown after clean exit (status $status); treating as success" >&2
		status=0
	fi
	if [ "$status" -ne 0 ] && python3 "$here/vulkan_recovery.py" is-device-lost "$2"; then
		if [ "${OC_RETRY_DEVICE_LOST:-0}" = 1 ] && [ "$attempt" -eq 1 ]; then
			retried=1
			first_status=$status
			first_log=$(mktemp)
			python3 "$here/vulkan_recovery.py" is-device-lost --print "$2" >"$first_log" || true
			echo "ue_run: Vulkan device lost (vkQueueSubmit VkResult=-4) in $2 (exit $status); retrying once" >&2
			attempt=2
			continue
		fi
		if [ "$retried" -eq 1 ]; then
			echo "ue_run: retry also died with Vulkan device lost (exit $status); not retrying again" >&2
		else
			echo "ue_run: Vulkan device lost (vkQueueSubmit VkResult=-4) in $2 (exit $status); not retrying (set OC_RETRY_DEVICE_LOST=1 only for scripts safe to repeat)" >&2
		fi
	fi
	break
done
if [ "$retried" -eq 1 ] && [ -n "$first_log" ] && [ -f "$first_log" ]; then
	merged=$(mktemp)
	{
		echo "ue_run: attempt 1 died with Vulkan device lost (exit $first_status); retried once"
		cat "$first_log"
		echo "ue_run: === attempt 2 ==="
		cat "$2"
	} >"$merged"
	mv -f -- "$merged" "$2"
	rm -f -- "$first_log"
	first_log=
fi
grep -E "LogPython|Error" "$2" | grep -v -E "Deprecation|LogPython: (Warning|Display)" | cut -c30- | tail -"${OC_TAIL:-40}"
exit "$status"
