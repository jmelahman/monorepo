#!/usr/bin/env bash
# Pause-menu stills for the world-settings strip: default (strip below the card) and top-of-card,
# at 1920x1080 and 1280x720. Runs inside vv. Output: $OC_OUT_ROOT (default scratch/pause).
set -u
root=${OC_OUT_ROOT:-/workspace/ue/scratch/pause}
for res in 1920x1080 1280x720; do
	for v in default top; do
		cv=""
		[ "$v" = top ] && cv="vv.PauseWorldSettingsTop=1"
		OC_TOUR=1 OC_RES=$res OC_CVARS="$cv" OC_OUT="$root/${v}_$res" timeout 900 \
			bash scripts/ride_test.sh 200 5 0 -RideTourPause -RideTourRide=20 -RideTourSettle=20 || echo "FAILED $v $res"
	done
done
