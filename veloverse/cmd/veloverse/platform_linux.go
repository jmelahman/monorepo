//go:build linux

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
)

const platformKey = "linux-x86_64"

func defaultInstallRoot() string {
	if v := os.Getenv("VELOVERSE_HOME"); v != "" {
		return filepath.Clean(v)
	}
	if exe, err := os.Executable(); err == nil {
		if realExe, err := filepath.EvalSymlinks(exe); err == nil {
			exeDir := filepath.Dir(realExe)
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
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "veloverse")
}

func defaultBinDir() string {
	if v := os.Getenv("VELOVERSE_BIN_DIR"); v != "" {
		return filepath.Clean(v)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "bin")
}

func defaultAppDir() string {
	if v := os.Getenv("XDG_DATA_HOME"); v != "" {
		return filepath.Join(filepath.Clean(v), "applications")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "applications")
}

func readActiveVersion(root, name string) string {
	target, err := os.Readlink(filepath.Join(root, name))
	if err != nil {
		return ""
	}
	if !strings.HasPrefix(target, "versions/") {
		return ""
	}
	ver := strings.TrimPrefix(target, "versions/")
	if !versionRe.MatchString(ver) {
		return ""
	}
	return ver
}

func setActiveVersion(root, linkName, targetVer string) error {
	verDir := filepath.Join(root, "versions", targetVer)
	if _, err := os.Stat(gameBinaryPath(verDir)); err != nil {
		if _, err2 := os.Stat(filepath.Join(verDir, "Veloverse.sh")); err2 != nil {
			return fmt.Errorf("version %s is missing game binary", targetVer)
		}
	}
	tmpLink := filepath.Join(root, fmt.Sprintf(".%s.new.%d", linkName, os.Getpid()))
	_ = os.Remove(tmpLink)
	if err := os.Symlink(filepath.Join("versions", targetVer), tmpLink); err != nil {
		return err
	}
	if err := os.Rename(tmpLink, filepath.Join(root, linkName)); err != nil {
		_ = os.Remove(tmpLink)
		return err
	}
	syncDir(root)
	return nil
}

func gameBinaryPath(verDir string) string {
	return filepath.Join(verDir, "Veloverse", "Binaries", "Linux", "Veloverse")
}

func updaterBinaryName() string { return "veloverse-updater" }

func selfExecutablePath() string { return "/proc/self/exe" }

func redirectLogFile(logFile string) error {
	if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	_ = syscall.Dup3(int(f.Fd()), int(os.Stdout.Fd()), 0)
	_ = syscall.Dup3(int(f.Fd()), int(os.Stderr.Fd()), 0)
	return f.Close()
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
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			f.Close()
			return nil, err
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
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}

func checkDiskSpace(dir string, needBytes int64) error {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return nil
	}
	avail := int64(st.Bavail) * int64(st.Bsize)
	if avail < needBytes {
		needGB := (needBytes + (1 << 30) - 1) / (1 << 30)
		availGB := avail / (1 << 30)
		return fmt.Errorf("not enough free disk space in %s (need ~%d GB, have %d GB)", dir, needGB, availGB)
	}
	return nil
}

func installLauncherAndDesktop(launcherSrc, root, binDir, appDir string) error {
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		return err
	}
	rootBin := filepath.Join(root, "veloverse")
	if launcherSrc == "" {
		launcherSrc = selfExecutablePath()
	}
	srcReal, _ := filepath.EvalSymlinks(launcherSrc)
	rootReal, _ := filepath.EvalSymlinks(rootBin)
	if srcReal == "" || srcReal != rootReal {
		if err := copyFileAtomic(launcherSrc, rootBin, 0o755); err != nil {
			return err
		}
	}
	destBin := filepath.Join(binDir, "veloverse")
	tmpLink := fmt.Sprintf("%s.tmp.%d", destBin, os.Getpid())
	_ = os.Remove(tmpLink)
	if err := os.Symlink(rootBin, tmpLink); err != nil {
		return err
	}
	if err := os.Rename(tmpLink, destBin); err != nil {
		_ = os.Remove(tmpLink)
		return err
	}
	syncDir(binDir)
	desktop := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=Veloverse
Comment=Open-world indoor cycling simulator
Exec="%s"
Terminal=false
Categories=Game;SportsGame;
`, escapeDesktopExec(destBin))
	return os.WriteFile(filepath.Join(appDir, "veloverse.desktop"), []byte(desktop), 0o644)
}

func launchGame(root string, args []string, detach bool) error {
	ver := readActiveVersion(root, "current")
	if ver == "" {
		return fmt.Errorf("no installed Veloverse version in %s (run `veloverse --install`)", root)
	}
	resolved := filepath.Join(root, "versions", ver)
	bin := gameBinaryPath(resolved)
	var argv []string
	if _, err := os.Stat(bin); err == nil {
		argv = append([]string{bin, "Veloverse"}, args...)
	} else {
		bin = filepath.Join(resolved, "Veloverse.sh")
		if _, err2 := os.Stat(bin); err2 != nil {
			return fmt.Errorf("game binary not found in %s", resolved)
		}
		argv = append([]string{bin}, args...)
	}

	if detach {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = resolved
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		return cmd.Start()
	}
	if err := os.Chdir(resolved); err != nil {
		return err
	}
	return syscall.Exec(bin, argv, os.Environ())
}
