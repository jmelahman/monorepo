package director

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantoml"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/systemone"
	"github.com/jmelahman/kanban/internal/usage"
)

// The check-in is a periodic line typed into the running director (every
// director.checkin_minutes, default 60) listing workers that have been
// working longer than director.checkin_after_minutes (default 30) and
// Review/Doing tickets idle that long. Selection is deterministic
// (selectCheckin). When the server has a decision model, each long-running
// worker is annotated with what it is likely doing (annotateCheckin); the
// annotation only shapes the line and fails open.

const (
	// checkinTick is how often the check-in job samples worker activity and
	// checks whether a board's check-in is due.
	checkinTick = time.Minute
	// maxCheckinEntries caps each list in one check-in line.
	maxCheckinEntries = 8
	// checkinScreenLines is how many screen lines go to the decision model.
	checkinScreenLines = 40
)

// Columns whose tickets a check-in lists when they sit idle.
var checkinIdleColumns = []string{"Review", "Doing"}

// Idle states of a Review/Doing ticket in a check-in.
const (
	checkinWaiting  = "waiting"   // agent at its prompt
	checkinBlocked  = "blocked"   // agent at a permission prompt
	checkinStopped  = "stopped"   // agent exited
	checkinNoWorker = "no worker" // ticket never had a session
)

// checkinTicket is what selection needs to know about one ticket and its
// latest worker session.
type checkinTicket struct {
	Slug    string
	Column  string
	Harness string
	// SessionID is the ticket's latest session, or 0 when it has none.
	SessionID int64
	// Live reports whether the session's agent PTY is running.
	Live bool
	// Activity is the agent's session.Activity* state.
	Activity string
	// WorkingSince is when the agent was first seen working without a
	// break; zero when it isn't working.
	WorkingSince time.Time
	// IdleSince is when the worker last did anything: its last output, its
	// last working sample, or when it stopped. Zero when unknown.
	IdleSince time.Time
	// LastOutput is the agent's last PTY output; zero when unknown.
	LastOutput time.Time
}

// CheckinEntry is one ticket listed in a check-in.
type CheckinEntry struct {
	SessionID int64
	Slug      string
	Column    string
	Harness   string
	// State is "working" for a running worker, or an idle state.
	State string
	// For is how long it has been running, or idle.
	For time.Duration
	// SinceOutput is how long since the agent last printed anything.
	SinceOutput time.Duration

	// Verdict and Confidence are the decision model's answer for a running
	// worker; Scored is false when there is none.
	Verdict    string
	Confidence float64
	Scored     bool
}

// Checkin is one check-in for a board.
type Checkin struct {
	// Board names the board when the line goes to another board's director
	// (a monorepo's root director); empty otherwise.
	Board    string
	After    time.Duration
	Running  []CheckinEntry
	Idle     []CheckinEntry
	Capacity string
	Limits   string
	// Friction summarises the friction reports workers filed since the
	// last check-in; empty when there were none.
	Friction string
	// MetaReview summarises new decision-model verdicts since the last
	// check-in; empty when there were none.
	MetaReview string
	// AllProgressing is set when every running worker was scored as
	// progressing at or above the configured threshold.
	AllProgressing bool
}

// Empty reports whether the check-in has nothing to list.
func (c Checkin) Empty() bool {
	return len(c.Running) == 0 && len(c.Idle) == 0 && c.Limits == "" && c.Capacity == "" && c.Friction == "" && c.MetaReview == ""
}

// maxFrictionCategories caps the categories a check-in names.
const maxFrictionCategories = 3

// summarizeFriction renders reports as "3 friction reports: tooling 2 (25m),
// tests 1", most reported category first (ties by minutes, then name), or ""
// when there are none.
func summarizeFriction(reports []db.FrictionReport) string {
	if len(reports) == 0 {
		return ""
	}
	type cat struct {
		name           string
		count, minutes int
	}
	byName := map[string]*cat{}
	var cats []*cat
	for _, r := range reports {
		c, ok := byName[r.Category]
		if !ok {
			c = &cat{name: r.Category}
			byName[r.Category] = c
			cats = append(cats, c)
		}
		c.count++
		c.minutes += r.Minutes
	}
	slices.SortFunc(cats, func(a, b *cat) int {
		if a.count != b.count {
			return b.count - a.count
		}
		if a.minutes != b.minutes {
			return b.minutes - a.minutes
		}
		return strings.Compare(a.name, b.name)
	})
	parts := make([]string, 0, maxFrictionCategories+1)
	for i, c := range cats {
		if i == maxFrictionCategories {
			parts = append(parts, fmt.Sprintf("+%d more", len(cats)-maxFrictionCategories))
			break
		}
		p := fmt.Sprintf("%s %d", sanitizeInline(c.name, 40), c.count)
		if c.minutes > 0 {
			p += " (" + formatCheckinDuration(time.Duration(c.minutes)*time.Minute) + ")"
		}
		parts = append(parts, p)
	}
	noun := "friction reports"
	if len(reports) == 1 {
		noun = "friction report"
	}
	return fmt.Sprintf("%d %s: %s (kanban friction list)", len(reports), noun, strings.Join(parts, ", "))
}

// summarizeMetaReviews renders new meta-review verdicts as one line, newest
// first, with a duplicate marker when a verdict matched an open item. total
// counts every verdict in the window, which may exceed len(reviews).
func summarizeMetaReviews(reviews []db.MetaReview, total int) string {
	if len(reviews) == 0 || total == 0 {
		return ""
	}
	parts := make([]string, 0, min(len(reviews), 3)+1)
	for i, r := range reviews {
		if i == 3 {
			break
		}
		p := fmt.Sprintf("#%d %s/%s %.2f", r.SessionID, sanitizeInline(r.Category, 30), sanitizeInline(r.Cause, 30), r.Confidence)
		if r.DuplicateOf != "" {
			p += " (duplicate of " + sanitizeInline(r.DuplicateOf, 60) + ")"
		}
		parts = append(parts, p)
	}
	if total > min(len(reviews), 3) {
		parts = append(parts, fmt.Sprintf("+%d more", total-min(len(reviews), 3)))
	}
	noun := "meta-reviews"
	if total == 1 {
		noun = "meta-review"
	}
	return fmt.Sprintf("%d %s: %s (kanban friction sessions)", total, noun, strings.Join(parts, ", "))
}

// selectCheckin picks, deterministically, the workers working for at least
// after and the Review/Doing tickets with no working worker idle for at
// least after. A ticket whose auto-review is running is left out. Each list
// is sorted longest first, then by slug.
func selectCheckin(now time.Time, after time.Duration, tickets []checkinTicket) Checkin {
	c := Checkin{After: after}
	for _, t := range tickets {
		var sinceOutput time.Duration
		if !t.LastOutput.IsZero() && now.After(t.LastOutput) {
			sinceOutput = now.Sub(t.LastOutput)
		}
		entry := CheckinEntry{
			SessionID: t.SessionID, Slug: t.Slug, Column: t.Column,
			Harness: t.Harness, SinceOutput: sinceOutput,
		}
		if t.Live && t.Activity == session.ActivityWorking {
			if t.WorkingSince.IsZero() || now.Sub(t.WorkingSince) < after {
				continue
			}
			entry.State = session.ActivityWorking
			entry.For = now.Sub(t.WorkingSince)
			c.Running = append(c.Running, entry)
			continue
		}
		if !slices.ContainsFunc(checkinIdleColumns, func(col string) bool { return strings.EqualFold(col, t.Column) }) {
			continue
		}
		switch {
		case t.Activity == session.ActivityReviewing:
			continue
		case t.SessionID == 0:
			entry.State = checkinNoWorker
		case !t.Live:
			entry.State = checkinStopped
		case t.Activity == session.ActivityPromptBlocked:
			entry.State = checkinBlocked
		default:
			entry.State = checkinWaiting
		}
		if t.IdleSince.IsZero() || now.Sub(t.IdleSince) < after {
			continue
		}
		entry.For = now.Sub(t.IdleSince)
		c.Idle = append(c.Idle, entry)
	}
	byAge := func(a, b CheckinEntry) int {
		if a.For != b.For {
			if a.For > b.For {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Slug, b.Slug)
	}
	slices.SortFunc(c.Running, byAge)
	slices.SortFunc(c.Idle, byAge)
	return c
}

// Verdicts the decision model picks among for a long-running worker. The
// order is the order the model reads them in.
var checkinVerdicts = []systemone.Option{
	{Label: "progressing", Description: "it is still making progress on the task: new tool calls, edits, builds or tests are moving forward"},
	{Label: "waiting_for_input", Description: "it stopped and is waiting for the user or the director to answer a question, approve something or give direction"},
	{Label: "unsent_prompt_text", Description: "text has been typed at its input prompt but never submitted"},
	{Label: "looping", Description: "it is stuck: repeating the same failing step, retrying in a loop, or spinning without getting anywhere"},
	{Label: "finished_unreported", Description: "it finished the task and is sitting idle at its prompt, but never reported that it was done"},
}

// checkinVerdictText is how each verdict reads in the check-in line.
var checkinVerdictText = map[string]string{
	"progressing":         "progressing",
	"waiting_for_input":   "likely waiting for input",
	"unsent_prompt_text":  "likely unsent text at its prompt",
	"looping":             "likely looping or stuck",
	"finished_unreported": "likely finished without reporting",
}

// checkinQuestions is the one typed question set asked about each
// long-running worker in a check-in.
func checkinQuestions() []systemone.Question {
	return []systemone.Question{{
		ID:   "worker_state",
		Type: systemone.KindChoice,
		Instructions: "A coding agent worker has been running on a kanban ticket for a long time. " +
			"From the tail of its terminal screen and its timing, what is it most likely doing right now?",
		Options: checkinVerdicts,
	}}
}

// renderCheckinState builds the state sent to the decision model for one
// long-running worker: its identity, age and idle features, and the tail of
// its screen.
func renderCheckinState(e CheckinEntry, screen []string) string {
	var b strings.Builder
	b.WriteString("Long-running kanban worker in the director's periodic check-in.\n")
	fmt.Fprintf(&b, "slug: %s\n", sanitizeInline(e.Slug, 80))
	if e.Column != "" {
		fmt.Fprintf(&b, "column: %s\n", sanitizeInline(e.Column, 40))
	}
	harness := sanitizeInline(e.Harness, 60)
	if harness == "" {
		harness = "unknown"
	}
	fmt.Fprintf(&b, "worker-harness: %s\n", harness)
	fmt.Fprintf(&b, "working-for: %s\n", formatCheckinDuration(e.For))
	fmt.Fprintf(&b, "since-last-output: %s\n", formatCheckinDuration(e.SinceOutput))
	b.WriteString("screen-tail:\n")
	for _, line := range screen {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return systemone.TruncateState(b.String())
}

// annotateCheckin asks the decision model, for each listed running worker,
// what it is likely doing, and records the answer on its entry. It never
// changes which entries are listed. A nil asker, an error, or an answer
// outside the question's options leaves that entry unscored. screen returns
// a session's screen tail; it may be nil.
func annotateCheckin(ctx context.Context, asker systemone.Asker, c Checkin, screen func(sessionID int64) []string, progressing float64) Checkin {
	if asker == nil || len(c.Running) == 0 {
		return c
	}
	c.Running = slices.Clone(c.Running)
	all := true
	for i := range c.Running {
		if i >= maxCheckinEntries || ctx.Err() != nil {
			all = false
			break
		}
		e := &c.Running[i]
		var lines []string
		if screen != nil {
			lines = screen(e.SessionID)
		}
		askCtx, cancel := context.WithTimeout(ctx, systemone.DefaultTimeout)
		res, err := asker.Ask(askCtx, renderCheckinState(*e, lines), checkinQuestions())
		cancel()
		if err != nil {
			log.Printf("director: check-in score failed for session %d (%s), leaving it unannotated: %v", e.SessionID, e.Slug, err)
			all = false
			continue
		}
		ans, ok := res["worker_state"]
		_, known := checkinVerdictText[ans.Choice]
		if !ok || ans.Type != systemone.KindChoice || !known || ans.Confidence < 0 || ans.Confidence > 1 {
			all = false
			continue
		}
		e.Verdict, e.Confidence, e.Scored = ans.Choice, ans.Confidence, true
		if ans.Choice != "progressing" || ans.Confidence < progressing {
			all = false
		}
	}
	c.AllProgressing = all
	return c
}

// FormatCheckin renders a check-in as one line for the director's terminal,
// for example:
//
//	[kanban] check-in: 1 running over 30m: fix-bug #17 (1h22m, opencode) — likely waiting for input 0.82 · 1 idle in Review/Doing: docs #9 (Review, waiting 1h10m)
//
// When every running worker scored as progressing, the running list drops
// harness and annotations and says so once.
func FormatCheckin(c Checkin) string {
	var b strings.Builder
	b.WriteString("[kanban] check-in")
	if board := sanitizeInline(c.Board, 80); board != "" {
		fmt.Fprintf(&b, " (%s)", board)
	}
	b.WriteString(":")
	after := formatCheckinDuration(c.After)
	var sections []string
	if n := len(c.Running); n > 0 {
		head := fmt.Sprintf("%d running over %s", n, after)
		if c.AllProgressing {
			head += ", all progressing"
		}
		sections = append(sections, head+": "+joinCheckinEntries(c.Running, func(e CheckinEntry) string {
			if c.AllProgressing {
				return fmt.Sprintf("%s (%s)", checkinName(e), formatCheckinDuration(e.For))
			}
			s := checkinName(e) + " (" + formatCheckinDuration(e.For)
			if h := sanitizeInline(e.Harness, 40); h != "" {
				s += ", " + h
			}
			s += ")"
			if e.Scored {
				s += fmt.Sprintf(" — %s %.2f", checkinVerdictText[e.Verdict], e.Confidence)
			}
			return s
		}))
	}
	if n := len(c.Idle); n > 0 {
		sections = append(sections, fmt.Sprintf("%d idle in Review/Doing: ", n)+joinCheckinEntries(c.Idle, func(e CheckinEntry) string {
			return fmt.Sprintf("%s (%s, %s %s)", checkinName(e), sanitizeInline(e.Column, 40), e.State, formatCheckinDuration(e.For))
		}))
	}
	if c.Limits != "" {
		sections = append(sections, c.Limits)
	}
	if c.Capacity != "" {
		sections = append(sections, c.Capacity)
	}
	if c.Friction != "" {
		sections = append(sections, c.Friction)
	}
	if c.MetaReview != "" {
		sections = append(sections, c.MetaReview)
	}
	if len(sections) == 0 {
		b.WriteString(" nothing running over " + after)
		return b.String()
	}
	b.WriteString(" " + strings.Join(sections, " · "))
	return b.String()
}

func checkinName(e CheckinEntry) string {
	name := sanitizeInline(e.Slug, 80)
	if e.SessionID != 0 {
		name += fmt.Sprintf(" #%d", e.SessionID)
	}
	return name
}

func joinCheckinEntries(entries []CheckinEntry, render func(CheckinEntry) string) string {
	parts := make([]string, 0, min(len(entries), maxCheckinEntries)+1)
	for i, e := range entries {
		if i == maxCheckinEntries {
			parts = append(parts, fmt.Sprintf("+%d more", len(entries)-maxCheckinEntries))
			break
		}
		parts = append(parts, render(e))
	}
	return strings.Join(parts, "; ")
}

// formatCheckinDuration renders d as "45m" or "1h05m", rounded down to the
// minute.
func formatCheckinDuration(d time.Duration) string {
	m := int(d / time.Minute)
	if m < 60 {
		return fmt.Sprintf("%dm", max(m, 0))
	}
	return fmt.Sprintf("%dh%02dm", m/60, m%60)
}

// checkinTracker remembers, between samples, when each worker started its
// current working stretch and when each board last had a check-in. It is in
// memory: a server restart starts every clock again.
type checkinTracker struct {
	mu sync.Mutex
	// workingSince is when each session was first seen working without a
	// break.
	workingSince map[int64]time.Time
	// lastWorked is the last sample that saw each live session working.
	lastWorked map[int64]time.Time
	// last is when each board's check-in clock last started: its last
	// check-in, or when its director was first seen taking notices.
	last map[int64]time.Time
	// Capacity clocks are keyed by the source board, not the destination PTY.
	readySince         map[int64]time.Time
	lastCapacityNotice map[int64]time.Time
}

func newCheckinTracker() *checkinTracker {
	return &checkinTracker{
		workingSince:       map[int64]time.Time{},
		lastWorked:         map[int64]time.Time{},
		last:               map[int64]time.Time{},
		readySince:         map[int64]time.Time{},
		lastCapacityNotice: map[int64]time.Time{},
	}
}

// RunCheckins samples worker activity every minute and sends each board's
// director its check-in when one is due, until ctx is done. A panic is
// logged rather than taking the server down.
func (d *Director) RunCheckins(ctx context.Context) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("director: check-ins stopped: panicked: %v", rec)
		}
	}()
	t := time.NewTicker(checkinTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			d.checkinTick(ctx, now)
		}
	}
}

// checkinTick runs one sample over every board whose notices reach a
// running director, and sends the check-ins that are due.
func (d *Director) checkinTick(ctx context.Context, now time.Time) {
	if d == nil || d.cfg.Store == nil || d.notices == nil || d.checkins == nil {
		return
	}
	if d.Paused() {
		d.checkins.mu.Lock()
		clear(d.checkins.readySince)
		d.checkins.mu.Unlock()
		return
	}
	boards, err := d.cfg.Store.ListBoards(ctx)
	if err != nil {
		log.Printf("director: check-in: list boards: %v", err)
		return
	}
	quotas := d.usageLimits(ctx)
	d.checkDisk(ctx, d.diskTargets(ctx, boards, quotas), now)
	dueCheckin := false
	for _, b := range boards {
		if ctx.Err() != nil {
			return
		}
		target := d.notifyTarget(ctx, b.ID)
		if target == 0 {
			d.checkins.mu.Lock()
			delete(d.checkins.last, b.ID)
			delete(d.checkins.readySince, b.ID)
			d.checkins.mu.Unlock()
			continue
		}
		lim := EffectiveLimits(d.Limits(ctx, b.ID), quotas)
		interval := lim.CheckinInterval()
		if interval <= 0 {
			d.checkins.readyStallAge(b.ID, now, false, time.Time{})
			continue
		}
		sample, err := d.loadCheckinBoard(ctx, b.ID)
		if err != nil {
			d.checkins.readyStallAge(b.ID, now, false, time.Time{})
			log.Printf("director: board %d: check-in: %v", b.ID, err)
			continue
		}
		tickets := d.sampleCheckin(sample, now)
		var capacity capacitySnapshot
		var free string
		var stallAge time.Duration
		stallAfter := d.readyStallAfter()
		if d.capacityAlertsEnabled() {
			capacity = d.sampleCapacity(sample, lim)
			free = capacity.freeCapacity(lim)
			stallAge = d.checkins.readyStallAge(b.ID, now, stallAfter > 0 && free != "" && capacity.queued > 0, capacity.lastStarted)
		}
		d.checkins.mu.Lock()
		last, seen := d.checkins.last[b.ID]
		due := seen && now.Sub(last) >= interval
		if !seen || due {
			d.checkins.last[b.ID] = now
		}
		d.checkins.mu.Unlock()
		if !due {
			continue
		}
		dueCheckin = true
		c := selectCheckin(now, lim.CheckinAfter(), tickets)
		c.Limits = limitSummary(quotas)
		if free != "" {
			switch {
			case capacity.queued == 0:
				c.Capacity = idleCapacityLine(capacity.queue, free)
			case stallAfter > 0 && stallAge > stallAfter:
				c.Capacity = queueStalledLine(capacity, stallAge, free)
			}
		}
		if reports, err := d.cfg.Store.ListFrictionReports(ctx, b.ID, last); err != nil {
			log.Printf("director: board %d: check-in: friction reports: %v", b.ID, err)
		} else {
			c.Friction = summarizeFriction(reports)
		}
		flags, err := d.cfg.Store.ListSessionFriction(ctx, db.SessionFrictionFilter{
			BoardID: b.ID, FlaggedOnly: true, Since: last, Limit: 4,
		})
		if err != nil {
			log.Printf("director: board %d: check-in: flagged sessions: %v", b.ID, err)
		} else if len(flags) > 0 {
			var parts []string
			for _, f := range flags[:min(3, len(flags))] {
				parts = append(parts, fmt.Sprintf("#%d (%d)", f.SessionID, f.Score))
			}
			if len(flags) > 3 {
				parts = append(parts, "…")
			}
			c.Friction = strings.TrimPrefix(c.Friction+" · newly flagged: "+strings.Join(parts, ", ")+" (kanban friction sessions --flagged)", " · ")
		}
		if reviews, total, err := d.cfg.Store.ClaimNewMetaReviews(ctx, b.ID, 3, now); err != nil {
			log.Printf("director: board %d: check-in: meta-reviews: %v", b.ID, err)
		} else if len(reviews) > 0 {
			c.MetaReview = summarizeMetaReviews(reviews, total)
		}
		if c.Empty() {
			continue
		}
		if target != b.ID {
			c.Board = b.Slug
		}
		c = annotateCheckin(ctx, d.cfg.Decision, c, d.checkinScreen, d.checkinProgressing())
		d.notices.enqueueLine(ptyID(target), fmt.Sprintf("checkin:%d", b.ID), FormatCheckin(c))
	}
	if dueCheckin {
		d.refreshDiskBreakdown(ctx, now)
	}
}

// diskTargets lists each running director that receives a check-in, once,
// for the disk free-space warning.
func (d *Director) diskTargets(ctx context.Context, boards []db.Board, quotas map[string]usage.Limit) []int64 {
	var targets []int64
	seen := map[int64]bool{}
	for _, b := range boards {
		if ctx.Err() != nil {
			return targets
		}
		target := d.notifyTarget(ctx, b.ID)
		if target == 0 || EffectiveLimits(d.Limits(ctx, b.ID), quotas).CheckinInterval() <= 0 {
			continue
		}
		if !seen[target] {
			seen[target] = true
			targets = append(targets, target)
		}
	}
	return targets
}

// checkinProgressing is the configured progressing threshold, or the
// default.
func (d *Director) checkinProgressing() float64 {
	if p := d.cfg.CheckinProgressing; p != nil && *p >= 0 && *p <= 1 {
		return *p
	}
	return kanbantoml.DefaultCheckinProgressingThreshold
}

// checkinScreen returns the tail of a worker's screen, or nil.
func (d *Director) checkinScreen(sessionID int64) []string {
	if d.cfg.Sessions == nil {
		return nil
	}
	raw, err := d.cfg.Sessions.AgentScreen(sessionID)
	if err != nil {
		return nil
	}
	return session.ScreenTail(raw, checkinScreenLines)
}

// sampleCheckin reads a board's tickets and latest sessions, updates the
// working-stretch clocks, and returns the selection input.
func (d *Director) sampleCheckin(sample checkinBoard, now time.Time) []checkinTicket {
	colName := make(map[int64]string, len(sample.columns))
	for _, c := range sample.columns {
		colName[c.ID] = c.Name
	}
	latest := make(map[int64]db.Session, len(sample.sessions))
	for _, s := range sample.sessions {
		if cur, ok := latest[s.TicketID]; !ok || s.ID > cur.ID {
			latest[s.TicketID] = s
		}
	}

	d.checkins.mu.Lock()
	defer d.checkins.mu.Unlock()
	out := make([]checkinTicket, 0, len(sample.tickets))
	for _, t := range sample.tickets {
		ct := checkinTicket{Slug: t.Slug, Column: colName[t.ColumnID]}
		s, ok := latest[t.ID]
		if !ok {
			ct.IdleSince = time.Unix(t.CreatedAt, 0)
			out = append(out, ct)
			continue
		}
		ct.SessionID, ct.Harness = s.ID, s.Harness
		var info session.ActivityInfo
		if d.cfg.Sessions != nil {
			info = d.cfg.Sessions.SessionActivity(s.ID, s.Status)
		} else {
			info = session.ClassifyActivity(now, false, s.Status, "", time.Time{}, time.Time{}, nil)
		}
		ct.Live, ct.Activity = info.AgentRunning, info.State
		if ct.Harness == "" {
			ct.Harness = info.Harness
		}
		if info.LastOutputAt != nil {
			ct.LastOutput = *info.LastOutputAt
		}
		if ct.Live && ct.Activity == session.ActivityWorking {
			since, ok := d.checkins.workingSince[s.ID]
			if !ok {
				since = now
				d.checkins.workingSince[s.ID] = now
			}
			d.checkins.lastWorked[s.ID] = now
			ct.WorkingSince = since
		} else {
			delete(d.checkins.workingSince, s.ID)
			if !ct.Live {
				delete(d.checkins.lastWorked, s.ID)
			}
		}
		idle := d.checkins.lastWorked[s.ID]
		for _, at := range []*int64{s.StartedAt, s.StoppedAt} {
			if at != nil && *at > 0 {
				if u := time.Unix(*at, 0); u.After(idle) {
					idle = u
				}
			}
		}
		if ct.LastOutput.After(idle) {
			idle = ct.LastOutput
		}
		ct.IdleSince = idle
		out = append(out, ct)
	}
	return out
}
