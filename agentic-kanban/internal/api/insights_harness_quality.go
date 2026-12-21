package api

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/friction"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/harness"
)

// Diff-size buckets for churn-by-size: changed lines (added + removed) in a
// landed ticket's commits. Small is 100 lines or fewer, medium is up to 500,
// and large is anything above that.
const (
	harnessSizeSmallMax  = 100
	harnessSizeMediumMax = 500
)

// InsightsHarnessChurnBucket is one diff-size bucket's review churn. Churn is
// the total number of send-backs (auto-review CHANGES NEEDED notes plus
// director send-back notes); churned_tickets counts tickets with at least one.
type InsightsHarnessChurnBucket struct {
	Tickets          int      `json:"tickets"`
	ReviewChurn      int      `json:"review_churn"`
	ChurnedTickets   int      `json:"churned_tickets"`
	FirstPassTickets int      `json:"first_pass_tickets"`
	FirstPassRate    *float64 `json:"first_pass_rate,omitempty"`
}

// InsightsHarnessChurnBySize splits one harness row's churn by landed diff
// size. Tickets without measurable landed commits (for example a board whose
// repository is unavailable) stay out of every bucket.
type InsightsHarnessChurnBySize struct {
	Small  InsightsHarnessChurnBucket `json:"small"`
	Medium InsightsHarnessChurnBucket `json:"medium"`
	Large  InsightsHarnessChurnBucket `json:"large"`
}

// InsightsHarnessQualityRow compares landed tickets for one harness, or for
// one observed model within a harness (nested in Harnesses[].Models). Counts
// are always present so small samples stay visible; rates and medians with no
// denominator are omitted. First-pass means landed with zero send-backs, where
// a send-back is an auto-review CHANGES NEEDED verdict or a director note
// sending work back. Time to land runs from the first dispatch (or first
// Doing entry when there was no dispatch record) to landing. Active time and
// tokens come only from persisted worker turns; missing evidence is omitted,
// never reported as zero. Diff size measures the latest landing note's
// commits in the board's repository. Post-land defects are not derivable
// cheaply from current data and stay null until a tracked defect link exists.
type InsightsHarnessQualityRow struct {
	Harness       string `json:"harness"`
	ObservedModel string `json:"observed_model,omitempty"`
	SmallSample   bool   `json:"small_sample"`

	LandedTickets    int `json:"landed_tickets"`
	AbandonedTickets int `json:"abandoned_tickets"`
	ReopenedTickets  int `json:"reopened_tickets"`

	ReviewChurn      int      `json:"review_churn"`
	ChurnedTickets   int      `json:"churned_tickets"`
	FirstPassTickets int      `json:"first_pass_tickets"`
	FirstPassRate    *float64 `json:"first_pass_rate,omitempty"`

	PostLandDefects    *int     `json:"post_land_defects"`
	PostLandDefectRate *float64 `json:"post_land_defect_rate,omitempty"`

	TimeToLandTickets       int      `json:"time_to_land_tickets"`
	MedianTimeToLandSeconds *float64 `json:"median_time_to_land_seconds,omitempty"`
	ActiveTimeTickets       int      `json:"active_time_tickets"`
	MedianActiveSeconds     *float64 `json:"median_active_seconds,omitempty"`

	TokenTickets          int      `json:"token_tickets"`
	TokenCoverage         *float64 `json:"token_coverage,omitempty"`
	TotalTokens           *int64   `json:"total_tokens,omitempty"`
	TokensPerLandedTicket *float64 `json:"tokens_per_landed_ticket,omitempty"`

	DiffSizeTickets int                        `json:"diff_size_tickets"`
	MedianDiffLines *float64                   `json:"median_diff_lines,omitempty"`
	MedianDiffFiles *float64                   `json:"median_diff_files,omitempty"`
	ChurnBySize     InsightsHarnessChurnBySize `json:"churn_by_size"`

	Models []InsightsHarnessQualityRow `json:"models,omitempty"`
}

// InsightsHarnessQuality is the per-harness (and per-model where observed)
// quality comparison section of GET /api/insights.
type InsightsHarnessQuality struct {
	Harnesses []InsightsHarnessQualityRow `json:"harnesses"`
}

type harnessQualityBucketAcc struct {
	tickets, churn, churned, firstPass int
}

type harnessQualityAcc struct {
	landed, abandoned, reopened int
	churn, churned, firstPass   int
	timeToLand, active          []time.Duration
	tokenTickets                int
	totalTokens                 int64
	diffLines, diffFiles        []float64
	buckets                     map[string]*harnessQualityBucketAcc
	models                      map[string]*harnessQualityAcc
}

func newHarnessQualityAcc() *harnessQualityAcc {
	return &harnessQualityAcc{
		buckets: map[string]*harnessQualityBucketAcc{},
		models:  map[string]*harnessQualityAcc{},
	}
}

func (a *harnessQualityAcc) bucket(name string) *harnessQualityBucketAcc {
	b := a.buckets[name]
	if b == nil {
		b = &harnessQualityBucketAcc{}
		a.buckets[name] = b
	}
	return b
}

func (a *harnessQualityAcc) model(name string) *harnessQualityAcc {
	m := a.models[name]
	if m == nil {
		m = newHarnessQualityAcc()
		a.models[name] = m
	}
	return m
}

type harnessQualityTicket struct {
	key           ticketTurnKey
	et            efficiencyTicket
	ticket        board.Ticket
	turns         []db.WorkerTurn
	harness       string
	model         string
	sendBacks     int
	timeToLand    time.Duration
	hasTimeToLand bool
	active        time.Duration
	hasActive     bool
	tokens        *int64
	diffLines     int
	diffFiles     int
	hasDiffSize   bool
	reopened      bool
}

func normalizeHarnessIdentity(set map[string]bool) string {
	known := map[string]bool{}
	for id := range set {
		id = strings.TrimSpace(id)
		if id != "" && harness.IsKnown(id) {
			known[id] = true
		}
	}
	return breakdownIdentity(known)
}

func sessionHarnesses(sessions map[int64][]db.TicketSession) map[ticketTurnKey]map[string]bool {
	out := map[ticketTurnKey]map[string]bool{}
	for boardID, rows := range sessions {
		for _, s := range rows {
			if s.TicketSlug == "" || !harness.IsKnown(s.Harness) {
				continue
			}
			key := ticketTurnKey{boardID: boardID, slug: s.TicketSlug}
			if out[key] == nil {
				out[key] = map[string]bool{}
			}
			out[key][s.Harness] = true
		}
	}
	return out
}

// qualityTicketHarness attributes a ticket to one harness: its dispatch
// history up to cutoff, else its recorded session harness, else Codex when
// persisted worker turns are present (today only Codex writes turns). A ticket
// with both non-Codex harness attribution and Codex turns is Mixed, matching
// model_efficiency.comparisons.
func qualityTicketHarness(history []board.Event, cutoff time.Time, sessionSets map[ticketTurnKey]map[string]bool, key ticketTurnKey, turns []db.WorkerTurn) string {
	dispatched := map[string]bool{}
	mixed := false
	for _, ev := range history {
		if ev.Kind != board.EventDispatched || ev.At.After(cutoff) {
			continue
		}
		id := strings.TrimSpace(ev.Harness)
		if id == "" {
			continue
		}
		if len(dispatched) > 0 && !dispatched[id] {
			mixed = true
		}
		dispatched[id] = true
	}
	base := ""
	switch {
	case mixed || len(dispatched) > 1:
		base = breakdownMixed
	case len(dispatched) == 1:
		for id := range dispatched {
			base = id
		}
	default:
		base = normalizeHarnessIdentity(sessionSets[key])
		if base == breakdownUnknown && len(turns) > 0 {
			base = "codex"
		}
	}
	if base == "" {
		base = breakdownUnknown
	}
	if len(turns) > 0 && base != "codex" && base != breakdownMixed && base != breakdownUnknown {
		base = breakdownMixed
	}
	return base
}

func qualityTicketModel(turns []db.WorkerTurn) string {
	if len(turns) == 0 {
		return ""
	}
	mixed, models := ticketHasMixedModel(turns)
	if mixed || len(models) > 1 {
		return breakdownMixed
	}
	if len(models) == 1 {
		for m := range models {
			return m
		}
	}
	return ""
}

func ticketSendBacks(notes []board.Note, until time.Time) int {
	count := 0
	for _, n := range notes {
		if n.At.After(until) {
			continue
		}
		if ar, ok := parseAutoReviewNote(n.Text); ok && ar.outcome == "CHANGES NEEDED" {
			count++
			continue
		}
		if friction.IsDirectorSendBack(n.Author, n.Text) {
			count++
		}
	}
	return count
}

func firstDoingTime(history []board.Event, until time.Time) time.Time {
	events := append([]board.Event(nil), history...)
	slices.SortFunc(events, func(a, b board.Event) int { return a.At.Compare(b.At) })
	for _, ev := range events {
		if ev.At.After(until) {
			break
		}
		if (ev.Kind == board.EventMoved || ev.Kind == board.EventCreated) && strings.EqualFold(ev.To, "Doing") {
			return ev.At
		}
	}
	return time.Time{}
}

func ticketReopenedAfter(history []board.Event, landedAt, until time.Time) bool {
	for _, ev := range history {
		if ev.Kind != board.EventMoved || ev.At.Before(landedAt) || ev.At.After(until) {
			continue
		}
		if strings.EqualFold(ev.From, "Done") && !strings.EqualFold(ev.To, "Done") {
			return true
		}
	}
	return false
}

// latestLandingCommits returns the commit SHAs from the landing note(s) at
// landedAt, so a re-landed ticket measures its current landing.
func latestLandingCommits(notes []board.Note, landedAt time.Time) []string {
	var out []string
	for _, n := range notes {
		if !isLandedNote(n.Text) || !n.At.Equal(landedAt) {
			continue
		}
		for _, sha := range parseLandedCommits(n.Text) {
			sha = strings.ToLower(strings.TrimSpace(sha))
			if sha != "" && !slices.Contains(out, sha) {
				out = append(out, sha)
			}
		}
	}
	return out
}

func ticketWorkedBefore(history []board.Event, cutoff time.Time) bool {
	for _, ev := range history {
		if ev.At.After(cutoff) {
			continue
		}
		if ev.Kind == board.EventDispatched {
			return true
		}
		if (ev.Kind == board.EventMoved || ev.Kind == board.EventCreated) && strings.EqualFold(ev.To, "Doing") {
			return true
		}
	}
	return false
}

func ticketLandedAtOrBefore(notes []board.Note, cutoff time.Time) bool {
	for _, n := range notes {
		if !n.At.After(cutoff) && isLandedNote(n.Text) && len(parseLandedCommits(n.Text)) > 0 {
			return true
		}
	}
	return false
}

func (a *harnessQualityAcc) addLanded(t harnessQualityTicket) {
	a.landed++
	if t.sendBacks > 0 {
		a.churn += t.sendBacks
		a.churned++
	} else {
		a.firstPass++
	}
	if t.reopened {
		a.reopened++
	}
	if t.hasTimeToLand {
		a.timeToLand = append(a.timeToLand, t.timeToLand)
	}
	if t.hasActive {
		a.active = append(a.active, t.active)
	}
	if t.tokens != nil {
		a.tokenTickets++
		a.totalTokens += *t.tokens
	}
	if t.hasDiffSize {
		a.diffLines = append(a.diffLines, float64(t.diffLines))
		a.diffFiles = append(a.diffFiles, float64(t.diffFiles))
		bucket := "large"
		switch {
		case t.diffLines <= harnessSizeSmallMax:
			bucket = "small"
		case t.diffLines <= harnessSizeMediumMax:
			bucket = "medium"
		}
		b := a.bucket(bucket)
		b.tickets++
		b.churn += t.sendBacks
		if t.sendBacks > 0 {
			b.churned++
		} else {
			b.firstPass++
		}
	}
}

func (a *harnessQualityAcc) row(harnessID, model string) InsightsHarnessQualityRow {
	row := InsightsHarnessQualityRow{
		Harness:          harnessID,
		ObservedModel:    model,
		LandedTickets:    a.landed,
		AbandonedTickets: a.abandoned,
		ReopenedTickets:  a.reopened,
		ReviewChurn:      a.churn,
		ChurnedTickets:   a.churned,
		FirstPassTickets: a.firstPass,
		PostLandDefects:  nil,
		DiffSizeTickets:  len(a.diffLines),
		SmallSample:      a.landed < 5,
		ChurnBySize:      InsightsHarnessChurnBySize{},
	}
	if a.landed > 0 {
		v := float64(a.firstPass) / float64(a.landed)
		row.FirstPassRate = &v
	}
	if len(a.timeToLand) > 0 {
		v := medianDuration(a.timeToLand).Seconds()
		row.MedianTimeToLandSeconds = &v
		row.TimeToLandTickets = len(a.timeToLand)
	}
	if len(a.active) > 0 {
		v := medianDuration(a.active).Seconds()
		row.MedianActiveSeconds = &v
		row.ActiveTimeTickets = len(a.active)
	}
	if a.tokenTickets > 0 {
		total := a.totalTokens
		row.TokenTickets = a.tokenTickets
		row.TotalTokens = &total
		if a.landed > 0 {
			coverage := float64(a.tokenTickets) / float64(a.landed)
			row.TokenCoverage = &coverage
			per := float64(total) / float64(a.landed)
			row.TokensPerLandedTicket = &per
		}
	}
	if len(a.diffLines) > 0 {
		lines := distribution(a.diffLines)
		files := distribution(a.diffFiles)
		row.MedianDiffLines = lines.Median
		row.MedianDiffFiles = files.Median
	}
	fill := func(b *harnessQualityBucketAcc) InsightsHarnessChurnBucket {
		if b == nil {
			return InsightsHarnessChurnBucket{}
		}
		out := InsightsHarnessChurnBucket{
			Tickets:          b.tickets,
			ReviewChurn:      b.churn,
			ChurnedTickets:   b.churned,
			FirstPassTickets: b.firstPass,
		}
		if b.tickets > 0 {
			v := float64(b.firstPass) / float64(b.tickets)
			out.FirstPassRate = &v
		}
		return out
	}
	row.ChurnBySize = InsightsHarnessChurnBySize{
		Small:  fill(a.buckets["small"]),
		Medium: fill(a.buckets["medium"]),
		Large:  fill(a.buckets["large"]),
	}
	if len(a.models) > 0 {
		names := make([]string, 0, len(a.models))
		for name := range a.models {
			names = append(names, name)
		}
		slices.Sort(names)
		row.Models = make([]InsightsHarnessQualityRow, 0, len(names))
		for _, name := range names {
			row.Models = append(row.Models, a.models[name].row(harnessID, name))
		}
	}
	return row
}

func turnsByTicketKey(turns []db.WorkerTurn) map[ticketTurnKey][]db.WorkerTurn {
	out := map[ticketTurnKey][]db.WorkerTurn{}
	for _, t := range turns {
		if t.TicketSlug == "" {
			continue
		}
		key := ticketTurnKey{boardID: t.BoardID, slug: t.TicketSlug}
		out[key] = append(out[key], t)
	}
	return out
}

func boardTicketsByKey(files []insightsFileBoard) map[ticketTurnKey]board.Ticket {
	out := map[ticketTurnKey]board.Ticket{}
	for _, fb := range files {
		for _, tk := range fb.tickets {
			out[ticketTurnKey{boardID: fb.id, slug: tk.Slug}] = tk
		}
	}
	return out
}

func accForHarness(accs map[string]*harnessQualityAcc, id string) *harnessQualityAcc {
	a := accs[id]
	if a == nil {
		a = newHarnessQualityAcc()
		accs[id] = a
	}
	return a
}

func harnessQualityTicketStart(et efficiencyTicket, tk board.Ticket) time.Time {
	if !et.firstDispatch.IsZero() {
		return et.firstDispatch
	}
	return firstDoingTime(tk.History, et.landedAt)
}

func buildHarnessQualityItems(cohort []efficiencyTicket, ticketByKey map[ticketTurnKey]board.Ticket, turnsByKey map[ticketTurnKey][]db.WorkerTurn, sessionSets map[ticketTurnKey]map[string]bool, now time.Time) ([]harnessQualityTicket, map[ticketTurnKey][]string) {
	items := make([]harnessQualityTicket, 0, len(cohort))
	commitsByTicket := map[ticketTurnKey][]string{}
	for _, et := range cohort {
		key := ticketTurnKey{boardID: et.boardID, slug: et.slug}
		tk := ticketByKey[key]
		ticketTurns := landedTicketTurns(turnsByKey[key], et.landedAt)
		item := harnessQualityTicket{
			key:       key,
			et:        et,
			ticket:    tk,
			turns:     ticketTurns,
			harness:   qualityTicketHarness(tk.History, et.landedAt, sessionSets, key, ticketTurns),
			model:     qualityTicketModel(ticketTurns),
			sendBacks: ticketSendBacks(tk.Notes, et.landedAt),
			reopened:  ticketReopenedAfter(tk.History, et.landedAt, now),
		}
		start := harnessQualityTicketStart(et, tk)
		if !start.IsZero() && !et.landedAt.Before(start) {
			item.timeToLand = et.landedAt.Sub(start)
			item.hasTimeToLand = true
		}
		if item.harness != breakdownMixed {
			if active := observedActiveSeconds(ticketTurns, start, et.landedAt); active != nil {
				item.active = time.Duration(*active * float64(time.Second))
				item.hasActive = true
			}
		}
		var tokens modelTokenTotals
		for _, t := range ticketTurns {
			tokens.addTurn(t)
		}
		item.tokens = tokens.total
		commitsByTicket[key] = latestLandingCommits(tk.Notes, et.landedAt)
		items = append(items, item)
	}
	return items, commitsByTicket
}

func ticketCommitStats(stats map[string]git.CommitNumstat, resolved map[string]string, shas []string) (git.CommitNumstat, bool) {
	if len(shas) == 0 {
		return git.CommitNumstat{}, false
	}
	var total git.CommitNumstat
	seen := map[string]bool{}
	for _, sha := range shas {
		key := strings.ToLower(sha)
		st, found := stats[key]
		if !found {
			return git.CommitNumstat{}, false
		}
		canonical := resolved[key]
		if canonical == "" {
			canonical = key
		}
		if seen[canonical] {
			continue
		}
		seen[canonical] = true
		total.Lines += st.Lines
		total.Files += st.Files
		total.Additions += st.Additions
		total.Deletions += st.Deletions
		total.TestAdditions += st.TestAdditions
		total.TestDeletions += st.TestDeletions
		total.Paths = append(total.Paths, st.Paths...)
	}
	return total, true
}

// diffSizesByTicket measures landed diff sizes in one batch per board/commit
// set. Tickets whose commits are missing from the repo are left out.
func (h *handlers) diffSizesByTicket(ctx context.Context, files []insightsFileBoard, items []harnessQualityTicket, commitsByTicket map[ticketTurnKey][]string) map[ticketTurnKey]git.CommitNumstat {
	out := map[ticketTurnKey]git.CommitNumstat{}
	commitsByBoard := map[int64][]string{}
	for _, item := range items {
		commitsByBoard[item.et.boardID] = append(commitsByBoard[item.et.boardID], commitsByTicket[item.key]...)
	}
	for _, fb := range files {
		shas := commitsByBoard[fb.id]
		if len(shas) == 0 || strings.TrimSpace(fb.repo) == "" {
			continue
		}
		stats, resolved := h.insightsGit.numstats(ctx, fb.repo, shas)
		for _, item := range items {
			if item.et.boardID != fb.id {
				continue
			}
			if st, ok := ticketCommitStats(stats, resolved, commitsByTicket[item.key]); ok {
				out[item.key] = st
			}
		}
	}
	return out
}

func accumulateHarnessQuality(items []harnessQualityTicket, stats map[ticketTurnKey]git.CommitNumstat, accs map[string]*harnessQualityAcc) {
	for i := range items {
		item := &items[i]
		if st, ok := stats[item.key]; ok {
			item.diffLines, item.diffFiles, item.hasDiffSize = st.Lines, st.Files, true
		}
		a := accForHarness(accs, item.harness)
		a.addLanded(*item)
		// Mixed-model tickets stay on the harness row; "Mixed" is a label, not
		// an observed model that should appear as a nested model row.
		if item.model != "" && item.model != breakdownMixed {
			a.model(item.model).addLanded(*item)
		}
	}
}

// ticketAttemptInWindow reports work started (dispatch or Doing) in the
// window and the latest archive timestamp in it.
func ticketAttemptInWindow(tk board.Ticket, since, now time.Time) (bool, time.Time) {
	attempted := false
	var archivedAt time.Time
	for _, ev := range tk.History {
		if ev.At.Before(since) || ev.At.After(now) {
			continue
		}
		switch {
		case ev.Kind == board.EventArchived:
			if archivedAt.IsZero() || ev.At.After(archivedAt) {
				archivedAt = ev.At
			}
		case ev.Kind == board.EventDispatched:
			attempted = true
		case (ev.Kind == board.EventMoved || ev.Kind == board.EventCreated) && strings.EqualFold(ev.To, "Doing"):
			attempted = true
		}
	}
	return attempted, archivedAt
}

func turnsBeforeCutoff(turns []db.WorkerTurn, cutoff time.Time) []db.WorkerTurn {
	var out []db.WorkerTurn
	for _, t := range turns {
		if !turnStartedAfter(t, cutoff) {
			out = append(out, t)
		}
	}
	return out
}

// addAttemptedHarnesses includes harnesses with attempted work or abandoned
// tickets in the window even when they landed nothing, so a zero-landed
// harness is visible instead of silently missing from the comparison.
func addAttemptedHarnesses(files []insightsFileBoard, accs map[string]*harnessQualityAcc, turnsByKey map[ticketTurnKey][]db.WorkerTurn, sessionSets map[ticketTurnKey]map[string]bool, landed map[ticketTurnKey]bool, since, now time.Time) {
	for _, fb := range files {
		for _, tk := range fb.tickets {
			key := ticketTurnKey{boardID: fb.id, slug: tk.Slug}
			// Landed tickets are already counted under the harness that landed
			// them. A later reopen/redispatch must not add an attempted row at
			// now under another harness (or Mixed) with all-zero metrics.
			if landed[key] {
				continue
			}
			attempted, archivedAt := ticketAttemptInWindow(tk, since, now)
			cutoff := now
			if !archivedAt.IsZero() {
				cutoff = archivedAt
			}
			worked := ticketWorkedBefore(tk.History, cutoff)
			abandoned := !archivedAt.IsZero() && worked && !ticketLandedAtOrBefore(tk.Notes, archivedAt)
			// An archive event alone is not work: an untouched archived ticket,
			// or one archived after an earlier landing, must not create a
			// zero row. In-window dispatch/Doing work or an abandoned worked
			// ticket does make the harness visible.
			if !attempted && !abandoned {
				continue
			}
			turns := turnsBeforeCutoff(turnsByKey[key], cutoff)
			harnessID := qualityTicketHarness(tk.History, cutoff, sessionSets, key, turns)
			a := accForHarness(accs, harnessID)
			if abandoned {
				a.abandoned++
				if model := qualityTicketModel(turns); model != "" && model != breakdownMixed {
					a.model(model).abandoned++
				}
			}
		}
	}
}

// aggregateHarnessQuality builds the per-harness and per-observed-model quality
// comparison over landed tickets in the window. It reads board files already
// loaded by the report, the worker turns and sessions loaded for the other
// sections, and batched read-only git numstat calls for landed diff sizes.
func (h *handlers) aggregateHarnessQuality(ctx context.Context, resp *InsightsResponse, files, attributionFiles []insightsFileBoard, cohort []efficiencyTicket, turns []db.WorkerTurn, sessions map[int64][]db.TicketSession, since, now time.Time) {
	sessionSets := sessionHarnesses(sessions)
	turnsByKey := turnsByTicketKey(turns)
	ticketByKey := boardTicketsByKey(files)
	items, commitsByTicket := buildHarnessQualityItems(cohort, ticketByKey, turnsByKey, sessionSets, now)
	stats := h.diffSizesByTicket(ctx, files, items, commitsByTicket)
	h.aggregateVersionControl(ctx, resp, files, attributionFiles, items, commitsByTicket, stats, since, now)
	accs := map[string]*harnessQualityAcc{}
	accumulateHarnessQuality(items, stats, accs)
	landed := make(map[ticketTurnKey]bool, len(items))
	for _, item := range items {
		landed[item.key] = true
	}
	addAttemptedHarnesses(files, accs, turnsByKey, sessionSets, landed, since, now)

	rows := make([]InsightsHarnessQualityRow, 0, len(accs))
	for id, a := range accs {
		rows = append(rows, a.row(id, ""))
	}
	slices.SortFunc(rows, func(a, b InsightsHarnessQualityRow) int {
		return cmp.Or(cmp.Compare(b.LandedTickets, a.LandedTickets), strings.Compare(a.Harness, b.Harness))
	})
	resp.HarnessQuality = InsightsHarnessQuality{Harnesses: rows}
}
