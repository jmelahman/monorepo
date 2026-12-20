package board

import "time"

// HarnessSlot is the worker usage and optional board cap for one harness.
type HarnessSlot struct {
	UsageStatus  string     `json:"usage_status,omitempty"`
	LimitedUntil *time.Time `json:"limited_until,omitempty"`
	Used         int        `json:"used"`
	Limit        *int       `json:"limit,omitempty"`
}

// WorkerSlots counts occupied slots, including workers without a known harness
// in the overall count. Per-harness entries cover configured caps and harnesses
// in use; an unlisted harness is bounded only by the total.
type WorkerSlots struct {
	Limit     int
	Used      int
	ByHarness map[string]HarnessSlot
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

// Occupy adds one worker to the overall count and its harness count.
func (s *WorkerSlots) Occupy(harness string) {
	s.Used++
	if harness == "" {
		return
	}
	if s.ByHarness == nil {
		s.ByHarness = make(map[string]HarnessSlot)
	}
	slot := s.ByHarness[harness]
	slot.Used++
	s.ByHarness[harness] = slot
}

// Free returns how many more workers of this harness can fit under BOTH
// limits. Free counts for different harnesses share the same overall slots.
func (s *WorkerSlots) Free(harness string) int {
	free := s.Limit - s.Used
	if slot := s.ByHarness[harness]; slot.Limit != nil {
		free = min(free, *slot.Limit-slot.Used)
	}
	return max(free, 0)
}
