#!/usr/bin/env bash
# Capture (resumable ~15 min batches) or assemble the v1.1 Steam gameplay trailer.
#
# Usage:
#   bash scripts/capture_steam_trailer.sh [--dry-run] <1|2|3|4|cut>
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
TICKET="a-new-gameplay-trailer-shows-the-game-as-it-looks-now"
DEFAULT_OUT="$HOME/.cache/veloverse/scratch/$TICKET/trailer"

DRY_RUN=0
if [[ ${1:-} == "--dry-run" ]]; then
	DRY_RUN=1
	shift
fi

MODE="${1:-}"
case "$MODE" in
1 | 2 | 3 | 4 | cut) ;;
*)
	echo "usage: $0 [--dry-run] <1|2|3|4|cut>" >&2
	exit 2
	;;
esac

OUT_DIR="${OC_TRAILER_OUT:-$DEFAULT_OUT}"
mkdir -p "$OUT_DIR"
touch "$(dirname "$OUT_DIR")/.keep"

if [[ $DRY_RUN == "1" ]]; then
	if [[ $MODE == "cut" ]]; then
		exec python3 "$REPO/scripts/build_trailer.py" --steam --assemble-only --dry-run \
			--out-dir "$OUT_DIR"
	fi
	exec python3 "$REPO/scripts/build_trailer.py" --steam --batch "$MODE" --skip-existing --dry-run \
		--out-dir "$OUT_DIR"
fi

if [[ $MODE == "cut" ]]; then
	# Assembly uses numpy/scipy/Pillow (nix develop) plus ffmpeg (PATH, FFMPEG, or vv).
	FF="${FFMPEG:-$(command -v ffmpeg || true)}"
	if [[ -z $FF ]] && command -v nix >/dev/null 2>&1; then
		FF="$(nix run --offline "$REPO#vv" -- which ffmpeg 2>/dev/null || true)"
	fi
	if [[ -n $FF ]]; then
		exec timeout 600 nix develop "$REPO" -c python3 "$REPO/scripts/build_trailer.py" \
			--steam --assemble-only --out-dir "$OUT_DIR" --ffmpeg "$FF"
	fi
	exec timeout 600 nix develop "$REPO" -c python3 "$REPO/scripts/build_trailer.py" \
		--steam --assemble-only --out-dir "$OUT_DIR"
fi

# Capture runs inside vv and sources ue_env.sh (sets ulimit -c 0 and warm writable DDC).
# shellcheck source=ue_env.sh
source "$HERE/ue_env.sh"

export OC_TRAILER_OUT="$OUT_DIR"
exec timeout 900 python3 -I "$REPO/scripts/build_trailer.py" --steam --batch "$MODE" \
	--skip-existing --out-dir "$OUT_DIR"
