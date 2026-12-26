#!/usr/bin/env bash
# Checks that FRideProfile::Kit starts every RiderKit.h part at -1 (not picked), however many parts
# enum EPart declares. No Unreal. Run by tests/run.sh.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
pub=$here/../Veloverse/Source/Veloverse/Public
rider_kit=$pub/RiderKit.h
ride_record=$pub/RideRecord.h
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT

fail() {
	echo "FAIL: rider_kit_test: $*" >&2
	exit 1
}

# Count enumerators in enum EPart before Parts.
parts=$(awk '
	/enum EPart/ { in_enum = 1; next }
	in_enum && /Parts[[:space:]]*,/ { print count; exit }
	in_enum && /^[[:space:]]*[A-Za-z_][A-Za-z0-9_]*[[:space:]]*(,|=)/ { count++ }
' "$rider_kit")
[ -n "$parts" ] && [ "$parts" -gt 0 ] || fail "could not count EPart entries in RiderKit.h"

kit_line=$(grep -E '^[[:space:]]*int32 Kit\[Veloverse::Kit::Parts\]' "$ride_record" || true)
[ -n "$kit_line" ] || fail "FRideProfile::Kit declaration not found in RideRecord.h"

# If Kit uses a brace initializer with values, every part must be explicitly -1.
if printf '%s\n' "$kit_line" | grep -qE '=\{|=[[:space:]]*\{[[:space:]]*[^[:space:]}]'; then
	init=$(printf '%s\n' "$kit_line" | sed -n 's/.*{\([^}]*\)}.*/\1/p')
	count=$(printf '%s\n' "$init" | awk -F, '{
		n = 0
		for (i = 1; i <= NF; i++) {
			gsub(/^[[:space:]]+|[[:space:]]+$/, "", $i)
			if ($i != "") {
				if ($i != "-1") exit 2
				n++
			}
		}
		print n
	}') || fail "Kit initializer contains a non -1 value: $kit_line"
	[ "$count" = "$parts" ] || fail "Kit initializer has $count entries for $parts parts: $kit_line"
fi

# Extract FRideProfile()'s body and compile it against both Parts and Parts + 1.
ctor=$(awk '
	/^[[:space:]]*FRideProfile\(\)[[:space:]]*$/ { in_ctor = 1 }
	in_ctor { print; depth += gsub(/\{/, "{"); depth -= gsub(/\}/, "}"); if (depth == 0 && /}/) exit }
' "$ride_record")
[ -n "$ctor" ] || fail "expected FRideProfile() default constructor initializing Kit"

for n in "$parts" $((parts + 1)); do
	cat >"$out/test.cpp" <<EOF
#include <cstdint>
#include <cstdio>
using int32 = std::int32_t;
namespace Veloverse::Kit { constexpr int32 Parts = $n; }
struct FRideProfile {
	$kit_line
	$ctor
};
int main() {
	FRideProfile p;
	FRideProfile v{};
	for (int32 i = 0; i < Veloverse::Kit::Parts; ++i) {
		if (p.Kit[i] != -1 || v.Kit[i] != -1) {
			std::printf("FAIL part %d (p=%d, v=%d)\\n", i, p.Kit[i], v.Kit[i]);
			return 1;
		}
	}
	return 0;
}
EOF
	${CXX:-g++} -std=c++20 -Wall -Wextra -Werror "$out/test.cpp" -o "$out/test"
	"$out/test"
done
echo "ok   all $parts kit parts (and +1) start at -1"
