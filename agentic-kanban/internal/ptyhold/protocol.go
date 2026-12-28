// Package ptyhold runs a session PTY inside a small detached holder process so
// the PTY master file descriptor and its sandboxed child process survive server
// restarts. When systemd's user manager is reachable, each holder is placed in
// its own transient scope (systemd-run --user --scope) outside kanban.service's
// cgroup; otherwise it runs detached in its own session (Setsid).
package ptyhold

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	// replayBufferSize matches internal/session's replay buffer (64 KiB) so
	// output produced while the server is restarting is preserved and replayed
	// when the new server reconnects.
	replayBufferSize = 64 * 1024

	// maxFrameSize bounds a single protocol frame so a corrupt stream cannot
	// trigger an unbounded allocation.
	maxFrameSize = 1024 * 1024
)

// Frame types on the Unix socket between kanban serve and a holder process.
const (
	frameHello  byte = 'H' // holder -> server: JSON Hello
	frameReplay byte = 'P' // holder -> server: initial ring-buffer snapshot (may be empty)
	frameOutput byte = 'O' // holder -> server: live PTY output bytes
	frameExited byte = 'X' // holder -> server: child process exited
	frameInput  byte = 'I' // server -> holder: raw stdin bytes for PTY
	frameResize byte = 'R' // server -> holder: 4-byte big-endian (uint16 cols, uint16 rows)
	frameEnd    byte = 'E' // server -> holder: 4-byte big-endian grace milliseconds; stop child & exit
)

// Meta is persisted next to the holder's Unix socket (<id>-<kind>.json) so a
// restarted server can discover and reattach to surviving PTYs.
type Meta struct {
	SessionID        int64  `json:"session_id"`
	Kind             string `json:"kind"`
	SandboxID        string `json:"sandbox_id"`
	Harness          string `json:"harness,omitempty"`
	Marker           string `json:"marker"`
	Model            string `json:"model,omitempty"`
	HolderPID        int    `json:"holder_pid"`
	HolderStartTicks uint64 `json:"holder_start_ticks,omitempty"`
	ChildPID         int    `json:"child_pid"`
	ChildStartTicks  uint64 `json:"child_start_ticks,omitempty"`
	ScopeUnit        string `json:"scope_unit,omitempty"`
	StartedAt        int64  `json:"started_at"`
}

// LaunchSpec is passed from kanban serve to the holder via a 0600 temp file
// (so environment secrets never appear in /proc/<pid>/cmdline). The holder
// removes the file immediately after reading it.
type LaunchSpec struct {
	Argv []string `json:"argv"`
	// Program is the user-facing program inside Argv (for example the agent
	// binary behind a bwrap/nix wrapper), named in startup failures.
	Program  string   `json:"program,omitempty"`
	Dir      string   `json:"dir,omitempty"`
	Env      []string `json:"env,omitempty"`
	Cols     uint16   `json:"cols"`
	Rows     uint16   `json:"rows"`
	SockPath string   `json:"sock_path"`
	MetaPath string   `json:"meta_path"`
	ErrPath  string   `json:"err_path"`
	Meta     Meta     `json:"meta"`
}

// Hello is sent by the holder as the first frame on every connection.
type Hello struct {
	HolderPID        int    `json:"holder_pid"`
	HolderStartTicks uint64 `json:"holder_start_ticks,omitempty"`
	ChildPID         int    `json:"child_pid"`
	ChildStartTicks  uint64 `json:"child_start_ticks,omitempty"`
	Cols             uint16 `json:"cols"`
	Rows             uint16 `json:"rows"`
}

func writeFrame(w io.Writer, typ byte, payload []byte) error {
	if len(payload) > maxFrameSize {
		return fmt.Errorf("frame payload too large: %d", len(payload))
	}
	var hdr [5]byte
	hdr[0] = typ
	binary.BigEndian.PutUint32(hdr[1:], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

func readFrame(r io.Reader) (byte, []byte, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(hdr[1:])
	if n > maxFrameSize {
		return 0, nil, errors.New("frame exceeds maximum size")
	}
	var payload []byte
	if n > 0 {
		payload = make([]byte, n)
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, nil, err
		}
	}
	return hdr[0], payload, nil
}

// ringBuffer retains the most-recent bytes written to it, up to a fixed
// capacity. Not safe for concurrent use; the caller serializes access.
type ringBuffer struct {
	buf  []byte
	n    int
	head int
}

func newRingBuffer(size int) *ringBuffer {
	return &ringBuffer{buf: make([]byte, size)}
}

func (r *ringBuffer) Write(p []byte) {
	if len(r.buf) == 0 {
		return
	}
	if len(p) >= len(r.buf) {
		copy(r.buf, p[len(p)-len(r.buf):])
		r.head = 0
		r.n = len(r.buf)
		return
	}
	for len(p) > 0 {
		space := len(r.buf) - r.head
		n := min(len(p), space)
		copy(r.buf[r.head:], p[:n])
		r.head = (r.head + n) % len(r.buf)
		if r.n < len(r.buf) {
			r.n += n
			if r.n > len(r.buf) {
				r.n = len(r.buf)
			}
		}
		p = p[n:]
	}
}

func (r *ringBuffer) Snapshot() []byte {
	if r.n < len(r.buf) {
		out := make([]byte, r.n)
		copy(out, r.buf[:r.n])
		return out
	}
	out := make([]byte, len(r.buf))
	n := copy(out, r.buf[r.head:])
	copy(out[n:], r.buf[:r.head])
	return out
}
