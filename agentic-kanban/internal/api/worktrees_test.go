package api

import (
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

func TestPruneSessionSelection(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	old := now.Add(-40 * 24 * time.Hour)
	fresh := now.Add(-2 * 24 * time.Hour)
	archivedAt := now.Add(-time.Hour).Unix()

	cases := []struct {
		name       string
		ticket     db.Ticket
		sess       db.Session
		doneColID  int64
		idleDays   int
		activity   time.Time
		wantMatch  bool
		wantReason string
	}{
		{
			name:       "done ticket",
			ticket:     db.Ticket{ID: 1, Slug: "done", ColumnID: 9},
			sess:       db.Session{Status: db.SessionStatusStopped},
			doneColID:  9,
			activity:   fresh,
			wantMatch:  true,
			wantReason: "is in Done",
		},
		{
			name:       "archived ticket",
			ticket:     db.Ticket{ID: 2, Slug: "archived", ColumnID: 3, ArchivedAt: &archivedAt},
			sess:       db.Session{Status: db.SessionStatusStopped},
			doneColID:  9,
			activity:   fresh,
			wantMatch:  true,
			wantReason: "is archived",
		},
		{
			name:       "idle stopped ticket",
			ticket:     db.Ticket{ID: 3, Slug: "idle", ColumnID: 3},
			sess:       db.Session{Status: db.SessionStatusStopped},
			doneColID:  9,
			idleDays:   30,
			activity:   old,
			wantMatch:  true,
			wantReason: "idle since",
		},
		{
			name:       "idle error ticket",
			ticket:     db.Ticket{ID: 3, Slug: "idle-err", ColumnID: 3},
			sess:       db.Session{Status: db.SessionStatusError},
			doneColID:  9,
			idleDays:   30,
			activity:   old,
			wantMatch:  true,
			wantReason: "idle since",
		},
		{
			name:       "running session is not idle",
			ticket:     db.Ticket{ID: 4, Slug: "running", ColumnID: 3},
			sess:       db.Session{Status: db.SessionStatusWorking},
			doneColID:  9,
			idleDays:   1,
			activity:   old,
			wantMatch:  false,
			wantReason: "not in Done",
		},
		{
			name:       "idle sandbox session is not idle",
			ticket:     db.Ticket{ID: 4, Slug: "idle-sandbox", ColumnID: 3},
			sess:       db.Session{Status: db.SessionStatusIdle},
			doneColID:  9,
			idleDays:   1,
			activity:   old,
			wantMatch:  false,
			wantReason: "not in Done",
		},
		{
			name:       "recent activity is not idle",
			ticket:     db.Ticket{ID: 5, Slug: "fresh", ColumnID: 3},
			sess:       db.Session{Status: db.SessionStatusStopped},
			doneColID:  9,
			idleDays:   30,
			activity:   fresh,
			wantMatch:  false,
			wantReason: "not in Done",
		},
		{
			name:       "idle days disabled",
			ticket:     db.Ticket{ID: 6, Slug: "old", ColumnID: 3},
			sess:       db.Session{Status: db.SessionStatusStopped},
			doneColID:  9,
			idleDays:   0,
			activity:   old,
			wantMatch:  false,
			wantReason: "not in Done",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			match, reason := pruneSessionSelection(&tc.ticket, &tc.sess, tc.doneColID, tc.idleDays, now, tc.activity)
			if match != tc.wantMatch {
				t.Fatalf("match = %v, want %v (reason %q)", match, tc.wantMatch, reason)
			}
			if !strings.Contains(reason, tc.wantReason) {
				t.Fatalf("reason = %q, want containing %q", reason, tc.wantReason)
			}
		})
	}
}

func TestIdleDaysValidationAndThreshold(t *testing.T) {
	for _, days := range []int{0, 1, 30, maxIdleDays} {
		if err := validateIdleDays(days); err != nil {
			t.Errorf("validateIdleDays(%d) = %v, want nil", days, err)
		}
	}
	for _, days := range []int{-1, maxIdleDays + 1} {
		if err := validateIdleDays(days); err == nil {
			t.Errorf("validateIdleDays(%d) = nil, want error", days)
		}
	}
	maxInt := int(^uint(0) >> 1)
	if got, want := idleThreshold(maxInt), time.Duration(maxIdleDays)*24*time.Hour; got != want {
		t.Errorf("idleThreshold(maxInt) = %v, want clamped %v", got, want)
	}
	if got := idleThreshold(-3); got != 0 {
		t.Errorf("idleThreshold(-3) = %v, want 0", got)
	}
}

func TestSessionActivityTime(t *testing.T) {
	start, stop := int64(100), int64(300)
	sess := &db.Session{StartedAt: &start, StoppedAt: &stop}
	if got := sessionActivityTime(sess, time.Unix(400, 0)); !got.Equal(time.Unix(300, 0)) {
		t.Fatalf("activity = %v, want recorded stop time over fresh dir mtime", got)
	}
	if got := sessionActivityTime(&db.Session{}, time.Unix(400, 0)); !got.Equal(time.Unix(400, 0)) {
		t.Fatalf("activity = %v, want dir mtime fallback", got)
	}
}
