//go:build unix

package sandbox

import (
	"os/exec"
	"syscall"
)

// newGroup makes cmd lead its own process group, so the whole tree it
// starts can be signalled at once.
func newGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// SignalGroup sends sig to the process group led by pid.
func SignalGroup(pid int, sig syscall.Signal) error { return syscall.Kill(-pid, sig) }

// PauseGroup stops or continues the process group pid leads.
func PauseGroup(pid int, pause bool) error {
	if pause {
		return SignalGroup(pid, syscall.SIGSTOP)
	}
	return SignalGroup(pid, syscall.SIGCONT)
}
