package errreport

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/systemone"
)

const (
	alertTitleRunes   = 140
	maxPendingAlerts  = 64
	maxListedInBatch  = 5
	alertBatchLineMax = 900
	// maxConcurrentScoring bounds pre-triage fan-out per batch.
	maxConcurrentScoring = 8
	// decisionScoreTimeout bounds one pre-triage request.
	decisionScoreTimeout = 4 * time.Second
)

// pendingAlert is one error ticket's unflushed update in the alert batch.
type pendingAlert struct {
	ticketID int64
	slug     string
	title    string
	isNew    bool
	// repeats is how many recurrences arrived since the ticket was last
	// alerted (or since it was created, when isNew is still pending).
	repeats int
	// total is the ticket's occurrence count at the latest event.
	total int
	// source is the capture site ("panic", "http", "boundary", ...).
	source string
	// deferred marks a low-signal new alert held for the next batch digest.
	deferred bool
}

// repeatAlert describes a recurrent error ticket to enqueue.
type repeatAlert struct {
	ticketID      int64
	slug          string
	title         string
	occurrences   int
	investigating bool
}

// enqueueNew records a freshly filed ticket in the pending batch. It never
// waits for delivery: the flush worker runs asynchronously.
func (r *Reporter) enqueueNew(errorsBoardID int64, t *db.Ticket, source string) {
	if !r.alertsEnabled() {
		return
	}
	r.notifyMu.Lock()
	if r.pending == nil {
		r.pending = map[int64]*pendingAlert{}
	}
	r.addPendingLocked(&pendingAlert{
		ticketID: t.ID,
		slug:     t.Slug,
		title:    t.Title,
		isNew:    true,
		total:    1,
		source:   source,
	})
	r.scheduleLocked(errorsBoardID)
	r.notifyMu.Unlock()
}

// enqueueRepeat records a recurrence in the pending batch unless the ticket
// is in Investigating. Repeats accumulate counts; alerts are rate-limited per
// agent to at most one message per NotifyBatch window.
func (r *Reporter) enqueueRepeat(errorsBoardID int64, rep repeatAlert) {
	if !r.alertsEnabled() {
		return
	}
	r.notifyMu.Lock()
	if r.pending == nil {
		r.pending = map[int64]*pendingAlert{}
	}
	if rep.investigating {
		r.removePendingLocked(rep.ticketID)
		r.notifyMu.Unlock()
		return
	}
	if p := r.pending[rep.ticketID]; p != nil {
		p.repeats++
		p.total = rep.occurrences
		if rep.title != "" {
			p.title = rep.title
		}
	} else {
		r.addPendingLocked(&pendingAlert{
			ticketID: rep.ticketID,
			slug:     rep.slug,
			title:    rep.title,
			repeats:  1,
			total:    rep.occurrences,
		})
	}
	r.scheduleLocked(errorsBoardID)
	r.notifyMu.Unlock()
}

// addPendingLocked coalesces a ticket update into the bounded pending map.
// Once the map is full, further updates are counted in overflow so an error
// storm can neither grow memory without bound nor cause extra sends.
func (r *Reporter) addPendingLocked(a *pendingAlert) {
	if _, exists := r.pending[a.ticketID]; exists {
		p := r.pending[a.ticketID]
		p.repeats++
		p.total = a.total
		return
	}
	if len(r.pending) >= maxPendingAlerts {
		r.overflow++
		return
	}
	r.pending[a.ticketID] = a
	r.order = append(r.order, a.ticketID)
}

func (r *Reporter) removePendingLocked(ticketID int64) {
	if _, ok := r.pending[ticketID]; !ok {
		return
	}
	delete(r.pending, ticketID)
	for i, id := range r.order {
		if id == ticketID {
			r.order = append(r.order[:i], r.order[i+1:]...)
			break
		}
	}
}

// scheduleLocked ensures one worker is either flushing now or waiting for
// the rate-limit window to end. Caller holds notifyMu.
func (r *Reporter) scheduleLocked(errorsBoardID int64) {
	if r.sending || len(r.order) == 0 {
		return
	}
	wait := r.batchInterval() - time.Since(r.lastAttempt)
	if r.lastAttempt.IsZero() || wait <= 0 {
		r.launchFlushLocked(errorsBoardID, true)
		return
	}
	if r.timer != nil {
		return
	}
	r.timer = time.AfterFunc(wait, func() { r.timerFlush(errorsBoardID) })
}

func (r *Reporter) launchFlushLocked(errorsBoardID int64, immediate bool) {
	if r.sending {
		return
	}
	r.sending = true
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	go r.runFlush(errorsBoardID, immediate)
}

func (r *Reporter) timerFlush(errorsBoardID int64) {
	r.notifyMu.Lock()
	r.timer = nil
	if !r.sending && len(r.order) > 0 {
		r.sending = true
		go r.runFlush(errorsBoardID, false)
	}
	r.notifyMu.Unlock()
}

// runFlush snapshots the pending updates, delivers one alert asynchronously,
// and schedules the next window if more updates arrived meanwhile. When this
// is the immediate first-alert path, new errors are scored by the optional
// decision model; low-signal ones go back into the pending batch for the next
// digest instead of waking the staff agent now.
func (r *Reporter) runFlush(errorsBoardID int64, immediate bool) {
	r.notifyMu.Lock()
	items := make([]pendingAlert, 0, len(r.order))
	for _, id := range r.order {
		if p := r.pending[id]; p != nil {
			items = append(items, *p)
		}
	}
	overflow := r.overflow
	r.pending = map[int64]*pendingAlert{}
	r.order = nil
	r.overflow = 0
	r.notifyMu.Unlock()

	items = r.dropInvestigating(items)
	var deferred []pendingAlert
	if immediate {
		items, deferred = r.splitByWake(items)
	}
	attempted := len(items) > 0 || overflow > 0 || len(deferred) > 0
	if len(items) > 0 || overflow > 0 {
		text := formatAlertBatch(errorsBoardID, items, overflow)
		if err := r.sendAlert(errorsBoardID, text); err != nil {
			log.Printf("errreport: alert staff: %v", err)
		}
	}

	r.notifyMu.Lock()
	if len(deferred) > 0 {
		r.requeueDeferredLocked(deferred)
	}
	if attempted {
		r.lastAttempt = time.Now()
	}
	r.sending = false
	r.scheduleLocked(errorsBoardID)
	r.notifyMu.Unlock()
}

// requeueDeferredLocked puts low-signal alerts back into the pending map so
// the next batch window digests them with any updates that arrived meanwhile.
func (r *Reporter) requeueDeferredLocked(deferred []pendingAlert) {
	for _, it := range deferred {
		if existing := r.pending[it.ticketID]; existing != nil {
			it.repeats += existing.repeats
			if existing.total > it.total {
				it.total = existing.total
			}
			if existing.title != "" {
				it.title = existing.title
			}
			if it.source == "" {
				it.source = existing.source
			}
			r.pending[it.ticketID] = &it
			continue
		}
		if len(r.pending) >= maxPendingAlerts {
			r.overflow++
			continue
		}
		cp := it
		r.pending[cp.ticketID] = &cp
		r.order = append(r.order, cp.ticketID)
	}
}

// shouldWake asks the configured decision model whether a new error deserves
// an immediate alert. Any failure or missing probability fails open (true):
// the staff agent outranks the model.
func (r *Reporter) shouldWake(it pendingAlert) bool {
	r.notifyMu.Lock()
	decision := r.decision
	threshold := r.cfg.DecisionThreshold
	r.notifyMu.Unlock()
	if decision == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), decisionScoreTimeout)
	defer cancel()
	r.mu.Lock()
	trace := &systemone.Trace{BoardID: r.boardID, Subject: it.slug}
	r.mu.Unlock()
	res, err := decision.Ask(systemone.WithTrace(ctx, trace), formatDecisionState(it), []systemone.Question{{
		ID:           "triage",
		Type:         systemone.KindChoice,
		Instructions: "An automated error triager decides whether an SRE agent should be woken now.",
		Options: []systemone.Option{
			{Label: "wake the SRE agent", Description: "The error needs prompt SRE attention."},
			{Label: "batch as low-signal noise", Description: "Routine, duplicate, or low-impact noise that can wait for the next digest."},
		},
	}})
	if err != nil {
		log.Printf("errreport: pre-triage decision failed, alerting anyway: %v", err)
		return true
	}
	ans, ok := res["triage"]
	if !ok {
		log.Printf("errreport: pre-triage response missing triage answer, alerting anyway")
		return true
	}
	p, ok := ans.Probabilities["wake the SRE agent"]
	if ans.Type != systemone.KindChoice || !ok || !(p >= 0 && p <= 1) {
		log.Printf("errreport: missing or invalid wake probability, alerting anyway")
		return true
	}
	wake := p >= threshold
	if wake {
		trace.Applied(systemone.OutcomeWake)
	} else {
		trace.Applied(systemone.OutcomeBatch)
	}
	return wake
}

// splitByWake scores new alerts concurrently with a bounded worker set so a
// slow decision model costs about one timeout for a whole batch rather than
// one timeout per alert. Non-new items pass through untouched. The original
// order is preserved in both returned slices.
func (r *Reporter) splitByWake(items []pendingAlert) (kept, deferred []pendingAlert) {
	if len(items) == 0 {
		return items, nil
	}
	wake := make([]bool, len(items))
	sem := make(chan struct{}, maxConcurrentScoring)
	var wg sync.WaitGroup
	for i := range items {
		if !items[i].isNew {
			wake[i] = true
			continue
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			wake[i] = r.shouldWake(items[i])
		}(i)
	}
	wg.Wait()

	kept = make([]pendingAlert, 0, len(items))
	for i, it := range items {
		if it.isNew && !wake[i] {
			it.deferred = true
			deferred = append(deferred, it)
			continue
		}
		kept = append(kept, it)
	}
	return kept, deferred
}

func formatDecisionState(it pendingAlert) string {
	source := it.source
	if source == "" {
		source = "unknown"
	}
	total := it.total
	if total <= 0 {
		total = 1
	}
	return fmt.Sprintf("Error alert pre-triage\nmessage: %s\nsource: %s\noccurrences: %d\nnew_ticket: %t\nfirst_seen: %s",
		cleanAlertText(it.title), source, total, it.isNew, time.Now().UTC().Format(time.RFC3339))
}

// dropInvestigating removes pending alerts for tickets already triaged into
// Investigating. The ticket's column is durable state, so this holds across
// server restarts.
func (r *Reporter) dropInvestigating(items []pendingAlert) []pendingAlert {
	if len(items) == 0 {
		return items
	}
	r.mu.Lock()
	investCol := r.investCol
	r.mu.Unlock()
	if investCol == 0 {
		return items
	}
	kept := items[:0]
	for _, it := range items {
		t, err := r.store.GetTicket(context.Background(), it.ticketID)
		if err != nil || t.ArchivedAt != nil || t.ColumnID == investCol {
			continue
		}
		kept = append(kept, it)
	}
	return kept
}

func formatAlertBatch(errorsBoardID int64, items []pendingAlert, overflow int) string {
	if len(items) == 1 && overflow == 0 {
		p := items[0]
		base := fmt.Sprintf("[kanban] error ticket #%d (%s) on errors board %d: %s",
			p.ticketID, p.slug, errorsBoardID, cleanAlertText(p.title))
		if p.isNew {
			if p.repeats == 0 {
				return base + " (first occurrence)"
			}
			return fmt.Sprintf("%s (new ticket, %d occurrences)", base, p.total)
		}
		return fmt.Sprintf("%s (%d new occurrence%s, %d total)", base, p.repeats, plural(p.repeats), p.total)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "[kanban] errors board %d: %d error update%s", errorsBoardID, len(items)+overflow, plural(len(items)+overflow))
	if len(items) > 0 {
		b.WriteString(":")
		listed := min(len(items), maxListedInBatch)
		for i := range listed {
			p := items[i]
			fmt.Fprintf(&b, " #%d (%s) %s", p.ticketID, p.slug, cleanAlertText(p.title))
			if p.isNew && p.repeats == 0 {
				b.WriteString(" [new")
			} else if p.isNew {
				fmt.Fprintf(&b, " [new, %d total", p.total)
			} else {
				fmt.Fprintf(&b, " [%d new, %d total", p.repeats, p.total)
			}
			b.WriteString("];")
		}
		if more := len(items) - listed; more > 0 {
			fmt.Fprintf(&b, " +%d more;", more)
		}
		if overflow > 0 {
			fmt.Fprintf(&b, " +%d overflow;", overflow)
		}
		// Drop the trailing separator.
		s := strings.TrimSuffix(b.String(), ";")
		b.Reset()
		b.WriteString(s)
	} else if overflow > 0 {
		fmt.Fprintf(&b, " (%d overflow)", overflow)
	}
	out := b.String()
	if runes := []rune(out); len(runes) > alertBatchLineMax {
		out = strings.TrimSpace(string(runes[:alertBatchLineMax-1])) + "…"
	}
	return out
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func (r *Reporter) alertsEnabled() bool {
	if r == nil || r.cfg.NotifyStaff == "" {
		return false
	}
	r.notifyMu.Lock()
	defer r.notifyMu.Unlock()
	return r.sender != nil
}

func (r *Reporter) batchInterval() time.Duration {
	if r.cfg.NotifyBatch > 0 {
		return r.cfg.NotifyBatch
	}
	return DefaultNotifyBatch
}

func (r *Reporter) sendAlert(errorsBoardID int64, text string) error {
	r.notifyMu.Lock()
	sender := r.sender
	name := r.cfg.NotifyStaff
	r.notifyMu.Unlock()
	if sender == nil || name == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	target := r.resolveNotifyBoard(ctx, errorsBoardID)
	if target == 0 {
		return nil
	}
	return sender.SendStaff(ctx, target, name, text)
}

// resolveNotifyBoard picks the board that runs the configured staff agent.
// Errors is the default; config can point at an ordinary project board when
// the errors board itself cannot host one.
func (r *Reporter) resolveNotifyBoard(ctx context.Context, errorsBoardID int64) int64 {
	ident := strings.TrimSpace(r.cfg.NotifyBoard)
	if ident == "" {
		return errorsBoardID
	}
	if id, err := strconv.ParseInt(ident, 10, 64); err == nil && id > 0 {
		if _, err := r.store.GetBoard(ctx, id); err == nil {
			return id
		}
		log.Printf("errreport: notify board %q not found", ident)
		return 0
	}
	if b, err := r.store.GetBoardBySlug(ctx, ident); err == nil {
		return b.ID
	}
	boards, err := r.store.ListBoards(ctx)
	if err == nil {
		for _, b := range boards {
			if strings.EqualFold(b.Name, ident) {
				return b.ID
			}
		}
	}
	log.Printf("errreport: notify board %q not found", ident)
	return 0
}

// cleanAlertText collapses a ticket title onto one printable line so it can
// be typed into a staff agent's terminal as a single alert.
func cleanAlertText(s string) string {
	var b strings.Builder
	lastSpace := true
	for _, r := range s {
		switch {
		case r == '\r' || r == '\n' || r == '\t' || unicode.IsSpace(r):
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
		case unicode.IsControl(r):
			continue
		default:
			b.WriteRune(r)
			lastSpace = false
		}
	}
	out := strings.TrimSpace(b.String())
	runes := []rune(out)
	if len(runes) > alertTitleRunes {
		out = strings.TrimSpace(string(runes[:alertTitleRunes-1])) + "…"
	}
	if out == "" {
		return "(unknown error)"
	}
	return out
}
