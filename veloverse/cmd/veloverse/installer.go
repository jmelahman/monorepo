package main

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ulikunitz/xz"
)

func defaultInstallRoot() string {
	if v := os.Getenv("VELOVERSE_HOME"); v != "" {
		return filepath.Clean(v)
	}
	// If invoked from inside an install root (e.g. ~/.local/share/veloverse/veloverse, or a
	// symlink to it, or inside a sandbox like `play` that overrides $HOME), detect the root
	// relative to the executable before falling back to $HOME.
	if exe, err := os.Executable(); err == nil {
		if realExe, err := filepath.EvalSymlinks(exe); err == nil {
			exeDir := filepath.Dir(realExe)
			if _, err := os.Lstat(filepath.Join(exeDir, "current")); err == nil {
				return exeDir
			}
			if filepath.Base(filepath.Dir(exeDir)) == "versions" {
				return filepath.Dir(filepath.Dir(exeDir))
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

func readSymlinkVersion(root, name string) string {
	target, err := os.Readlink(filepath.Join(root, name))
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

func flipSymlink(root, linkName, targetVer string) error {
	verDir := filepath.Join(root, "versions", targetVer)
	if _, err := os.Stat(gameBinaryPath(verDir)); err != nil {
		// Fall back to checking Veloverse.sh for synthetic test archives.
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
	return nil
}

func gameBinaryPath(verDir string) string {
	return filepath.Join(verDir, "Veloverse", "Binaries", "Linux", "Veloverse")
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
			return nil, fmt.Errorf("timed out waiting for Veloverse to exit (lock: %s)", lockPath)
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
		return nil // non-fatal on exotic filesystems
	}
	avail := int64(st.Bavail) * int64(st.Bsize)
	if avail < needBytes {
		needGB := (needBytes + (1 << 30) - 1) / (1 << 30)
		availGB := avail / (1 << 30)
		return fmt.Errorf("not enough free disk space in %s (need ~%d GB, have %d GB)", dir, needGB, availGB)
	}
	return nil
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func downloadParts(dlDir string, parts []Part) ([]string, error) {
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 0} // streaming large parts
	paths := make([]string, 0, len(parts))

	for i, part := range parts {
		dest := filepath.Join(dlDir, part.Name)
		paths = append(paths, dest)

		var existingSize int64
		if st, err := os.Stat(dest); err == nil {
			if got, err := sha256File(dest); err == nil && got == part.SHA256 {
				fmt.Printf("  [%d/%d] verified cached %s\n", i+1, len(parts), part.Name)
				continue
			}
			if part.Bytes > 0 && st.Size() >= part.Bytes {
				_ = os.Remove(dest)
			} else {
				existingSize = st.Size()
			}
		}

		if err := downloadOnePart(client, part, dest, existingSize, i+1, len(parts)); err != nil {
			return nil, err
		}
		got, err := sha256File(dest)
		if err != nil {
			return nil, err
		}
		if got != part.SHA256 {
			_ = os.Remove(dest)
			return nil, fmt.Errorf("SHA-256 mismatch for %s (expected %s, got %s)", part.Name, part.SHA256, got)
		}
	}
	return paths, nil
}

func downloadOnePart(client *http.Client, part Part, dest string, offset int64, idx, total int) error {
	req, err := http.NewRequest(http.MethodGet, part.URL, nil)
	if err != nil {
		return err
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	flags := os.O_CREATE | os.O_WRONLY
	switch resp.StatusCode {
	case http.StatusPartialContent:
		flags |= os.O_APPEND
	case http.StatusOK:
		flags |= os.O_TRUNC
		offset = 0
	default:
		return fmt.Errorf("HTTP %d downloading %s", resp.StatusCode, part.Name)
	}

	out, err := os.OpenFile(dest, flags, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()

	buf := make([]byte, 256*1024)
	written := offset
	start := time.Now()
	lastPrint := time.Time{}

	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return werr
			}
			written += int64(n)
			if time.Since(lastPrint) >= 500*time.Millisecond || rerr == io.EOF {
				elapsed := time.Since(start).Seconds()
				mbps := 0.0
				if elapsed > 0.05 {
					mbps = float64(written-offset) / (1024 * 1024) / elapsed
				}
				if part.Bytes > 0 {
					pct := float64(written) * 100 / float64(part.Bytes)
					fmt.Printf("\r  [%d/%d] %s  %5.1f%% (%.1f / %.1f MB)  %.1f MB/s   ",
						idx, total, part.Name, pct, float64(written)/(1024*1024), float64(part.Bytes)/(1024*1024), mbps)
				} else {
					fmt.Printf("\r  [%d/%d] %s  %.1f MB  %.1f MB/s   ",
						idx, total, part.Name, float64(written)/(1024*1024), mbps)
				}
				lastPrint = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	fmt.Println()
	return nil
}

func extractParts(partFiles []string, expectedArchiveSHA, destDir string) error {
	readers := make([]io.Reader, 0, len(partFiles))
	closers := make([]*os.File, 0, len(partFiles))
	defer func() {
		for _, f := range closers {
			_ = f.Close()
		}
	}()
	for _, p := range partFiles {
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		closers = append(closers, f)
		readers = append(readers, f)
	}

	archiveHash := sha256.New()
	stream := io.TeeReader(io.MultiReader(readers...), archiveHash)
	xzr, err := xz.NewReader(stream)
	if err != nil {
		return fmt.Errorf("open xz stream: %w", err)
	}
	tr := tar.NewReader(xzr)
	cleanDest := filepath.Clean(destDir)

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar: %w", err)
		}
		// Strip the single leading directory component (Veloverse-vX.Y.Z-linux-x86_64/).
		parts := strings.SplitN(filepath.ToSlash(strings.TrimPrefix(hdr.Name, "./")), "/", 2)
		if len(parts) < 2 || parts[1] == "" {
			continue
		}
		rel := filepath.Clean(filepath.FromSlash(parts[1]))
		if rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
			return fmt.Errorf("unsafe tar path %q", hdr.Name)
		}
		target := filepath.Join(cleanDest, rel)
		if !strings.HasPrefix(target, cleanDest+string(filepath.Separator)) {
			return fmt.Errorf("tar path escapes destination: %q", hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, os.FileMode(hdr.Mode)&0o777); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0o777)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		}
	}

	// Drain any trailing bytes so archiveHash covers the exact concatenated stream.
	_, _ = io.Copy(io.Discard, stream)
	if expectedArchiveSHA != "" {
		got := hex.EncodeToString(archiveHash.Sum(nil))
		if got != expectedArchiveSHA {
			return fmt.Errorf("assembled archive SHA-256 mismatch (expected %s, got %s)", expectedArchiveSHA, got)
		}
	}
	return nil
}

func installSelfAndDesktop(root, binDir, appDir string) error {
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		return err
	}
	rootBin := filepath.Join(root, "veloverse")
	if exe, err := os.Executable(); err == nil {
		exeReal, _ := filepath.EvalSymlinks(exe)
		rootReal, _ := filepath.EvalSymlinks(rootBin)
		if exeReal != rootReal {
			if err := copyFileAtomic(exe, rootBin, 0o755); err != nil {
				return err
			}
		}
	}
	// Symlink ~/.local/bin/veloverse -> ~/.local/share/veloverse/veloverse so sandboxes like
	// `play` see the game directory beside the resolved binary even when $HOME is isolated.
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
	execEsc := strings.ReplaceAll(strings.ReplaceAll(destBin, `\`, `\\`), `"`, `\"`)
	desktop := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=Veloverse
Comment=Open-world indoor cycling simulator
Exec="%s"
Terminal=false
Categories=Game;SportsGame;
`, execEsc)
	return os.WriteFile(filepath.Join(appDir, "veloverse.desktop"), []byte(desktop), 0o644)
}

func copyFileAtomic(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := fmt.Sprintf("%s.tmp.%d", dst, os.Getpid())
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func launchGame(root string, args []string, detach bool) error {
	curDir := filepath.Join(root, "current")
	resolved, err := filepath.EvalSymlinks(curDir)
	if err != nil {
		return fmt.Errorf("no installed Veloverse version at %s (run `veloverse --install`)", curDir)
	}
	bin := gameBinaryPath(resolved)
	var argv []string
	if _, err := os.Stat(bin); err == nil {
		_ = os.Chmod(bin, 0o755)
		argv = append([]string{bin, "Veloverse"}, args...)
	} else {
		// Fallback for synthetic test archives that only have Veloverse.sh.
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
	return syscall.Exec(bin, argv, os.Environ())
}
