package api_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

// qualityRepo is a board over a real repository, with tickets landed in it.
type qualityRepo struct {
	*testEnv
	board *db.Board
	files *board.Store
	now   time.Time
}

func newQualityRepo(t *testing.T) *qualityRepo {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	e := newEnv(t)
	b := e.seedBoard("Quality")
	fs, err := board.Init(e.repoPath, board.Board{Name: b.Name, Columns: []string{"Backlog", "Doing", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	return &qualityRepo{testEnv: e, board: b, files: fs, now: time.Now().UTC().Truncate(time.Second)}
}

func (r *qualityRepo) daysAgo(n float64) time.Time {
	return r.now.Add(-time.Duration(n * 24 * float64(time.Hour)))
}

// commit writes files and commits them, returning the short SHA.
func (r *qualityRepo) commit(at time.Time, subject string, files map[string]string) string {
	r.t.Helper()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(r.repoPath, name), []byte(content), 0o644); err != nil {
			r.t.Fatal(err)
		}
		mustGit(r.t, r.repoPath, "add", name)
	}
	cmd := exec.Command("git", "commit", "-q", "-m", subject)
	cmd.Dir = r.repoPath
	stamp := at.Format(time.RFC3339)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+stamp, "GIT_COMMITTER_DATE="+stamp)
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git commit: %v: %s", err, out)
	}
	return strings.TrimSpace(gitOut(r.t, r.repoPath, "rev-parse", "HEAD"))[:12]
}

// land records a ticket that landed the commits a minute after at.
func (r *qualityRepo) land(title string, at time.Time, shas ...string) *db.Ticket {
	r.t.Helper()
	at = at.Add(time.Minute)
	tk, err := r.files.Create(board.Ticket{Title: title, Column: "Done"}, "test")
	if err != nil {
		r.t.Fatal(err)
	}
	note := fmt.Sprintf("Landed kanban/quality/%s onto main (%s):\n- %s", title, shas[0], strings.Join(shas, "\n- "))
	if _, err := r.files.Update(tk.Slug, "test", func(t *board.Ticket) error {
		t.Notes = []board.Note{{At: at, Author: "kanban", Text: note}}
		t.History = []board.Event{{At: at, Kind: board.EventMoved, From: "Doing", To: "Done"}}
		return nil
	}); err != nil {
		r.t.Fatal(err)
	}
	return r.seedTicket(r.board, title)
}

func (r *qualityRepo) attempt(tk *db.Ticket, at time.Time, harness, requested string, observed ...string) {
	r.t.Helper()
	a := db.Attempt{
		SessionID: tk.ID, RunID: fmt.Sprintf("%d-%d-%s", tk.ID, at.Unix(), harness), Harness: harness,
		RequestedModel: requested, ObservedModels: observed, StartedAt: at,
	}
	if len(observed) > 0 {
		a.ObservedModel = observed[len(observed)-1]
	}
	if err := r.store.OpenAttempt(r.t.Context(), tk.ID, a); err != nil {
		r.t.Fatal(err)
	}
}

func (r *qualityRepo) verdict(tk *db.Ticket, at time.Time, source, model, verdict string) {
	r.t.Helper()
	if err := r.store.AddVerdict(r.t.Context(), tk.ID, db.Verdict{
		Source: source, ReviewerModel: model, Verdict: verdict, At: at,
	}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *qualityRepo) quality(query string) api.InsightsQuality {
	r.t.Helper()
	return getInsights(r.t, r.testEnv, query).Quality
}

func rate(p *float64) float64 {
	if p == nil {
		return -1
	}
	return *p
}

func TestInsightsQualityByModel(t *testing.T) {
	r := newQualityRepo(t)
	landing := func(title string, daysAgo float64) (*db.Ticket, time.Time) {
		at := r.daysAgo(daysAgo)
		sha := r.commit(at, "feat: "+title, map[string]string{title + ".go": "package " + title + "\n"})
		return r.land(title, at, sha), at
	}
	const flash = "opencode-go/deepseek-v4.1-flash"

	// Approved at once. Both effort labels are one model.
	first, at := landing("first", 5)
	r.attempt(first, at.Add(-2*time.Hour), "opencode", flash+"#low", flash, flash+"#low")
	r.verdict(first, at.Add(-time.Hour), db.VerdictFromAutoReview, "openai/gpt-6.2-sol#high", db.VerdictApproved)

	// Sent back by the auto-review and by the director before it landed. The
	// verdict and the attempt after landing say nothing about this work.
	sent, at := landing("sent", 4)
	r.attempt(sent, at.Add(-3*time.Hour), "opencode", flash, flash)
	r.verdict(sent, at.Add(-3*time.Hour), db.VerdictFromAutoReview, "", db.VerdictChanges)
	r.verdict(sent, at.Add(-2*time.Hour), db.VerdictFromAutoReview, "", db.VerdictApproved)
	r.verdict(sent, at.Add(-time.Hour), db.VerdictFromDirector, "", db.VerdictChanges)
	r.verdict(sent, at.Add(time.Hour), db.VerdictFromDirector, "", db.VerdictChanges)
	r.attempt(sent, at.Add(time.Hour), "claude", "", "claude-opus-5-5")

	// Nobody reviewed these: one has no verdict, one a review that failed.
	quiet, at := landing("quiet", 3)
	r.attempt(quiet, at.Add(-time.Hour), "claude", "opus", "claude-opus-5-5")
	failed, at := landing("failed", 3)
	r.attempt(failed, at.Add(-time.Hour), "claude", "opus", "claude-opus-5-5")
	r.verdict(failed, at.Add(-time.Minute), db.VerdictFromAutoReview, "", db.VerdictError)

	// Two models did this one.
	mixed, at := landing("mixed", 2)
	r.attempt(mixed, at.Add(-3*time.Hour), "opencode", "", flash)
	r.attempt(mixed, at.Add(-2*time.Hour), "claude", "", "claude-opus-5-5")
	r.verdict(mixed, at.Add(-time.Hour), db.VerdictFromDirector, "", db.VerdictApproved)

	// agy never says which model answered.
	asked, at := landing("asked", 2)
	r.attempt(asked, at.Add(-time.Hour), "agy", "gemini-helium-high")
	blind, at := landing("blind", 2)
	r.attempt(blind, at.Add(-time.Hour), "agy", "")

	if err := r.store.FinishWorkBackfill(t.Context(), "attempts-and-verdicts"); err != nil {
		t.Fatal(err)
	}
	q := r.quality("hours=168")
	if q.DirectorReviewsSince == nil || time.Since(*q.DirectorReviewsSince) > time.Hour {
		t.Errorf("director reviews since %v, want when the server began to record them", q.DirectorReviewsSince)
	}
	if q.LandedTickets != 7 || q.ReviewedTickets != 3 || q.NotReviewedTickets != 4 || q.FirstPassTickets != 2 || q.SendBacks != 2 {
		t.Errorf("totals = %+v, want 7 landed, 3 reviewed, 2 first pass, 2 send-backs", q.InsightsQualityCounts)
	}
	type row struct {
		model, attribution, harnesses     string
		landed, reviewed, first, sendBack int
		rate                              float64
		reviewers                         string
	}
	got := make([]row, 0, len(q.Models))
	for _, m := range q.Models {
		var reviewers []string
		for _, v := range m.Reviewers {
			reviewers = append(reviewers, fmt.Sprintf("%s:%d/%d", v.Reviewer, v.SendBacks, v.Reviews))
		}
		slices.Sort(reviewers)
		got = append(got, row{
			m.Model, m.Attribution, strings.Join(m.Harnesses, ","),
			m.LandedTickets, m.ReviewedTickets, m.FirstPassTickets, m.SendBacks, rate(m.FirstPassRate), strings.Join(reviewers, " "),
		})
	}
	want := []row{
		{"claude-opus-5-5", "observed", "claude", 2, 0, 0, 0, -1, ""},
		{"deepseek-v4.1-flash", "observed", "opencode", 2, 2, 1, 2, 0.5, ":1/2 director:1/1 gpt-6.2-sol:0/1"},
		{"", "mixed", "claude,opencode", 1, 1, 1, 0, 1, "director:0/1"},
		{"", "unknown", "agy", 1, 0, 0, 0, -1, ""},
		{"gemini-helium-high", "requested", "agy", 1, 0, 0, 0, -1, ""},
	}
	if !slices.Equal(got, want) {
		t.Errorf("models =\n%+v\nwant\n%+v", got, want)
	}

	// Every section counts the same reviews.
	report := getInsights(t, r.testEnv, "hours=168")
	if cur := report.Trends.Current; cur.LandedTickets != 7 || cur.ReviewedTickets != 3 || cur.FirstPassTickets != 2 {
		t.Errorf("trend totals = %+v, want 7 landed, 3 reviewed, 2 first pass", cur)
	}
}

func goLines(name string, from, to int) string {
	var b strings.Builder
	for i := from; i <= to; i++ {
		fmt.Fprintf(&b, "%s line %d does its own thing\n", name, i)
	}
	return b.String()
}

func TestInsightsQualityFollowUpFixes(t *testing.T) {
	r := newQualityRepo(t)
	// Each ticket adds ten lines and is judged by what a later commit did.
	add := func(name string, daysAgo float64) {
		at := r.daysAgo(daysAgo)
		file := name + ".go"
		if name == "guide" {
			file = "guide.md"
		}
		r.land(name, at, r.commit(at, "feat: "+name, map[string]string{file: goLines(name, 1, 10)}))
	}
	later := func(ticket, subject string, daysAgo float64, files map[string]string) {
		at := r.daysAgo(daysAgo)
		r.land(ticket, at, r.commit(at, subject, files))
	}
	add("broken", 20)
	add("nearly", 20)
	add("late", 20)
	add("polished", 20)
	add("moved", 20)
	add("guide", 20)
	later("mend-broken", "fix: broken", 14, map[string]string{"broken.go": goLines("mended", 1, 5) + goLines("broken", 6, 10)})
	later("mend-nearly", "fix: nearly", 14, map[string]string{"nearly.go": goLines("mended", 1, 4) + goLines("nearly", 5, 10)})
	later("mend-late", "fix: late", 12, map[string]string{"late.go": goLines("mended", 1, 10)})
	later("polish", "refactor: polished", 14, map[string]string{"polished.go": goLines("neater", 1, 10)})
	later("split", "fix(web): split a file that grew too long", 14, map[string]string{
		"moved.go": goLines("moved", 1, 2), "moved_more.go": goLines("moved", 3, 10),
	})
	later("mend-guide", "fix(docs): guide", 14, map[string]string{"guide.md": goLines("mended", 1, 10)})

	// A ticket's own fix commit is part of its work.
	at := r.daysAgo(20)
	one := r.commit(at, "feat: own", map[string]string{"own.go": goLines("own", 1, 10)})
	two := r.commit(at, "fix: own", map[string]string{"own.go": goLines("better", 1, 10)})
	r.land("own", at, one, two)
	// Git can't say anything about a commit it doesn't have.
	r.land("lost", at, "abcdef012345")

	// Too young to be in the rate, whatever happened so far.
	add("young", 3)
	add("young-broken", 3)
	later("mend-young", "fix: young", 2, map[string]string{"young-broken.go": goLines("mended", 1, 10)})

	q := r.quality("hours=720")
	if q.LandedTickets != 17 || q.FollowUpTickets != 13 || q.FollowUpFixedTickets != 1 || q.FollowUpUnknownTickets != 1 ||
		q.FollowUpOpenTickets != 3 || q.FollowUpOpenFixedTickets != 1 || rate(q.FollowUpRate) != 1.0/13 {
		t.Errorf("follow-ups = %+v, want only broken fixed of 13, young-broken of 3 open, lost unknown", q.InsightsQualityCounts)
	}

	// A new fix shows in the next report, which keeps the earlier answers.
	later("mend-more", "fix: young again", 1, map[string]string{"young.go": goLines("mended", 1, 5) + goLines("young", 6, 10)})
	q = r.quality("hours=719")
	if q.FollowUpFixedTickets != 1 || q.FollowUpOpenTickets != 4 || q.FollowUpOpenFixedTickets != 2 {
		t.Errorf("after another fix = %+v, want 2 of 4 open fixed", q.InsightsQualityCounts)
	}
}

// TestInsightsQualityFollowUpAcrossBoards covers a fix landed from another
// board over the same repository, in a report scoped to the first board.
func TestInsightsQualityFollowUpAcrossBoards(t *testing.T) {
	r := newQualityRepo(t)
	at := r.daysAgo(12)
	r.land("shared", at, r.commit(at, "feat: shared", map[string]string{"shared.go": goLines("shared", 1, 10)}))
	at = r.daysAgo(10)
	fix := r.commit(at, "fix: shared", map[string]string{"shared.go": goLines("mended", 1, 10)})

	if q := r.quality(fmt.Sprintf("hours=720&board_id=%d", r.board.ID)); q.FollowUpTickets != 1 || q.FollowUpFixedTickets != 0 {
		t.Errorf("fix that no ticket landed = %+v, want it in no figure", q.InsightsQualityCounts)
	}
	dir := filepath.Join(r.repoPath, "other")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	other := &db.Board{Name: "Other", Slug: "other", RepoPath: r.repoPath, ProjectDir: "other", BaseBranch: "main"}
	if err := r.store.CreateBoard(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	fs, err := board.Init(dir, board.Board{Name: "Other", Columns: []string{"Done"}})
	if err != nil {
		t.Fatal(err)
	}
	(&qualityRepo{testEnv: r.testEnv, board: other, files: fs, now: r.now}).land("mend", at, fix)
	if q := r.quality(fmt.Sprintf("hours=719&board_id=%d", r.board.ID)); q.LandedTickets != 1 || q.FollowUpFixedTickets != 1 {
		t.Errorf("fix from another board = %+v, want the ticket fixed", q.InsightsQualityCounts)
	}
}
