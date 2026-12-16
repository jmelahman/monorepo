//go:build !unix

package ptyhold

import (
	"os/exec"
	"syscall"
)

func detachCmd(*exec.Cmd) {}

func systemdScopeAvailable() bool { return false }

func signalPID(int, syscall.Signal) error { return nil }
