package session

import (
	"io"
	"testing"
)

// exitedProc is a terminal whose process has already ended with code.
type exitedProc struct{ code int }

func (p exitedProc) Read([]byte) (int, error)    { return 0, io.EOF }
func (p exitedProc) Write(b []byte) (int, error) { return len(b), nil }
func (p exitedProc) Resize(uint, uint) error     { return nil }
func (p exitedProc) Close()                      {}
func (p exitedProc) ExitCode() (int, bool)       { return p.code, true }

func TestRecordExit(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		closed     bool
		want       []int
	}{
		{name: "an agent that exits on its own", kind: "agent", want: []int{2}},
		{name: "an agent the server closed", kind: "agent", closed: true},
		{name: "a shell", kind: "shell"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []int
			set := newBrokerSet()
			set.onAgentExit = func(_ int64, code *int) { got = append(got, *code) }
			b := &sessionPTY{key: brokerKey{sessionID: 1, kind: tc.kind}, set: set, proc: exitedProc{code: 2}, closed: tc.closed}
			b.recordExit()
			if len(got) != len(tc.want) || (len(got) > 0 && got[0] != tc.want[0]) {
				t.Fatalf("recorded %v, want %v", got, tc.want)
			}
		})
	}
}
