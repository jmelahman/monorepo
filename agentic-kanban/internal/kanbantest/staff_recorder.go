package kanbantest

import (
	"context"
	"sync"
)

// StaffMessage is one alert or message typed into a staff agent.
type StaffMessage struct {
	BoardID int64
	Name    string
	Text    string
}

// StaffRecorder is an errreport.StaffSender that records messages delivered
// to staff agents so integration tests can assert what the server sent.
type StaffRecorder struct {
	// Block, when non-nil, holds SendStaff until it is closed (or receives).
	// Tests use it to keep a delivery in flight while checking intake.
	Block <-chan struct{}

	mu   sync.Mutex
	sent []StaffMessage
}

// SendStaff records a message to name on boardID.
func (r *StaffRecorder) SendStaff(_ context.Context, boardID int64, name, text string) error {
	if r.Block != nil {
		<-r.Block
	}
	r.mu.Lock()
	r.sent = append(r.sent, StaffMessage{BoardID: boardID, Name: name, Text: text})
	r.mu.Unlock()
	return nil
}

// Messages returns the recorded messages in order.
func (r *StaffRecorder) Messages() []StaffMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]StaffMessage(nil), r.sent...)
}
