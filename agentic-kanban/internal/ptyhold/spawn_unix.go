//go:build unix

package ptyhold

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func detachCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func systemdScopeAvailable() bool {
	if os.Getenv("KANBAN_NO_SYSTEMD_SCOPE") == "1" {
		return false
	}
	if _, err := exec.LookPath("systemd-run"); err != nil {
		return false
	}
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		return true
	}
	if xdg := os.Getenv("XDG_RUNTIME_DIR"); xdg != "" {
		if _, err := os.Stat(filepath.Join(xdg, "bus")); err == nil {
			return true
		}
	}
	return false
}

func signalPID(pid int, sig syscall.Signal) error {
	if pid <= 0 {
		return nil
	}
	return syscall.Kill(pid, sig)
}

func processStat(pid int) (state byte, ppid int, startTicks uint64, ok bool) {
	if pid <= 0 {
		return 0, 0, 0, false
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, 0, 0, false
	}
	idx := bytes.LastIndexByte(stat, ')')
	if idx < 0 || idx+1 >= len(stat) {
		return 0, 0, 0, false
	}
	fields := strings.Fields(string(stat[idx+1:]))
	if len(fields) < 20 || len(fields[0]) == 0 {
		return 0, 0, 0, false
	}
	ppid, err = strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0, 0, false
	}
	startTicks, err = strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, 0, 0, false
	}
	return fields[0][0], ppid, startTicks, true
}

func processStartTicks(pid int) (uint64, bool) {
	state, _, ticks, ok := processStat(pid)
	if !ok || state == 'Z' {
		return 0, false
	}
	return ticks, true
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}
	// Treat Linux zombies as dead: kill(pid, 0) succeeds until reaped.
	if state, _, _, ok := processStat(pid); ok && state == 'Z' {
		return false
	}
	return true
}

func processCmdlineArgs(pid int) []string {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil || len(raw) == 0 {
		return nil
	}
	parts := bytes.Split(bytes.TrimRight(raw, "\x00"), []byte{0})
	args := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) > 0 {
			args = append(args, string(p))
		}
	}
	return args
}

func processCgroupContains(pid int, substr string) bool {
	if substr == "" {
		return false
	}
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return false
	}
	return strings.Contains(string(raw), substr)
}

func processEnvHas(pid int, entry string) bool {
	if entry == "" {
		return false
	}
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	if err != nil {
		return false
	}
	for kv := range bytes.SplitSeq(raw, []byte{0}) {
		if string(kv) == entry {
			return true
		}
	}
	return false
}

// isVerifiedHolder reports whether pid is alive and really is the holder
// described by meta (never trusting a bare PID from metadata alone).
// When HolderStartTicks is recorded, the kernel start time must match; for
// older metadata without it, fall back to verifying its scope unit or that its
// command line invokes a pty-hold helper with a --spec path under dir.
func isVerifiedHolder(pid int, meta Meta, dir string) bool {
	if pid <= 0 || !processAlive(pid) {
		return false
	}
	if meta.HolderStartTicks > 0 {
		ticks, ok := processStartTicks(pid)
		return ok && ticks == meta.HolderStartTicks
	}
	if meta.ScopeUnit != "" && processCgroupContains(pid, meta.ScopeUnit) {
		return true
	}
	args := processCmdlineArgs(pid)
	if len(args) == 0 {
		return false
	}
	var specArg string
	hasPtyHold := false
	for i, arg := range args {
		if arg == "_pty-hold" || arg == "--pty-hold" {
			hasPtyHold = true
		}
		if arg == "--spec" && i+1 < len(args) {
			specArg = args[i+1]
		} else if after, ok := strings.CutPrefix(arg, "--spec="); ok {
			specArg = after
		}
	}
	if specArg == "" {
		return false
	}
	if dir != "" {
		return filepath.Clean(filepath.Dir(specArg)) == filepath.Clean(dir)
	}
	return hasPtyHold && strings.HasPrefix(filepath.Base(specArg), ".launch-")
}

// isVerifiedChild reports whether childPID is alive and really is the child
// described by meta. When ChildStartTicks is recorded, the kernel start time
// must match; for older metadata without it, accept only a direct child of a
// verified holder or a process whose environ carries meta.Marker.
func isVerifiedChild(childPID, holderPID int, meta Meta, dir string) bool {
	if childPID <= 0 || !processAlive(childPID) {
		return false
	}
	if meta.ChildStartTicks > 0 {
		ticks, ok := processStartTicks(childPID)
		return ok && ticks == meta.ChildStartTicks
	}
	if meta.Marker != "" && processEnvHas(childPID, "KANBAN_PTY_ID="+meta.Marker) {
		return true
	}
	if holderPID > 0 && isVerifiedHolder(holderPID, meta, dir) {
		if state, ppid, _, ok := processStat(childPID); ok && state != 'Z' && ppid == holderPID {
			return true
		}
	}
	return false
}

func endSessionScopes(ctx context.Context, sessionID int64, grace time.Duration) []string {
	if !systemdScopeAvailable() || sessionID <= 0 {
		return nil
	}
	listCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	pattern := fmt.Sprintf("kanban-pty-%d-*.scope", sessionID)
	out, err := exec.CommandContext(
		listCtx,
		"systemctl", "--user", "list-units",
		"--type=scope", "--plain", "--no-legend", "--no-pager",
		"--state=active,activating,deactivating",
		"--", pattern,
	).Output()
	if err != nil {
		return nil
	}
	units := parseSessionScopeUnits(string(out), sessionID)
	var stopped []string
	for _, unit := range units {
		stopCtx, stopCancel := context.WithTimeout(ctx, grace+2*time.Second)
		if err := exec.CommandContext(stopCtx, "systemctl", "--user", "stop", "--", unit).Run(); err == nil {
			stopped = append(stopped, unit)
		}
		stopCancel()
	}
	return stopped
}

func parseSessionScopeUnits(output string, sessionID int64) []string {
	prefix := fmt.Sprintf("kanban-pty-%d-", sessionID)
	var units []string
	for line := range strings.SplitSeq(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		unit := fields[0]
		if strings.HasPrefix(unit, prefix) && strings.HasSuffix(unit, ".scope") {
			units = append(units, unit)
		}
	}
	return units
}
