#!/usr/bin/env bash
# Perf regression check for the hot API handlers.
#
#   scripts/perf/check.sh            # check against perf/budgets.json
#   scripts/perf/check.sh --update   # rewrite perf/budgets.json and perf/baseline.txt
#
# Runs BenchmarkHotHandlers (internal/api/bench_test.go) over the
# internal/perffixture boards at sizes S/M/L, then:
#   - fails if any benchmark goes over its allocs/op, queries/op (SQL
#     statements) or opens/op (files opened) ceiling in perf/budgets.json;
#   - warns, without failing, on ns/op regressions benchstat finds against
#     perf/baseline.txt. Timing depends on the machine, so treat a warning as
#     a prompt to rerun on yours with the baseline regenerated from master.
#
# Env: PERF_COUNT (default 4) and PERF_BENCHTIME (default 50ms) tune the run;
# BENCHSTAT names a benchstat binary (else benchstat on PATH, else a pinned
# `go run`; if that can't download, the timing check is skipped).
set -euo pipefail

cd "$(dirname "$0")/../.."

update=false
case "${1:-}" in
"") ;;
--update) update=true ;;
*)
	echo "usage: $0 [--update]" >&2
	exit 2
	;;
esac

# The fixture sets its own HOME and config; a developer's KANBAN_* would
# point the handlers at a real server's state.
while IFS= read -r v; do unset "$v"; done < <(env | sed -n 's/^\(KANBAN_[A-Za-z0-9_]*\)=.*/\1/p')

benchstat_pkg=golang.org/x/perf/cmd/benchstat@v0.0.0-20261117185222-4febdb082b2c
count=${PERF_COUNT:-4}
benchtime=${PERF_BENCHTIME:-50ms}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

echo "perf: running BenchmarkHotHandlers (count=$count, benchtime=$benchtime)" >&2
# allocs/op grows with the length of the fixture's paths, so pin where it is
# built: a nested `nix develop` TMPDIR alone puts size S over budget. Go's
# TempDir prefers GOTMPDIR. See REGRESSIONS.md: "Perf allocs/op depend on TMPDIR".
if ! TMPDIR=/tmp GOTMPDIR='' go test -run '^$' -bench '^BenchmarkHotHandlers$' -benchtime="$benchtime" -count="$count" \
	./internal/api/ >"$tmp/bench.txt" 2>"$tmp/stderr"; then
	cat "$tmp/bench.txt" "$tmp/stderr" >&2
	echo "perf: benchmarks failed" >&2
	exit 1
fi

if $update; then
	go run ./internal/perftest/perfbudget update -budgets perf/budgets.json -results "$tmp/bench.txt"
	grep -E '^(goos|goarch|pkg|cpu|Benchmark)' "$tmp/bench.txt" >perf/baseline.txt
	echo "perf: wrote perf/budgets.json and perf/baseline.txt" >&2
	exit 0
fi

status=0
go run ./internal/perftest/perfbudget check -budgets perf/budgets.json -results "$tmp/bench.txt" || status=$?

# ns/op: advisory only.
if [[ -n ${BENCHSTAT:-} ]]; then
	benchstat=("$BENCHSTAT")
elif command -v benchstat >/dev/null; then
	benchstat=(benchstat)
else
	benchstat=(go run "$benchstat_pkg")
fi
if "${benchstat[@]}" -filter '.unit:sec/op' perf/baseline.txt "$tmp/bench.txt" >"$tmp/stat.txt" 2>"$tmp/stat.err"; then
	# benchstat prints a percentage only for a significant change.
	if grep -vE '^geomean' "$tmp/stat.txt" | grep -E '\+[0-9.]+%' >"$tmp/slower.txt"; then
		echo "perf: WARNING: ns/op slower than perf/baseline.txt (advisory, not a failure):" >&2
		cat "$tmp/slower.txt" >&2
	else
		echo "perf: ns/op: no significant slowdown against perf/baseline.txt" >&2
	fi
else
	echo "perf: ns/op check skipped: benchstat unavailable ($(head -n1 "$tmp/stat.err"))" >&2
fi

if [[ $status -ne 0 ]]; then
	echo "perf: FAIL: over budget. If the change is intended, run $0 --update and commit perf/." >&2
fi
exit "$status"
