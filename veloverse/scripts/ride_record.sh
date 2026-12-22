#!/usr/bin/env bash
# Records an unattended ride's sound: ride_test.sh with the game's audio written to disk, then the
# ride cut out as CLIP.wav and checked for gaps. Exits 1 when the clip has them.
# Usage: scripts/ride_record.sh CLIP.wav [ride_test.sh's WATTS SHOTS START_METRES ARGS...]
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
[[ ${1:-} == *.wav ]] || {
	echo "usage: ride_record.sh CLIP.wav [ride_test.sh arguments]" >&2
	exit 2
}
# The game runs from another folder.
clip=$(realpath -m -- "$1") || exit 1
shift
mkdir -p "$(dirname -- "$clip")" || exit 1
raw=${clip%.wav}.pcm
rm -f -- "$raw" "$clip"
# About 1.4 MB a second, from boot on: not kept.
trap 'rm -f -- "$raw"' EXIT
# The first stops Unreal forcing SDL's dummy driver; the file is written in real time.
SDL_AUDIODRIVER=disk SDL_AUDIO_DRIVER=disk SDL_AUDIO_DISK_OUTPUT_FILE=$raw \
	bash "$here/ride_test.sh" "$@"
status=$?
[ -s "$raw" ] || {
	echo "ride_record: the game recorded no sound" >&2
	exit 1
}
python3 "$here/audio_gaps.py" "$raw" --out "$clip" || exit 1
exit "$status"
