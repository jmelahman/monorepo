//go:build linux

package sandbox

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// waitExited blocks until cmd's process has exited, without reaping it.
func waitExited(cmd *exec.Cmd) {
	pid := cmd.Process.Pid
	var info unix.Siginfo
	for errors.Is(unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil), unix.EINTR) {
	}
}

// hangUp hangs up the terminal session that pid leads.
//
// bwrap itself must be spared: it dies of SIGHUP, and --die-with-parent then
// kills the sandbox before the program in it can react. Only the programs in
// the sandbox are signalled. Until there is one, nothing needs time to exit.
func hangUp(pid int) {
	if !isBwrap(pid) {
		_ = SignalGroup(pid, syscall.SIGHUP)
		return
	}
	var programs []int
	for _, m := range sandboxed(pid) {
		if m.session == pid && !m.init {
			programs = append(programs, m.pid)
		}
	}
	if len(programs) == 0 {
		_ = killSession(pid)
		return
	}
	for _, p := range programs {
		_ = syscall.Kill(p, syscall.SIGHUP)
		// A stopped job handles the hangup only once it runs again.
		_ = syscall.Kill(p, syscall.SIGCONT)
	}
}

// killSession kills the sandbox that pid leads, or pid's process group if it
// is not bwrap.
//
// bwrap's group can hold a host helper that has to clean up after the sandbox,
// so only bwrap and the namespace are killed.
func killSession(pid int) error {
	if !isBwrap(pid) {
		return SignalGroup(pid, syscall.SIGKILL)
	}
	// bwrap first: a pid 1 it forks meanwhile is killed once it has exited.
	err := syscall.Kill(pid, syscall.SIGKILL)
	killSandboxInits(pid)
	return err
}

// killSandboxInits kills the pid 1 of each namespace in the process group that
// leader leads, and so everything in those namespaces.
func killSandboxInits(leader int) {
	for _, m := range sandboxed(leader) {
		if m.group == leader && m.init {
			_ = syscall.Kill(m.pid, syscall.SIGKILL)
		}
	}
}

func isBwrap(pid int) bool {
	comm, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm")
	return err == nil && string(bytes.TrimSpace(comm)) == "bwrap"
}

type member struct {
	pid, group, session int
	init                bool // pid 1 of its namespace
}

// sandboxed lists the processes of leader's group or session that are in a
// pid namespace below leader's.
func sandboxed(leader int) []member {
	depth := len(nsPids(leader))
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	var members []member
	for _, path := range stats {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		// pid (comm) state ppid pgrp session; comm may hold spaces and ")".
		pidField, _, _ := strings.Cut(string(data), " ")
		fields := strings.Fields(string(data[bytes.LastIndexByte(data, ')')+1:]))
		if len(fields) < 4 {
			continue
		}
		var m member
		m.pid, _ = strconv.Atoi(pidField)
		m.group, _ = strconv.Atoi(fields[2])
		m.session, _ = strconv.Atoi(fields[3])
		if m.pid <= 0 || (m.group != leader && m.session != leader) {
			continue
		}
		if ids := nsPids(m.pid); len(ids) > depth {
			m.init = ids[len(ids)-1] == "1"
			members = append(members, m)
		}
	}
	return members
}

// nsPids returns pid's ids in each namespace it is in, outermost first. A
// zombie keeps them.
func nsPids(pid int) []string {
	status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return nil
	}
	_, rest, _ := strings.Cut(string(status), "\nNSpid:")
	line, _, _ := strings.Cut(rest, "\n")
	return strings.Fields(line)
}
