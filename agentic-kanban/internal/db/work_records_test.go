package db

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func workTicket(t *testing.T, s *Store, b *Board, slug, title string, labels ...string) (*Ticket, string) {
	t.Helper()
	ctx := t.Context()
	cols, err := s.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	tk := &Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: title, Slug: slug, Labels: labels}
	if err := s.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	uid, err := s.GetTicketUID(ctx, tk.ID)
	if err != nil || uid == "" {
		t.Fatalf("uid of %s = %q, %v", slug, uid, err)
	}
	return tk, uid
}

func workStore(t *testing.T, path string) (*Store, *Board) {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	b := &Board{Name: "work", Slug: "work", BaseBranch: "main"}
	if err := s.CreateBoard(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	return s, b
}

// TestMigrateAddWorkRecords upgrades a database holding tickets from before
// the work records and checks only sizes their labels or titles state become
// estimates, marked as backfilled.
func TestMigrateAddWorkRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kanban.db")
	s, b := workStore(t, path)
	want := map[string]string{}
	for _, c := range []struct {
		slug, title, size string
		labels            []string
	}{
		{"label", "Fix it", "M", []string{"bug", "m"}},
		{"title", "Fix it (S)", "S", nil},
		{"both", "Fix it (S)", "L", []string{"L"}},
		{"list", "Fix it (fix 9, M)", "M", nil},
		{"none", "Fix the (L) thing", "", nil},
		{"unclear", "Fix it (S)", "", []string{"M", "L"}},
	} {
		_, uid := workTicket(t, s, b, c.slug, c.title, c.labels...)
		want[uid] = c.size
	}
	for _, table := range []string{"ticket_estimates", "work_attempts", "review_verdicts", "work_backfills"} {
		if _, err := s.DB().Exec("DROP TABLE " + table); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB().Exec(fmt.Sprintf(`PRAGMA user_version = %d`, migrationBefore(t, "add work records"))); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open (migrate): %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if v := userVersion(t, s.DB()); v != schemaVersion() {
		t.Fatalf("user_version = %d, want %d", v, schemaVersion())
	}
	for uid, size := range want {
		got, err := s.TicketEstimates(t.Context(), uid)
		if err != nil {
			t.Fatal(err)
		}
		var wantRows []Estimate
		if size != "" {
			wantRows = []Estimate{{Difficulty: size, Backfilled: true}}
		}
		if !reflect.DeepEqual(got, wantRows) {
			t.Errorf("estimates of %s = %+v, want %+v", uid, got, wantRows)
		}
	}
}

func TestEstimateAfterAnAttemptIsAReestimate(t *testing.T) {
	s, b := workStore(t, ":memory:")
	ctx := t.Context()
	tk, uid := workTicket(t, s, b, "a", "A")
	at := time.Unix(1_800_000_000, 0).UTC()
	first := Estimate{Difficulty: "S", SetBy: "director", SetAt: at}
	add := func(es ...Estimate) {
		t.Helper()
		if err := s.AddEstimates(ctx, b.ID, map[string][]Estimate{"a": es, "gone": es}); err != nil {
			t.Fatal(err)
		}
	}
	add(first)
	if err := s.OpenAttempt(ctx, tk.ID, Attempt{SessionID: 1, RunID: "r1", Harness: "agy", StartedAt: at.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	late := Estimate{Difficulty: "L", SetBy: "director", SetAt: at.Add(time.Hour)}
	add(first, late)
	add(first, late) // seen again on the next sync
	add(Estimate{Difficulty: "M", Backfilled: true})
	late.Reestimate = true
	got, err := s.TicketEstimates(ctx, uid)
	if want := []Estimate{first, late}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("estimates = %+v, %v; want %+v", got, err, want)
	}
}

func TestWorkRecordsOutliveTheirTicket(t *testing.T) {
	s, b := workStore(t, ":memory:")
	ctx := t.Context()
	tk, uid := workTicket(t, s, b, "a", "A")
	at := time.Unix(1_800_000_000, 0).UTC()
	if err := s.AddEstimates(ctx, b.ID, map[string][]Estimate{"a": {{Difficulty: "S", SetAt: at}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.OpenAttempt(ctx, tk.ID, Attempt{SessionID: 1, RunID: "r1", Harness: "agy", StartedAt: at}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddVerdict(ctx, tk.ID, Verdict{Source: VerdictFromDirector, Verdict: VerdictApproved, At: at}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTicket(ctx, tk.ID); err != nil {
		t.Fatal(err)
	}
	// A new ticket with the same slug, and maybe the same id, has none of it.
	_, reused := workTicket(t, s, b, "a", "A")
	for uid, want := range map[string]int{uid: 1, reused: 0} {
		es, err1 := s.TicketEstimates(ctx, uid)
		as, err2 := s.TicketAttempts(ctx, uid)
		vs, err3 := s.TicketVerdicts(ctx, uid)
		if len(es) != want || len(as) != want || len(vs) != want {
			t.Errorf("%s has %d estimates (%v), %d attempts (%v), %d verdicts (%v); want %d of each",
				uid, len(es), err1, len(as), err2, len(vs), err3, want)
		}
	}
}

func TestAttemptEndingsAndModels(t *testing.T) {
	s, b := workStore(t, ":memory:")
	ctx := context.Background()
	tk, uid := workTicket(t, s, b, "a", "A")
	at := time.Unix(1_800_000_000, 0).UTC()
	open := func(run string, d time.Duration) {
		t.Helper()
		if err := s.OpenAttempt(ctx, tk.ID, Attempt{SessionID: 7, RunID: run, Harness: "claude", RequestedModel: "opus", StartedAt: at.Add(d)}); err != nil {
			t.Fatal(err)
		}
	}
	open("r1", 0)
	open("r1", time.Hour) // the same process again
	if closed, err := s.CloseAttempt(ctx, "r1", AttemptHandedOff, at.Add(time.Minute)); err != nil || !closed {
		t.Fatalf("close = %v, %v", closed, err)
	}
	if closed, err := s.CloseAttempt(ctx, "r1", AttemptCrashed, at.Add(time.Hour)); err != nil || closed {
		t.Fatalf("second close = %v, %v; want the first ending to stand", closed, err)
	}
	open("r2", 2*time.Minute)
	// History added late doesn't end the run in progress; a newer run does.
	open(BackfillRunPrefix+"x:1", -time.Hour)
	if a, err := s.AttemptByRun(ctx, "r2"); err != nil || a.Ending != "" {
		t.Fatalf("running attempt = %+v, %v", a, err)
	}
	open("r3", 3*time.Minute)
	for _, models := range [][]string{{"m1"}, {"m1"}, {"m2", "m1"}} {
		if err := s.ObserveAttemptModels(ctx, "r3", models...); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ObserveAttemptModels(ctx, "unknown", "m1"); err != nil {
		t.Fatal(err)
	}
	got, err := s.TicketAttempts(ctx, uid)
	if err != nil || len(got) != 4 {
		t.Fatalf("attempts = %+v, %v", got, err)
	}
	if got[1].Ending != AttemptHandedOff || got[1].ObservedModel != "" || got[1].RequestedModel != "opus" {
		t.Errorf("r1 = %+v; the requested model must not show as observed", got[1])
	}
	if got[2].Ending != AttemptCrashed || got[3].Ending != "" {
		t.Errorf("r2 ended %q and r3 %q; want crashed and still running", got[2].Ending, got[3].Ending)
	}
	if got[3].ObservedModel != "m1" || !reflect.DeepEqual(got[3].ObservedModels, []string{"m1", "m2"}) {
		t.Errorf("r3 models = %q, %q", got[3].ObservedModel, got[3].ObservedModels)
	}
}
