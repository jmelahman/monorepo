//go:build !unix

package ptyhold

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

func detachCmd(*exec.Cmd) {}

func systemdScopeAvailable() bool { return false }

func signalPID(int, syscall.Signal) error { return nil }

func processStartTicks(int) (uint64, bool) { return 0, false }

func processAlive(int) bool { return false }

func isVerifiedHolder(int, Meta, string) bool { return false }

func isVerifiedChild(int, int, Meta, string) bool { return false }

func endSessionScopes(context.Context, int64, time.Duration) []string { return nil }
