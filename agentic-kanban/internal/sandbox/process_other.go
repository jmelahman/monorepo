//go:build unix && !linux

package sandbox

import (
	"os/exec"
	"syscall"
)

// waitExited reaps cmd: without waitid, the group is killed after reaping.
func waitExited(cmd *exec.Cmd) { _ = cmd.Wait() }

func hangUp(pid int) { _ = SignalGroup(pid, syscall.SIGHUP) }

func killSession(pid int) error { return SignalGroup(pid, syscall.SIGKILL) }

func killSandboxInits(int) {}
