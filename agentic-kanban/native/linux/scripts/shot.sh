#!/usr/bin/env bash
# Screenshot the native INSIGHTS tab under Xvfb and report pixel/OCR metrics.
#
# Usage: native/linux/scripts/shot.sh --server http://127.0.0.1:7474 [--out DIR]
#
# It enters a nix-shell with Xvfb, ImageMagick, xdotool and tesseract, builds
# the debug binary, launches it at 1440x900, clicks INSIGHTS, captures the top
# and scrolled-bottom views, then prints:
#   - whole-page lit share (pixels > 20% gray)
#   - per-45px band lit shares and the worst dead band
#   - an OCR text dump of both views

set -euo pipefail

if [[ ${KANBAN_SHOT_IN_SHELL:-} != "1" ]]; then
	quoted=""
	for arg in "$0" "$@"; do
		quoted+="$(printf '%q ' "$arg")"
	done
	exec env KANBAN_SHOT_IN_SHELL=1 \
		nix-shell -p xvfb imagemagick xdotool tesseract --run "exec $quoted"
fi

SERVER=""
OUT_DIR=""
while [[ $# -gt 0 ]]; do
	case "$1" in
	--server)
		SERVER="${2:-}"
		shift 2
		;;
	--server=*)
		SERVER="${1#--server=}"
		shift
		;;
	--out)
		OUT_DIR="${2:-}"
		shift 2
		;;
	--out=*)
		OUT_DIR="${1#--out=}"
		shift
		;;
	-*)
		echo "unknown option: $1" >&2
		exit 2
		;;
	*)
		if [[ -z $SERVER ]]; then
			SERVER="$1"
		else
			echo "unexpected argument: $1" >&2
			exit 2
		fi
		shift
		;;
	esac
done

if [[ -z $SERVER ]]; then
	echo "usage: $0 --server <url> [--out <dir>]" >&2
	exit 2
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
LINUX_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
if [[ -z $OUT_DIR ]]; then
	OUT_DIR="$(mktemp -d "${TMPDIR:-/tmp}/insights-shot.XXXXXX")"
fi
mkdir -p "$OUT_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd)"

DISPLAY_NUM="${KANBAN_SHOT_DISPLAY:-:99}"
export DISPLAY="$DISPLAY_NUM"

echo "==> building debug native binary"
(cd "$LINUX_DIR" && nix develop . -c cargo build)
BIN="$LINUX_DIR/target/debug/agentic-kanban-native"

LOG="$OUT_DIR/app.log"
XVFB_LOG="$OUT_DIR/xvfb.log"
rm -f "$OUT_DIR/top.png" "$OUT_DIR/bottom.png" "$OUT_DIR/ocr.txt"

cleanup() {
	if [[ -n ${APP_PID:-} ]]; then
		kill -- "-$APP_PID" 2>/dev/null || kill "$APP_PID" 2>/dev/null || true
	fi
	if [[ -n ${XVFB_PID:-} ]]; then
		kill "$XVFB_PID" 2>/dev/null || true
	fi
}
trap cleanup EXIT

echo "==> starting Xvfb $DISPLAY_NUM at 1440x900"
Xvfb "$DISPLAY_NUM" -screen 0 1440x900x24 -nolisten tcp >"$XVFB_LOG" 2>&1 &
XVFB_PID=$!
for _ in $(seq 1 50); do
	if xdotool getdisplaygeometry >/dev/null 2>&1; then
		break
	fi
	sleep 0.1
done
xdotool getdisplaygeometry

echo "==> launching native client against $SERVER"
(
	cd "$LINUX_DIR"
	exec setsid nix develop . --command "$BIN" --server "$SERVER" --non-unique
) >"$LOG" 2>&1 &
APP_PID=$!

# Wait for the app window to map.
for _ in $(seq 1 100); do
	if xdotool search --onlyvisible --name "Agentic Kanban" >/dev/null 2>&1; then
		break
	fi
	sleep 0.2
done
if ! xdotool search --onlyvisible --name "Agentic Kanban" >/dev/null 2>&1; then
	echo "native window did not appear; app log:" >&2
	cat "$LOG" >&2
	exit 1
fi

# Give the initial API fetches and board render time to settle.
sleep 4

echo "==> clicking INSIGHTS tab"
xdotool mousemove 287 18 click 1
sleep 4

img_tool() {
	if command -v magick >/dev/null 2>&1; then
		if [[ $1 == "import" ]]; then
			printf '%s\n' "magick import"
		else
			command -v magick
		fi
	else
		command -v "$1"
	fi
}
CONVERT="$(img_tool convert)"
IMPORT="$(img_tool import)"

echo "==> capturing top view"
if [[ $IMPORT == "magick import" ]]; then
	magick import -display "$DISPLAY_NUM" -window root "$OUT_DIR/top.png"
else
	"$IMPORT" -display "$DISPLAY_NUM" -window root "$OUT_DIR/top.png"
fi

echo "==> scrolling to bottom and capturing"
xdotool mousemove 720 500
for _ in $(seq 1 40); do
	xdotool click 5
done
sleep 1
if [[ $IMPORT == "magick import" ]]; then
	magick import -display "$DISPLAY_NUM" -window root "$OUT_DIR/bottom.png"
else
	"$IMPORT" -display "$DISPLAY_NUM" -window root "$OUT_DIR/bottom.png"
fi

run_convert() {
	if [[ $CONVERT == *" magick"* ]]; then
		magick "$@"
	else
		"$CONVERT" "$@"
	fi
}

lit_share() {
	local image="$1"
	run_convert "$image" -colorspace gray -threshold 20% -format '%[fx:100*mean]' info:
}

echo
echo "=== lit-share metrics (gray > 20%) ==="
for view in top bottom; do
	image="$OUT_DIR/$view.png"
	whole="$(lit_share "$image")"
	worst_pct="999"
	worst_band=""
	bands_file="$OUT_DIR/${view}-bands.txt"
	: >"$bands_file"
	for y in $(seq 0 45 855); do
		band_pct="$(run_convert "$image" -crop "1440x45+0+${y}" +repage -colorspace gray -threshold 20% -format '%[fx:100*mean]' info:)"
		printf 'y=%3d-%3d %7.4f%%\n' "$y" "$((y + 45))" "$band_pct" | tee -a "$bands_file"
		if awk -v a="$band_pct" -v b="$worst_pct" 'BEGIN { exit !(a < b) }'; then
			worst_pct="$band_pct"
			worst_band="y=$y-$((y + 45))"
		fi
	done
	printf 'VIEW %s whole-page lit share: %.4f%%\n' "$view" "$whole"
	printf 'VIEW %s worst 45px band: %s at %.4f%%\n' "$view" "$worst_band" "$worst_pct"
done

echo
echo "=== OCR (top) ==="
run_convert "$OUT_DIR/top.png" -resize 200% "$OUT_DIR/top-ocr.png"
tesseract "$OUT_DIR/top-ocr.png" stdout --psm 6 2>/dev/null | tee "$OUT_DIR/ocr.txt"
echo
echo "=== OCR (bottom) ==="
run_convert "$OUT_DIR/bottom.png" -resize 200% "$OUT_DIR/bottom-ocr.png"
tesseract "$OUT_DIR/bottom-ocr.png" stdout --psm 6 2>/dev/null | tee -a "$OUT_DIR/ocr.txt"

echo
echo "artifacts: $OUT_DIR"
