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

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}
	// Treat Linux zombies as dead: kill(pid, 0) succeeds until reaped.
	if stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		if idx := bytes.LastIndexByte(stat, ')'); idx >= 0 && idx+2 < len(stat) && stat[idx+2] == 'Z' {
			return false
		}
	}
	return true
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
