package testenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestWaitForFileShellStopsOnFileAndRemovedDir(t *testing.T) {
	t.Run("stops when file appears", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "with space and 'quote'")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		release := filepath.Join(dir, "release")
		cmd := exec.Command("sh", "-c", WaitForFileShell(release))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		t.Cleanup(func() {
			if cmd.Process != nil {
				_ = StopPID(cmd.Process.Pid, 0)
			}
		})

		select {
		case err := <-done:
			t.Fatalf("wait exited before release file existed: %v", err)
		case <-time.After(120 * time.Millisecond):
		}

		if err := os.WriteFile(release, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("wait exited with error after release: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("wait did not exit after release file appeared")
		}
	})

	t.Run("stops when directory is removed", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "vanishing")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		release := filepath.Join(dir, "release")
		cmd := exec.Command("sh", "-c", WaitForFileShell(release))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		t.Cleanup(func() {
			if cmd.Process != nil {
				_ = StopPID(cmd.Process.Pid, 0)
			}
		})

		select {
		case err := <-done:
			t.Fatalf("wait exited before directory was removed: %v", err)
		case <-time.After(120 * time.Millisecond):
		}

		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("wait exited with error after dir removal: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("wait did not exit after parent directory was removed")
		}
	})

	t.Run("relative path stops when cwd is removed", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "rel")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", "-c", WaitForFileShell("release"))
		cmd.Dir = dir
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		t.Cleanup(func() {
			if cmd.Process != nil {
				_ = StopPID(cmd.Process.Pid, 0)
			}
		})

		time.Sleep(120 * time.Millisecond)
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("wait exited with error after cwd removal: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("wait did not exit after cwd was removed")
		}
	})
}

func TestStopPIDsFromFile(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitDone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(waitDone)
	}()
	pidFile := filepath.Join(t.TempDir(), "pids")
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Run a short shell that appends its own PID and exits so both lines parse.
	rec := exec.Command("sh", "-c", RecordPIDShell(pidFile))
	if err := rec.Run(); err != nil {
		t.Fatal(err)
	}

	StopPIDsFromFile(t, pidFile, 0)
	select {
	case <-waitDone:
	case <-time.After(2 * time.Second):
		t.Fatal("sleep process was not reaped after StopPIDsFromFile")
	}
	if PIDAlive(cmd.Process.Pid) {
		t.Fatalf("pid %d still alive after StopPIDsFromFile", cmd.Process.Pid)
	}
}
