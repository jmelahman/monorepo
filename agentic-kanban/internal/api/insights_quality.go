package api

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

// followUpFixLines is how many of a ticket's own lines one later fix commit
// must change for the ticket to have needed a follow-up fix.
const followUpFixLines = 5

// How a quality row's model is known.
const (
	modelObserved  = "observed"
	modelRequested = "requested" // asked for, never seen answering
	modelMixed     = "mixed"     // several models worked on the ticket
	modelUnknown   = "unknown"
)

// InsightsQuality is the quality section of GET /api/insights: did agents get
// landed tickets right first time, and was the same code fixed again soon
// after. See REGRESSIONS.md: "Insights rates say what they are divided by". The
// totals cover every landed ticket; Models splits them by the model
// that did the work, so its rows add up to the totals.
type InsightsQuality struct {
	// DirectorReviewsSince is when director reviews began to be recorded.
	// Earlier ones are in no figure.
	DirectorReviewsSince *time.Time `json:"director_reviews_since,omitempty"`
	InsightsQualityCounts
	Models []InsightsModelQuality `json:"models"`
}

// InsightsModelQuality is one model's quality. Attribution says how the model
// is known: "observed", "requested", "mixed" or "unknown". Model is empty for
// the last two.
type InsightsModelQuality struct {
	Model       string   `json:"model"`
	Attribution string   `json:"attribution"`
	Harnesses   []string `json:"harnesses"`
	InsightsQualityCounts
}

// InsightsQualityCounts are the quality figures of a group of landed tickets.
type InsightsQualityCounts struct {
	LandedTickets int `json:"landed_tickets"`
	// ReviewedTickets got at least one verdict, from the auto-review or the
	// director, before landing. FirstPassTickets of them were never sent back.
	// A review that failed gives no verdict.
	ReviewedTickets    int      `json:"reviewed_tickets"`
	NotReviewedTickets int      `json:"not_reviewed_tickets"`
	FirstPassTickets   int      `json:"first_pass_tickets"`
	FirstPassRate      *float64 `json:"first_pass_rate,omitempty"`
	SendBacks          int      `json:"send_backs"`
	// FollowUpTickets landed at least seven days ago. In FollowUpFixedTickets
	// of them, one fix commit from another ticket changed at least five of the
	// ticket's own lines within seven days.
	FollowUpTickets      int      `json:"follow_up_tickets"`
	FollowUpFixedTickets int      `json:"follow_up_fixed_tickets"`
	FollowUpRate         *float64 `json:"follow_up_rate,omitempty"`
	// Open tickets landed less than seven days ago, so their count of fixed
	// ones can still grow. Unknown ones git could not answer for.
	FollowUpOpenTickets      int                `json:"follow_up_open_tickets"`
	FollowUpOpenFixedTickets int                `json:"follow_up_open_fixed_tickets"`
	FollowUpUnknownTickets   int                `json:"follow_up_unknown_tickets"`
	Reviewers                []InsightsReviewer `json:"reviewers"`
}

// InsightsReviewer is one reviewer's verdicts on a group of tickets. Reviewer
// is the model the auto-review was started with, "director", or empty when the
// model wasn't recorded.
type InsightsReviewer struct {
	Reviewer  string `json:"reviewer"`
	Reviews   int    `json:"reviews"`
	SendBacks int    `json:"send_backs"`
}

// reviewOutcome is what the reviews of one ticket came to.
type reviewOutcome struct {
	reviews   int
	sendBacks int
	reviewers map[string]InsightsReviewer
}

func (o reviewOutcome) reviewed() bool  { return o.reviews > 0 }
func (o reviewOutcome) firstPass() bool { return o.reviews > 0 && o.sendBacks == 0 }

// reviewOutcomeAt sums up a ticket's verdicts up to its landing. A review that
// ended in an error judged nothing and is no review.
func reviewOutcomeAt(verdicts []db.Verdict, landedAt time.Time) reviewOutcome {
	var o reviewOutcome
	for _, v := range verdicts {
		if v.At.After(landedAt) || (v.Verdict != db.VerdictApproved && v.Verdict != db.VerdictChanges) {
			continue
		}
		name := modelName(v.ReviewerModel)
		if v.Source == db.VerdictFromDirector {
			name = db.VerdictFromDirector
		}
		if o.reviewers == nil {
			o.reviewers = map[string]InsightsReviewer{}
		}
		r := o.reviewers[name]
		r.Reviewer = name
		r.Reviews++
		o.reviews++
		if v.Verdict == db.VerdictChanges {
			r.SendBacks++
			o.sendBacks++
		}
		o.reviewers[name] = r
	}
	return o
}

// modelName is a model's name without its provider and effort, so
// "opencode-go/glm-5.3#high" and "glm-5.3" are one model.
func modelName(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "#")
	if s == "" {
		return ""
	}
	return path.Base(s)
}

// ticketModel names the model that did a ticket's work up to its landing. A
// requested model is used only where none was observed, and says so. An
// attempt whose model isn't known counts as another model when it ran in
// another harness.
func ticketModel(attempts []db.Attempt, landedAt time.Time, dispatchHarness string) InsightsModelQuality {
	m := InsightsModelQuality{Attribution: modelUnknown, Harnesses: []string{}}
	models := map[string]bool{} // whether each was observed
	known, blind := map[string]bool{}, map[string]bool{}
	for _, a := range attempts {
		if a.StartedAt.After(landedAt) {
			continue
		}
		if a.Harness != "" && !slices.Contains(m.Harnesses, a.Harness) {
			m.Harnesses = append(m.Harnesses, a.Harness)
		}
		seen := false
		for _, label := range append([]string{a.ObservedModel}, a.ObservedModels...) {
			if name := modelName(label); name != "" {
				models[name], seen = true, true
			}
		}
		if name := modelName(a.RequestedModel); !seen && name != "" {
			seen = true
			if !models[name] {
				models[name] = false // asked for only, so far
			}
		}
		if seen {
			known[a.Harness] = true
		} else {
			blind[a.Harness] = true
		}
	}
	if len(m.Harnesses) == 0 && dispatchHarness != "" {
		m.Harnesses = append(m.Harnesses, dispatchHarness)
	}
	slices.Sort(m.Harnesses)
	other := len(models) == 0 && len(blind) > 1
	for h := range blind {
		other = other || len(models) > 0 && !known[h]
	}
	switch {
	case len(models) > 1 || other:
		m.Attribution = modelMixed
	case len(models) == 1:
		for name, observed := range models {
			m.Model, m.Attribution = name, modelRequested
			if observed {
				m.Attribution = modelObserved
			}
		}
	}
	return m
}

// aggregateQuality fills resp.Quality from the landed cohort. files are the
// boards sharing the cohort's repositories, which say whose commit is whose.
func (h *handlers) aggregateQuality(ctx context.Context, resp *InsightsResponse, files []insightsFileBoard, boardIDs []int64, cohort []efficiencyTicket, now time.Time) error {
	since, err := h.store.WorkRecordsSince(ctx)
	if err != nil {
		return err
	}
	attempts, err := h.store.BoardAttempts(ctx, boardIDs)
	if err != nil {
		return err
	}
	fixed := h.followUpFixes(ctx, files, cohort, now)
	q := InsightsQuality{Models: []InsightsModelQuality{}}
	if !since.IsZero() {
		q.DirectorReviewsSince = &since
	}
	total := qualityGroup{}
	groups := map[string]*qualityGroup{}
	for _, et := range cohort {
		m := ticketModel(attempts[et.key()], et.landedAt, et.dispatchHarness)
		id := m.Attribution + "\x00" + m.Model
		if m.Attribution == modelUnknown {
			id += "\x00" + strings.Join(m.Harnesses, ",")
		}
		g := groups[id]
		if g == nil {
			g = &qualityGroup{row: m}
			groups[id] = g
		}
		for _, name := range m.Harnesses {
			if !slices.Contains(g.row.Harnesses, name) {
				g.row.Harnesses = append(g.row.Harnesses, name)
			}
		}
		total.add(et, fixed[et.key()], now)
		g.add(et, fixed[et.key()], now)
	}
	q.InsightsQualityCounts = total.counts()
	for _, g := range groups {
		g.row.InsightsQualityCounts = g.counts()
		slices.Sort(g.row.Harnesses)
		q.Models = append(q.Models, g.row)
	}
	slices.SortFunc(q.Models, func(a, b InsightsModelQuality) int {
		return cmp.Or(
			cmp.Compare(b.LandedTickets, a.LandedTickets),
			cmp.Compare(a.Model, b.Model),
			cmp.Compare(a.Attribution, b.Attribution),
			slices.Compare(a.Harnesses, b.Harnesses),
		)
	})
	resp.Quality = q
	return nil
}

type qualityGroup struct {
	row       InsightsModelQuality
	n         InsightsQualityCounts
	reviewers map[string]InsightsReviewer
}

func (g *qualityGroup) add(et efficiencyTicket, fix followUp, now time.Time) {
	g.n.LandedTickets++
	if et.review.reviewed() {
		g.n.ReviewedTickets++
	} else {
		g.n.NotReviewedTickets++
	}
	if et.review.firstPass() {
		g.n.FirstPassTickets++
	}
	g.n.SendBacks += et.review.sendBacks
	for name, r := range et.review.reviewers {
		if g.reviewers == nil {
			g.reviewers = map[string]InsightsReviewer{}
		}
		sum := g.reviewers[name]
		sum.Reviewer = name
		sum.Reviews += r.Reviews
		sum.SendBacks += r.SendBacks
		g.reviewers[name] = sum
	}
	tickets, fixed := &g.n.FollowUpTickets, &g.n.FollowUpFixedTickets
	if now.Before(et.landedAt.Add(insightsFollowUpWindow)) {
		tickets, fixed = &g.n.FollowUpOpenTickets, &g.n.FollowUpOpenFixedTickets
	}
	switch fix {
	case followUpUnknown:
		g.n.FollowUpUnknownTickets++
	case followUpFixed:
		*tickets++
		*fixed++
	case followUpNone:
		*tickets++
	}
}

func (g *qualityGroup) counts() InsightsQualityCounts {
	n := g.n
	n.FirstPassRate = ratio(n.FirstPassTickets, n.ReviewedTickets)
	n.FollowUpRate = ratio(n.FollowUpFixedTickets, n.FollowUpTickets)
	n.Reviewers = make([]InsightsReviewer, 0, len(g.reviewers))
	for _, r := range g.reviewers {
		n.Reviewers = append(n.Reviewers, r)
	}
	slices.SortFunc(n.Reviewers, func(a, b InsightsReviewer) int {
		return cmp.Or(cmp.Compare(b.Reviews, a.Reviews), cmp.Compare(a.Reviewer, b.Reviewer))
	})
	return n
}

func ratio(n, of int) *float64 {
	if of == 0 {
		return nil
	}
	v := float64(n) / float64(of)
	return &v
}

// followUp is whether a ticket needed a follow-up fix.
type followUp int

const (
	followUpUnknown followUp = iota // git could not answer
	followUpNone
	followUpFixed
)

type landedCommit struct {
	ticket db.TicketKey
	at     time.Time
}

// followUpFixes finds which cohort tickets another ticket's fix commit changed
// at least followUpFixLines lines of, within insightsFollowUpWindow of landing
// them. Each fix commit is blamed once and kept. See REGRESSIONS.md: "Insights
// reports are built once, behind the request".
func (h *handlers) followUpFixes(ctx context.Context, files []insightsFileBoard, cohort []efficiencyTicket, now time.Time) map[db.TicketKey]followUp {
	out := make(map[db.TicketKey]followUp, len(cohort))
	landedAt := make(map[db.TicketKey]time.Time, len(cohort))
	for _, et := range cohort {
		landedAt[et.key()] = et.landedAt
	}
	byRepo := map[string][]insightsFileBoard{}
	for _, fb := range files {
		if repo := strings.TrimSpace(fb.repo); repo != "" {
			byRepo[repo] = append(byRepo[repo], fb)
		}
	}
	for repo, boards := range byRepo {
		if !slices.ContainsFunc(cohort, func(et efficiencyTicket) bool {
			return slices.ContainsFunc(boards, func(fb insightsFileBoard) bool { return fb.id == et.boardID })
		}) {
			continue
		}
		history, err := h.insightsGit.get(ctx, repo)
		if err != nil {
			continue // every ticket of it stays unknown
		}
		history.followUpFixes(ctx, boards, landedAt, now, out)
	}
	return out
}

func (e *insightsGitHistory) followUpFixes(ctx context.Context, boards []insightsFileBoard, cohort map[db.TicketKey]time.Time, now time.Time, out map[db.TicketKey]followUp) {
	owners := e.landedCommits(boards, now)
	var first, last time.Time
	for _, landings := range owners {
		for _, l := range landings {
			if _, ok := cohort[l.ticket]; !ok {
				continue
			}
			out[l.ticket] = followUpNone
			if first.IsZero() || l.at.Before(first) {
				first = l.at
			}
			if l.at.After(last) {
				last = l.at
			}
		}
	}
	if last.IsZero() {
		return
	}
	var fixes []string
	for _, c := range e.commits {
		// A fix may be committed just before its landing note is written, and
		// so before the note of the landing it follows.
		if len(owners[c.SHA]) > 0 && subjectIsFixCommit(c.Subject) &&
			c.CommittedAt.After(first.Add(-time.Hour)) && !c.CommittedAt.After(last.Add(insightsFollowUpWindow)) {
			fixes = append(fixes, c.SHA)
		}
	}
	origins := e.repo.fixOrigins(ctx, fixes)
	for _, fix := range fixes {
		at := e.commits[e.index[fix]].CommittedAt
		own := func(ticket db.TicketKey) bool {
			return slices.ContainsFunc(owners[fix], func(l landedCommit) bool { return l.ticket == ticket })
		}
		changed, ok := origins[fix]
		if !ok {
			// Any ticket this fix could have been for has no answer.
			for _, landings := range owners {
				for _, l := range landings {
					if _, in := cohort[l.ticket]; in && !own(l.ticket) && out[l.ticket] == followUpNone &&
						at.After(l.at) && !at.After(l.at.Add(insightsFollowUpWindow)) {
						out[l.ticket] = followUpUnknown
					}
				}
			}
			continue
		}
		lines := map[db.TicketKey]int{}
		for sha, n := range changed {
			for _, l := range owners[sha] {
				if _, in := cohort[l.ticket]; in && !own(l.ticket) && !at.After(l.at.Add(insightsFollowUpWindow)) {
					lines[l.ticket] += n
				}
			}
		}
		for ticket, n := range lines {
			if n >= followUpFixLines {
				out[ticket] = followUpFixed
			}
		}
	}
}

// landedCommits maps each commit that a landing note names to the tickets that
// landed it. Notes hold abbreviated SHAs.
func (e *insightsGitHistory) landedCommits(boards []insightsFileBoard, now time.Time) map[string][]landedCommit {
	const abbrev = 7
	byPrefix := make(map[string][]string, len(e.commits))
	for _, c := range e.commits {
		byPrefix[c.SHA[:abbrev]] = append(byPrefix[c.SHA[:abbrev]], c.SHA)
	}
	owners := map[string][]landedCommit{}
	for _, fb := range boards {
		for _, t := range fb.tickets {
			for _, n := range t.Notes {
				if n.At.After(now) || !isLandedNote(n.Text) {
					continue
				}
				for _, sha := range parseLandedCommits(n.Text) {
					if len(sha) < abbrev {
						continue
					}
					for _, full := range byPrefix[sha[:abbrev]] {
						if strings.HasPrefix(full, sha) {
							owners[full] = append(owners[full], landedCommit{db.TicketKey{BoardID: fb.id, Slug: t.Slug}, n.At})
						}
					}
				}
			}
		}
	}
	return owners
}
