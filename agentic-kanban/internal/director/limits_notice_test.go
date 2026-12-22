package director

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/session"
)

type busyAgentIO struct {
	sent []string
}

func (b *busyAgentIO) AgentActivity(int64) session.AgentActivity {
	return session.AgentActivity{Running: true, HasOutput: true, UserTyping: true, LastInput: time.Now()}
}

func (b *busyAgentIO) SendAgent(_ int64, text string) error {
	b.sent = append(b.sent, text)
	return nil
}

func TestFormatLimitChange(t *testing.T) {
	for _, tc := range []struct {
		name string
		old  limitState
		cur  limitState
		want string
	}{
		{"unchanged", limitState{max: 4, harness: map[string]int{"claude": 2}}, limitState{max: 4, harness: map[string]int{"claude": 2}}, ""},
		{"nil-vs-empty", limitState{max: 2}, limitState{max: 2, harness: map[string]int{}}, ""},
		{"max-only", limitState{max: 5}, limitState{max: 7}, "max 5 -> 7"},
		{"mixed-sorted", limitState{max: 5, harness: map[string]int{"claude": 2, "codex": 1}}, limitState{max: 7, harness: map[string]int{"agy": 3, "claude": 4}}, "max 5 -> 7, agy unset -> 3, claude 2 -> 4, codex 1 -> unset"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatLimitChange(tc.old, tc.cur); got != tc.want {
				t.Errorf("formatLimitChange() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLimitNoticePendingRevertAndLateAPI(t *testing.T) {
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repo := filepath.Join(dir, "repo")
	b := &db.Board{Name: "Opencycle", Slug: "opencycle", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	if _, err := board.Init(repo, board.Board{
		Name: "Opencycle", Columns: []string{"Backlog"},
		Director: &board.Director{Mode: board.ModeOperator, MaxSessions: 5, HarnessLimits: map[string]int{"claude": 2}},
	}); err != nil {
		t.Fatal(err)
	}

	io := &busyAgentIO{}
	d := New(Config{Store: store, AgentIO: io, StateDir: filepath.Join(dir, "director")})
	key := limitNoticeKey(b.ID)

	// Record baseline via ObserveLimitsFile.
	d.ObserveLimitsFile(t.Context(), b.ID)
	if d.notices.pendingKey(key) {
		t.Fatal("baseline observation queued a notice")
	}

	// Simulate a queued notice from 5 -> 7 while the PTY is held (user typing).
	base := limitState{max: 5, harness: map[string]int{"claude": 2}}
	mid := limitState{max: 7, harness: map[string]int{"claude": 2}}
	d.noteLimitChange(t.Context(), b.ID, base, mid)
	d.limitsMu.Lock()
	seq := d.limitBursts[b.ID].seq
	d.limitsMu.Unlock()
	d.flushLimitBurst(b.ID, seq)
	if !d.notices.pendingKey(key) {
		t.Fatal("expected pending limit notice")
	}

	// A delayed duplicate notice for the same old->mid change is ignored.
	d.noteLimitChange(t.Context(), b.ID, base, mid)
	if got := d.notices.Pending(b.ID); got != 1 {
		t.Fatalf("pending = %d, want 1", got)
	}

	// Another change updates the pending notice cumulatively from base.
	hi := limitState{max: 9, harness: map[string]int{"claude": 4}}
	d.noteLimitChange(t.Context(), b.ID, mid, hi)
	d.notices.mu.Lock()
	line := d.notices.targets[ptyID(b.ID)].items[0].line
	d.notices.mu.Unlock()
	if want := "[kanban] worker limits changed on opencycle: max 5 -> 9, claude 2 -> 4"; line != want {
		t.Fatalf("updated pending line = %q, want %q", line, want)
	}

	// Reverting back to base drops the pending notice completely.
	d.noteLimitChange(t.Context(), b.ID, hi, base)
	if d.notices.pendingKey(key) {
		t.Fatal("expected reverted limit notice to be dropped")
	}
}

func TestObserveLimitsFileIgnoresUnreadableBoard(t *testing.T) {
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repo := filepath.Join(dir, "repo")
	b := &db.Board{Name: "Opencycle", Slug: "opencycle", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(t.Context(), b); err != nil {
		t.Fatal(err)
	}

	io := &busyAgentIO{}
	d := New(Config{Store: store, AgentIO: io, StateDir: filepath.Join(dir, "director")})

	// Missing board.json must not record default limits as the baseline.
	d.ObserveLimitsFile(t.Context(), b.ID)
	d.limitsMu.Lock()
	_, seeded := d.limitsKnown[b.ID]
	d.limitsMu.Unlock()
	if seeded {
		t.Fatal("missing board.json recorded a baseline")
	}

	// Initializing board.json with non-default limits now records the real baseline.
	if _, err := board.Init(repo, board.Board{
		Name: "Opencycle", Columns: []string{"Backlog"},
		Director: &board.Director{Mode: board.ModeOperator, MaxSessions: 5},
	}); err != nil {
		t.Fatal(err)
	}
	d.ObserveLimitsFile(t.Context(), b.ID)
	d.limitsMu.Lock()
	got := d.limitsKnown[b.ID]
	_, hasBurst := d.limitBursts[b.ID]
	d.limitsMu.Unlock()
	if got.max != 5 || hasBurst {
		t.Fatalf("baseline = %+v, burst=%v, want max=5 without burst", got, hasBurst)
	}
}
