#!/usr/bin/env bash
# A second opinion / QA signoff from Claude (the `claude` CLI), read-only: it reads only the
# images or files given, in plan mode (no edits, no shell), and writes its answer to OUT.
#   claude_review.sh OUT "WHAT THE IMAGES ARE" IMAGE...
#   claude_review.sh --ask OUT "QUESTION" [FILE...]   any question, over copies of any files
# Mirrors scripts/gemini_review.sh so Gemini and Claude work as teammates on Veloverse.
set -euo pipefail
ask=0
if [ "${1:-}" = --ask ]; then
	ask=1
	shift
fi
[ $# -ge $((3 - ask)) ] || {
	sed -n 2,6p "$0"
	exit 2
}
out=$1 what=$2
shift 2
CLAUDE=${CLAUDE:-$(command -v claude || echo /usr/local/bin/claude)}
limit=${CLAUDE_TIMEOUT:-300}
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
names=()
for img in "$@"; do
	name=$(basename "$img" | tr ' ' '_')
	[ -e "$dir/$name" ] && name="$(basename "$(dirname "$img")" | tr ' ' '_')_$name"
	cp "$img" "$dir/$name"
	names+=("$dir/$name")
done
refs=()
if [ $ask = 0 ]; then
	ref=/workspace/ue/ref/climb
	for img in ${CLAUDE_REFS-$ref/style_meadow_peak.jpg $ref/beech_road.jpg}; do
		[ -f "$img" ] || continue
		cp "$img" "$dir/REF_$(basename "$img")"
		refs+=("$dir/REF_$(basename "$img")")
	done
fi
prompt="You are Claude, the QA sign-off teammate for Veloverse, a lifelike open-world cycling game
in Unreal Engine 5. The bar is a AAA environment: dense, lived-in, lit and composed like the best
open-world games. The target look is vibrant yet realistic: rich green grass with small flowers,
warm brown dirt, deep shadows (readable, not crushed black), knee-high dense grass that shows no
ground, and real roads (clean edges, lines, verges).

Read and inspect these images: ${names[*]}
What they are: $what
The references, the bar to judge against (not renders of this game): ${refs[*]:-none}

Judge each image absolutely against the AAA bar and references, not merely against an earlier
version. A pass means a player would accept it as a real place at a glance in the full-resolution
crop. Most work in progress should fail; passing a shot that looks fake costs more than failing.

For each image:
- Score it 1-10 (7 or more is a pass; say what a 9 would need).
- List every fault you can see, worst first, with where it is in the frame. Always name at least
  one, even in a pass.
Then: which is best, and the single biggest remaining fault, located precisely in the frame.
End with this table, one row per image:
| image | score | pass/fail | primary fault, where in the frame | next change to try (a value or a direction) |
Be concrete and terse. Do not edit or create any files."
if [ $ask = 1 ]; then
	prompt="You are Claude, a teammate on Veloverse, a lifelike open-world cycling game in Unreal
Engine 5 (C++ game code, Python generators and editor scripts). Answer as a senior colleague:
direct, concrete, ranked by importance, and say where you disagree. Read-only: do not edit or
create any files.

The files (copies) to read: ${names[*]:-none}

$what"
fi
model=()
[ -n "${CLAUDE_MODEL:-}" ] && model=(--model "$CLAUDE_MODEL")
mkdir -p "$(dirname "$out")"
timeout "$limit" "$CLAUDE" -p --permission-mode plan --allowedTools Read --add-dir "$dir" \
	${model[@]+"${model[@]}"} -- "$prompt" >"$out"
echo "claude review in $out"
