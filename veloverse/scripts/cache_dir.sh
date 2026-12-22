#!/usr/bin/env bash
# Prints the host folder that holds the Unreal checkout: vv binds it at /workspace/ue.
#
#   scripts/cache_dir.sh [HOME]
#
# It is moving from ~/.cache/opencycle to ~/.cache/veloverse (scripts/move_cache.py). The new
# folder already exists before the move (it holds unreal/), so what decides is the old one: it is
# used while it is a folder of its own, and not once it is gone or is the link to the new one.
# HOME matters where $HOME is not the user's, as on the GitHub runner.
# scripts/cache_dir.py is the same rule for Python.
base=${1:-$HOME}/.cache
if [ -d "$base/opencycle" ] && ! [ "$base/opencycle" -ef "$base/veloverse" ]; then
	printf '%s\n' "$base/opencycle"
else
	printf '%s\n' "$base/veloverse"
fi
