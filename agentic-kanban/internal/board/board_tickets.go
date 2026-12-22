package board

import (
	"slices"
	"strings"
)

// ReviewNotePrefix starts a note that records a review of a ticket's work,
// such as "Review: diff reads correctly, tests pass".
const ReviewNotePrefix = "review:"

// IsReviewNote reports whether n records a review: its text starts with
// ReviewNotePrefix, in any case.
func IsReviewNote(n Note) bool {
	t := strings.TrimSpace(n.Text)
	return len(t) >= len(ReviewNotePrefix) && strings.EqualFold(t[:len(ReviewNotePrefix)], ReviewNotePrefix)
}

// IsDirectorReview distinguishes sign-offs from general review comments.
func IsDirectorReview(n Note) bool { return n.Author == "director" && IsReviewNote(n) }

// HasReview ignores legacy notes without an explicit commit.
//
// A later verdict that the same commit needs changes takes the approval back.
func (t *Ticket) HasReview(tip string) bool {
	if tip == "" {
		return false
	}
	approved := false
	for _, n := range t.Notes {
		if !IsDirectorReview(n) {
			continue
		}
		text := strings.TrimSpace(n.Text)
		if len(text) >= len(ChangesNeededPrefix) && strings.EqualFold(text[:len(ChangesNeededPrefix)], ChangesNeededPrefix) {
			if n.ReviewedSHA == tip || strings.HasSuffix(text, ReviewedSuffix(tip)) {
				approved = false
			}
		} else if n.ReviewedSHA == tip {
			approved = true
		}
	}
	return approved
}

// ChangesNeededPrefix starts the note of a verdict that sends work back.
const ChangesNeededPrefix = "Review: changes needed"

// ReviewedSuffix ends a note with the commit it is about, where setting
// ReviewedSHA would let that commit land.
func ReviewedSuffix(tip string) string { return " (reviewed " + tip + ")" }

// DefaultLabels is the small taxonomy suggested for ticket labels.
var DefaultLabels = []string{"feature", "bug", "productivity", "performance", "chore"}

// TicketCategory picks the ticket's category label for dispatch-time evidence:
// the first label in the default taxonomy, otherwise the first label. Labels
// are normalized to lower case so grouping is stable.
func TicketCategory(labels []string) string {
	first := ""
	for _, label := range labels {
		label = strings.ToLower(strings.TrimSpace(label))
		if label == "" {
			continue
		}
		if first == "" {
			first = label
		}
		if slices.Contains(DefaultLabels, label) {
			return label
		}
	}
	return first
}

// IsAgentActor reports whether actor is one of the built-in agent actors:
// director, worker, auto-review or the server (kanban). Staff agent names
// are passed in separately when the board knows them.
func IsAgentActor(actor string) bool {
	switch strings.ToLower(strings.TrimSpace(actor)) {
	case "director", "staff", "worker", "auto-review", "auto_review", "kanban":
		return true
	}
	return false
}

// IsAgentActorOn reports whether actor is a built-in agent actor or one of
// the board's configured staff agents.
func (b *Board) IsAgentActorOn(actor string) bool {
	if IsAgentActor(actor) {
		return true
	}
	if b != nil && b.Director != nil {
		for _, s := range b.Director.Staff {
			if strings.EqualFold(strings.TrimSpace(s.Name), strings.TrimSpace(actor)) {
				return true
			}
		}
	}
	return false
}

// ReporterKind returns "user" or "agent" for a reporter actor, given staff
// names when known. A known agent actor is an agent; everything else
// (including an empty legacy actor) is the user.
func ReporterKind(reporter string, staff ...string) string {
	if IsAgentActor(reporter) {
		return "agent"
	}
	for _, name := range staff {
		if strings.EqualFold(strings.TrimSpace(name), strings.TrimSpace(reporter)) {
			return "agent"
		}
	}
	return "user"
}

// ReporterMatches reports whether a ticket's reporter satisfies a CLI/API
// reporter filter: user, agent, or an actor name (case-insensitive).
func ReporterMatches(reporter, filter string, staff ...string) bool {
	filter = strings.TrimSpace(filter)
	if filter == "" {
		return true
	}
	switch strings.ToLower(filter) {
	case "user":
		return ReporterKind(reporter, staff...) == "user"
	case "agent":
		return ReporterKind(reporter, staff...) == "agent"
	}
	return strings.EqualFold(strings.TrimSpace(reporter), filter)
}

// AnsweredByUser reports whether the ticket's current question has an answer
// recorded by a user actor rather than an agent.
func (b *Board) AnsweredByUser(t *Ticket) bool {
	if t == nil || t.NeedsUser == nil || strings.TrimSpace(t.NeedsUser.Answer) == "" {
		return false
	}
	for _, ev := range slices.Backward(t.History) {
		if ev.Kind != EventAnswered {
			continue
		}
		actor := strings.TrimSpace(ev.Actor)
		if actor == "" {
			return false
		}
		return !b.IsAgentActorOn(actor)
	}
	return false
}

// NormalizeLabels trims labels, drops empties and duplicates, and preserves
// their first-seen order.
func NormalizeLabels(labels []string) []string {
	if len(labels) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(labels))
	out := make([]string, 0, len(labels))
	for _, l := range labels {
		l = strings.TrimSpace(l)
		if l == "" || seen[l] {
			continue
		}
		seen[l] = true
		out = append(out, l)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// deriveReporter fills Reporter from the creation history entry when it
// isn't already set on the ticket.
func (t *Ticket) deriveReporter() {
	if strings.TrimSpace(t.Reporter) != "" {
		return
	}
	for _, ev := range t.History {
		if ev.Kind == EventCreated {
			if strings.TrimSpace(ev.Actor) != "" {
				t.Reporter = ev.Actor
			}
			return
		}
	}
	if len(t.History) > 0 {
		t.Reporter = t.History[0].Actor
	}
}

// Waiting reports whether the ticket holds an unanswered question for the user.
func (t *Ticket) Waiting() bool {
	return t.NeedsUser != nil && t.NeedsUser.Answer == ""
}
