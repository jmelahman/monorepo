#!/usr/bin/env bash
# Runs the packaged game that package.sh built, on the host or in the devcontainer.
# The Unreal checkout is what cache_dir.sh prints on the host and /workspace/ue in the container;
# OC_UE points somewhere else. Extra arguments pass through, e.g. -RideTrainer=sim -RideFtp=230.
set -u
host=$(bash "$(dirname -- "${BASH_SOURCE[0]}")/cache_dir.sh")
for ue in "${OC_UE:-}" "$host" /workspace/ue; do
	game="$ue/out/package/Linux/Veloverse.sh"
	if [ -n "$ue" ] && [ -x "$game" ]; then
		echo "playing the build of $(date -r "$ue/out/package/Linux/Veloverse/Binaries/Linux/Veloverse" '+%a %d %b %H:%M')"
		exec "$game" "$@"
	fi
done
echo "no packaged game found; build one with scripts/package.sh" >&2
exit 1
