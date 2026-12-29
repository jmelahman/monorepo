#!/usr/bin/env bash
# Builds and runs the engine-free tests of the ride's C++ (physics) with the system compiler,
# then the shell tests (*_test.sh). Usage: tests/run.sh [cpp|scripts|shell]
set -eu
case "$#:${1-}" in
0:) groups=(cpp scripts) ;;
1:cpp) groups=(cpp) ;;
1:scripts | 1:shell) groups=(scripts) ;;
*)
	echo "Usage: $0 [cpp|scripts|shell]" >&2
	exit 2
	;;
esac
ulimit -c 0
here=$(cd "$(dirname "$0")" && pwd)
out=$(mktemp -d)
group=
started=0
finish() {
	local status=$?
	[ -z "$group" ] || echo "== $group: $((SECONDS - started))s (exit $status)"
	rm -rf "$out"
}
trap finish EXIT
cpp() {
	# Opt in to ASan/UBSan on the chart evaluator, index, builder and file tests.
	for test in "$here"/*_test.cpp; do
		flags=()
		if [[ ${OC_CHART_SANITIZERS:-0} == 1 && ${test##*/} == custom_chart*_test.cpp ]]; then
			flags=(-g "-fsanitize=address,undefined" -fno-omit-frame-pointer -fno-sanitize-recover=all)
		fi
		echo "== $(basename "$test")"
		${CXX:-g++} -std=c++20 -Wall -Wextra -Werror "${flags[@]}" -I"$here/../Veloverse/Source/Veloverse/Public" \
			"$test" -o "$out/test"
		"$out/test"
	done
}
scripts() {
	for test in "$here"/*_test.sh; do
		echo "== $(basename "$test")"
		bash "$test"
	done
}
for group in "${groups[@]}"; do
	echo "== $group"
	started=$SECONDS
	"$group"
	echo "== $group: $((SECONDS - started))s"
	group=
done
