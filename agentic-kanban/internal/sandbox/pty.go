package sandbox

import (
	"context"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/creack/pty"
)

// PTY is a process running in the sandbox on a pseudo-terminal. The process
// leads its own session, with the terminal as its controlling terminal.
type PTY struct {
	cmd  *exec.Cmd
	tty  *os.File
	proc *Process

	closeOnce sync.Once
}

// closeGrace is how long a process hung up by Close has to exit.
const closeGrace = 5 * time.Second

// killWait bounds how long End waits for a killed process to be reaped.
const killWait = 2 * time.Second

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
	return &PTY{cmd: cmd, tty: tty, proc: WatchProcess(cmd)}, nil
}

// Read reads the terminal's output. It returns an error once the process has
// exited and its output is drained, or the terminal is closed. Keep reading
// after Close, so a process writing its last output is not blocked.
func (p *PTY) Read(b []byte) (int, error) { return p.tty.Read(b) }

// Write sends input to the terminal.
func (p *PTY) Write(b []byte) (int, error) { return p.tty.Write(b) }

// Resize sets the terminal size.
func (p *PTY) Resize(cols, rows uint) error {
	return pty.Setsize(p.tty, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

// Done is closed when the process has exited.
func (p *PTY) Done() <-chan struct{} { return p.proc.Done() }

// ExitCode waits briefly for the process to finish and reports its exit code,
// -1 when a signal killed it. ok is false while it is still running.
func (p *PTY) ExitCode() (code int, ok bool) {
	select {
	case <-p.proc.Done():
		return p.cmd.ProcessState.ExitCode(), true
	case <-time.After(exitCodeWait):
		return 0, false
	}
}

// Pid is the process's pid, which is also its process group and session id.
func (p *PTY) Pid() int { return p.cmd.Process.Pid }

// Close hangs up the terminal, as closing a terminal window would: the
// processes on it get SIGHUP, and are killed if they stay. It does not wait
// for them to go; End does.
func (p *PTY) Close() { p.hangUp(closeGrace) }

// hangUp asks the process to exit, and kills it if it has not after grace. The
// terminal closes only then: see Process.HangUp. Only the first call counts.
func (p *PTY) hangUp(grace time.Duration) {
	p.closeOnce.Do(func() {
		p.proc.HangUp()
		go func() {
			select {
			case <-p.proc.Done():
			case <-time.After(grace):
				_ = p.proc.Kill()
				<-p.proc.Done()
			}
			_ = p.tty.Close()
		}()
	})
}

// End hangs up the terminal and waits up to grace for the process to exit,
// then kills it. Either way, nothing is left in its sandbox.
func (p *PTY) End(ctx context.Context, grace time.Duration) error {
	p.hangUp(grace)
	t := time.NewTimer(grace)
	defer t.Stop()
	select {
	case <-p.proc.Done():
		return nil
	case <-t.C:
	case <-ctx.Done():
	}
	if err := p.proc.Kill(); err != nil {
		return err
	}
	select {
	case <-p.proc.Done():
	case <-time.After(killWait):
	}
	return nil
}
