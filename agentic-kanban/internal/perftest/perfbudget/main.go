// Command perfbudget checks `go test -bench` output against perf/budgets.json,
// or rewrites the budgets from it. scripts/perf/check.sh runs it.
//
//	perfbudget check  -budgets perf/budgets.json -results bench.txt
//	perfbudget update -budgets perf/budgets.json -results bench.txt
//
// A budget is a ceiling per benchmark on allocs/op, queries/op (SQL
// statements) and opens/op (files opened). Results over a ceiling fail the
// check, as do benchmarks with no budget and budgets with no benchmark.
// With -count > 1 the worst sample is the one checked. update sets
// queries and opens to exactly what was measured, which is deterministic,
// and allocs to the measurement plus allocs_headroom, which absorbs the
// little run-to-run noise allocation counts have.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Budget is one benchmark's ceilings. A missing (nil) ceiling is not checked.
type Budget struct {
	Allocs  *float64 `json:"allocs,omitempty"`
	Queries *float64 `json:"queries,omitempty"`
	Opens   *float64 `json:"opens,omitempty"`
}

// File is perf/budgets.json.
type File struct {
	Comment        string            `json:"comment"`
	AllocsHeadroom float64           `json:"allocs_headroom"`
	Benchmarks     map[string]Budget `json:"benchmarks"`
}

// metric units the budgets cover, keyed by their go test unit.
var units = map[string]string{"allocs/op": "allocs", "queries/op": "queries", "opens/op": "opens"}

// procSuffix is the -GOMAXPROCS suffix go test appends to benchmark names.
var procSuffix = regexp.MustCompile(`-\d+$`)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: perfbudget check|update -budgets FILE -results FILE")
		os.Exit(2)
	}
	cmd := os.Args[1]
	fl := flag.NewFlagSet(cmd, flag.ExitOnError)
	budgetsPath := fl.String("budgets", "perf/budgets.json", "budgets file")
	resultsPath := fl.String("results", "", "go test -bench output")
	_ = fl.Parse(os.Args[2:])

	results, err := readResults(*resultsPath)
	if err == nil && len(results) == 0 {
		err = errors.New("no benchmark results found")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "perfbudget:", err)
		os.Exit(2)
	}
	switch cmd {
	case "check":
		f, err := readBudgets(*budgetsPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "perfbudget:", err)
			os.Exit(2)
		}
		if !check(os.Stdout, f, results) {
			os.Exit(1)
		}
	case "update":
		if err := update(*budgetsPath, results); err != nil {
			fmt.Fprintln(os.Stderr, "perfbudget:", err)
			os.Exit(2)
		}
	default:
		fmt.Fprintf(os.Stderr, "perfbudget: unknown command %q\n", cmd)
		os.Exit(2)
	}
}

// readResults returns each benchmark's worst value per budgeted metric,
// keyed by its name below the top-level benchmark ("S/inbox").
func readResults(path string) (map[string]map[string]float64, error) {
	var r io.Reader = os.Stdin
	if path != "" && path != "-" {
		fh, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer func() { _ = fh.Close() }()
		r = fh
	}
	out := map[string]map[string]float64{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 4 || !strings.HasPrefix(fields[0], "Benchmark") {
			continue
		}
		name := procSuffix.ReplaceAllString(fields[0], "")
		if _, sub, ok := strings.Cut(name, "/"); ok {
			name = sub
		}
		// fields[1] is the iteration count; then value/unit pairs.
		for i := 2; i+1 < len(fields); i += 2 {
			key, ok := units[fields[i+1]]
			if !ok {
				continue
			}
			v, err := strconv.ParseFloat(fields[i], 64)
			if err != nil {
				return nil, fmt.Errorf("%s: bad %s value %q", name, fields[i+1], fields[i])
			}
			if out[name] == nil {
				out[name] = map[string]float64{}
			}
			if prev, seen := out[name][key]; !seen || v > prev {
				out[name][key] = v
			}
		}
	}
	return out, sc.Err()
}

func readBudgets(path string) (File, error) {
	var f File
	data, err := os.ReadFile(path)
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return f, fmt.Errorf("%s: %w", path, err)
	}
	return f, nil
}

func ceilings(b Budget) map[string]*float64 {
	return map[string]*float64{"allocs": b.Allocs, "queries": b.Queries, "opens": b.Opens}
}

// check prints one line per benchmark and reports whether all are in budget.
func check(w io.Writer, f File, results map[string]map[string]float64) bool {
	ok := true
	names := make([]string, 0, len(results))
	for name := range results {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		got := results[name]
		b, has := f.Benchmarks[name]
		if !has {
			fmt.Fprintf(w, "FAIL %-28s no budget in perf/budgets.json (run scripts/perf/check.sh --update)\n", name)
			ok = false
			continue
		}
		var over, parts []string
		for _, key := range []string{"allocs", "queries", "opens"} {
			v, measured := got[key]
			limit := ceilings(b)[key]
			if !measured || limit == nil {
				continue
			}
			parts = append(parts, fmt.Sprintf("%s %g/%g", key, v, *limit))
			if v > *limit {
				over = append(over, fmt.Sprintf("%s %g > %g", key, v, *limit))
			}
		}
		if len(over) > 0 {
			fmt.Fprintf(w, "FAIL %-28s %s\n", name, strings.Join(over, ", "))
			ok = false
			continue
		}
		fmt.Fprintf(w, "ok   %-28s %s\n", name, strings.Join(parts, "  "))
	}
	for name := range f.Benchmarks {
		if _, ran := results[name]; !ran {
			fmt.Fprintf(w, "FAIL %-28s budgeted but not run (stale budget?)\n", name)
			ok = false
		}
	}
	return ok
}

func update(path string, results map[string]map[string]float64) error {
	f, err := readBudgets(path)
	if errors.Is(err, os.ErrNotExist) {
		f, err = File{AllocsHeadroom: 0.05}, nil
	}
	if err != nil {
		return err
	}
	if f.Comment == "" {
		f.Comment = "Ceilings for BenchmarkHotHandlers, checked by scripts/perf/check.sh. " +
			"Regenerate with scripts/perf/check.sh --update after an intended change."
	}
	f.Benchmarks = map[string]Budget{}
	for name, got := range results {
		var b Budget
		if v, ok := got["allocs"]; ok {
			c := math.Ceil(v * (1 + f.AllocsHeadroom))
			b.Allocs = &c
		}
		if v, ok := got["queries"]; ok {
			b.Queries = &v
		}
		if v, ok := got["opens"]; ok {
			b.Opens = &v
		}
		f.Benchmarks[name] = b
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}
