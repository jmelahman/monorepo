package testenv

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// ShellQuote wraps s in POSIX single quotes so it is safe to embed in sh scripts.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// WaitForFileShell returns a POSIX shell loop that polls until path exists or
// its parent directory is removed, so a fake script exits on its own even if
// t.TempDir deletes the directory before the script notices a release file.
func WaitForFileShell(path string) string {
	dir := ShellQuote(filepath.Dir(filepath.Clean(path)))
	if !filepath.IsAbs(path) {
		dir = `"$PWD"`
	}
	return fmt.Sprintf("while [ -d %s ] && [ ! -e %s ]; do sleep 0.05; done", dir, ShellQuote(path))
}

// RecordPIDShell returns a POSIX shell line that appends the current shell's
// PID to pidFile so test cleanup can wait for or kill only processes it started.
func RecordPIDShell(pidFile string) string {
	return `printf '%s\n' "$$" >> ` + ShellQuote(pidFile)
}

// PIDAlive reports whether pid exists and is not a zombie.
func PIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil {
		return false
	}
	if stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		if idx := bytes.LastIndexByte(stat, ')'); idx >= 0 && idx+2 < len(stat) && stat[idx+2] == 'Z' {
			return false
		}
	}
	return true
}

// WaitPIDGone polls until pid is no longer alive (treating zombies as gone) or
// timeout elapses, returning true if it exited.
func WaitPIDGone(pid int, timeout time.Duration) bool {
	if !PIDAlive(pid) {
		return true
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		if !PIDAlive(pid) {
			return true
		}
	}
	return !PIDAlive(pid)
}

// StopPID waits up to grace for pid to exit, then SIGKILLs it (and its process
// group when pid is a group leader other than the caller's own group) and waits
// briefly for it to disappear. It only signals the given PID.
func StopPID(pid int, grace time.Duration) bool {
	if grace > 0 && WaitPIDGone(pid, grace) {
		return true
	}
	if !PIDAlive(pid) {
		return true
	}
	if pgid, err := syscall.Getpgid(pid); err == nil && pgid == pid && pid != syscall.Getpgrp() {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	return WaitPIDGone(pid, 2*time.Second)
}

// StopPIDsFromFile reads PIDs recorded one per line in pidFile and stops each
// with StopPID, reporting an error if any process is still alive afterwards.
func StopPIDsFromFile(t testing.TB, pidFile string, grace time.Duration) {
	t.Helper()
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return
	}
	for field := range strings.FieldsSeq(string(data)) {
		pid, err := strconv.Atoi(field)
		if err != nil || pid <= 0 {
			continue
		}
		if !StopPID(pid, grace) {
			t.Errorf("process pid %d from %s still alive after cleanup", pid, pidFile)
		}
	}
}
