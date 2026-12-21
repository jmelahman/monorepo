package api

import (
	"context"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/git"
)

func TestLandedVersionControlTicketRequiresLandingInWindow(t *testing.T) {
	now := time.Unix(10_000, 0)
	since := now.Add(-24 * time.Hour)
	itemAt := func(at time.Time) harnessQualityTicket {
		item := harnessQualityTicket{}
		item.et.landedAt = at
		return item
	}
	if !landedVersionControlTicket(itemAt(now.Add(-time.Hour)), since, now) {
		t.Fatal("landed ticket inside the window was rejected")
	}
	for name, at := range map[string]time.Time{
		"zero":   {},
		"before": since.Add(-time.Second),
		"after":  now.Add(time.Second),
	} {
		if landedVersionControlTicket(itemAt(at), since, now) {
			t.Fatalf("%s landing was accepted", name)
		}
	}
}

func TestReworkForCommitDoesNotCacheGitFailure(t *testing.T) {
	entry := &insightsGitEntry{
		head:   "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		paths:  map[string]insightsPathResolution{},
		blame:  map[string]map[string]int{},
		rework: map[string]insightsRework{},
	}
	c := git.CommitChange{
		SHA:         "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		CommittedAt: time.Unix(1000, 0),
		Additions:   3,
		Paths:       []string{"a.go"},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := entry.reworkForCommit(ctx, t.TempDir(), c); ok {
		t.Fatal("canceled git call reported a successful rework measurement")
	}
	if len(entry.rework) != 0 {
		t.Fatalf("failed rework was cached: %+v", entry.rework)
	}
}
