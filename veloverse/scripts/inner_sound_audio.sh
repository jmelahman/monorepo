#!/usr/bin/env bash
# Single source of truth for Inner Sound's loose audio files (sound field + recordings).
# Reads MapDef.h (inner_sound's SoundField) and InnerSoundAudio.h (Loops and CallNames).
set -eu

repo=$(cd -- "$(dirname -- "$(readlink -f "${BASH_SOURCE[0]}")")/.." && pwd -P)
default_mapdef=$repo/Veloverse/Source/Veloverse/Public/MapDef.h
default_header=$repo/Veloverse/Source/Veloverse/Public/InnerSoundAudio.h

usage() {
	echo "usage: $0 field [MAP_DEF_H] | recordings [INNER_SOUND_AUDIO_H] | files [MAP_DEF_H] [INNER_SOUND_AUDIO_H] | check-project PROJECT | check-package PKG_CONTENT SRC_CONTENT TAR_LIST [MAP_DEF_H] [INNER_SOUND_AUDIO_H]" >&2
	exit 2
}

list_field() {
	local mapdef=$1 field
	[ -f "$mapdef" ] || {
		echo "inner_sound_audio: missing $mapdef" >&2
		exit 1
	}
	field=$(awk '
		/"inner_sound",/ { in_entry = 1; next }
		in_entry && /^[[:space:]]*\},?[[:space:]]*$/ { exit }
		in_entry && /"[^"]+\.bin"/ {
			line = $0
			sub(/^[^"]*"/, "", line)
			sub(/".*$/, "", line)
			print line
			found = 1
			exit
		}
		END { if (!found) exit 1 }
	' "$mapdef") || {
		echo "inner_sound_audio: could not find inner_sound SoundField in $mapdef" >&2
		exit 1
	}
	[ -n "$field" ] || {
		echo "inner_sound_audio: empty SoundField in $mapdef" >&2
		exit 1
	}
	printf '%s\n' "$field"
}

list_recordings() {
	local header=$1
	[ -f "$header" ] || {
		echo "inner_sound_audio: missing $header" >&2
		exit 1
	}
	awk '
		/Loops\{\{/ { in_loops = 1; sub(/^.*Loops\{\{/, ""); }
		in_loops {
			end_loops = index($0, "}};")
			chunk = end_loops ? substr($0, 1, end_loops - 1) : $0
			rest = chunk
			while (match(rest, /\{"[A-Za-z0-9_]+"/)) {
				tok = substr(rest, RSTART + 2, RLENGTH - 3)
				rest = substr(rest, RSTART + RLENGTH)
				if (seen[tok]++) {
					print "inner_sound_audio: duplicate recording name: " tok > "/dev/stderr"
					bad = 1
					exit 1
				}
				print tok ".wav"
				loops++
			}
			if (end_loops) in_loops = 0
			next
		}
		/CallNames\{/ { in_calls = 1; sub(/^.*CallNames\{/, ""); }
		in_calls {
			end_calls = index($0, "};")
			chunk = end_calls ? substr($0, 1, end_calls - 1) : $0
			rest = chunk
			while (match(rest, /"[A-Za-z0-9_]+"/)) {
				tok = substr(rest, RSTART + 1, RLENGTH - 2)
				rest = substr(rest, RSTART + RLENGTH)
				if (seen[tok]++) {
					print "inner_sound_audio: duplicate recording name: " tok > "/dev/stderr"
					bad = 1
					exit 1
				}
				print tok ".wav"
				calls++
			}
			if (end_calls) in_calls = 0
			next
		}
		END {
			if (bad) exit 1
			if (loops == 0 || calls == 0) {
				print "inner_sound_audio: expected non-empty Loops and CallNames (got " loops " loops, " calls " calls)" > "/dev/stderr"
				exit 1
			}
		}
	' "$header"
}

list_files() {
	local mapdef=$1 header=$2 field dir rec
	field=$(list_field "$mapdef")
	dir=${field%/*}
	printf '%s\n' "$field"
	while IFS= read -r rec; do
		[ -n "$rec" ] || continue
		printf '%s/%s\n' "$dir" "$rec"
	done < <(list_recordings "$header")
}

mode=${1-}
[ -n "$mode" ] || usage
shift

case "$mode" in
field)
	[ "$#" -le 1 ] || usage
	list_field "${1:-$default_mapdef}"
	;;
recordings)
	[ "$#" -le 1 ] || usage
	list_recordings "${1:-$default_header}"
	;;
files)
	[ "$#" -le 2 ] || usage
	list_files "${1:-$default_mapdef}" "${2:-$default_header}"
	;;
check-project)
	[ "$#" -eq 1 ] || usage
	proj=$1
	if [ -f "$proj/Source/Veloverse/Public/MapDef.h" ] && [ -f "$proj/Source/Veloverse/Public/InnerSoundAudio.h" ]; then
		mapdef=$proj/Source/Veloverse/Public/MapDef.h
		header=$proj/Source/Veloverse/Public/InnerSoundAudio.h
	else
		mapdef=$default_mapdef
		header=$default_header
	fi
	files=$(list_files "$mapdef" "$header")
	while IFS= read -r rel; do
		[ -n "$rel" ] || continue
		req="$proj/Content/$rel"
		[ -f "$req" ] || {
			echo "OC_PKG_INNER_SOUND=1: missing required file $req" >&2
			exit 1
		}
	done <<<"$files"
	;;
check-package)
	[ "$#" -ge 3 ] && [ "$#" -le 5 ] || usage
	pkg_content=$1 src_content=$2 tar_list=$3
	mapdef=${4:-$default_mapdef}
	header=${5:-$default_header}
	files=$(list_files "$mapdef" "$header")
	while IFS= read -r rel; do
		[ -n "$rel" ] || continue
		cmp -s "$pkg_content/$rel" "$src_content/$rel" || {
			echo "Content/$rel missing or different" >&2
			exit 1
		}
		grep -q "Content/${rel//./\\.}\$" "$tar_list" || {
			echo "Content/$rel not in the tarball" >&2
			exit 1
		}
	done <<<"$files"
	;;
*)
	usage
	;;
esac
