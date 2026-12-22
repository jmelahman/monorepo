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

// exitCodeWait bounds how long ExitCode waits: a terminal can close a moment
// before its process is reaped.
const exitCodeWait = 2 * time.Second

// ptyDefaults are the terminal capabilities advertised to processes started on
// a PTY when the sandbox spec does not set them. kanban.service runs under
// systemd without TERM or COLORTERM, so inheriting os.Environ() alone leaves
// agent TUIs monochrome.
var ptyDefaults = [][2]string{
	{"TERM", "xterm-256color"},
	{"COLORTERM", "truecolor"},
}

// PTYCommand returns the argv, working directory and merged environment for
// starting argv in the sandbox on a pseudo-terminal. Used by StartPTY and by
// out-of-process PTY holders so both launch identical processes.
func (s *Sandbox) PTYCommand(argv []string, dir string, extraEnv []string) (cmdArgv []string, cmdDir string, cmdEnv []string, err error) {
	env := make([]string, 0, len(ptyDefaults)+len(extraEnv))
	for _, kv := range ptyDefaults {
		if _, set := s.Spec.Env[kv[0]]; !set {
			env = append(env, kv[0]+"="+kv[1])
		}
	}
	env = append(env, extraEnv...)
	cmdArgv, err = s.Args(argv, dir)
	if err != nil {
		return nil, "", nil, err
	}
	if s.Spec.Direct {
		cmdDir = dir
		if cmdDir == "" {
			cmdDir = s.Spec.Dir
		}
	}
	cmdEnv = s.processEnv(env)
	if err := s.CheckProgram(argv, cmdEnv, dir); err != nil {
		return nil, "", nil, err
	}
	return cmdArgv, cmdDir, cmdEnv, nil
}

// StartPTY starts argv in the sandbox on a new pseudo-terminal.
func (s *Sandbox) StartPTY(argv []string, dir string, extraEnv []string) (*PTY, error) {
	cmdArgv, cmdDir, cmdEnv, err := s.PTYCommand(argv, dir, extraEnv)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(cmdArgv[0], cmdArgv[1:]...)
	cmd.Dir = cmdDir
	cmd.Env = cmdEnv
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

// ExitCode waits briefly for the process to finish and reports its exit code,
// -1 when a signal killed it. ok is false while it is still running.
func (p *PTY) ExitCode() (code int, ok bool) {
	select {
	case <-p.done:
		return p.cmd.ProcessState.ExitCode(), true
	case <-time.After(exitCodeWait):
		return 0, false
	}
}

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
