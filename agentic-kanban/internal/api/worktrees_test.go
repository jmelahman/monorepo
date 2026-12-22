package api

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
		name        string
		ticket      db.Ticket
		sess        db.Session
		doneColID   int64
		idleDays    int
		activity    time.Time
		activityErr error
		wantMatch   bool
		wantReason  string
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
		{
			name:        "unknown activity fails safe",
			ticket:      db.Ticket{ID: 7, Slug: "unknown", ColumnID: 3},
			sess:        db.Session{Status: db.SessionStatusStopped},
			doneColID:   9,
			idleDays:    30,
			activity:    old,
			activityErr: errors.New("permission denied"),
			wantMatch:   false,
			wantReason:  "cannot determine worktree activity",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			match, reason := pruneSessionSelection(&tc.ticket, &tc.sess, tc.doneColID, tc.idleDays, now, tc.activity, tc.activityErr)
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
	if got := sessionActivityTime(sess, time.Unix(200, 0)); !got.Equal(time.Unix(300, 0)) {
		t.Fatalf("activity = %v, want latest session timestamp %v", got, time.Unix(300, 0))
	}
	if got := sessionActivityTime(sess, time.Unix(400, 0)); !got.Equal(time.Unix(400, 0)) {
		t.Fatalf("activity = %v, want newer worktree activity %v", got, time.Unix(400, 0))
	}
	if got := sessionActivityTime(&db.Session{}, time.Unix(400, 0)); !got.Equal(time.Unix(400, 0)) {
		t.Fatalf("activity = %v, want worktree activity without session timestamps", got)
	}
	if got := sessionActivityTime(&db.Session{}, time.Time{}); !got.IsZero() {
		t.Fatalf("activity = %v, want zero with no timestamps or worktree activity", got)
	}
}

func TestNewestWorktreeActivity(t *testing.T) {
	dir := t.TempDir()
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	newer := old.Add(72 * time.Hour)
	oldDir := filepath.Join(dir, "nested")
	if err := os.MkdirAll(oldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(oldDir, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{dir, oldDir, file} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := newestWorktreeActivity(dir); err != nil || !got.Equal(old) {
		t.Fatalf("newestWorktreeActivity = %v, %v; want %v", got, err, old)
	}
	if err := os.Chtimes(file, newer, newer); err != nil {
		t.Fatal(err)
	}
	if got, err := newestWorktreeActivity(dir); err != nil || !got.Equal(newer) {
		t.Fatalf("newestWorktreeActivity = %v, %v; want newest file %v", got, err, newer)
	}
	if got, err := newestWorktreeActivity(filepath.Join(dir, "missing")); err != nil || !got.IsZero() {
		t.Fatalf("newestWorktreeActivity(missing) = %v, %v; want zero, nil", got, err)
	}
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := newestWorktreeActivity(link); err == nil {
		t.Fatal("newestWorktreeActivity followed a symlinked worktree root")
	}
}

func TestSessionBusyReasonReadsFreshStatus(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	b := &db.Board{Name: "Fresh", Slug: "fresh"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("columns: %v %v", cols, err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Fresh", Slug: "fresh"}
	if err := store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	sess := &db.Session{TicketID: tk.ID, Status: db.SessionStatusIdle}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}

	h := &handlers{store: store}
	staleIdle := *sess

	// Stale snapshot says idle while the store moved to working.
	if err := store.UpdateSessionLifecycle(ctx, sess.ID, db.SessionStatusWorking, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := h.sessionBusyReason(ctx, &staleIdle); got != "session is working" {
		t.Fatalf("sessionBusyReason(stale idle over working) = %q, want %q", got, "session is working")
	}

	// Stale snapshot says working while the store moved back to idle.
	staleWorking := *sess
	staleWorking.Status = db.SessionStatusWorking
	if err := store.UpdateSessionLifecycle(ctx, sess.ID, db.SessionStatusIdle, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := h.sessionBusyReason(ctx, &staleWorking); got != "" {
		t.Fatalf("sessionBusyReason(stale working over idle) = %q, want empty", got)
	}
}
