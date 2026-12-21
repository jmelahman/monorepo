#!/usr/bin/env bash
# Opens the Unreal editor on the host's Wayland display. Run it inside vv (the repo's flake).
cd /workspace/ue || exit 1
# shellcheck disable=SC2024 # the log redirect is meant to run as the calling user
env UE-LocalDataCachePath=/workspace/ddc XDG_RUNTIME_DIR="$XDG_RUNTIME_DIR" \
	WAYLAND_DISPLAY="$WAYLAND_DISPLAY" SDL_VIDEO_DRIVER=wayland \
	setsid nohup "$UE_ROOT"/Engine/Binaries/Linux/UnrealEditor \
	/workspace/ue/Veloverse/Veloverse.uproject -log >editor.log 2>&1 </dev/null &
echo "editor starting; log in /workspace/ue/editor.log"
