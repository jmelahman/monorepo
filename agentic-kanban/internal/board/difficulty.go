package board

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Difficulties are the estimates a ticket may carry, easiest first.
var Difficulties = []string{"S", "M", "L"}

// ParseDifficulty returns s as one of Difficulties, whatever its case.
func ParseDifficulty(s string) (string, error) {
	if d := knownDifficulty(s); d != "" {
		return d, nil
	}
	return "", fmt.Errorf("difficulty %q is not S, M or L", s)
}

// knownDifficulty is ParseDifficulty for what a file holds: a value this
// version doesn't know, from a newer server or a typo, reads as no estimate.
func knownDifficulty(s string) string {
	switch s = strings.ToUpper(strings.TrimSpace(s)); s {
	case "S", "M", "L":
		return s
	}
	return ""
}

// sizeSuffix matches the size a title ends with: "(M)" or "(fix 9, M)".
var sizeSuffix = regexp.MustCompile(`(?:\(|, )([SML])\)\s*$`)

// textDifficulty is the size a ticket's labels, or else its title, state.
func (t *Ticket) textDifficulty() string {
	size := ""
	for _, l := range t.Labels {
		if d := knownDifficulty(l); d != "" && size != "" && d != size {
			return ""
		} else if d != "" {
			size = d
		}
	}
	if m := sizeSuffix.FindStringSubmatch(t.Title); size == "" && m != nil {
		size = m[1]
	}
	return size
}

// recordedDifficulty is the last estimate in the ticket's history, or "".
func (t *Ticket) recordedDifficulty() string {
	last := ""
	for _, ev := range t.History {
		if ev.Kind == EventEstimated {
			if d := knownDifficulty(ev.To); d != "" {
				last = d
			}
		}
	}
	return last
}

// deriveDifficulty fills Difficulty of a ticket read from its file: the last
// recorded estimate, else a "difficulty" someone wrote by hand, else the size
// its labels or title state.
func (t *Ticket) deriveDifficulty() {
	byHand := knownDifficulty(t.Difficulty)
	if t.Difficulty = t.recordedDifficulty(); t.Difficulty != "" {
		return
	}
	if t.Difficulty = byHand; t.Difficulty == "" {
		t.Difficulty = t.textDifficulty()
	}
}

// recordEstimate appends an estimated event when the edit from before to t
// changed the difficulty, whether through Difficulty itself or a size in the
// labels or title. before is nil for a new ticket.
func (t *Ticket) recordEstimate(before *Ticket, actor string, at time.Time) error {
	was, text := t.recordedDifficulty(), t.textDifficulty()
	if before == nil {
		// A ticket written again from the database comes with its events.
		if t.Difficulty == "" && was == "" {
			t.Difficulty = text
		}
	} else {
		wasText := before.textDifficulty()
		if t.Difficulty == before.Difficulty && text != "" && text != wasText {
			t.Difficulty = text
		}
		if was == "" {
			was = wasText
		}
	}
	if t.Difficulty == "" {
		t.Difficulty = was
		return nil
	}
	d, err := ParseDifficulty(t.Difficulty)
	if err != nil {
		return err
	}
	if t.Difficulty = d; d != was {
		t.History = append(t.History, Event{At: at, Actor: actor, Kind: EventEstimated, From: was, To: d})
	}
	return nil
}

// Estimate is one estimated event of a ticket's history.
type Estimate struct {
	Event
	AfterDispatch bool // a worker had already been sent
}

// Estimates returns the ticket's recorded estimates, oldest first.
func (t *Ticket) Estimates() []Estimate {
	var out []Estimate
	dispatched := false
	for _, ev := range t.History {
		switch ev.Kind {
		case EventDispatched:
			dispatched = true
		case EventEstimated:
			if ev.To = knownDifficulty(ev.To); ev.To != "" {
				out = append(out, Estimate{Event: ev, AfterDispatch: dispatched})
			}
		}
	}
	return out
}

// writeTicket writes a ticket's file. Difficulty stays out of it: servers from
// before the field refuse a file with a key they don't know, and the history
// already holds the estimate.
// See REGRESSIONS.md: "Ticket files are parsed strictly, so a new key breaks older servers".
func writeTicket(path string, t Ticket) error {
	t.Difficulty = ""
	return writeJSON(path, &t)
}
