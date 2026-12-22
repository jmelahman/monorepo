package api

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/jobs"
)

// insightsMinGroupTickets is the fewest tickets a group, or a median of
// working time, is shown for.
const insightsMinGroupTickets = 5

// InsightsTimeParts splits Doing → Done time into whole seconds. Every second
// is in exactly one part. Where records overlap, the first of these that
// covers the second takes it: a job running, a job queued, a worker turn, a
// question or harness limit, the Review column. The rest is unknown.
type InsightsTimeParts struct {
	WorkingSeconds int64 `json:"working_seconds"`
	QueuedSeconds  int64 `json:"queued_seconds"`
	JobSeconds     int64 `json:"job_seconds"`
	// WaitingSeconds is time waiting for the user's answer or a harness limit.
	WaitingSeconds int64 `json:"waiting_seconds"`
	ReviewSeconds  int64 `json:"review_seconds"`
	UnknownSeconds int64 `json:"unknown_seconds"`
}

// InsightsTimeSummary describes a set of Done tickets. TotalSeconds is the sum
// of their Doing → Done times and of Parts. MedianWorkingSeconds covers only
// the WorkingTickets, whose every work attempt recorded turns, and is null
// for fewer than 5 of them.
type InsightsTimeSummary struct {
	Tickets              int               `json:"tickets"`
	MedianSeconds        *float64          `json:"median_seconds"`
	WorkingTickets       int               `json:"working_tickets"`
	MedianWorkingSeconds *float64          `json:"median_working_seconds"`
	TotalSeconds         int64             `json:"total_seconds"`
	Parts                InsightsTimeParts `json:"parts"`
}

// InsightsTimeModel is one model's share of a set of tickets. Model is
// "several models" or "unknown" for tickets no single model can claim.
type InsightsTimeModel struct {
	Model   string `json:"model"`
	Tickets int    `json:"tickets"`
}

// InsightsTimeSize is one size's share of a set of tickets. Size is S, M, L or
// "unsized".
type InsightsTimeSize struct {
	Size    string `json:"size"`
	Tickets int    `json:"tickets"`
}

// InsightsTimeOverall is every Done ticket of a window, with the models that
// did them: a change of mix can move these figures without any model or
// board changing.
type InsightsTimeOverall struct {
	InsightsTimeSummary
	Mix   []InsightsTimeModel `json:"mix"`
	Sizes []InsightsTimeSize  `json:"sizes"`
}

// InsightsTimeGroup is the Done tickets of one board, model and size.
// Previous is the same group in the window before, null under 5 tickets.
type InsightsTimeGroup struct {
	BoardID int64  `json:"board_id"`
	Board   string `json:"board"`
	Model   string `json:"model"`
	Size    string `json:"size"`
	InsightsTimeSummary
	Previous *InsightsTimeSummary `json:"previous"`
}

// InsightsTime is the time section of GET /api/insights. Groups leave out
// tickets without a size or a single model, and groups under
// MinGroupTickets; HiddenTickets counts the latter.
type InsightsTime struct {
	MinGroupTickets     int                 `json:"min_group_tickets"`
	All                 InsightsTimeOverall `json:"all"`
	Previous            InsightsTimeOverall `json:"previous"`
	Groups              []InsightsTimeGroup `json:"groups"`
	HiddenTickets       int                 `json:"hidden_tickets"`
	UnsizedTickets      int                 `json:"unsized_tickets"`
	UnknownModelTickets int                 `json:"unknown_model_tickets"`
	MixedModelTickets   int                 `json:"mixed_model_tickets"`
	// RecordedSince is from when each harness's worker turns are recorded.
	RecordedSince []InsightsRecordedSince `json:"recorded_since"`
}

// InsightsRecordedSince is from when a harness's worker turns are recorded.
// Older work has no working time.
type InsightsRecordedSince struct {
	Harness string    `json:"harness"`
	Since   time.Time `json:"since"`
}

const (
	timeModelMixed   = "several models"
	timeModelUnknown = "unknown"
	timeUnsized      = "unsized"
)

// Parts in the order that claims an instant several of them cover.
const (
	partJob = iota
	partQueued
	partWorking
	partWaiting
	partReview
	partCount
)

type timeSpan struct{ start, end int64 } // unix seconds

func spanOf(start, end time.Time) timeSpan { return timeSpan{start.Unix(), end.Unix()} }

// splitSpan divides total among the parts, so the result always adds up to
// total's length however the records overlap.
func splitSpan(total timeSpan, records [partCount][]timeSpan) InsightsTimeParts {
	cuts := []int64{total.start, total.end}
	for _, spans := range records {
		for _, s := range spans {
			for _, at := range [2]int64{s.start, s.end} {
				if at > total.start && at < total.end {
					cuts = append(cuts, at)
				}
			}
		}
	}
	slices.Sort(cuts)
	cuts = slices.Compact(cuts)
	var seconds [partCount + 1]int64 // the last is unknown
	for i := 1; i < len(cuts); i++ {
		from, to := cuts[i-1], cuts[i]
		part := 0
		for ; part < partCount; part++ {
			if slices.ContainsFunc(records[part], func(s timeSpan) bool { return s.start <= from && s.end >= to }) {
				break
			}
		}
		seconds[part] += to - from
	}
	return InsightsTimeParts{
		JobSeconds:     seconds[partJob],
		QueuedSeconds:  seconds[partQueued],
		WorkingSeconds: seconds[partWorking],
		WaitingSeconds: seconds[partWaiting],
		ReviewSeconds:  seconds[partReview],
		UnknownSeconds: seconds[partCount],
	}
}

// cycleSpan is a ticket's Doing → Done time for its first Done move in
// [since, until]: from its first entry into Doing since any earlier Done.
func cycleSpan(history []board.Event, since, until time.Time) (start, done time.Time, ok bool) {
	for _, ev := range history {
		switch {
		case (ev.Kind == board.EventMoved || ev.Kind == board.EventCreated) && strings.EqualFold(ev.To, "Doing"):
			if start.IsZero() {
				start = ev.At
			}
		case ev.Kind == board.EventMoved && strings.EqualFold(ev.To, "Done"):
			if inWindow(ev.At, since, until) {
				return start, ev.At, !start.IsZero() && !ev.At.Before(start)
			}
			start = time.Time{}
		}
	}
	return time.Time{}, time.Time{}, false
}

// timeRecords are the records one report splits tickets' time with.
type timeRecords struct {
	now       time.Time
	attempts  map[db.TicketKey][]db.Attempt
	turns     map[ticketTurnKey][]db.WorkerTurn
	jobs      map[db.TicketKey][]jobs.Job
	sizes     map[db.TicketKey]string
	jobsSince time.Time // zero when no finished job has been dropped
	// recordedSince holds, for harnesses whose turns come from their hooks,
	// when recording began: an earlier attempt's turns are partial at best.
	recordedSince map[string]int64
}

type timedTicket struct {
	group   InsightsTimeGroup // only its key
	seconds int64
	parts   InsightsTimeParts
	// timed is whether parts.WorkingSeconds is all of the worker's time.
	timed bool
}

// split divides one ticket's [start, done] among the parts.
func (tr *timeRecords) split(key db.TicketKey, t board.Ticket, start, done time.Time) (InsightsTimeParts, bool) {
	var records [partCount][]timeSpan
	for _, j := range tr.jobs[key] {
		end := tr.now
		if j.FinishedAt != nil {
			end = *j.FinishedAt
		}
		if j.StartedAt == nil {
			records[partQueued] = append(records[partQueued], spanOf(j.CreatedAt, end))
			continue
		}
		records[partQueued] = append(records[partQueued], spanOf(j.CreatedAt, *j.StartedAt))
		records[partJob] = append(records[partJob], spanOf(*j.StartedAt, end))
	}

	// A dropped job may have been what a turn was waiting on, so turns before
	// the kept history can't be told from job waits.
	turnsFrom := int64(0)
	if !tr.jobsSince.IsZero() {
		turnsFrom = tr.jobsSince.Unix()
	}
	sessions := map[int64]bool{} // that recorded turns
	for _, turn := range tr.turns[ticketTurnKey{key.BoardID, key.Slug}] {
		// An unfinished turn's end is not known: a lost one would claim
		// everything up to Done.
		if turn.StartedAt == nil || turn.EndedAt == nil {
			continue
		}
		s := timeSpan{*turn.StartedAt, *turn.EndedAt}
		if s.end <= start.Unix() || s.start >= done.Unix() {
			continue
		}
		if turn.Status == turnWaiting {
			records[partWaiting] = append(records[partWaiting], s)
			continue
		}
		sessions[turn.SessionID] = true
		s.start = max(s.start, turnsFrom)
		records[partWorking] = append(records[partWorking], s)
	}
	timed := len(sessions) > 0 && start.Unix() >= turnsFrom

	var asked time.Time
	for _, ev := range t.History {
		switch ev.Kind {
		case board.EventAsked:
			if asked.IsZero() {
				asked = ev.At
			}
		case board.EventAnswered, board.EventDismissed, board.EventWithdrawn:
			if !asked.IsZero() {
				records[partWaiting] = append(records[partWaiting], spanOf(asked, ev.At))
				asked = time.Time{}
			}
		}
	}
	if !asked.IsZero() {
		records[partWaiting] = append(records[partWaiting], spanOf(asked, done))
	}

	attempts := tr.attempts[key]
	for i, a := range attempts {
		if a.StartedAt.Before(done) && (a.EndedAt.IsZero() || a.EndedAt.After(start)) &&
			(!sessions[a.SessionID] || a.StartedAt.Unix() < tr.recordedSince[a.Harness]) {
			timed = false
		}
		if a.Ending != db.AttemptLimit || a.EndedAt.IsZero() {
			continue
		}
		until := done
		for _, next := range attempts[i+1:] {
			if !next.StartedAt.Before(a.EndedAt) {
				until = next.StartedAt
				break
			}
		}
		records[partWaiting] = append(records[partWaiting], spanOf(a.EndedAt, until))
	}

	for _, iv := range columnIntervals(t.History, "Review") {
		end := iv.end
		if end.IsZero() {
			end = done
		}
		records[partReview] = append(records[partReview], spanOf(iv.start, end))
	}
	return splitSpan(spanOf(start, done), records), timed
}

// window splits the time of every ticket done in [since, until].
func (tr *timeRecords) window(files []insightsFileBoard, since, until time.Time) []timedTicket {
	var out []timedTicket
	for _, fb := range files {
		for _, t := range fb.tickets {
			start, done, ok := cycleSpan(t.History, since, until)
			if !ok {
				continue
			}
			key := db.TicketKey{BoardID: fb.id, Slug: t.Slug}
			harness := ""
			for _, ev := range t.History {
				if ev.Kind == board.EventDispatched && !ev.At.After(done) {
					harness = ev.Harness
				}
			}
			m := ticketModel(tr.attempts[key], done, harness)
			model := m.Model
			switch m.Attribution {
			case modelMixed:
				model = timeModelMixed
			case modelUnknown:
				model = timeModelUnknown
			}
			parts, timed := tr.split(key, t, start, done)
			out = append(out, timedTicket{
				group:   InsightsTimeGroup{BoardID: fb.id, Board: fb.name, Model: model, Size: tr.sizes[key]},
				seconds: done.Unix() - start.Unix(),
				parts:   parts,
				timed:   timed,
			})
		}
	}
	return out
}

func summarizeTime(tickets []timedTicket) InsightsTimeSummary {
	s := InsightsTimeSummary{Tickets: len(tickets)}
	all := make([]time.Duration, 0, len(tickets))
	var working []time.Duration
	for _, t := range tickets {
		all = append(all, time.Duration(t.seconds)*time.Second)
		if t.timed {
			working = append(working, time.Duration(t.parts.WorkingSeconds)*time.Second)
		}
		s.TotalSeconds += t.seconds
		s.Parts.WorkingSeconds += t.parts.WorkingSeconds
		s.Parts.QueuedSeconds += t.parts.QueuedSeconds
		s.Parts.JobSeconds += t.parts.JobSeconds
		s.Parts.WaitingSeconds += t.parts.WaitingSeconds
		s.Parts.ReviewSeconds += t.parts.ReviewSeconds
		s.Parts.UnknownSeconds += t.parts.UnknownSeconds
	}
	s.MedianSeconds = medianSeconds(all)
	s.WorkingTickets = len(working)
	if len(working) >= insightsMinGroupTickets {
		s.MedianWorkingSeconds = medianSeconds(working)
	}
	return s
}

func overallTime(tickets []timedTicket) InsightsTimeOverall {
	counts := map[string]int{}
	for _, t := range tickets {
		counts[t.group.Model]++
	}
	mix := make([]InsightsTimeModel, 0, len(counts))
	for model, n := range counts {
		mix = append(mix, InsightsTimeModel{Model: model, Tickets: n})
	}
	slices.SortFunc(mix, func(a, b InsightsTimeModel) int {
		return cmp.Or(cmp.Compare(b.Tickets, a.Tickets), cmp.Compare(a.Model, b.Model))
	})
	bySize := map[string]int{}
	for _, t := range tickets {
		bySize[cmp.Or(t.group.Size, timeUnsized)]++
	}
	sizes := []InsightsTimeSize{}
	for _, size := range []string{"S", "M", "L", timeUnsized} {
		if bySize[size] > 0 {
			sizes = append(sizes, InsightsTimeSize{Size: size, Tickets: bySize[size]})
		}
	}
	return InsightsTimeOverall{InsightsTimeSummary: summarizeTime(tickets), Mix: mix, Sizes: sizes}
}

type timeGroupKey struct {
	boardID     int64
	model, size string
}

// comparableGroups sorts the tickets that have a size and a single known
// model into their groups.
func comparableGroups(tickets []timedTicket) map[timeGroupKey][]timedTicket {
	out := map[timeGroupKey][]timedTicket{}
	for _, t := range tickets {
		g := t.group
		if g.Size == "" || g.Model == timeModelMixed || g.Model == timeModelUnknown {
			continue
		}
		key := timeGroupKey{g.BoardID, g.Model, g.Size}
		out[key] = append(out[key], t)
	}
	return out
}

func compareTime(current, previous []timedTicket) InsightsTime {
	out := InsightsTime{
		MinGroupTickets: insightsMinGroupTickets,
		All:             overallTime(current),
		Previous:        overallTime(previous),
		Groups:          []InsightsTimeGroup{},
	}
	for _, t := range current {
		if t.group.Size == "" {
			out.UnsizedTickets++
		}
		switch t.group.Model {
		case timeModelUnknown:
			out.UnknownModelTickets++
		case timeModelMixed:
			out.MixedModelTickets++
		}
	}
	before := comparableGroups(previous)
	for key, tickets := range comparableGroups(current) {
		if len(tickets) < insightsMinGroupTickets {
			out.HiddenTickets += len(tickets)
			continue
		}
		g := tickets[0].group
		g.InsightsTimeSummary = summarizeTime(tickets)
		if was := before[key]; len(was) >= insightsMinGroupTickets {
			s := summarizeTime(was)
			g.Previous = &s
		}
		out.Groups = append(out.Groups, g)
	}
	sizes := map[string]int{"S": 0, "M": 1, "L": 2}
	slices.SortFunc(out.Groups, func(a, b InsightsTimeGroup) int {
		return cmp.Or(cmp.Compare(a.Board, b.Board), cmp.Compare(a.BoardID, b.BoardID),
			cmp.Compare(a.Model, b.Model), cmp.Compare(sizes[a.Size], sizes[b.Size]))
	})
	return out
}

// aggregateTime fills resp.Time for the report's window and the equal one
// before it. It adds three queries, however many tickets there are; the jobs
// are the queue's in memory.
func (h *handlers) aggregateTime(ctx context.Context, resp *InsightsResponse, files []insightsFileBoard, boardIDs []int64,
	attempts map[db.TicketKey][]db.Attempt, turns []db.WorkerTurn, hours int, since, now time.Time,
) error {
	tr := timeRecords{
		now:      now,
		attempts: attempts,
		turns:    map[ticketTurnKey][]db.WorkerTurn{},
		jobs:     map[db.TicketKey][]jobs.Job{},
	}
	for _, t := range turns {
		key := ticketTurnKey{t.BoardID, t.TicketSlug}
		tr.turns[key] = append(tr.turns[key], t)
	}
	recorded, err := h.store.TurnRecordingSince(ctx)
	if err != nil {
		return err
	}
	tr.recordedSince = map[string]int64{"claude": recorded["claude"], "agy": recorded["agy"]}
	if tr.sizes, err = h.store.BoardSizes(ctx, boardIDs); err != nil {
		return err
	}
	if h.jobs != nil {
		ids, err := h.store.BoardTicketIDs(ctx, boardIDs)
		if err != nil {
			return err
		}
		for _, j := range h.jobs.List(jobs.Filter{}) {
			if key, ok := ids[j.TicketID]; ok && key.BoardID == j.BoardID {
				tr.jobs[key] = append(tr.jobs[key], j)
			}
		}
		tr.jobsSince = h.jobs.HistorySince()
	}
	prevSince := since.Add(-time.Duration(hours) * time.Hour)
	resp.Time = compareTime(tr.window(files, since, now), tr.window(files, prevSince, since.Add(-time.Second)))
	for _, name := range slices.Sorted(maps.Keys(recorded)) {
		resp.Time.RecordedSince = append(resp.Time.RecordedSince,
			InsightsRecordedSince{Harness: name, Since: time.Unix(recorded[name], 0).UTC()})
	}
	return nil
}
