package session

import (
	"bytes"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// pipeProc is a ptyProc over one end of a net.Pipe.
type pipeProc struct{ net.Conn }

func (p pipeProc) Resize(uint, uint) error { return nil }
func (p pipeProc) Close()                  { _ = p.Conn.Close() }

// addFakeBroker registers a broker whose process is one end of a pipe, so
// the set can be exercised without starting anything. The other end is returned:
// it reads EOF once the broker closes its connection.
func addFakeBroker(t *testing.T, s *brokerSet, sessionID int64, kind, harnessID string) (*sessionPTY, net.Conn) {
	t.Helper()
	ours, theirs := net.Pipe()
	t.Cleanup(func() { ours.Close(); theirs.Close() })
	b := &sessionPTY{
		key:     brokerKey{sessionID: sessionID, kind: kind},
		proc:    pipeProc{ours},
		set:     s,
		harness: harnessID,
		marker:  kind + "-TEST",
		buf:     newRingBuffer(16),
		clients: map[*websocket.Conn]*clientView{},
	}
	s.mu.Lock()
	s.perSess[b.key] = b
	s.mu.Unlock()
	return b, theirs
}

func TestCloseAgentUnless(t *testing.T) {
	t.Run("different_harness_is_closed", func(t *testing.T) {
		s := newBrokerSet()
		agent, exec := addFakeBroker(t, s, 1, "agent", "claude")
		shell, _ := addFakeBroker(t, s, 1, "shell", "")
		other, _ := addFakeBroker(t, s, 2, "agent", "claude")

		if got := s.closeAgentUnless(1, "agy"); got != agent {
			t.Fatalf("closed %v; want the session's agent broker", got)
		}
		if s.get(1, "agent") != nil {
			t.Error("agent broker still registered; a new attach would rejoin it")
		}
		if !agent.closed {
			t.Error("agent broker not shut down")
		}
		if _, err := exec.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			t.Errorf("exec connection read = %v; want EOF after close", err)
		}
		if s.get(1, "shell") != shell || shell.closed {
			t.Error("shell broker was touched")
		}
		if s.get(2, "agent") != other || other.closed {
			t.Error("another session's agent was touched")
		}
	})

	t.Run("same_harness_is_kept", func(t *testing.T) {
		s := newBrokerSet()
		agent, _ := addFakeBroker(t, s, 1, "agent", "agy")
		if got := s.closeAgentUnless(1, "agy"); got != nil {
			t.Fatalf("closed %v; want nothing", got)
		}
		if s.get(1, "agent") != agent || agent.closed {
			t.Error("agent broker running the requested harness was closed")
		}
	})

	t.Run("nothing_running", func(t *testing.T) {
		s := newBrokerSet()
		addFakeBroker(t, s, 1, "shell", "")
		if got := s.closeAgentUnless(1, "agy"); got != nil {
			t.Fatalf("closed %v; want nothing", got)
		}
	})
}

func TestRingBuffer_PartialFill(t *testing.T) {
	r := newRingBuffer(16)
	r.Write([]byte("hello"))
	if got, want := r.Snapshot(), []byte("hello"); !bytes.Equal(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
	r.Write([]byte(" world"))
	if got, want := r.Snapshot(), []byte("hello world"); !bytes.Equal(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestRingBuffer_Wrap(t *testing.T) {
	r := newRingBuffer(8)
	r.Write([]byte("abcdef"))
	r.Write([]byte("ghijk")) // 11 bytes total; last 8 should be retained
	if got, want := r.Snapshot(), []byte("defghijk"); !bytes.Equal(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestRingBuffer_OversizedSingleWrite(t *testing.T) {
	r := newRingBuffer(4)
	r.Write([]byte("0123456789"))
	if got, want := r.Snapshot(), []byte("6789"); !bytes.Equal(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
	// Subsequent small write should append to the latest tail.
	r.Write([]byte("ab"))
	if got, want := r.Snapshot(), []byte("89ab"); !bytes.Equal(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestTrackTyping(t *testing.T) {
	cur := 0
	if cur = trackTyping(cur, []byte("hello")); cur != 5 {
		t.Fatalf("after 'hello' = %d, want 5", cur)
	}
	// Focus-in / focus-out and arrow keys must not count as typing.
	if cur = trackTyping(cur, []byte("\x1b[I\x1b[A\x1b[O")); cur != 5 {
		t.Fatalf("after escape sequences = %d, want 5", cur)
	}
	// Backspace reduces count.
	if cur = trackTyping(cur, []byte{0x7f, 0x7f}); cur != 3 {
		t.Fatalf("after 2 backspaces = %d, want 3", cur)
	}
	// Enter submits and resets typing count.
	if cur = trackTyping(cur, []byte("\r")); cur != 0 {
		t.Fatalf("after Enter = %d, want 0", cur)
	}
	// Focus event alone leaves typing at 0.
	if cur = trackTyping(cur, []byte("\x1b[I")); cur != 0 {
		t.Fatalf("after focus-in = %d, want 0", cur)
	}
	// Ctrl+C and Ctrl+U clear partial input.
	if cur = trackTyping(trackTyping(0, []byte("abc")), []byte{0x03}); cur != 0 {
		t.Fatalf("after Ctrl+C = %d, want 0", cur)
	}
	if cur = trackTyping(trackTyping(0, []byte("abc")), []byte{0x15}); cur != 0 {
		t.Fatalf("after Ctrl+U = %d, want 0", cur)
	}
}

func TestAgentActivityTracksOutputAndTyping(t *testing.T) {
	m := &Manager{brokers: newBrokerSet()}
	b, peer := addFakeBroker(t, m.brokers, -5, "agent", "claude")
	go b.readLoop()

	if act := m.AgentActivity(-5); !act.Running || act.HasOutput || act.UserTyping {
		t.Fatalf("initial activity = %+v, want Running=true HasOutput=false UserTyping=false", act)
	}
	if _, err := peer.Write([]byte("ready> ")); err != nil {
		t.Fatalf("peer write: %v", err)
	}
	// Wait briefly for readLoop to process the pipe write.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if m.AgentActivity(-5).HasOutput {
			break
		}
		time.Sleep(time.Millisecond)
	}
	act := m.AgentActivity(-5)
	if !act.HasOutput || act.LastOutput.IsZero() {
		t.Fatalf("after output activity = %+v, want HasOutput=true and non-zero LastOutput", act)
	}

	// Simulate an attached client typing a partial command.
	fakeConn := new(websocket.Conn)
	b.mu.Lock()
	b.clients[fakeConn] = &clientView{}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.clients, fakeConn)
		b.mu.Unlock()
	}()
	go func() {
		_, _ = io.Copy(io.Discard, peer)
	}()
	if err := b.write(fakeConn, []byte("status")); err != nil {
		t.Fatalf("b.write: %v", err)
	}
	if act := m.AgentActivity(-5); !act.UserTyping || act.LastInput.IsZero() {
		t.Fatalf("while typing activity = %+v, want UserTyping=true", act)
	}
	if err := b.write(fakeConn, []byte("\r")); err != nil {
		t.Fatalf("b.write enter: %v", err)
	}
	if act := m.AgentActivity(-5); act.UserTyping {
		t.Fatalf("after enter activity = %+v, want UserTyping=false", act)
	}
}

func TestRingBuffer_ExactSize(t *testing.T) {
	r := newRingBuffer(4)
	r.Write([]byte("abcd"))
	if got, want := r.Snapshot(), []byte("abcd"); !bytes.Equal(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
	r.Write([]byte("ef"))
	if got, want := r.Snapshot(), []byte("cdef"); !bytes.Equal(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestRingBuffer_Empty(t *testing.T) {
	r := newRingBuffer(8)
	if got := r.Snapshot(); len(got) != 0 {
		t.Fatalf("got %q want empty", got)
	}
}

func TestReplayPayload_PrependsResetWithSnapshot(t *testing.T) {
	got := replayPayload([]byte("hello"))
	want := []byte("\x1bchello")
	if !bytes.Equal(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestReplayPayload_EmptySnapshotStillResets(t *testing.T) {
	got := replayPayload(nil)
	want := []byte("\x1bc")
	if !bytes.Equal(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}
