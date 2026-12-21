package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

type confusion struct{ tp, fp, tn, fn int }

func (m *confusion) add(actual, predicted bool) {
	switch {
	case actual && predicted:
		m.tp++
	case predicted:
		m.fp++
	case actual:
		m.fn++
	default:
		m.tn++
	}
}

func ratio(n, d int) string {
	if d == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(d))
}

func (m *confusion) row(w *strings.Builder, name string) {
	fmt.Fprintf(w, "%-22s %4d %4d %4d %4d %4d %10s %10s\n", name,
		m.tp+m.fp+m.tn+m.fn, m.tp, m.fp, m.tn, m.fn,
		ratio(m.tp, m.tp+m.fp), ratio(m.tp, m.tp+m.fn))
}

func (ss samples) summary(w *strings.Builder, name string) {
	latencies := make([]time.Duration, 0, len(ss))
	positive := 0
	for _, s := range ss {
		latencies = append(latencies, s.elapsed)
		if s.positive {
			positive++
		}
	}
	slices.Sort(latencies)
	fmt.Fprintf(w, "\n%s: n=%d (positive=%d negative=%d), scored=%d, unscored=%d\n",
		name, len(ss), positive, len(ss)-positive, len(ss)-ss.failures(), ss.failures())
	fmt.Fprintf(w, "Decision request latency (all attempts, n=%d): p50=%s p95=%s\n",
		len(ss), percentile(latencies, .5), percentile(latencies, .95))
	for _, s := range ss {
		if s.failure != "" {
			fmt.Fprintf(w, "  unscored %q: %s\n", s.id, s.failure)
		}
	}
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[int(math.Ceil(p*float64(len(sorted))))-1]
}

func sweep(w *strings.Builder, thresholds []float64, ss samples, sre bool) {
	fmt.Fprintf(w, "%-22s %4s %4s %4s %4s %4s %10s %10s\n", "Policy / threshold",
		"n", "TP", "FP", "TN", "FN", "Precision", "Recall")
	if sre {
		var baseline confusion
		for _, s := range ss {
			baseline.add(s.positive, true)
		}
		baseline.row(w, "off (always wake)")
	}
	for _, p := range thresholds {
		var scored, deployed confusion
		for _, s := range ss {
			if s.failure == "" {
				scored.add(s.positive, s.p >= p)
			}
			if sre {
				deployed.add(s.positive, s.failure != "" || s.p >= p)
			}
		}
		scored.row(w, fmt.Sprintf("%g (scored only)", p))
		if sre {
			deployed.row(w, fmt.Sprintf("%g (fail open)", p))
		}
	}
}

func writeReport(w *strings.Builder, thresholds []float64, sre, finished samples) {
	sre.summary(w, "SRE error pre-triage (positive = wake)")
	sweep(w, thresholds, sre, true)

	finished.summary(w, "Finished-work urgency (positive = attend now; thresholds for analysis only)")
	sweep(w, thresholds, finished, false)
	var matrix [3][3]int
	correct, n := 0, 0
	for _, s := range finished {
		if s.failure == "" {
			matrix[slices.Index(depths, s.depth)][slices.Index(depths, s.chosen)]++
			n++
			if s.chosen == s.depth {
				correct++
			}
		}
	}
	fmt.Fprintf(w, "\nFinished-work review depth (scored only, n=%d): exact accuracy %s\n", n, ratio(correct, n))
	fmt.Fprintf(w, "%-20s %6s %6s %12s\n", "Actual / predicted", depths[0], depths[1], depths[2])
	for i, row := range matrix {
		fmt.Fprintf(w, "%-20s %6d %6d %12d\n", depths[i], row[0], row[1], row[2])
	}
}
