#!/usr/bin/env bash
# What every script that starts Unreal shares: no core dumps, the check that it runs inside vv,
# and the one choice of the shared derived data cache. Source it, or run it to start a command on
# that cache: scripts/ue_env.sh COMMAND [ARGS...]
# Callers run under their own "set -e", "-u" and "pipefail": everything here has to work under each.
#
# OC_DDC_MIN_MB is the size a cache needs to count as warm (default 4000). 0 also takes a cold or
# missing one, to build it. OC_UE_DIR replaces /workspace/ue, for tests.

# A game stopped by a time limit can crash on the way out, and its core dump takes about 20 GB.
ulimit -c 0

UE_DIR=${OC_UE_DIR:-/workspace/ue}

# ue_require_vv SCRIPT [ARGS...]: exits at once, with the right command, outside vv.
ue_require_vv() {
	[ -n "${UE_ROOT:-}" ] && [ -d "$UE_DIR" ] && return 0
	local script=${1##*/} run=bash args=''
	shift
	[[ $script == *.py ]] && run=python3
	[ $# -eq 0 ] || args=" ${*@Q}"
	echo "$script: no $UE_DIR and engine here: it runs inside vv. From veloverse/:" >&2
	echo "  nix run --offline .#vv -- $run scripts/$script$args" >&2
	exit 2
}

# Whether the folder holds at least this many MB; stops counting once it does.
# find is not in a pipeline: awk stopping kills it with SIGPIPE, which pipefail would report.
ue_ddc_holds() {
	awk -v want="$2" '{ sum += $1; if (sum >= want * 1048576) { found = 1; exit } }
		END { exit !(found || want <= 0) }' < <(find "$1/" -type f -printf '%s\n' 2>/dev/null)
}

# Exports UE_LocalDataCachePath as the first writable, warm cache: the one asked for, or else
# /workspace/ddc and then the workers' persistent one under the real home (call this before HOME
# is replaced). Exits when there is none.
ue_ddc() {
	local asked shared dir cache min=${OC_DDC_MIN_MB:-4000} why=''
	# The engine reads either spelling; BaseEngine.ini's has hyphens.
	asked=${UE_LocalDataCachePath:-$(printenv UE-LocalDataCachePath || true)}
	shared=$(dirname -- "$UE_DIR")/ddc
	cache=${XDG_CACHE_HOME:-}
	[[ $cache == /* ]] || cache=$HOME/.cache
	cache=$cache/veloverse/unreal/ddc
	local dirs=("$shared" "$cache")
	[ -z "$asked" ] || [ "$asked" = "$shared" ] || dirs=("$asked")
	for dir in "${dirs[@]}"; do
		# Building a new cache: make the asked one, or the persistent one.
		if [ "$min" -le 0 ] && { [ "$dir" = "$asked" ] || [ "$dir" = "$cache" ]; }; then
			mkdir -p -- "$dir" 2>/dev/null || true # reported below
		fi
		if [ ! -d "$dir" ]; then
			why+=" $dir is missing;"
		elif [ ! -w "$dir" ]; then
			why+=" $dir is not writable;"
		elif ! ue_ddc_holds "$dir" "$min"; then
			why+=" $dir is cold (under $min MB);"
		else
			export UE_LocalDataCachePath="$dir"
			return 0
		fi
	done
	echo "ue_env: no writable warm derived data cache:${why%;}. OC_DDC_MIN_MB=0 builds a new one." >&2
	exit 1
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
	ue_ddc
	exec "$@"
fi
