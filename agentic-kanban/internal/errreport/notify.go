package errreport

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jmelahman/kanban/internal/db"
)

const alertTitleRunes = 140

// notifyNew sends an immediate alert for a freshly filed error ticket and
// starts the repeat batch window for it.
func (r *Reporter) notifyNew(errorsBoardID int64, t *db.Ticket) {
	if !r.alertsEnabled() {
		return
	}
	now := time.Now()
	r.notifyMu.Lock()
	if r.batches == nil {
		r.batches = map[int64]*repeatBatch{}
	}
	if b := r.batches[t.ID]; b != nil {
		if b.timer != nil {
			b.timer.Stop()
		}
		b.pending = 0
		b.lastSent = now
	} else {
		r.batches[t.ID] = &repeatBatch{lastSent: now}
	}
	r.notifyMu.Unlock()

	text := fmt.Sprintf("[kanban] error ticket #%d (%s) on errors board %d: %s (first occurrence)",
		t.ID, t.Slug, errorsBoardID, cleanAlertText(t.Title))
	if err := r.sendAlert(errorsBoardID, text); err != nil {
		log.Printf("errreport: alert staff: %v", err)
	}
}

// notifyRepeat accumulates a recurrence into the ticket's batch unless the
// ticket was already in Investigating. A flush happens at most once per
// NotifyBatch interval and includes the number of occurrences accumulated.
func (r *Reporter) notifyRepeat(errorsBoardID, ticketID int64, investigating bool) {
	if !r.alertsEnabled() {
		return
	}
	r.notifyMu.Lock()
	if investigating {
		if r.muted == nil {
			r.muted = map[int64]bool{}
		}
		r.muted[ticketID] = true
		if b := r.batches[ticketID]; b != nil {
			if b.timer != nil {
				b.timer.Stop()
			}
			delete(r.batches, ticketID)
		}
		r.notifyMu.Unlock()
		return
	}
	if r.muted[ticketID] {
		r.notifyMu.Unlock()
		return
	}
	b := r.batches[ticketID]
	if b == nil {
		b = &repeatBatch{lastSent: time.Now()}
		r.batches[ticketID] = b
	}
	b.pending++
	if b.timer != nil {
		r.notifyMu.Unlock()
		return
	}
	wait := max(r.batchInterval()-time.Since(b.lastSent), 0)
	b.timer = time.AfterFunc(wait, func() { r.flushRepeat(errorsBoardID, ticketID) })
	r.notifyMu.Unlock()
}

func (r *Reporter) flushRepeat(errorsBoardID, ticketID int64) {
	r.notifyMu.Lock()
	b := r.batches[ticketID]
	if b == nil || b.pending == 0 {
		r.notifyMu.Unlock()
		return
	}
	count := b.pending
	b.pending = 0
	b.timer = nil
	attemptedAt := time.Now()
	b.lastSent = attemptedAt
	r.notifyMu.Unlock()

	t, err := r.store.GetTicket(context.Background(), ticketID)
	if err != nil || t.ArchivedAt != nil {
		return
	}
	r.mu.Lock()
	investCol := r.investCol
	r.mu.Unlock()
	if investCol != 0 && t.ColumnID == investCol {
		return
	}
	total := strings.Count(t.Body, "Seen again at") + 1
	if total < 2 {
		total = count + 1
	}
	text := fmt.Sprintf("[kanban] error ticket #%d (%s) on errors board %d: %s (%d new occurrence%s, %d total)",
		t.ID, t.Slug, errorsBoardID, cleanAlertText(t.Title), count, plural(count), total)
	if err := r.sendAlert(errorsBoardID, text); err != nil {
		log.Printf("errreport: alert staff: %v", err)
		// Keep the counts for the next batch window; the next recurrence
		// schedules the retry.
		r.notifyMu.Lock()
		if b := r.batches[ticketID]; b != nil {
			b.pending += count
		}
		r.notifyMu.Unlock()
	}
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
