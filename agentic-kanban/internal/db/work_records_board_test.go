package db

import (
	"path/filepath"
	"testing"
	"time"
)

// TestBoardRecords covers the bulk reads behind Insights: records follow a
// renamed ticket, outlive a deleted one, and never pass to a new ticket that
// takes the old slug.
func TestBoardRecords(t *testing.T) {
	ctx := t.Context()
	s, b := workStore(t, filepath.Join(t.TempDir(), "kanban.db"))
	other := &Board{Name: "other", Slug: "other", BaseBranch: "main"}
	if err := s.CreateBoard(ctx, other); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_797_000_000, 0).UTC()
	record := func(tk *Ticket, run string, when time.Time) {
		t.Helper()
		if err := s.OpenAttempt(ctx, tk.ID, Attempt{SessionID: tk.ID, RunID: run, Harness: "claude", RequestedModel: "opus", ObservedModel: "opus-1", ObservedModels: []string{"opus-0", "opus-1"}, StartedAt: when}); err != nil {
			t.Fatal(err)
		}
		if err := s.AddVerdict(ctx, tk.ID, Verdict{Source: VerdictFromDirector, Verdict: VerdictChanges, At: when.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	renamed, _ := workTicket(t, s, b, "before", "Renamed")
	deleted, _ := workTicket(t, s, b, "deleted", "Deleted")
	replaced, _ := workTicket(t, s, b, "replaced", "Replaced")
	elsewhere, _ := workTicket(t, s, other, "elsewhere", "Elsewhere")
	record(renamed, "r2", at.Add(24*time.Hour))
	record(renamed, "r1", at)
	record(deleted, "d1", at)
	record(replaced, "p1", at)
	record(elsewhere, "e1", at)
	if _, err := s.db.ExecContext(ctx, `UPDATE tickets SET slug='after' WHERE id=?`, renamed.ID); err != nil {
		t.Fatal(err)
	}
	for _, tk := range []*Ticket{deleted, replaced} {
		if err := s.DeleteTicket(ctx, tk.ID); err != nil {
			t.Fatal(err)
		}
	}
	workTicket(t, s, b, "replaced", "Another ticket")

	attempts, err := s.BoardAttempts(ctx, []int64{b.ID})
	if err != nil {
		t.Fatal(err)
	}
	verdicts, err := s.BoardVerdicts(ctx, []int64{b.ID})
	if err != nil {
		t.Fatal(err)
	}
	after, gone := TicketKey{b.ID, "after"}, TicketKey{b.ID, "deleted"}
	if len(attempts) != 2 || len(attempts[after]) != 2 || len(attempts[gone]) != 1 {
		t.Fatalf("attempts = %+v, want two on after and one on deleted", attempts)
	}
	if a := attempts[after][0]; !a.StartedAt.Equal(at) || a.Harness != "claude" || a.RequestedModel != "opus" || a.ObservedModel != "opus-1" || len(a.ObservedModels) != 2 {
		t.Errorf("first attempt = %+v, want the older with its models", a)
	}
	if len(verdicts) != 2 || len(verdicts[after]) != 2 || len(verdicts[gone]) != 1 {
		t.Fatalf("verdicts = %+v, want two on after and one on deleted", verdicts)
	}
	if v := verdicts[after][0]; !v.At.Equal(at.Add(time.Hour)) || v.Source != VerdictFromDirector || v.Verdict != VerdictChanges {
		t.Errorf("first verdict = %+v, want the older send-back", v)
	}
	if all, err := s.BoardVerdicts(ctx, []int64{b.ID, other.ID}); err != nil || len(all) != 3 {
		t.Errorf("verdicts of both boards = %+v, %v, want three tickets", all, err)
	}
	if none, err := s.BoardAttempts(ctx, nil); err != nil || len(none) != 0 {
		t.Errorf("attempts of no board = %+v, %v", none, err)
	}
}
