#!/usr/bin/env bash
# The every-route goal matches a ride's title by substring (RideGoals.h: a ride that changed
# routes joins titles with ", then ", so a route counts when the ride's title contains it). That
# only works if no shipped route title contains another — a ride of one route must never count
# for two. The titles' one source is scripts/make_chain.py's GRAPH_ROUTES, which also feeds the
# routes the game loads.
set -eu
here=$(cd "$(dirname "$0")" && pwd)

mapfile -t titles < <(
	python3 - "$here/../scripts/make_chain.py" <<'EOF'
import re
import sys

src = open(sys.argv[1]).read()
block = re.search(r"^GRAPH_ROUTES = \[(.*?)^\]", src, re.S | re.M).group(1)
for key, title in re.findall(r'^\s{8}"([a-z0-9_]+)",\s*\n\s{8}"([^"]+)"', block, re.M):
    print(title)
EOF
)

if [ "${#titles[@]}" -lt 2 ]; then
	echo "FAIL no route titles found in scripts/make_chain.py"
	exit 1
fi

fail=0
for a in "${titles[@]}"; do
	for b in "${titles[@]}"; do
		if [ "$a" != "$b" ] && [[ $b == *"$a"* ]]; then
			echo "FAIL \"$b\" contains \"$a\""
			fail=1
		fi
	done
done
if [ "$fail" -eq 0 ]; then
	echo "ok  no route title contains another (${#titles[@]} titles)"
fi
exit $fail
