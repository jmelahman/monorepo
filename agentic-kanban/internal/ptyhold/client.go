package ptyhold

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jmelahman/kanban/internal/sandbox"
)

const (
	startWaitTimeout = 5 * time.Second
	dialTimeout      = 2 * time.Second
)

// ErrDisconnected is returned by Client.Read when the connection to a holder
// closes without the holder reporting that its child exited.
// See REGRESSIONS.md: "A dropped holder connection must not orphan a worker or start a second one".
var ErrDisconnected = errors.New("pty holder connection dropped")

// ErrAlreadyRunning is returned by Start when a live holder already owns the
// session's socket or metadata file.
var ErrAlreadyRunning = errors.New("pty holder already running")

// ExitedError is returned by Dial when the holder reports that its child has
// already exited.
type ExitedError struct {
	Code    int
	HasCode bool
}

func (e *ExitedError) Error() string {
	if e.HasCode {
		return fmt.Sprintf("pty holder child exited with code %d", e.Code)
	}
	return "pty holder child exited"
}

// IsNotRunningError reports whether err from Dial proves no live holder is
// listening on the socket.
func IsNotRunningError(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED)
}

// HolderAlive reports whether meta's holder process is alive and verified to
// be this session's holder under dir (never trusting a bare PID from metadata).
func HolderAlive(dir string, meta Meta) bool {
	return isVerifiedHolder(meta.HolderPID, meta, dir)
}

// HolderAlive reports whether this client's holder process is still alive and
// verified to be the same holder (by start ticks or legacy cmdline/scope).
func (c *Client) HolderAlive() bool {
	return isVerifiedHolder(c.holderPID, c.meta, filepath.Dir(c.sockPath))
}

// ReadMeta reads and parses a holder metadata file.
func ReadMeta(path string) (Meta, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Meta{}, false
	}
	var m Meta
	if err := json.Unmarshal(raw, &m); err != nil || m.Kind == "" {
		return Meta{}, false
	}
	return m, true
}

// StartOptions configures launching a new PTY holder process.
type StartOptions struct {
	Argv []string
	// Program names the program Argv launches, for startup errors. Empty
	// means Argv[0].
	Program   string
	Dir       string
	Env       []string
	Cols      uint16
	Rows      uint16
	Meta      Meta
	NoSystemd bool
	// HolderCmd overrides how the holder binary is invoked (default:
	// [resolveExecutable(), "_pty-hold"]). Tests use this to invoke their own
	// test binary as a holder helper.
	HolderCmd []string
}

// Client is the server's connection to a running PTY holder process. It
// implements io.ReadWriter, Resize, Close (detach without killing the child),
// and End (explicitly stop the child and holder).
type Client struct {
	conn      net.Conn
	sockPath  string
	metaPath  string
	meta      Meta
	holderPID int
	childPID  int
	cols      uint16
	rows      uint16

	writeMu   sync.Mutex
	closeOnce sync.Once
	closed    atomic.Bool
	exited    atomic.Bool
	pending   []byte
	// exitCode is set by Read when the holder reports the child's exit;
	// holders started by an older server report none.
	exitCode *int
}

// SocketPath returns the Unix socket path for a session PTY holder.
func SocketPath(dir string, sessionID int64, kind string) string {
	return filepath.Join(dir, fmt.Sprintf("%d-%s.sock", sessionID, kind))
}

// MetaPath returns the metadata file path for a session PTY holder.
func MetaPath(dir string, sessionID int64, kind string) string {
	return filepath.Join(dir, fmt.Sprintf("%d-%s.json", sessionID, kind))
}

// ResolveExecutable returns the path to the current binary, stripping Linux's
// " (deleted)" suffix when the binary on disk has been replaced by an atomic
// rename during a deploy.
func ResolveExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if trimmed, ok := strings.CutSuffix(exe, " (deleted)"); ok {
		if _, err := os.Stat(trimmed); err == nil {
			return trimmed, nil
		}
	}
	return exe, nil
}

// Start launches a new detached PTY holder process in dir and connects to it,
// returning the connected Client and any initial replay bytes.
func Start(dir string, opts StartOptions) (*Client, []byte, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("create pty dir: %w", err)
	}
	sockPath := SocketPath(dir, opts.Meta.SessionID, opts.Meta.Kind)
	metaPath := MetaPath(dir, opts.Meta.SessionID, opts.Meta.Kind)
	if existing, alive := holderProcessAlive(dir, sockPath, metaPath); alive {
		return nil, nil, fmt.Errorf("%w: session %d %s (holder pid %d, child pid %d)", ErrAlreadyRunning, opts.Meta.SessionID, opts.Meta.Kind, existing.HolderPID, existing.ChildPID)
	}
	if _, err := os.Stat(sockPath); err == nil {
		existing, _, dialErr := Dial(context.Background(), sockPath, metaPath, opts.Meta)
		if dialErr == nil {
			existing.Close()
			return nil, nil, fmt.Errorf("%w: session %d %s (holder pid %d, child pid %d)", ErrAlreadyRunning, opts.Meta.SessionID, opts.Meta.Kind, existing.holderPID, existing.childPID)
		}
		var ex *ExitedError
		if !IsNotRunningError(dialErr) && !errors.As(dialErr, &ex) {
			return nil, nil, fmt.Errorf("%w: session %d %s socket %s exists and could not be checked: %w", ErrAlreadyRunning, opts.Meta.SessionID, opts.Meta.Kind, sockPath, dialErr)
		}
	}
	_ = os.Remove(sockPath)
	_ = os.Remove(metaPath)

	holderCmd := opts.HolderCmd
	if len(holderCmd) == 0 {
		exe, err := ResolveExecutable()
		if err != nil {
			return nil, nil, fmt.Errorf("resolve executable: %w", err)
		}
		holderCmd = []string{exe, "_pty-hold"}
	}

	useSystemd := !opts.NoSystemd && systemdScopeAvailable()
	if useSystemd {
		unit := fmt.Sprintf("kanban-pty-%d-%s-%s", opts.Meta.SessionID, opts.Meta.Kind, strings.ToLower(rand.Text()[:8]))
		client, replay, fellBack, err := spawnAndDial(dir, sockPath, metaPath, holderCmd, opts, unit)
		if err == nil {
			return client, replay, nil
		}
		if !fellBack {
			return nil, nil, err
		}
		log.Printf("ptyhold: systemd-run scope unavailable (%v); launching detached holder directly", err)
	}

	client, replay, _, err := spawnAndDial(dir, sockPath, metaPath, holderCmd, opts, "")
	return client, replay, err
}

func spawnAndDial(dir, sockPath, metaPath string, holderCmd []string, opts StartOptions, scopeUnit string) (*Client, []byte, bool, error) {
	specFile, err := os.CreateTemp(dir, ".launch-*.json")
	if err != nil {
		return nil, nil, false, fmt.Errorf("create launch spec: %w", err)
	}
	specPath := specFile.Name()
	errPath := specPath + ".err"
	defer os.Remove(specPath)
	defer os.Remove(errPath)

	meta := opts.Meta
	meta.ScopeUnit = scopeUnit
	program := opts.Program
	if program == "" && len(opts.Argv) > 0 {
		program = opts.Argv[0]
	}
	spec := LaunchSpec{
		Argv:     opts.Argv,
		Program:  program,
		Dir:      opts.Dir,
		Env:      opts.Env,
		Cols:     opts.Cols,
		Rows:     opts.Rows,
		SockPath: sockPath,
		MetaPath: metaPath,
		ErrPath:  errPath,
		Meta:     meta,
	}
	data, err := json.Marshal(spec)
	if err != nil {
		_ = specFile.Close()
		return nil, nil, false, err
	}
	if err := specFile.Chmod(0o600); err != nil {
		_ = specFile.Close()
		return nil, nil, false, err
	}
	if _, err := specFile.Write(data); err != nil {
		_ = specFile.Close()
		return nil, nil, false, err
	}
	if err := specFile.Close(); err != nil {
		return nil, nil, false, err
	}

	argv := append(append([]string{}, holderCmd...), "--spec", specPath)
	var cmd *exec.Cmd
	if scopeUnit != "" {
		sdArgs := append([]string{"--user", "--scope", "--quiet", "--collect", "--unit=" + scopeUnit, "--"}, argv...)
		cmd = exec.Command("systemd-run", sdArgs...)
	} else {
		cmd = exec.Command(argv[0], argv[1:]...)
	}
	// Never attach pipes to a detached helper: leaving stdio nil connects it
	// to /dev/null so the holder cannot hang the server or receive SIGPIPE.
	// See REGRESSIONS.md: "Piping a daemonizing helper's stdio hangs cmd.Run()".
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	detachCmd(cmd)

	if err := cmd.Start(); err != nil {
		return nil, nil, scopeUnit != "", fmt.Errorf("spawn holder: %w", err)
	}
	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	deadline := time.Now().Add(startWaitTimeout)
	for {
		select {
		case werr := <-waitCh:
			if msg, rerr := os.ReadFile(errPath); rerr == nil && len(strings.TrimSpace(string(msg))) > 0 {
				return nil, nil, false, errors.New(strings.TrimSpace(string(msg)))
			}
			// If specPath still exists, the holder never even started (e.g.
			// systemd-run failed to talk to the user bus), so a direct launch
			// fallback is safe.
			_, statErr := os.Stat(specPath)
			canFallback := scopeUnit != "" && statErr == nil
			if werr == nil {
				return nil, nil, canFallback, fmt.Errorf("pty holder exited before listening while starting program %q", program)
			}
			return nil, nil, canFallback, fmt.Errorf("pty holder exited while starting program %q: %w", program, werr)
		default:
		}

		client, replay, err := Dial(context.Background(), sockPath, metaPath, meta)
		if err == nil {
			return client, replay, false, nil
		}
		if time.Now().After(deadline) {
			return nil, nil, false, fmt.Errorf("timed out waiting for pty holder starting program %q: %w", program, err)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

// Dial connects to an already-running PTY holder at sockPath and completes the
// handshake, returning the Client and the holder's buffered replay output.
func Dial(ctx context.Context, sockPath, metaPath string, meta Meta) (*Client, []byte, error) {
	d := net.Dialer{Timeout: dialTimeout}
	conn, err := d.DialContext(ctx, "unix", sockPath)
	if err != nil {
		return nil, nil, err
	}
	readDeadline := time.Now().Add(dialTimeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(readDeadline) {
		readDeadline = dl
	}
	_ = conn.SetReadDeadline(readDeadline)
	typ, payload, err := readFrame(conn)
	if err != nil {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("read hello: %w", err)
	}
	if typ == frameExited {
		_ = conn.Close()
		ex := &ExitedError{}
		if code, err := strconv.Atoi(string(payload)); err == nil {
			ex.Code = code
			ex.HasCode = true
		}
		return nil, nil, ex
	}
	if typ != frameHello {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("unexpected handshake frame %q", typ)
	}
	var hello Hello
	if err := json.Unmarshal(payload, &hello); err != nil {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("parse hello: %w", err)
	}
	typ, replay, err := readFrame(conn)
	if err != nil {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("read replay: %w", err)
	}
	if typ != frameReplay {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("unexpected replay frame %q", typ)
	}
	_ = conn.SetReadDeadline(time.Time{})

	meta.HolderPID = hello.HolderPID
	if hello.HolderStartTicks > 0 {
		meta.HolderStartTicks = hello.HolderStartTicks
	}
	meta.ChildPID = hello.ChildPID
	if hello.ChildStartTicks > 0 {
		meta.ChildStartTicks = hello.ChildStartTicks
	}
	return &Client{
		conn:      conn,
		sockPath:  sockPath,
		metaPath:  metaPath,
		meta:      meta,
		holderPID: hello.HolderPID,
		childPID:  hello.ChildPID,
		cols:      hello.Cols,
		rows:      hello.Rows,
	}, replay, nil
}

func holderProcessAlive(dir, sockPath, metaPath string) (Meta, bool) {
	if _, err := os.Stat(sockPath); err != nil {
		return Meta{}, false
	}
	meta, ok := ReadMeta(metaPath)
	if !ok || !isVerifiedHolder(meta.HolderPID, meta, dir) {
		return Meta{}, false
	}
	return meta, true
}

type metaEntry struct {
	path string
	meta Meta
}

func discoverEntries(dir string) []metaEntry {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []metaEntry
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		p := filepath.Join(dir, name)
		m, ok := ReadMeta(p)
		if !ok {
			continue
		}
		out = append(out, metaEntry{path: p, meta: m})
	}
	return out
}

// Discover reads all holder metadata files in dir. Invalid or unreadable files
// are skipped; callers should Dial each entry and call CleanupStale on entries
// whose holder is no longer reachable.
func Discover(dir string) []Meta {
	entries := discoverEntries(dir)
	if len(entries) == 0 {
		return nil
	}
	out := make([]Meta, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.meta)
	}
	return out
}

// EndSessionHolders ends any remaining live holders for sessionID discovered
// under dir, plus (when includeScopes is true) any matching transient systemd
// scopes (kanban-pty-<sessionID>-*.scope). It returns descriptions of the
// extra holders and scopes it handled.
func EndSessionHolders(ctx context.Context, dir string, sessionID int64, grace time.Duration, includeScopes bool) []string {
	if sessionID <= 0 {
		return nil
	}
	if grace <= 0 {
		grace = 5 * time.Second
	}
	var ended []string
	for _, e := range discoverEntries(dir) {
		if e.meta.SessionID != sessionID {
			continue
		}
		sockPath := SocketPath(dir, e.meta.SessionID, e.meta.Kind)
		metaPath := MetaPath(dir, e.meta.SessionID, e.meta.Kind)
		c := &Client{
			sockPath:  sockPath,
			metaPath:  metaPath,
			meta:      e.meta,
			holderPID: e.meta.HolderPID,
			childPID:  e.meta.ChildPID,
		}
		_ = c.End(ctx, grace)
		// If the holder PID is still alive and verified to be this session's
		// holder (for example, its socket was replaced by a second holder),
		// ask it to end cleanly and kill if it lingers. Never signal a PID
		// from metadata alone (PID reuse guard).
		if e.meta.HolderPID > 0 && isVerifiedHolder(e.meta.HolderPID, e.meta, dir) {
			_ = signalPID(e.meta.HolderPID, syscall.SIGTERM)
			deadline := time.Now().Add(grace)
			for time.Now().Before(deadline) && isVerifiedHolder(e.meta.HolderPID, e.meta, dir) {
				time.Sleep(25 * time.Millisecond)
			}
			if isVerifiedHolder(e.meta.HolderPID, e.meta, dir) {
				if isVerifiedChild(e.meta.ChildPID, e.meta.HolderPID, e.meta, dir) {
					_ = sandbox.SignalGroup(e.meta.ChildPID, syscall.SIGKILL)
				}
				_ = signalPID(e.meta.HolderPID, syscall.SIGKILL)
			}
		} else if isVerifiedChild(e.meta.ChildPID, e.meta.HolderPID, e.meta, dir) {
			_ = sandbox.SignalGroup(e.meta.ChildPID, syscall.SIGKILL)
		}
		_ = os.Remove(e.path)
		CleanupStale(dir, e.meta)
		ended = append(ended, fmt.Sprintf("%s pty holder (pid %d, holder pid %d)", e.meta.Kind, e.meta.ChildPID, e.meta.HolderPID))
	}
	if includeScopes {
		for _, unit := range endSessionScopes(ctx, sessionID, grace) {
			ended = append(ended, "scope "+unit)
		}
	}
	return ended
}

// CleanupStale removes the socket and metadata files for a dead holder.
func CleanupStale(dir string, meta Meta) {
	_ = os.Remove(SocketPath(dir, meta.SessionID, meta.Kind))
	_ = os.Remove(MetaPath(dir, meta.SessionID, meta.Kind))
}

// Read returns live output from the held PTY. It returns io.EOF once the child
// exits (after receiving frameExited), or wraps ErrDisconnected when the
// connection closes without the holder reporting an exit.
func (c *Client) Read(p []byte) (int, error) {
	if len(c.pending) > 0 {
		n := copy(p, c.pending)
		c.pending = c.pending[n:]
		return n, nil
	}
	for {
		typ, payload, err := readFrame(c.conn)
		if err != nil {
			if c.closed.Load() {
				return 0, err
			}
			return 0, fmt.Errorf("%w: %w", ErrDisconnected, err)
		}
		switch typ {
		case frameOutput:
			if len(payload) == 0 {
				continue
			}
			n := copy(p, payload)
			if n < len(payload) {
				c.pending = append(c.pending[:0], payload[n:]...)
			}
			return n, nil
		case frameExited:
			if code, err := strconv.Atoi(string(payload)); err == nil {
				c.exitCode = &code
			}
			c.exited.Store(true)
			return 0, io.EOF
		}
	}
}

// Exited reports whether the holder sent frameExited for its child.
func (c *Client) Exited() bool {
	return c.exited.Load()
}

// ExitCode reports the child's exit code, -1 when a signal killed it. ok is
// false until Read has returned io.EOF for an exit that carried one. Call it
// from the reading goroutine.
func (c *Client) ExitCode() (code int, ok bool) {
	if c.exitCode == nil {
		return 0, false
	}
	return *c.exitCode, true
}

// Write sends stdin bytes to the held PTY.
func (c *Client) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := writeFrame(c.conn, frameInput, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Resize updates the held PTY's window size.
func (c *Client) Resize(cols, rows uint) error {
	var payload [4]byte
	binary.BigEndian.PutUint16(payload[0:2], uint16(cols))
	binary.BigEndian.PutUint16(payload[2:4], uint16(rows))
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return writeFrame(c.conn, frameResize, payload[:])
}

// Close detaches from the holder without terminating the child process.
func (c *Client) Close() {
	c.closed.Store(true)
	c.closeOnce.Do(func() {
		if c.conn != nil {
			_ = c.conn.Close()
		}
	})
}

// SockPath returns the Unix socket path for this holder.
func (c *Client) SockPath() string { return c.sockPath }

// MetaPath returns the metadata file path for this holder.
func (c *Client) MetaPath() string { return c.metaPath }

// Pid returns the child process's PID (its process group and session id).
func (c *Client) Pid() int { return c.childPID }

// HolderPid returns the holder process's PID.
func (c *Client) HolderPid() int { return c.holderPID }

// Size returns the held PTY's current terminal size, as reported in the
// holder's hello frame.
func (c *Client) Size() (cols, rows uint) { return uint(c.cols), uint(c.rows) }

// Meta returns the holder's metadata.
func (c *Client) Meta() Meta { return c.meta }

// End instructs the holder to hang up the PTY, wait up to grace for the child
// to exit, and kill its process group if it lingers. Safe to call after Close.
func (c *Client) End(ctx context.Context, grace time.Duration) error {
	c.Close()
	if grace <= 0 {
		grace = 5 * time.Second
	}
	d := net.Dialer{Timeout: dialTimeout}
	conn, err := d.DialContext(ctx, "unix", c.sockPath)
	if err == nil {
		defer conn.Close()
		var payload [4]byte
		binary.BigEndian.PutUint32(payload[:], uint32(grace.Milliseconds()))
		_ = conn.SetWriteDeadline(time.Now().Add(dialTimeout))
		if werr := writeFrame(conn, frameEnd, payload[:]); werr == nil {
			// Drain frames until the holder closes the connection (after child exit)
			// or the grace period + buffer elapses.
			waitLimit := grace + 2*time.Second
			deadline := time.Now().Add(waitLimit)
			if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
				deadline = dl
			}
			_ = conn.SetReadDeadline(deadline)
			for {
				typ, _, rerr := readFrame(conn)
				if rerr != nil || typ == frameExited {
					return nil
				}
			}
		}
	}

	// Fallback if the holder is unreachable or timed out: only signal
	// processes verified to match this holder/child (never trust a bare PID
	// from metadata if it could have been reused).
	dir := filepath.Dir(c.sockPath)
	holderVerified := isVerifiedHolder(c.holderPID, c.meta, dir)
	if isVerifiedChild(c.childPID, c.holderPID, c.meta, dir) {
		err := sandbox.SignalGroup(c.childPID, syscall.SIGKILL)
		if err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
	}
	if holderVerified {
		_ = signalPID(c.holderPID, syscall.SIGKILL)
	}
	_ = os.Remove(c.sockPath)
	if c.metaPath != "" {
		_ = os.Remove(c.metaPath)
	}
	return nil
}
