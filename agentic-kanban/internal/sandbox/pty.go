package sandbox

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// PTY is a process running in the sandbox on a pseudo-terminal. The process
// leads its own session, with the terminal as its controlling terminal.
type PTY struct {
	cmd  *exec.Cmd
	tty  *os.File
	done chan struct{}

	closeOnce sync.Once
}

// StartPTY starts argv in the sandbox on a new pseudo-terminal.
func (s *Sandbox) StartPTY(argv []string, dir string, extraEnv []string) (*PTY, error) {
	cmd := s.Command(context.TODO(), argv, dir, extraEnv)
	// pty.Start makes the child a session leader with the terminal as its
	// controlling terminal, which implies its own process group.
	cmd.SysProcAttr = nil
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 120, Rows: 40})
	if err != nil {
		return nil, err
	}
	p := &PTY{cmd: cmd, tty: tty, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

// Read reads the terminal's output. It returns an error once the process has
// exited and its output is drained, or after Close.
func (p *PTY) Read(b []byte) (int, error) { return p.tty.Read(b) }

// Write sends input to the terminal.
func (p *PTY) Write(b []byte) (int, error) { return p.tty.Write(b) }

// Resize sets the terminal size.
func (p *PTY) Resize(cols, rows uint) error {
	return pty.Setsize(p.tty, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

// Done is closed when the process has exited.
func (p *PTY) Done() <-chan struct{} { return p.done }

// Pid is the process's pid, which is also its process group and session id.
func (p *PTY) Pid() int { return p.cmd.Process.Pid }

// Close hangs up the terminal, as closing a terminal window would: the
// kernel sends SIGHUP to its foreground job. It does not wait for the
// process to go; End does.
func (p *PTY) Close() {
	p.closeOnce.Do(func() {
		_ = SignalGroup(p.Pid(), syscall.SIGHUP)
		_ = p.tty.Close()
	})
}

// End hangs up the terminal and waits up to grace for the process to exit,
// then kills its process group.
func (p *PTY) End(ctx context.Context, grace time.Duration) error {
	p.Close()
	t := time.NewTimer(grace)
	defer t.Stop()
	select {
	case <-p.done:
		return nil
	case <-t.C:
	case <-ctx.Done():
	}
	err := SignalGroup(p.Pid(), syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
