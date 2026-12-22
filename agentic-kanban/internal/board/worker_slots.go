package board

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/jmelahman/kanban/internal/harness"
)

// WorkerCaps are the server-wide worker caps, counted across all boards. They
// add to each board's own caps. A nil Total or a harness missing from
// Harnesses has no global cap; 0 allows no workers.
type WorkerCaps struct {
	Total     *int
	Harnesses map[string]int
}

// Empty reports whether no global cap is set.
func (c WorkerCaps) Empty() bool { return c.Total == nil && len(c.Harnesses) == 0 }

// Refusal says why one more worker running harness want doesn't fit the global
// caps, given the harness of every other worker running now on any board. It
// is nil when the worker fits.
func (c WorkerCaps) Refusal(running []string, want string) error {
	if c.Total != nil && len(running) >= *c.Total {
		if *c.Total <= 0 {
			return fmt.Errorf("workers are at their global limit (%d/%d across all boards): it allows no workers", len(running), *c.Total)
		}
		return fmt.Errorf("workers are at their global limit (%d/%d across all boards): wait for one to finish or stop one", len(running), *c.Total)
	}
	limit, ok := c.Harnesses[want]
	if !ok {
		return nil
	}
	n := 0
	for _, id := range running {
		if id == want {
			n++
		}
	}
	if n < limit {
		return nil
	}
	if limit <= 0 {
		return fmt.Errorf("%s is at its global limit (%d/%d across all boards): it allows no %s workers; pick another harness", want, n, limit, want)
	}
	return fmt.Errorf("%s is at its global limit (%d/%d across all boards): wait for one to finish, stop one, or pick another harness", want, n, limit)
}

// HarnessSlot is the worker usage and optional caps for one harness. Used and
// Limit are this board's. GlobalUsed and GlobalLimit count every board's
// workers and are set only when the harness has a global cap.
type HarnessSlot struct {
	UsageStatus  string     `json:"usage_status,omitempty"`
	LimitedUntil *time.Time `json:"limited_until,omitempty"`
	Used         int        `json:"used"`
	Limit        *int       `json:"limit,omitempty"`
	GlobalUsed   *int       `json:"global_used,omitempty"`
	GlobalLimit  *int       `json:"global_limit,omitempty"`
}

// Count words the slot's use, such as "1/2", or "1/2 here, 4/4 overall" when a
// global cap applies.
func (s HarnessSlot) Count() string {
	return SlotCount(s.Used, s.Limit, s.GlobalUsed, s.GlobalLimit)
}

// Cap is the most workers of this harness the board can have now: its own cap,
// or fewer when other boards leave less room under the global cap. ok is false
// when neither cap is set.
func (s HarnessSlot) Cap() (limit int, ok bool) {
	return effectiveCap(s.Used, s.Limit, s.GlobalUsed, s.GlobalLimit)
}

// SlotCount words a board's worker count next to the global one. The caps that
// aren't set (nil) are left out.
func SlotCount(used int, limit, globalUsed, globalLimit *int) string {
	here := strconv.Itoa(used)
	if limit != nil {
		here = fmt.Sprintf("%d/%d", used, *limit)
	}
	if globalLimit == nil {
		return here
	}
	n := 0
	if globalUsed != nil {
		n = *globalUsed
	}
	return fmt.Sprintf("%s here, %d/%d overall", here, n, *globalLimit)
}

func effectiveCap(used int, limit, globalUsed, globalLimit *int) (int, bool) {
	if globalLimit == nil {
		if limit == nil {
			return 0, false
		}
		return *limit, true
	}
	room := *globalLimit
	if globalUsed != nil {
		room -= *globalUsed
	}
	effective := used + max(room, 0)
	if limit != nil {
		effective = min(effective, *limit)
	}
	return effective, true
}

// WorkerSlots counts occupied slots, including workers without a known harness
// in the overall count. Per-harness entries cover configured caps and harnesses
// in use; an unlisted harness is bounded only by the total.
type WorkerSlots struct {
	Limit     int
	Used      int
	ByHarness map[string]HarnessSlot
	// GlobalUsed and GlobalLimit are the total across all boards, set only
	// when there is a global total cap.
	GlobalUsed  *int
	GlobalLimit *int

	global WorkerCaps
}

// NewWorkerSlots initializes the board-wide and per-harness caps.
func NewWorkerSlots(limit int, caps map[string]int) WorkerSlots {
	s := WorkerSlots{Limit: max(limit, 1)}
	if len(caps) > 0 {
		s.ByHarness = make(map[string]HarnessSlot, len(caps))
		for id, limit := range caps {
			s.ByHarness[id] = HarnessSlot{Limit: new(max(limit, 0))}
		}
	}
	return s
}

// WithGlobal adds the global caps, given the harness of each worker running on
// OTHER boards. This board's own workers are added by Occupy, to both counts.
// Without global caps it changes nothing.
func (s *WorkerSlots) WithGlobal(caps WorkerCaps, elsewhere []string) {
	if caps.Empty() {
		return
	}
	s.global = caps
	if caps.Total != nil {
		s.GlobalLimit = new(max(*caps.Total, 0))
		s.GlobalUsed = new(len(elsewhere))
	}
	for id, limit := range caps.Harnesses {
		if s.ByHarness == nil {
			s.ByHarness = make(map[string]HarnessSlot)
		}
		n := 0
		for _, other := range elsewhere {
			if other == id {
				n++
			}
		}
		slot := s.ByHarness[id]
		slot.GlobalLimit = new(max(limit, 0))
		slot.GlobalUsed = &n
		s.ByHarness[id] = slot
	}
}

// Occupy adds one worker to the overall count and its harness count.
func (s *WorkerSlots) Occupy(harness string) {
	s.Used++
	if s.GlobalUsed != nil {
		s.GlobalUsed = new(*s.GlobalUsed + 1)
	}
	if harness == "" {
		return
	}
	if s.ByHarness == nil {
		s.ByHarness = make(map[string]HarnessSlot)
	}
	slot := s.ByHarness[harness]
	slot.Used++
	if slot.GlobalUsed != nil {
		slot.GlobalUsed = new(*slot.GlobalUsed + 1)
	}
	s.ByHarness[harness] = slot
}

// Total is the most workers the board can have now under its own total and the
// global one, whatever they run.
func (s *WorkerSlots) Total() int {
	total, _ := effectiveCap(s.Used, &s.Limit, s.GlobalUsed, s.GlobalLimit)
	return total
}

// Free returns how many more workers of this harness can fit under ALL the
// limits. Free counts for different harnesses share the same overall slots.
func (s *WorkerSlots) Free(harness string) int {
	free := s.Total() - s.Used
	slot := s.ByHarness[harness]
	if limit, ok := slot.Cap(); ok {
		free = min(free, limit-slot.Used)
	}
	return max(free, 0)
}

// Reported is the slot total to show for the board: its own limit, or fewer
// when a global cap forbids some of those slots. only is the board's fixed
// worker harness, if it has one.
func (s *WorkerSlots) Reported(only string) int {
	if s.global.Empty() {
		return s.Limit
	}
	candidates := []string{only}
	if only == "" {
		candidates = slices.Collect(maps.Keys(s.ByHarness))
		for _, h := range harness.Registry {
			if _, listed := s.ByHarness[h.ID]; !listed {
				candidates = append(candidates, h.ID)
			}
		}
	}
	usable := 0
	for _, id := range candidates {
		usable += s.Free(id)
	}
	return min(s.Total(), s.Used+usable)
}
