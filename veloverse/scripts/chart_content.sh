#!/usr/bin/env bash
# Copy checkout chart data into a live or frozen project, or check a staged package.
set -eu
if [ "$#" -lt 3 ]; then
	echo "usage: $0 copy SOURCE_CHARTS TARGET_CHARTS | check SOURCE_CHARTS TARGET_CHARTS [TAR_LIST PROJECT_PREFIX]" >&2
	exit 2
fi
mode=$1 source=$2 target=$3
case $mode in copy) install -d -- "$target" ;; check) ;; *) exit 2 ;; esac
for file in "$source"/*.chart.json; do
	name=${file##*/}
	[ -f "$file" ] || {
		echo "no checkout charts in $source" >&2
		exit 1
	}
	if [ "$mode" = copy ]; then
		if ! cmp -s -- "$file" "$target/$name"; then
			# Never write through a snapshot hard link.
			tmp=$(mktemp -- "$target/.chart.XXXXXX")
			trap 'rm -f -- "$tmp"' EXIT
			install -m 644 -- "$file" "$tmp"
			mv -fT -- "$tmp" "$target/$name"
			trap - EXIT
		fi
	else
		cmp -s -- "$file" "$target/$name" || {
			echo "chart $name missing or different in the package" >&2
			exit 1
		}
		if [ "$#" = 5 ] && ! grep -Fxq -- "$5/Veloverse/Content/Charts/$name" "$4"; then
			echo "chart $name missing from the archive" >&2
			exit 1
		fi
	fi
done
