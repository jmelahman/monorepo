package board

import "testing"

func TestWorkerSlotsGlobalCaps(t *testing.T) {
	caps := WorkerCaps{Total: new(5), Harnesses: map[string]int{"claude": 4}}
	s := NewWorkerSlots(3, map[string]int{"claude": 2})
	s.WithGlobal(caps, []string{"claude", "claude", "agy"})
	s.Occupy("claude")
	if got := s.ByHarness["claude"].Count(); got != "1/2 here, 3/4 overall" {
		t.Errorf("count = %q", got)
	}
	// One slot is left under the global total: 5 minus 4 running.
	if s.Free("claude") != 1 || s.Free("agy") != 1 || s.Total() != 2 || s.Reported("") != 2 {
		t.Errorf("free claude %d, agy %d, total %d, reported %d", s.Free("claude"), s.Free("agy"), s.Total(), s.Reported(""))
	}

	// The board has room, but its only harness is full elsewhere.
	s = NewWorkerSlots(3, nil)
	s.WithGlobal(WorkerCaps{Harnesses: map[string]int{"claude": 2}}, []string{"claude", "claude", "claude"})
	if s.Free("claude") != 0 || s.Reported("claude") != 0 || s.Reported("") != 3 {
		t.Errorf("free %d, reported %d and %d", s.Free("claude"), s.Reported("claude"), s.Reported(""))
	}

	// Unset caps leave the board's own numbers alone.
	s = NewWorkerSlots(3, map[string]int{"claude": 1})
	s.WithGlobal(WorkerCaps{}, []string{"claude"})
	s.Occupy("claude")
	if s.Reported("claude") != 3 || s.GlobalLimit != nil || s.ByHarness["claude"].Count() != "1/1" {
		t.Errorf("unset global caps changed the slots: %+v", s)
	}
}

func TestWorkerCapsRefusal(t *testing.T) {
	four := []string{"claude", "claude", "claude", "claude"}
	for _, tc := range []struct {
		name    string
		caps    WorkerCaps
		running []string
		want    string // "" means it fits
	}{
		{"unset", WorkerCaps{}, four, ""},
		{"other harness", WorkerCaps{Harnesses: map[string]int{"agy": 0}}, four, ""},
		{"room", WorkerCaps{Total: new(5), Harnesses: map[string]int{"claude": 5}}, four, ""},
		{"full", WorkerCaps{Harnesses: map[string]int{"claude": 4}}, four,
			"claude is at its global limit (4/4 across all boards): wait for one to finish, stop one, or pick another harness"},
		{"lowered below running", WorkerCaps{Harnesses: map[string]int{"claude": 2}}, four,
			"claude is at its global limit (4/2 across all boards): wait for one to finish, stop one, or pick another harness"},
		{"zero", WorkerCaps{Harnesses: map[string]int{"claude": 0}}, nil,
			"claude is at its global limit (0/0 across all boards): it allows no claude workers; pick another harness"},
		{"total full", WorkerCaps{Total: new(4)}, four,
			"workers are at their global limit (4/4 across all boards): wait for one to finish or stop one"},
		{"total zero", WorkerCaps{Total: new(0)}, nil,
			"workers are at their global limit (0/0 across all boards): it allows no workers"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ""
			if err := tc.caps.Refusal(tc.running, "claude"); err != nil {
				got = err.Error()
			}
			if got != tc.want {
				t.Errorf("refusal = %q, want %q", got, tc.want)
			}
		})
	}
}
