// Package resumed formats the compact state summary delivered after a server
// restart and shown by `kanban director status --all-boards`.
package resumed

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
)

// ServerVersion is the build metadata in a resumed-state summary.
type ServerVersion struct {
	Version        string `json:"version,omitempty"`
	Commit         string `json:"commit,omitempty"`
	Short          string `json:"short,omitempty"`
	PreviousCommit string `json:"previous_commit,omitempty"`
	PreviousShort  string `json:"previous_short,omitempty"`
	HasPrev        bool   `json:"has_prev,omitempty"`
}

// HarnessLimit is one active global harness limit.
type HarnessLimit struct {
	Harness string    `json:"harness"`
	Until   time.Time `json:"until"`
	Status  string    `json:"status"`
}

// Worker is one active worker session in a resumed-state summary.
type Worker struct {
	SessionID int64  `json:"session_id"`
	Slug      string `json:"slug"`
	Harness   string `json:"harness,omitempty"`
	Activity  string `json:"activity"`
}

// HarnessSlot is one harness's worker slot use and limit for a board.
type HarnessSlot struct {
	Harness      string     `json:"harness"`
	Used         int        `json:"used"`
	Limit        *int       `json:"limit,omitempty"`
	LimitedUntil *time.Time `json:"limited_until,omitempty"`
	UsageStatus  string     `json:"usage_status,omitempty"`
	// GlobalUsed and GlobalLimit count every board's workers of this harness;
	// nil without a global cap for it.
	GlobalUsed  *int `json:"global_used,omitempty"`
	GlobalLimit *int `json:"global_limit,omitempty"`
}

// Ticket is the top queued ticket on a board.
type Ticket struct {
	ID    int64  `json:"id"`
	Slug  string `json:"slug"`
	Title string `json:"title,omitempty"`
}

// Board is one board's slice of a resumed-state summary.
type Board struct {
	BoardID   int64         `json:"board_id"`
	Name      string        `json:"name"`
	Slug      string        `json:"slug"`
	Slots     int           `json:"slots"`
	Used      int           `json:"used_slots"`
	Harnesses []HarnessSlot `json:"harnesses,omitempty"`
	// GlobalUsed and GlobalLimit count every board's workers; nil without a
	// global total cap.
	GlobalUsed  *int     `json:"global_used,omitempty"`
	GlobalLimit *int     `json:"global_limit,omitempty"`
	Workers     []Worker `json:"workers"`
	Queued      int      `json:"queued"`
	TopQueued   *Ticket  `json:"top_queued,omitempty"`
}

// Summary is the compact state a director needs to refill its slots after a
// server restart.
type Summary struct {
	Version       ServerVersion  `json:"version"`
	HarnessLimits []HarnessLimit `json:"harness_limits"`
	Boards        []Board        `json:"boards"`
}

// Text renders the summary compactly for a director prompt or CLI output.
func (s Summary) Text() string {
	var b strings.Builder
	cur := firstNonEmpty(s.Version.Short, s.Version.Commit, s.Version.Version, "unknown")
	fmt.Fprintf(&b, "resumed server: commit %s", cur)
	if s.Version.HasPrev {
		prev := firstNonEmpty(s.Version.PreviousShort, s.Version.PreviousCommit)
		if prev != "" {
			fmt.Fprintf(&b, " (prev %s)", prev)
		} else {
			b.WriteString(" (.prev present)")
		}
	}
	b.WriteByte('\n')
	if len(s.HarnessLimits) == 0 {
		b.WriteString("harness limits: none\n")
	} else {
		parts := make([]string, 0, len(s.HarnessLimits))
		for _, l := range s.HarnessLimits {
			parts = append(parts, l.Harness+" "+l.Status)
		}
		fmt.Fprintf(&b, "harness limits: %s\n", strings.Join(parts, ", "))
	}
	for _, rb := range s.Boards {
		slug := sanitizeInline(rb.Slug, 80)
		if slug == "" {
			slug = sanitizeInline(rb.Name, 80)
		}
		fmt.Fprintf(&b, "board %d %s\n", rb.BoardID, slug)
		if len(rb.Workers) == 0 {
			b.WriteString("  workers: none\n")
		} else {
			parts := make([]string, 0, len(rb.Workers))
			for _, w := range rb.Workers {
				parts = append(parts, fmt.Sprintf("#%d %s %s %s",
					w.SessionID,
					dashIfEmpty(sanitizeInline(w.Slug, 80)),
					dashIfEmpty(w.Harness),
					dashIfEmpty(w.Activity)))
			}
			fmt.Fprintf(&b, "  workers: %s\n", strings.Join(parts, "; "))
		}
		fmt.Fprintf(&b, "  slots: %s used, %d free", board.SlotCount(rb.Used, &rb.Slots, rb.GlobalUsed, rb.GlobalLimit), max(rb.Slots-rb.Used, 0))
		if len(rb.Harnesses) > 0 {
			parts := make([]string, 0, len(rb.Harnesses))
			for _, hs := range rb.Harnesses {
				parts = append(parts, formatSlot(hs))
			}
			fmt.Fprintf(&b, " (%s)", strings.Join(parts, ", "))
		}
		b.WriteByte('\n')
		if rb.TopQueued == nil {
			fmt.Fprintf(&b, "  top queued: none (%d queued)\n", rb.Queued)
		} else {
			label := sanitizeInline(rb.TopQueued.Slug, 80)
			if title := sanitizeInline(rb.TopQueued.Title, 100); title != "" && title != label {
				label += " — " + title
			}
			fmt.Fprintf(&b, "  top queued: %s (%d queued)\n", label, rb.Queued)
		}
	}
	return b.String()
}

func formatSlot(hs HarnessSlot) string {
	slot := board.HarnessSlot{Used: hs.Used, Limit: hs.Limit, GlobalUsed: hs.GlobalUsed, GlobalLimit: hs.GlobalLimit}
	s := hs.Harness + " " + slot.Count()
	if limit, capped := slot.Cap(); capped {
		s += " free " + strconv.Itoa(max(limit-hs.Used, 0))
	} else {
		s += " (no cap)"
	}
	switch {
	case hs.LimitedUntil != nil:
		if strings.HasPrefix(hs.UsageStatus, "limited until ") {
			s += " " + hs.UsageStatus
		} else {
			s += " limited until " + hs.LimitedUntil.UTC().Format("2006-01-02 15:04:05Z")
		}
	case hs.UsageStatus != "" && hs.UsageStatus != "usage unknown":
		s += " (" + hs.UsageStatus + ")"
	}
	return s
}

func sanitizeInline(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if runes := []rune(s); len(runes) > n {
		s = string(runes[:n]) + "…"
	}
	return s
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
