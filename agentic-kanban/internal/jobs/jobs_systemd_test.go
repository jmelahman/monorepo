//go:build unix

package jobs

import (
	"os"
	"path/filepath"
	"testing"
)

// A user bus socket and the systemd tools don't make the user manager
// reachable: a session sandbox has no bus, or one that only reaches the
// keyring, so every call fails. Jobs
// must then run as children, not be recorded as units that never launched.
func TestUnreachableUserManagerRunsJobsAsChildren(t *testing.T) {
	for name, tc := range map[string]struct {
		script string
		units  bool
	}{
		"answers":     {"#!/bin/sh\nexit 0\n", true},
		"unreachable": {"#!/bin/sh\necho 'Failed to connect to user scope bus' >&2\nexit 1\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			for _, tool := range []string{"systemctl", "systemd-run"} {
				if err := os.WriteFile(filepath.Join(bin, tool), []byte(tc.script), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(bin, "bus"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("XDG_RUNTIME_DIR", bin)
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

			q, err := Load(t.TempDir(), nil, false)
			if err != nil {
				t.Fatal(err)
			}
			if q.systemd != tc.units {
				t.Fatalf("systemd = %v, want %v", q.systemd, tc.units)
			}
			// An earlier server's units must still be watchable.
			if q.systemctl == "" || q.systemdRun == "" {
				t.Fatalf("tools = %q %q, want both kept", q.systemdRun, q.systemctl)
			}
		})
	}
}
