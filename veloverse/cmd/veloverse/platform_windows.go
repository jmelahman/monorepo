//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const platformKey = "windows-x86_64"

var (
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procGetDiskFreeSpaceEx = kernel32.NewProc("GetDiskFreeSpaceExW")
	procLockFileEx         = kernel32.NewProc("LockFileEx")
	procUnlockFileEx       = kernel32.NewProc("UnlockFileEx")
)

const (
	lockfileFailImmediately = 0x00000001
	lockfileExclusiveLock   = 0x00000002
)

func defaultInstallRoot() string {
	if v := os.Getenv("VELOVERSE_HOME"); v != "" {
		return filepath.Clean(v)
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		if readActiveVersion(exeDir, "current") != "" {
			return exeDir
		}
		if filepath.Base(filepath.Dir(exeDir)) == "versions" {
			cand := filepath.Dir(filepath.Dir(exeDir))
			if readActiveVersion(cand, "current") != "" {
				return cand
			}
		}
	}
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		return filepath.Join(la, "Veloverse")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "AppData", "Local", "Veloverse")
}

func defaultBinDir() string { return defaultInstallRoot() }
func defaultAppDir() string { return defaultInstallRoot() }

// Windows uses atomic pointer files (current.txt / previous.txt) instead of symlinks so
// installs and upgrades never require Administrator or Developer Mode privileges.
func readActiveVersion(root, name string) string {
	b, err := os.ReadFile(filepath.Join(root, name+".txt"))
	if err != nil {
		return ""
	}
	ver := strings.TrimSpace(string(b))
	if !versionRe.MatchString(ver) {
		return ""
	}
	return ver
}

func setActiveVersion(root, linkName, targetVer string) error {
	verDir := filepath.Join(root, "versions", targetVer)
	if _, err := os.Stat(gameBinaryPath(verDir)); err != nil {
		return fmt.Errorf("version %s is missing Veloverse.exe", targetVer)
	}
	dst := filepath.Join(root, linkName+".txt")
	tmp := fmt.Sprintf("%s.tmp.%d", dst, os.Getpid())
	if err := os.WriteFile(tmp, []byte(targetVer+"\n"), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func gameBinaryPath(verDir string) string {
	return filepath.Join(verDir, "Veloverse.exe")
}

func updaterBinaryName() string { return "veloverse-updater.exe" }

func selfExecutablePath() string {
	exe, _ := os.Executable()
	return exe
}

func redirectLogFile(logFile string) error {
	if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	os.Stdout = f
	os.Stderr = f
	return nil
}

func acquireLockWait(lockPath string, timeout time.Duration) (*os.File, error) {
	if lockPath == "" {
		return nil, nil
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	var ov syscall.Overlapped
	for {
		r1, _, _ := procLockFileEx.Call(
			f.Fd(),
			uintptr(lockfileExclusiveLock|lockfileFailImmediately),
			0,
			1,
			0,
			uintptr(unsafe.Pointer(&ov)),
		)
		if r1 != 0 {
			return f, nil
		}
		if time.Now().After(deadline) {
			f.Close()
			return nil, fmt.Errorf("timed out waiting for lock %s", lockPath)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func releaseLock(f *os.File) {
	if f == nil {
		return
	}
	var ov syscall.Overlapped
	_, _, _ = procUnlockFileEx.Call(f.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&ov)))
	_ = f.Close()
}

func checkDiskSpace(dir string, needBytes int64) error {
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return nil
	}
	var freeBytes uint64
	r1, _, _ := procGetDiskFreeSpaceEx.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&freeBytes)),
		0,
		0,
	)
	if r1 == 0 {
		return nil
	}
	if int64(freeBytes) < needBytes {
		needGB := (needBytes + (1 << 30) - 1) / (1 << 30)
		availGB := int64(freeBytes) / (1 << 30)
		return fmt.Errorf("not enough free disk space in %s (need ~%d GB, have %d GB)", dir, needGB, availGB)
	}
	return nil
}

func installLauncherAndDesktop(launcherSrc, root, _, _ string) error {
	rootBin := filepath.Join(root, "veloverse.exe")
	if launcherSrc == "" {
		launcherSrc = selfExecutablePath()
	}
	if launcherSrc != "" && !strings.EqualFold(filepath.Clean(launcherSrc), filepath.Clean(rootBin)) {
		if err := copyFileAtomic(launcherSrc, rootBin, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func launchGame(root string, args []string, detach bool) error {
	ver := readActiveVersion(root, "current")
	if ver == "" {
		return fmt.Errorf("no installed Veloverse version in %s", root)
	}
	resolved := filepath.Join(root, "versions", ver)
	bin := gameBinaryPath(resolved)
	cmd := exec.Command(bin, args...)
	cmd.Dir = resolved
	if detach {
		return cmd.Start()
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	started := time.Now()
	err := cmd.Run()
	// The launcher has no console, and Unreal's own message boxes can fail (the build has no
	// dialog resources), so say why the game stopped, from its log.
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	}
	if (err == nil || exitErr != nil) && os.Getenv("VELOVERSE_NO_GUI") != "1" {
		if msg := gameFailureMessage(resolved, code, started); msg != "" {
			showErrorDialog("Veloverse", msg)
		}
	}
	return err
}
