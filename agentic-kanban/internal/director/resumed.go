package director

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/deploy"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/resumed"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/usage"
)

// ServerVersion is the build metadata in a resumed-state summary.
type ServerVersion = resumed.ServerVersion

// ResumedSummary is the compact state a director needs to refill its slots
// after a server restart.
type ResumedSummary = resumed.Summary

// ServerVersionFor resolves the running binary's commit and, when a .prev
// backup exists, the previous commit, matching GET /api/server/version.
func ServerVersionFor(version, commit, binPath string) resumed.ServerVersion {
	v := resumed.ServerVersion{Version: version, Commit: commit, Short: deploy.ShortSHA(commit)}
	if v.Short == "" {
		v.Short = version
	}
	if binPath == "" {
		return v
	}
	v.HasPrev = deploy.HasPrev(binPath)
	if st, err := deploy.ReadState(binPath); err == nil && st != nil {
		if v.Commit == "" {
			v.Commit = st.Commit
			v.Short = st.Short
			if v.Short == "" {
				v.Short = deploy.ShortSHA(st.Commit)
			}
		}
		v.PreviousCommit = st.PreviousCommit
		v.PreviousShort = st.PreviousShort
		if v.PreviousShort == "" {
			v.PreviousShort = deploy.ShortSHA(v.PreviousCommit)
		}
	}
	if v.HasPrev && v.PreviousShort == "" {
		v.PreviousShort = deploy.ShortSHA(v.PreviousCommit)
	}
	return v
}

// ResumedSummary builds the all-boards resumed-state summary.
func (d *Director) ResumedSummary(ctx context.Context) (resumed.Summary, error) {
	out := resumed.Summary{
		HarnessLimits: []resumed.HarnessLimit{},
		Boards:        []resumed.Board{},
	}
	if d == nil || d.cfg.Store == nil {
		return out, nil
	}
	if d.cfg.ServerVersion != nil {
		out.Version = d.cfg.ServerVersion()
	}
	boards, err := d.cfg.Store.ListBoards(ctx)
	if err != nil {
		return out, err
	}
	quotas := d.usageLimits(ctx)
	for id, l := range quotas {
		if l.Until.IsZero() {
			continue
		}
		out.HarnessLimits = append(out.HarnessLimits, resumed.HarnessLimit{
			Harness: id, Until: l.Until.UTC(), Status: l.Status(),
		})
	}
	slices.SortFunc(out.HarnessLimits, func(a, b resumed.HarnessLimit) int {
		return strings.Compare(a.Harness, b.Harness)
	})
	for _, b := range boards {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		rb, err := d.resumedBoard(ctx, b, quotas)
		if err != nil {
			return out, err
		}
		out.Boards = append(out.Boards, rb)
	}
	return out, nil
}

func (d *Director) resumedBoard(ctx context.Context, b db.Board, quotas map[string]usage.Limit) (resumed.Board, error) {
	cols, err := d.cfg.Store.ListColumns(ctx, b.ID)
	if err != nil {
		return resumed.Board{}, err
	}
	tickets, err := d.cfg.Store.ListTickets(ctx, b.ID)
	if err != nil {
		return resumed.Board{}, err
	}
	sessions, err := d.cfg.Store.ListSessionsByBoard(ctx, b.ID)
	if err != nil {
		return resumed.Board{}, err
	}
	rb := resumed.Board{
		BoardID: b.ID, Name: b.Name, Slug: b.Slug,
		Workers: []resumed.Worker{},
	}
	queue := QueueColumn(cols)
	var waiting func(string) bool
	if queue.ColumnID != 0 && !queue.Legacy {
		waiting = WaitingOnUser(ctx, d.cfg.Store, b.ID)
	}
	rb.Queued = CountQueuedTickets(queue, tickets, waiting)
	slugs := make(map[int64]string, len(tickets))
	for i := range tickets {
		t := &tickets[i]
		slugs[t.ID] = t.Slug
		if rb.TopQueued != nil || t.ArchivedAt != nil || queue.ColumnID == 0 || t.ColumnID != queue.ColumnID {
			continue
		}
		if !queue.Legacy && waiting != nil && waiting(t.Slug) {
			continue
		}
		rb.TopQueued = &resumed.Ticket{ID: t.ID, Slug: t.Slug, Title: t.Title}
	}

	quotas = BoardUsageLimits(&b, quotas)
	limits := EffectiveLimits(d.Limits(ctx, b.ID), quotas)
	slots := board.NewWorkerSlots(limits.MaxSessions, limits.HarnessLimits)
	caps, err := d.cfg.Store.WorkerCaps(ctx)
	if err != nil {
		return resumed.Board{}, err
	}
	if !caps.Empty() {
		slots.WithGlobal(caps, d.cfg.Sessions.WorkersElsewhere(sessions))
	}
	fallbackHarness := harness.Resolve(b.RepoPath).ID
	now := time.Now().UTC()
	for i := range sessions {
		s := &sessions[i]
		var info session.ActivityInfo
		if d.cfg.Sessions != nil {
			info = d.cfg.Sessions.SessionActivity(s.ID, s.Status)
		} else {
			info = session.ClassifyActivity(now, false, s.Status, "", time.Time{}, time.Time{}, nil)
		}
		if !info.AgentRunning && s.Status != db.SessionStatusReviewing {
			continue
		}
		harnessID := s.Harness
		if d.cfg.Sessions != nil {
			if id, running := d.cfg.Sessions.AgentHarness(s.ID); running && id != "" {
				harnessID = id
			}
		}
		if !harness.IsKnown(harnessID) {
			harnessID = fallbackHarness
		}
		slots.Occupy(harnessID)
		rb.Workers = append(rb.Workers, resumed.Worker{
			SessionID: s.ID, Slug: slugs[s.TicketID], Harness: harnessID, Activity: info.State,
		})
	}
	slices.SortFunc(rb.Workers, func(a, b resumed.Worker) int {
		switch {
		case a.SessionID < b.SessionID:
			return -1
		case a.SessionID > b.SessionID:
			return 1
		default:
			return 0
		}
	})
	rb.Slots = slots.Reported(limits.WorkerHarness)
	rb.GlobalUsed, rb.GlobalLimit = slots.GlobalUsed, slots.GlobalLimit
	rb.Used = slots.Used
	byHarness := slots.ByHarness
	for id, q := range quotas {
		slot, exists := byHarness[id]
		if !q.Until.IsZero() {
			until := q.Until.UTC()
			slot.LimitedUntil = &until
			slot.UsageStatus = q.SlotStatus()
		} else if !exists && !q.HasWarning() && !q.HasAdvisory() {
			continue
		} else {
			slot.UsageStatus = q.SlotStatus()
		}
		if byHarness == nil {
			byHarness = map[string]board.HarnessSlot{}
		}
		byHarness[id] = slot
	}
	ids := make([]string, 0, len(byHarness))
	for id := range byHarness {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		slot := byHarness[id]
		rb.Harnesses = append(rb.Harnesses, resumed.HarnessSlot{
			Harness: id, Used: slot.Used, Limit: slot.Limit,
			LimitedUntil: slot.LimitedUntil, UsageStatus: slot.UsageStatus,
			GlobalUsed: slot.GlobalUsed, GlobalLimit: slot.GlobalLimit,
		})
	}
	return rb, nil
}
