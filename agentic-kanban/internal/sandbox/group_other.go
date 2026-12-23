//go:build !unix

package sandbox

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// Sessions only run on Linux (bubblewrap); elsewhere this package just has
// to build for the CLI.

func newGroup(*exec.Cmd) {}

// SignalGroup kills the process pid: there are no process groups to signal.
func SignalGroup(pid int, _ syscall.Signal) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Kill()
}

// PauseGroup is unsupported without process groups.
func PauseGroup(int, bool) error { return errors.ErrUnsupported }
