#!/usr/bin/env bash
# Opens the Unreal editor on the host's Wayland display. Run it inside vv (the repo's flake).
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
cd "$UE_DIR" || exit 1
ue_ddc
ue_library || exit 1
# shellcheck disable=SC2024 # the log redirect is meant to run as the calling user
env XDG_RUNTIME_DIR="$XDG_RUNTIME_DIR" \
	WAYLAND_DISPLAY="$WAYLAND_DISPLAY" SDL_VIDEO_DRIVER=wayland \
	setsid nohup "$UE_ROOT"/Engine/Binaries/Linux/UnrealEditor \
	"$UE_DIR"/Veloverse/Veloverse.uproject -log >editor.log 2>&1 </dev/null &
echo "editor starting; log in $UE_DIR/editor.log"
