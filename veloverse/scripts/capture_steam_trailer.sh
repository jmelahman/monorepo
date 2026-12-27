#!/usr/bin/env bash
# Capture (resumable ~15 min batches) or assemble the v1.1 Steam gameplay trailer.
#
# Usage:
#   bash scripts/capture_steam_trailer.sh [--dry-run] [--4k] <1|2|3|4|cut|retake SHOTS>
#
# Inside a kanban Unreal job (no quoted spaces):
#   kanban job submit --resource unreal --expect 15m -- nix run --offline .#vv -- bash scripts/capture_steam_trailer.sh 1
#   kanban job submit --resource unreal --expect 15m -- nix run --offline .#vv -- bash scripts/capture_steam_trailer.sh 2
#   kanban job submit --resource unreal --expect 15m -- nix run --offline .#vv -- bash scripts/capture_steam_trailer.sh 3
#   kanban job submit --resource unreal --expect 15m -- nix run --offline .#vv -- bash scripts/capture_steam_trailer.sh 4
#
# Assembly (needs numpy/scipy/PIL from nix develop + ffmpeg from vv or PATH):
#   bash scripts/capture_steam_trailer.sh cut
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$HERE/.." && pwd)"
TICKET="${OC_SCRATCH_TICKET:-the-steam-trailer-sounds-natural-and-its-weak-shots-are-retaken}"
DEFAULT_OUT="$HOME/.cache/veloverse/scratch/$TICKET/trailer"

DRY_RUN=0
if [[ ${1:-} == "--dry-run" ]]; then
	DRY_RUN=1
	shift
fi

# --4k refilms the same cut at 3840x2160 for YouTube, rendered at full resolution (the 1080p cut
# used the default upscaling); frames go to steam_4k/ and "cut" writes veloverse_youtube_4k.mp4.
SIZE_ARGS=()
UPSCALING=1
if [[ ${1:-} == "--4k" ]]; then
	SIZE_ARGS=(--4k)
	UPSCALING=0
	shift
fi

STARTS_ARGS=()
if [[ -n ${OC_STEAM_STARTS:-} ]]; then
	STARTS_ARGS=(--starts "$OC_STEAM_STARTS")
fi

MODE="${1:-}"
SHOT_SUBSET=""
case "$MODE" in
1 | 2 | 3 | 4 | cut) ;;
retake)
	SHOT_SUBSET="${2:-}"
	if [[ -z $SHOT_SUBSET ]]; then
		echo "usage: $0 [--dry-run] [--4k] retake <shot1,shot2,...>" >&2
		exit 2
	fi
	;;
*)
	echo "usage: $0 [--dry-run] [--4k] <1|2|3|4|cut|retake>" >&2
	exit 2
	;;
esac

OUT_DIR="${OC_TRAILER_OUT:-$DEFAULT_OUT}"
mkdir -p "$OUT_DIR"
touch "$(dirname "$OUT_DIR")/.keep"

if [[ $DRY_RUN == "1" ]]; then
	if [[ $MODE == "cut" ]]; then
		exec python3 "$REPO/scripts/build_trailer.py" --steam --assemble-only --dry-run \
			"${SIZE_ARGS[@]}" "${STARTS_ARGS[@]}" --out-dir "$OUT_DIR"
	fi
	if [[ $MODE == "retake" ]]; then
		exec python3 "$REPO/scripts/build_trailer.py" --steam --shots "$SHOT_SUBSET" \
			--capture-only --encode-and-clean --min-free-gb 13 --dry-run \
			"${SIZE_ARGS[@]}" "${STARTS_ARGS[@]}" --out-dir "$OUT_DIR"
	fi
	exec python3 "$REPO/scripts/build_trailer.py" --steam --batch "$MODE" --skip-existing \
		--encode-and-clean --min-free-gb 13 --dry-run "${SIZE_ARGS[@]}" "${STARTS_ARGS[@]}" --out-dir "$OUT_DIR"
fi

if [[ $MODE == "cut" ]]; then
	# Assembly uses numpy/scipy/Pillow (nix develop) plus ffmpeg (PATH, FFMPEG, or vv).
	FF="${FFMPEG:-$(command -v ffmpeg || true)}"
	if [[ -z $FF ]] && command -v nix >/dev/null 2>&1; then
		FF="$(nix run --offline "$REPO#vv" -- which ffmpeg 2>/dev/null || true)"
	fi
	if [[ -n $FF ]]; then
		exec timeout 600 nix develop "$REPO" -c python3 "$REPO/scripts/build_trailer.py" \
			--steam --assemble-only "${SIZE_ARGS[@]}" "${STARTS_ARGS[@]}" --out-dir "$OUT_DIR" --ffmpeg "$FF"
	fi
	exec timeout 600 nix develop "$REPO" -c python3 "$REPO/scripts/build_trailer.py" \
		--steam --assemble-only "${SIZE_ARGS[@]}" "${STARTS_ARGS[@]}" --out-dir "$OUT_DIR"
fi

# Capture runs inside vv and sources ue_env.sh (sets ulimit -c 0 and warm writable DDC).
# shellcheck source=ue_env.sh
source "$HERE/ue_env.sh"
ue_library || exit 1

# Isolate Veloverse's rider profile via the shared ue_env.sh/ue_config.py helper so host
# preferences (fps counter, imperial units) never burn into Steam trailer frames.
TRAILER_PROFILE="$OUT_DIR/trailer_profile.json"
cat >"$TRAILER_PROFILE" <<JSON
{
	"ftp_w": 260,
	"weight_kg": 72,
	"bike_kg": 8,
	"theme": "Ember",
	"imperial": false,
	"set_up": true,
	"hud": true,
	"hud_scale": 100,
	"bike_computer": true,
	"graphs": false,
	"fps": false,
	"tune_graphics": false,
	"graphics_quality": 3,
	"upscaling": $UPSCALING,
	"difficulty": 50
}
JSON

export OC_TRAILER_OUT="$OUT_DIR"
if [[ $MODE == "retake" ]]; then
	exec timeout 1050 python3 -I "$REPO/scripts/build_trailer.py" --steam --shots "$SHOT_SUBSET" \
		--capture-only --encode-and-clean --min-free-gb 13 --profile "$TRAILER_PROFILE" \
		"${SIZE_ARGS[@]}" "${STARTS_ARGS[@]}" --out-dir "$OUT_DIR"
fi
exec timeout 1050 python3 -I "$REPO/scripts/build_trailer.py" --steam --batch "$MODE" \
	--skip-existing --encode-and-clean --min-free-gb 13 --profile "$TRAILER_PROFILE" \
	"${SIZE_ARGS[@]}" "${STARTS_ARGS[@]}" --out-dir "$OUT_DIR"
