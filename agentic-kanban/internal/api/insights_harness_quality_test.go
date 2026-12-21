package api

import (
	"math"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/friction"
	"github.com/jmelahman/kanban/internal/git"
)

func TestHarnessQualitySendBacksAndFirstPass(t *testing.T) {
	at := time.Unix(1000, 0)
	notes := []board.Note{
		{At: at, Author: "auto-review", Text: "Auto-review (round 1): CHANGES NEEDED — fix it"},
		{At: at.Add(time.Second), Author: "director", Text: "Sent back to worker: changes needed"},
		{At: at.Add(2 * time.Second), Author: "director", Text: "Review: looks good"},
		{At: at.Add(3 * time.Second), Author: "auto-review", Text: "Auto-review (round 2): LGTM"},
		{At: at.Add(4 * time.Second), Author: "director", Text: "Landed branch onto master (abcdef1)"},
		// After landing must not count.
		{At: at.Add(5 * time.Second), Author: "auto-review", Text: "Auto-review (round 1): CHANGES NEEDED"},
	}
	if got := ticketSendBacks(notes, at.Add(4*time.Second)); got != 2 {
		t.Fatalf("ticketSendBacks = %d, want 2", got)
	}
	// Director "changes needed" without send-back wording counts only when
	// it matches the shared friction rule; here the note says "changes needed".
	if !friction.IsDirectorSendBack("director", "Sent back to worker: changes needed") {
		t.Fatal("expected director send-back")
	}
	if friction.IsDirectorSendBack("worker", "Sent back to worker") {
		t.Fatal("worker note must not count as a director send-back")
	}
}

func TestHarnessQualityModelAndReopen(t *testing.T) {
	ptr := func(v int64) *int64 { return &v }
	start, end := ptr(10), ptr(20)
	turns := make([]db.WorkerTurn, 0, 2)
	turns = append(turns, db.WorkerTurn{StartedAt: start, EndedAt: end, ObservedModel: "deepseek", TotalTokens: ptr(42), Status: "completed"})
	if got := qualityTicketModel(turns); got != "deepseek" {
		t.Fatalf("model = %q, want deepseek", got)
	}
	turns = append(turns, db.WorkerTurn{StartedAt: ptr(11), EndedAt: ptr(12), ObservedModel: "other", Status: "completed"})
	if got := qualityTicketModel(turns); got != breakdownMixed {
		t.Fatalf("mixed model = %q, want %s", got, breakdownMixed)
	}
	if got := qualityTicketModel(nil); got != "" {
		t.Fatalf("no-turn model = %q, want empty", got)
	}

	landed := time.Unix(100, 0)
	history := []board.Event{
		{At: landed.Add(-time.Hour), Kind: board.EventMoved, To: "Doing"},
		{At: landed.Add(time.Second), Kind: board.EventMoved, From: "Doing", To: "Done"},
		{At: landed.Add(2 * time.Second), Kind: board.EventMoved, From: "Done", To: "Doing"},
	}
	if !ticketReopenedAfter(history, landed, landed.Add(time.Hour)) {
		t.Fatal("expected reopen after landing")
	}
	if ticketReopenedAfter(history, landed.Add(3*time.Second), landed.Add(time.Hour)) {
		t.Fatal("reopen before latest landing must not count")
	}
}

func TestHarnessQualityRowMetricsAndSizeBuckets(t *testing.T) {
	a := newHarnessQualityAcc()
	day := 24 * time.Hour
	add := func(sendBacks int, lines int, timeToLand time.Duration, active bool, tokens *int64) {
		tk := harnessQualityTicket{
			sendBacks:     sendBacks,
			diffLines:     lines,
			diffFiles:     1,
			hasDiffSize:   true,
			timeToLand:    timeToLand,
			hasTimeToLand: true,
			active:        time.Duration(30) * time.Second,
			hasActive:     active,
			tokens:        tokens,
		}
		a.addLanded(tk)
	}
	tok := int64(100)
	add(0, 20, day, true, &tok)     // small, first pass
	add(1, 100, 3*day, true, nil)   // small boundary, churned
	add(2, 500, 2*day, false, &tok) // medium boundary
	add(0, 501, 4*day, false, nil)  // large
	a.abandoned = 1
	a.reopened = 1

	row := a.row("opencode", "")
	if row.LandedTickets != 4 || row.FirstPassTickets != 2 || row.ChurnedTickets != 2 ||
		row.ReviewChurn != 3 || row.AbandonedTickets != 1 || row.ReopenedTickets != 1 {
		t.Fatalf("counts = %+v", row)
	}
	if row.FirstPassRate == nil || math.Abs(*row.FirstPassRate-0.5) > 1e-9 {
		t.Fatalf("first pass rate = %v, want 0.5", row.FirstPassRate)
	}
	if row.PostLandDefects != nil || row.PostLandDefectRate != nil {
		t.Fatalf("post-land defects must be unavailable, not guessed: %v", row.PostLandDefects)
	}
	if row.TimeToLandTickets != 4 || row.MedianTimeToLandSeconds == nil || *row.MedianTimeToLandSeconds != 2.5*day.Seconds() {
		t.Fatalf("time to land = %v n=%d", row.MedianTimeToLandSeconds, row.TimeToLandTickets)
	}
	if row.ActiveTimeTickets != 2 || row.MedianActiveSeconds == nil || *row.MedianActiveSeconds != 30 {
		t.Fatalf("active = %v n=%d", row.MedianActiveSeconds, row.ActiveTimeTickets)
	}
	if row.TokenTickets != 2 || row.TokenCoverage == nil || *row.TokenCoverage != 0.5 || *row.TokensPerLandedTicket != 50 {
		t.Fatalf("tokens = total %v per %v coverage %v tickets %d", row.TotalTokens, row.TokensPerLandedTicket, row.TokenCoverage, row.TokenTickets)
	}
	if row.DiffSizeTickets != 4 || *row.MedianDiffLines != 300 || *row.MedianDiffFiles != 1 {
		t.Fatalf("diff medians = %v lines / %v files n=%d", row.MedianDiffLines, row.MedianDiffFiles, row.DiffSizeTickets)
	}
	if b := row.ChurnBySize; b.Small.Tickets != 2 || b.Small.ReviewChurn != 1 || b.Medium.Tickets != 1 || b.Medium.ReviewChurn != 2 || b.Large.Tickets != 1 || b.Large.ReviewChurn != 0 {
		t.Fatalf("churn by size = %+v", b)
	}
	if row.SmallSample != true {
		t.Fatal("four landed tickets should be a small sample")
	}
}

func TestHarnessQualityMixedModelStaysOnHarnessRow(t *testing.T) {
	accs := map[string]*harnessQualityAcc{}
	accumulateHarnessQuality([]harnessQualityTicket{
		{key: ticketTurnKey{boardID: 1, slug: "mixed"}, harness: "codex", model: breakdownMixed},
	}, nil, accs)
	row := accs["codex"].row("codex", "")
	if row.LandedTickets != 1 {
		t.Fatalf("landed = %d, want 1", row.LandedTickets)
	}
	if len(row.Models) != 0 {
		t.Fatalf("mixed model ticket created nested rows: %+v", row.Models)
	}
}

func TestHarnessQualityAttemptedAndAbandonedRows(t *testing.T) {
	now := time.Unix(1_000_000, 0).UTC()
	since := now.Add(-24 * time.Hour)
	ptr := func(v int64) *int64 { return &v }
	files := []insightsFileBoard{{id: 7, tickets: []board.Ticket{
		// Archived without any dispatch or Doing work: no phantom row.
		{Slug: "untouched", History: []board.Event{
			{At: now.Add(-2 * time.Hour), Kind: board.EventCreated, To: "Backlog"},
			{At: now.Add(-time.Hour), Kind: board.EventArchived},
		}},
		// Worked on Codex, then archived without landing: counted as
		// abandoned for both the harness and its known observed model.
		{Slug: "dropped", History: []board.Event{
			{At: now.Add(-3 * time.Hour), Kind: board.EventMoved, To: "Doing"},
			{At: now.Add(-3 * time.Hour), Kind: board.EventDispatched, Harness: "codex"},
			{At: now.Add(-time.Hour), Kind: board.EventArchived},
		}},
	}}}
	turnsByKey := map[ticketTurnKey][]db.WorkerTurn{
		{boardID: 7, slug: "dropped"}: {
			{StartedAt: ptr(now.Add(-3 * time.Hour).Unix()), EndedAt: ptr(now.Add(-2 * time.Hour).Unix()),
				ObservedModel: "deepseek", Status: "completed"},
		},
	}
	accs := map[string]*harnessQualityAcc{}
	addAttemptedHarnesses(files, accs, turnsByKey, map[ticketTurnKey]map[string]bool{}, map[ticketTurnKey]bool{}, since, now)
	if _, ok := accs[breakdownUnknown]; ok {
		t.Fatalf("untouched archive created a phantom row: %+v", accs[breakdownUnknown].row(breakdownUnknown, ""))
	}
	codex := accs["codex"]
	if codex == nil || codex.abandoned != 1 || codex.landed != 0 {
		t.Fatalf("codex acc = %+v, want 1 abandoned and 0 landed", codex)
	}
	model := codex.models["deepseek"]
	if model == nil || model.abandoned != 1 || model.landed != 0 {
		t.Fatalf("deepseek model acc = %+v, want 1 abandoned and 0 landed", model)
	}
}

func TestHarnessQualityAttemptedSkipsLandedTickets(t *testing.T) {
	now := time.Unix(1_000_000, 0).UTC()
	since := now.Add(-24 * time.Hour)
	key := ticketTurnKey{boardID: 7, slug: "landed-then-reopened"}
	files := []insightsFileBoard{{id: 7, tickets: []board.Ticket{{
		Slug: "landed-then-reopened",
		History: []board.Event{
			{At: now.Add(-3 * time.Hour), Kind: board.EventMoved, To: "Doing"},
			{At: now.Add(-3 * time.Hour), Kind: board.EventDispatched, Harness: "opencode"},
			{At: now.Add(-2 * time.Hour), Kind: board.EventMoved, From: "Doing", To: "Done"},
			{At: now.Add(-time.Hour), Kind: board.EventMoved, From: "Done", To: "Doing"},
			{At: now.Add(-time.Hour), Kind: board.EventDispatched, Harness: "codex"},
		},
	}}}}
	accs := map[string]*harnessQualityAcc{"opencode": newHarnessQualityAcc()}
	addAttemptedHarnesses(files, accs, nil, map[ticketTurnKey]map[string]bool{}, map[ticketTurnKey]bool{key: true}, since, now)
	if _, ok := accs["codex"]; ok {
		t.Fatalf("reopened landed ticket created a codex row: %+v", accs["codex"].row("codex", ""))
	}
	if _, ok := accs[breakdownMixed]; ok {
		t.Fatalf("reopened landed ticket created a Mixed row: %+v", accs[breakdownMixed].row(breakdownMixed, ""))
	}
	if len(accs) != 1 {
		t.Fatalf("accs = %+v, want only the landing harness", accs)
	}
}

func TestHarnessQualityTicketCommitStatsDedupesShortAndFullSHA(t *testing.T) {
	full := "abcdef1234567890abcdef1234567890abcdef12"
	short := full[:7]
	stats := map[string]git.CommitNumstat{
		short: {Lines: 12, Files: 2},
		full:  {Lines: 12, Files: 2},
	}
	resolved := map[string]string{short: full, full: full}
	got, ok := ticketCommitStats(stats, resolved, []string{short, full})
	if !ok || got.Lines != 12 || got.Files != 2 {
		t.Fatalf("short+full stats = %+v ok=%v, want 12 lines / 2 files once", got, ok)
	}
	if got, ok := ticketCommitStats(stats, resolved, []string{short, "deadbeef"}); ok || got.Lines != 0 || got.Files != 0 {
		t.Fatalf("missing commit stats = %+v ok=%v, want unavailable", got, ok)
	}
}
