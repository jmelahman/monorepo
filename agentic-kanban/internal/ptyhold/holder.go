package ptyhold

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"

	"github.com/jmelahman/kanban/internal/sandbox"
)

const holderWriteTimeout = 5 * time.Second

type holder struct {
	spec             LaunchSpec
	tty              *os.File
	holderStartTicks uint64
	childPID         int
	childStartTicks  uint64
	childDone        chan struct{}
	readDone         chan struct{}
	cleaned          chan struct{}
	ln               net.Listener

	endOnce sync.Once

	mu           sync.Mutex
	buf          *ringBuffer
	cols         uint16
	rows         uint16
	conn         net.Conn
	exited       bool
	everAttached bool
	// exitPayload is the child's exit code, sent with frameExited.
	exitPayload []byte
}

// Run executes the PTY holder process described by the JSON LaunchSpec at
// specPath. It removes specPath immediately after reading it so environment
// secrets do not linger on disk.
func Run(specPath string) error {
	if specPath == "" {
		return errors.New("missing --spec path")
	}
	raw, err := os.ReadFile(specPath)
	_ = os.Remove(specPath)
	if err != nil {
		return fmt.Errorf("read launch spec: %w", err)
	}
	var spec LaunchSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return fmt.Errorf("parse launch spec: %w", err)
	}
	fail := func(e error) error {
		if spec.ErrPath != "" {
			_ = os.WriteFile(spec.ErrPath, []byte(e.Error()), 0o600)
		}
		return e
	}
	if len(spec.Argv) == 0 {
		return fail(errors.New("launch spec has empty argv"))
	}
	if spec.SockPath == "" {
		return fail(errors.New("launch spec has empty sock_path"))
	}

	cols, rows := spec.Cols, spec.Rows
	if cols == 0 {
		cols = 120
	}
	if rows == 0 {
		rows = 40
	}

	cmd := exec.Command(spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Dir
	cmd.Env = spec.Env
	// pty.Start makes the child a session leader with the terminal as its
	// controlling terminal, which implies its own process group.
	cmd.SysProcAttr = nil
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		return fail(fmt.Errorf("start pty: %w", err))
	}

	_ = os.Remove(spec.SockPath)
	ln, err := net.Listen("unix", spec.SockPath)
	if err != nil {
		_ = sandbox.SignalGroup(cmd.Process.Pid, syscall.SIGKILL)
		_ = tty.Close()
		_ = cmd.Wait()
		return fail(fmt.Errorf("listen %s: %w", spec.SockPath, err))
	}
	_ = os.Chmod(spec.SockPath, 0o600)
	sockInfo, _ := os.Stat(spec.SockPath)

	meta := spec.Meta
	meta.HolderPID = os.Getpid()
	meta.HolderStartTicks, _ = processStartTicks(meta.HolderPID)
	meta.ChildPID = cmd.Process.Pid
	meta.ChildStartTicks, _ = processStartTicks(meta.ChildPID)
	meta.StartedAt = time.Now().Unix()
	if spec.MetaPath != "" {
		if err := writeMetaAtomic(spec.MetaPath, meta); err != nil {
			_ = ln.Close()
			_ = os.Remove(spec.SockPath)
			_ = sandbox.SignalGroup(cmd.Process.Pid, syscall.SIGKILL)
			_ = tty.Close()
			_ = cmd.Wait()
			return fail(fmt.Errorf("write meta: %w", err))
		}
	}

	h := &holder{
		spec:             spec,
		tty:              tty,
		holderStartTicks: meta.HolderStartTicks,
		childPID:         cmd.Process.Pid,
		childStartTicks:  meta.ChildStartTicks,
		childDone:        make(chan struct{}),
		readDone:         make(chan struct{}),
		cleaned:          make(chan struct{}),
		ln:               ln,
		buf:              newRingBuffer(replayBufferSize),
		cols:             cols,
		rows:             rows,
	}

	go func() {
		_ = cmd.Wait()
		close(h.childDone)
	}()
	go h.ptyReadLoop()
	go h.acceptLoop()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigCh)
	go func() {
		select {
		case <-sigCh:
			h.endChild(5 * time.Second)
		case <-h.childDone:
		}
	}()

	<-h.childDone
	// Give the PTY reader a brief window to drain any final bytes before
	// closing the master fd (in case a background grandchild still holds the
	// slave fd open).
	select {
	case <-h.readDone:
	case <-time.After(200 * time.Millisecond):
		_ = h.tty.Close()
		<-h.readDone
	}

	_ = h.ln.Close()
	removeOwnSocket(spec.SockPath, sockInfo)
	if spec.MetaPath != "" {
		removeOwnMeta(spec.MetaPath, os.Getpid(), meta.HolderStartTicks)
	}
	close(h.cleaned)

	h.mu.Lock()
	h.exited = true
	code := cmd.ProcessState.ExitCode()
	h.exitPayload = []byte(strconv.Itoa(code))
	conn := h.conn
	h.conn = nil
	attached := h.everAttached
	output := h.buf.Snapshot()
	h.mu.Unlock()

	if conn != nil {
		_ = conn.SetWriteDeadline(time.Now().Add(holderWriteTimeout))
		_ = writeFrame(conn, frameExited, h.exitPayload)
		_ = conn.Close()
	}
	if !attached && spec.ErrPath != "" {
		program := spec.Program
		if program == "" && len(spec.Argv) > 0 {
			program = spec.Argv[0]
		}
		msg := formatHolderFailure(program, code, output, spec.Env)
		_ = os.WriteFile(spec.ErrPath, []byte(msg), 0o600)
	}
	return nil
}

func (h *holder) ptyReadLoop() {
	defer close(h.readDone)
	buf := make([]byte, 4096)
	for {
		n, err := h.tty.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			h.mu.Lock()
			h.buf.Write(chunk)
			if h.conn != nil {
				_ = h.conn.SetWriteDeadline(time.Now().Add(holderWriteTimeout))
				if werr := writeFrame(h.conn, frameOutput, chunk); werr != nil {
					_ = h.conn.Close()
					h.conn = nil
				}
			}
			h.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (h *holder) acceptLoop() {
	for {
		conn, err := h.ln.Accept()
		if err != nil {
			return
		}
		h.attachConn(conn)
	}
}

func (h *holder) attachConn(conn net.Conn) {
	h.mu.Lock()
	if h.exited {
		h.mu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(holderWriteTimeout))
		_ = writeFrame(conn, frameExited, h.exitPayload)
		_ = conn.Close()
		return
	}
	if h.conn != nil {
		_ = h.conn.Close()
	}
	h.conn = conn
	hello, _ := json.Marshal(Hello{
		HolderPID:        os.Getpid(),
		HolderStartTicks: h.holderStartTicks,
		ChildPID:         h.childPID,
		ChildStartTicks:  h.childStartTicks,
		Cols:             h.cols,
		Rows:             h.rows,
	})
	replay := h.buf.Snapshot()
	_ = conn.SetWriteDeadline(time.Now().Add(holderWriteTimeout))
	if err := writeFrame(conn, frameHello, hello); err != nil {
		_ = conn.Close()
		h.conn = nil
		h.mu.Unlock()
		return
	}
	if err := writeFrame(conn, frameReplay, replay); err != nil {
		_ = conn.Close()
		h.conn = nil
		h.mu.Unlock()
		return
	}
	h.everAttached = true
	h.mu.Unlock()

	go h.handleConn(conn)
}

func (h *holder) handleConn(conn net.Conn) {
	defer func() {
		h.mu.Lock()
		if h.conn == conn {
			h.conn = nil
		}
		h.mu.Unlock()
		_ = conn.Close()
	}()
	for {
		typ, payload, err := readFrame(conn)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				return
			}
			return
		}
		switch typ {
		case frameInput:
			if len(payload) > 0 {
				_, _ = h.tty.Write(payload)
			}
		case frameResize:
			if len(payload) == 4 {
				cols := binary.BigEndian.Uint16(payload[0:2])
				rows := binary.BigEndian.Uint16(payload[2:4])
				if cols > 0 && rows > 0 {
					h.mu.Lock()
					h.cols = cols
					h.rows = rows
					h.mu.Unlock()
					_ = pty.Setsize(h.tty, &pty.Winsize{Cols: cols, Rows: rows})
				}
			}
		case frameEnd:
			grace := 5 * time.Second
			if len(payload) == 4 {
				if ms := binary.BigEndian.Uint32(payload); ms > 0 {
					grace = time.Duration(ms) * time.Millisecond
				}
			}
			h.endChild(grace)
			// Wait for Run to remove the socket/meta files and send frameExited
			// before closing conn, so Client.End observes a fully cleaned state.
			<-h.cleaned
			return
		}
	}
}

func (h *holder) endChild(grace time.Duration) {
	h.endOnce.Do(func() {
		_ = sandbox.SignalGroup(h.childPID, syscall.SIGHUP)
		_ = h.tty.Close()
		if grace <= 0 {
			grace = 5 * time.Second
		}
		t := time.NewTimer(grace)
		defer t.Stop()
		select {
		case <-h.childDone:
			return
		case <-t.C:
		}
		_ = sandbox.SignalGroup(h.childPID, syscall.SIGKILL)
		select {
		case <-h.childDone:
		case <-time.After(2 * time.Second):
		}
	})
}

func writeMetaAtomic(path string, meta Meta) error {
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".meta-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, path)
}

func removeOwnSocket(path string, expected os.FileInfo) {
	if expected == nil {
		return
	}
	cur, err := os.Stat(path)
	if err == nil && os.SameFile(expected, cur) {
		_ = os.Remove(path)
	}
}

func removeOwnMeta(path string, holderPID int, holderStartTicks uint64) {
	meta, ok := ReadMeta(path)
	if !ok || meta.HolderPID != holderPID {
		return
	}
	if holderStartTicks > 0 && meta.HolderStartTicks > 0 && meta.HolderStartTicks != holderStartTicks {
		return
	}
	_ = os.Remove(path)
}
