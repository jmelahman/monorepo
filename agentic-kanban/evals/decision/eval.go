package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/errreport"
	"github.com/jmelahman/kanban/internal/systemone"
	"github.com/jmelahman/kanban/internal/triage"
)

var depths = []string{"skim", "full", "full+checks"}

type fixture struct {
	ID    string `json:"id"`
	Site  string `json:"site"`
	State string `json:"state"`
	// Positive means "wake immediately" for SRE and "attend now" for finished work.
	Positive *bool  `json:"positive"`
	Depth    string `json:"depth,omitempty"`
}

func loadFixtures(r io.Reader) ([]fixture, error) {
	var cases []fixture
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(&cases); err != nil {
		return nil, fmt.Errorf("decode fixtures: %w", err)
	}
	if err := d.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return nil, errors.New("expected a single fixture array")
	}
	seen := make(map[string]bool)
	sites := make(map[string]int)
	for i, c := range cases {
		if strings.TrimSpace(c.ID) == "" || seen[c.ID] {
			return nil, fmt.Errorf("fixture %d: missing or duplicate id", i+1)
		}
		if c.Positive == nil || strings.TrimSpace(c.State) == "" || len(c.State) > systemone.MaxStateBytes {
			return nil, fmt.Errorf("fixture %q: need explicit positive label and nonempty state of at most %d bytes", c.ID, systemone.MaxStateBytes)
		}
		switch c.Site {
		case systemone.SiteErrorPreTriage:
			if c.Depth != "" {
				return nil, fmt.Errorf("fixture %q: error pre-triage cannot have review depth", c.ID)
			}
		case systemone.SiteFinishedTriage:
			if !slices.Contains(depths, c.Depth) {
				return nil, fmt.Errorf("fixture %q: want depth skim, full, or full+checks", c.ID)
			}
		default:
			return nil, fmt.Errorf("fixture %q: unknown call site %q", c.ID, c.Site)
		}
		seen[c.ID] = true
		sites[c.Site]++
	}
	if len(sites) != 2 {
		return nil, errors.New("fixtures must cover both error_pretriage and finished_triage")
	}
	return cases, nil
}

type sample struct {
	id       string
	positive bool
	depth    string
	p        float64
	chosen   string
	elapsed  time.Duration
	failure  string
}

type samples []sample

func (ss samples) failures() int {
	n := 0
	for _, s := range ss {
		if s.failure != "" {
			n++
		}
	}
	return n
}

func probability(p float64) bool { return p >= 0 && p <= 1 }

// evaluate issues one request per fixture. Sweeps reuse those scores so latency
// and stochastic differences in model responses do not confound thresholds.
func evaluate(ctx context.Context, asker systemone.Asker, cases []fixture) (sre, finished samples) {
	for _, c := range cases {
		isSRE := c.Site == systemone.SiteErrorPreTriage
		var questions []systemone.Question
		if isSRE {
			questions = errreport.PreTriageQuestions()
		} else {
			questions = triage.Questions()
		}
		s := sample{id: c.ID, positive: *c.Positive, depth: c.Depth}
		start := time.Now()
		res, err := asker.Ask(ctx, c.State, questions)
		s.elapsed = time.Since(start)
		if err != nil {
			// Do not print response bodies or raw fixture state.
			s.failure = "request or response error"
		} else if isSRE {
			p, ok := errreport.WakeProbability(res)
			s.p = p
			if !ok {
				s.failure = "invalid wake probability"
			}
		} else {
			p, ok := triage.ExtractAttentionUrgency(res)
			chosen, confidence, depthOK := triage.ExtractReviewDepth(res)
			s.p, s.chosen = p, chosen
			if !ok || !probability(p) || !depthOK || !probability(confidence) {
				s.failure = "invalid finished triage answer"
			}
		}
		if isSRE {
			sre = append(sre, s)
		} else {
			finished = append(finished, s)
		}
	}
	return sre, finished
}
