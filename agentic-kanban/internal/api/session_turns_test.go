package api

import (
	"testing"
	"time"
)

func TestTurnBroken(t *testing.T) {
	now := time.Now()
	last := now.Add(-time.Minute)
	for name, tc := range map[string]struct {
		last, submitted time.Time
		want            bool
	}{
		"next report":                 {last, time.Time{}, false},
		"input before the report":     {last, last.Add(-time.Second), false},
		"input since the report":      {last, last.Add(time.Second), true},
		"silent longer than a turn's": {now.Add(-turnMaxSilence - time.Second), time.Time{}, true},
	} {
		if got := turnBroken(tc.last, tc.submitted, now); got != tc.want {
			t.Errorf("%s: turnBroken = %t, want %t", name, got, tc.want)
		}
	}
}
