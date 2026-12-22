package api_test

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

func getInsights(t *testing.T, e *testEnv, query string) api.InsightsResponse {
	t.Helper()
	resp := e.get("/api/insights?" + query)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/insights?%s status=%d: %s", query, resp.StatusCode, readBody(t, resp))
	}
	defer resp.Body.Close()
	var got api.InsightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestInsightsTrendsBucketLandedTicketsAndCompareWindows(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Trends")
	fs, err := board.Init(e.repoPath, board.Board{Name: "Trends", Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	at := func(d time.Duration) time.Time { return now.Add(d) }
	landed := func(title string, doingAgo, landedAgo time.Duration, reviews ...string) time.Time {
		t.Helper()
		tk, err := fs.Create(board.Ticket{Title: title, Column: "Done"}, "test")
		if err != nil {
			t.Fatal(err)
		}
		landedAt := at(-landedAgo)
		row := e.seedTicket(b, title)
		for i, verdict := range reviews {
			if err := e.store.AddVerdict(t.Context(), row.ID, db.Verdict{
				Source: db.VerdictFromAutoReview, Verdict: verdict,
				At: landedAt.Add(-time.Duration(len(reviews)-i) * time.Minute),
			}); err != nil {
				t.Fatal(err)
			}
		}
		notes := []board.Note{{At: landedAt, Text: "Landed kanban/x/" + title + " onto main (abcdef1):\n- abcdef1 feat: " + title}}
		if _, err := fs.Update(tk.Slug, "test", func(t *board.Ticket) error {
			t.Notes = notes
			t.History = []board.Event{
				// Time waiting in Ready is not part of the cycle.
				{At: at(-doingAgo - time.Hour), Kind: board.EventCreated, To: "Ready"},
				{At: at(-doingAgo), Kind: board.EventMoved, From: "Ready", To: "Doing"},
				{At: landedAt, Kind: board.EventMoved, From: "Review", To: "Done"},
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return landedAt
	}
	aLanded := landed("a", 27*time.Hour, 24*time.Hour, db.VerdictApproved)                       // cycle 3h, first pass
	bLanded := landed("b", 5*time.Hour, time.Hour, db.VerdictChanges, db.VerdictApproved)        // cycle 4h, rework
	landed("c", 10*24*time.Hour+2*time.Hour, 10*24*time.Hour, db.VerdictApproved)                // previous 7d window
	landed("d", 40*24*time.Hour+time.Hour, 40*24*time.Hour, db.VerdictError, db.VerdictApproved) // 90d window only

	// One stopped 2h session inside the window feeds the worker-hour series.
	tk := e.seedTicket(b, "worker")
	started, stopped := at(-3*time.Hour).Unix(), at(-time.Hour).Unix()
	if err := e.store.UpsertSession(t.Context(), &db.Session{
		TicketID: tk.ID, WorktreePath: filepath.Join(e.dir, "worker"), BranchName: "kanban/worker",
		Status: db.SessionStatusStopped, StartedAt: &started, StoppedAt: &stopped,
	}); err != nil {
		t.Fatal(err)
	}

	got := getInsights(t, e, "hours=168")
	tr := got.Trends
	if tr.Bucket != "day" || len(tr.Buckets) != 8 {
		t.Fatalf("7d trends bucket=%q len=%d, want day x8", tr.Bucket, len(tr.Buckets))
	}
	byDay := map[string]api.InsightsTrendBucket{}
	var done, commits int
	var worker int64
	for _, bk := range tr.Buckets {
		if bk.Days != 1 {
			t.Errorf("bucket %s days=%d, want 1", bk.Start, bk.Days)
		}
		byDay[bk.Start] = bk
		done += bk.DoneTickets
		commits += bk.LandedCommits
		worker += bk.WorkerSeconds
	}
	if done != got.Throughput.DoneTickets || commits != got.Throughput.LandedCommits || worker != got.Workforce.WorkerSeconds {
		t.Errorf("bucket sums done/commits/worker = %d/%d/%d, want %d/%d/%d", done, commits, worker,
			got.Throughput.DoneTickets, got.Throughput.LandedCommits, got.Workforce.WorkerSeconds)
	}
	if worker != 2*3600 {
		t.Errorf("worker seconds = %d, want 7200", worker)
	}
	aDay := byDay[aLanded.Format("2006-01-02")]
	if aDay.LandedTickets < 1 || aDay.ReviewedTickets < 1 || aDay.FirstPassTickets < 1 {
		t.Errorf("bucket for a = %+v, want a landed first-pass ticket", aDay)
	}
	bDay := byDay[bLanded.Format("2006-01-02")]
	if bDay.ReviewedTickets < 1 || bDay.FirstPassTickets != bDay.ReviewedTickets-1 || bDay.CycleTickets < 1 || bDay.MedianCycleSeconds == nil {
		t.Errorf("bucket for b = %+v, want one changes-needed ticket with a cycle time", bDay)
	}

	cur, prev := tr.Current, tr.Previous
	if cur.LandedTickets != 2 || cur.ReviewedTickets != 2 || cur.FirstPassTickets != 1 {
		t.Errorf("current = %+v, want 2 landed, 2 reviewed, 1 first pass", cur)
	}
	if cur.LandedTickets != got.Efficiency.LandedTickets || cur.ReviewedTickets != got.Quality.ReviewedTickets ||
		cur.FirstPassTickets != got.Quality.FirstPassTickets {
		t.Errorf("current = %+v disagrees with quality %+v", cur, got.Quality)
	}
	if cur.CycleTickets != 2 || cur.MedianCycleSeconds == nil || *cur.MedianCycleSeconds != 3.5*3600 {
		t.Errorf("current cycle = %d / %v, want 2 / 3.5h", cur.CycleTickets, cur.MedianCycleSeconds)
	}
	if prev.LandedTickets != 1 || prev.FirstPassTickets != 1 || prev.MedianCycleSeconds == nil || *prev.MedianCycleSeconds != 2*3600 {
		t.Errorf("previous = %+v, want ticket c: 1 landed first pass, 2h cycle", prev)
	}

	long := getInsights(t, e, "hours=2160")
	if long.Trends.Bucket != "week" {
		t.Fatalf("90d bucket = %q, want week", long.Trends.Bucket)
	}
	days, landedTotal := 0, 0
	for _, bk := range long.Trends.Buckets {
		days += bk.Days
		landedTotal += bk.LandedTickets
		if bk.Days < 1 || bk.Days > 7 {
			t.Errorf("weekly bucket %s days=%d", bk.Start, bk.Days)
		}
	}
	if days != 91 || len(long.Trends.Buckets) != 13 {
		t.Errorf("90d buckets cover %d days in %d buckets, want 91 in 13", days, len(long.Trends.Buckets))
	}
	// d's failed review is not a send-back, so its later approval is still a first pass.
	if landedTotal != 4 || long.Trends.Current.FirstPassTickets != 3 || long.Quality.FirstPassTickets != 3 {
		t.Errorf("90d landed=%d first-pass=%d (quality %d), want 4 / 3 / 3", landedTotal,
			long.Trends.Current.FirstPassTickets, long.Quality.FirstPassTickets)
	}
}
