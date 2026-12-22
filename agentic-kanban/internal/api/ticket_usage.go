package api

import "context"

// usageChangedIn has the tokens of a session's work counted again soon.
func (h *handlers) usageChangedIn(sessionID int64) {
	if h.usageRecorder != nil {
		h.usageRecorder.Session(sessionID)
	}
}

// reportTicketUsage tells clients that a ticket's tokens were counted. For
// ticket 0, a change to many, only Insights is worth telling.
func (h *handlers) reportTicketUsage(ticketID int64) {
	h.invalidateInsights()
	h.publishTicketProgress(context.Background(), ticketID)
}
