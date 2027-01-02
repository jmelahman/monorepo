//go:build unix

package sandbox

import (
	"errors"
	"os/exec"
	"sync"
	"syscall"
)

// Process is a program leading a terminal's session: bwrap, or the command
// itself in a Direct sandbox. No sandbox it started outlives it.
//
// That rule is what ends a sandbox hung up while bwrap is still starting:
// bwrap dies of the SIGHUP, but the pid 1 of its namespace ignores it and may
// not have set --die-with-parent yet. It is still in bwrap's group, and
// killing it ends the namespace.
type Process struct {
	cmd  *exec.Cmd
	done chan struct{}

	mu     sync.Mutex // held to signal, so the pid is still the program's
	reaped bool
}

// WatchProcess takes over waiting for cmd, which must be started and lead its
// own session.
func WatchProcess(cmd *exec.Cmd) *Process {
	p := &Process{cmd: cmd, done: make(chan struct{})}
	go func() {
		// Before reaping, while the pid cannot name another group.
		waitExited(cmd)
		p.mu.Lock()
		killSandboxInits(cmd.Process.Pid)
		_ = cmd.Wait()
		p.reaped = true
		p.mu.Unlock()
		close(p.done)
	}()
	return p
}

// Done is closed once the program has exited and its sandbox has been killed.
func (p *Process) Done() <-chan struct{} { return p.done }

// HangUp asks the program to exit. Keep its terminal open until Done: closing
// it makes the kernel hang up bwrap, which kills the sandbox at once.
func (p *Process) HangUp() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.reaped {
		hangUp(p.cmd.Process.Pid)
	}
}

// Kill kills the program, and with it the sandbox.
func (p *Process) Kill() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.reaped {
		return nil
	}
	err := killSession(p.cmd.Process.Pid)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
