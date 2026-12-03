#!/usr/bin/env bash
# A second opinion on stills from Gemini (the `agy` CLI), for the look review: it reads only the
# images given, in plan mode (no edits, no shell), and writes its answer to OUT.
#   gemini_review.sh OUT "WHAT THE IMAGES ARE" IMAGE...
#   gemini_review.sh --ask OUT "QUESTION" [FILE...]   any question, over copies of any files
# The question list is AGENTS.md's "Judging the look". Its verdict is a second opinion beside our
# own crop review, never the decision. GEMINI_MODEL picks a model (`agy models`), GEMINI_TIMEOUT
# the limit in seconds (default 300). About 40 s for one stack (23 Nov).
# A look review also sends GEMINI_REFS (default: a modded-Skyrim still and a real mountain road
# photo from /workspace/ue/ref/climb; empty sends none), and grades the stills against them: its
# v193 reviews passed shots that only had nothing broken (30 Nov).
set -euo pipefail
ask=0
if [ "${1:-}" = --ask ]; then
	ask=1
	shift
fi
[ $# -ge $((3 - ask)) ] || {
	sed -n 2,8p "$0"
	exit 2
}
out=$1 what=$2
shift 2
AGY=${AGY:-/root/.local/bin/agy}
limit=${GEMINI_TIMEOUT:-300}
# Only copies of the images are in the agent's workspace.
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
names=()
for img in "$@"; do
	name=$(basename "$img" | tr ' ' '_')
	# Two versions of one view share a basename (hub_stills_v216/x.png, hub_stills_v217/x.png):
	# name the later by its folder too, or its copy overwrites the first.
	[ -e "$dir/$name" ] && name="$(basename "$(dirname "$img")" | tr ' ' '_')_$name"
	cp "$img" "$dir/$name"
	names+=("$dir/$name")
done
refs=()
if [ $ask = 0 ]; then
	ref=/workspace/ue/ref/climb
	for img in ${GEMINI_REFS-$ref/style_meadow_peak.jpg $ref/beech_road.jpg}; do
		[ -f "$img" ] || continue
		cp "$img" "$dir/REF_$(basename "$img")"
		refs+=("$dir/REF_$(basename "$img")")
	done
fi
prompt="You are the QA sign-off for a lifelike open-world cycling game in Unreal Engine 5. The
bar is a AAA environment: dense, lived-in, lit and composed like the best open-world games. The
target look is vibrant yet realistic: rich green grass with small flowers, warm brown dirt, deep
shadows, knee-high dense grass that shows no ground, and real roads (clean edges, lines, verges).

The images to judge: ${names[*]}
What they are: $what
The references, the bar to judge against (not renders of this game): ${refs[*]:-none}

Judge each image absolutely, against the references, not against an earlier version: an
improvement that still looks like a game asset, a CAD model or a tech demo fails. A pass means a
player would accept it as a real place at a glance in the full-resolution crop. Most work in
progress should fail; passing a shot that a reader would call fake costs more than failing one.

For each image or labelled crop:
- Score it 1-10 against the references (7 or more is a pass; say what a 9 would need).
- List every fault you can see, worst first, each with where it is in the frame. Always name at
  least one, even in a pass. Check in particular:
  - ground showing through the grass, in a different colour; blades that sparkle or go black;
    patchy cover; anything neon or lime;
  - anything growing on the road or path; road edges, lines and verges that no real road has;
  - repeated or tiled textures, flat cards, floating or sunk objects, wrong scale, plastic or
    untextured surfaces, empty or unlived-in space;
  - light: flat or missing shadows, haze, clipped skies, colours no camera would record.
Then: which is best, and the single biggest remaining fault, located precisely in the frame.
End with this table, one row per image, for the next trial to read:
| image | score | pass/fail | primary fault, where in the frame | next change to try (a value or a direction) |
Be concrete and terse. Do not edit or create any files."
if [ $ask = 1 ]; then
	prompt="You are Gemini, a teammate on Veloverse, a lifelike open-world cycling game in Unreal
Engine 5 (C++ game code, Python generators and editor scripts). Answer as a senior colleague:
direct, concrete, ranked by importance, and say where you disagree. Read-only: do not edit or
create any files.

The files (copies): ${names[*]:-none}

$what"
fi
model=()
[ -n "${GEMINI_MODEL:-}" ] && model=(--model "$GEMINI_MODEL")
mkdir -p "$(dirname "$out")"
timeout $((limit + 30)) "$AGY" --mode plan --print-timeout "${limit}s" --add-dir "$dir" \
	"${model[@]}" --output-format json --print="$prompt" >"$dir/reply.json"
cp "$dir/reply.json" "$out.json"
python3 -I - "$out.json" "$out" <<'PY'
import json
import sys

r = json.load(open(sys.argv[1]))
status = r.get("status")
if status != "SUCCESS":
    sys.exit("gemini: " + str(status))
open(sys.argv[2], "w").write(r["response"])
print("gemini review in %s (%.0f s)" % (sys.argv[2], r.get("duration_seconds", 0)))
PY
