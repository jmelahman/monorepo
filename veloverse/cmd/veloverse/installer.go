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
			if readSymlinkVersion(exeDir, "current") != "" {
				return exeDir
			}
			if filepath.Base(filepath.Dir(exeDir)) == "versions" {
				cand := filepath.Dir(filepath.Dir(exeDir))
				if readSymlinkVersion(cand, "current") != "" {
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

func readSymlinkVersion(root, name string) string {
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

func syncDir(path string) {
	if d, err := os.Open(path); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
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
	syncDir(root)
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

func downloadParts(dlDir string, parts []Part, allowLocalHTTP bool) ([]string, error) {
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		return nil, err
	}
	client := newSecureHTTPClient(0, allowLocalHTTP)
	paths := make([]string, 0, len(parts))

	for i, part := range parts {
		dest := filepath.Join(dlDir, part.Name)
		paths = append(paths, dest)

		if err := downloadVerifiedPart(client, part, dest, i+1, len(parts)); err != nil {
			return nil, err
		}
	}
	return paths, nil
}

func downloadVerifiedPart(client *http.Client, part Part, dest string, idx, total int) error {
	var existingSize int64
	if st, err := os.Stat(dest); err == nil {
		if got, err := sha256File(dest); err == nil && got == part.SHA256 {
			fmt.Printf("  [%d/%d] verified cached %s\n", idx, total, part.Name)
			return nil
		}
		if st.Size() >= part.Bytes {
			_ = os.Remove(dest)
		} else {
			existingSize = st.Size()
		}
	}

	err := downloadOnePart(client, part, dest, existingSize, idx, total)
	if err == nil {
		if got, herr := sha256File(dest); herr == nil && got == part.SHA256 {
			return nil
		}
	}
	// If resuming failed (e.g. HTTP 416 or stale prefix after --clobber), retry once from zero.
	if existingSize > 0 {
		_ = os.Remove(dest)
		if err = downloadOnePart(client, part, dest, 0, idx, total); err != nil {
			return err
		}
		got, herr := sha256File(dest)
		if herr != nil {
			return herr
		}
		if got != part.SHA256 {
			_ = os.Remove(dest)
			return fmt.Errorf("SHA-256 mismatch for %s (expected %s, got %s)", part.Name, part.SHA256, got)
		}
		return nil
	}
	if err != nil {
		return err
	}
	got, _ := sha256File(dest)
	_ = os.Remove(dest)
	return fmt.Errorf("SHA-256 mismatch for %s (expected %s, got %s)", part.Name, part.SHA256, got)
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
		wantPrefix := fmt.Sprintf("bytes %d-", offset)
		if !strings.HasPrefix(resp.Header.Get("Content-Range"), wantPrefix) {
			return fmt.Errorf("unexpected Content-Range %q for %s", resp.Header.Get("Content-Range"), part.Name)
		}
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

	// Cap bytes written to part.Bytes - offset + 1 so a hostile mirror cannot fill disk.
	remaining := part.Bytes - offset
	limited := io.LimitReader(resp.Body, remaining+1)

	buf := make([]byte, 256*1024)
	written := offset
	start := time.Now()
	lastPrint := time.Time{}

	for {
		n, rerr := limited.Read(buf)
		if n > 0 {
			if written+int64(n) > part.Bytes {
				return fmt.Errorf("part %s exceeded declared size %d bytes", part.Name, part.Bytes)
			}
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
				pct := float64(written) * 100 / float64(part.Bytes)
				fmt.Printf("\r  [%d/%d] %s  %5.1f%% (%.1f / %.1f MB)  %.1f MB/s   ",
					idx, total, part.Name, pct, float64(written)/(1024*1024), float64(part.Bytes)/(1024*1024), mbps)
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
	return out.Sync()
}

// extractParts extracts split .tar.xz parts strictly inside destDir using os.OpenRoot so no
// symlink or path traversal entry can escape the staging directory.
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

	root, err := os.OpenRoot(destDir)
	if err != nil {
		return fmt.Errorf("open staging root: %w", err)
	}
	defer root.Close()

	archiveHash := sha256.New()
	stream := io.TeeReader(io.MultiReader(readers...), archiveHash)
	xzr, err := xz.NewReader(stream)
	if err != nil {
		return fmt.Errorf("open xz stream: %w", err)
	}
	tr := tar.NewReader(xzr)
	topDir := ""

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar: %w", err)
		}
		cleanedName := strings.TrimPrefix(filepath.ToSlash(hdr.Name), "./")
		parts := strings.SplitN(cleanedName, "/", 2)
		if topDir == "" && parts[0] != "" {
			topDir = parts[0]
		} else if parts[0] != "" && parts[0] != topDir {
			return fmt.Errorf("archive has multiple top-level dirs (%q and %q)", topDir, parts[0])
		}
		if len(parts) < 2 || parts[1] == "" {
			continue
		}
		rel := filepath.Clean(filepath.FromSlash(parts[1]))
		if rel == "." || !filepath.IsLocal(rel) {
			return fmt.Errorf("unsafe tar path %q", hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			mode := (os.FileMode(hdr.Mode) & 0o777) | 0o700
			if err := root.MkdirAll(rel, mode); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if parent := filepath.Dir(rel); parent != "." {
				if err := root.MkdirAll(parent, 0o755); err != nil {
					return err
				}
			}
			f, err := root.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0o777)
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
			linkTarget := filepath.Clean(filepath.Join(filepath.Dir(rel), hdr.Linkname))
			if filepath.IsAbs(hdr.Linkname) || !filepath.IsLocal(linkTarget) {
				return fmt.Errorf("unsafe symlink %q -> %q", hdr.Name, hdr.Linkname)
			}
			if parent := filepath.Dir(rel); parent != "." {
				if err := root.MkdirAll(parent, 0o755); err != nil {
					return err
				}
			}
			_ = root.Remove(rel)
			if err := root.Symlink(hdr.Linkname, rel); err != nil {
				return err
			}
		case tar.TypeXHeader, tar.TypeXGlobalHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
			// Metadata headers handled by archive/tar.
		default:
			return fmt.Errorf("unsupported tar entry type %q for %q", hdr.Typeflag, hdr.Name)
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

func escapeDesktopExec(path string) string {
	r := strings.NewReplacer(
		`\`, `\\`,
		`"`, `\"`,
		`$`, `\$`,
		"`", "\\`",
		`%`, `%%`,
	)
	return r.Replace(path)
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
		launcherSrc = "/proc/self/exe"
	}
	srcReal, _ := filepath.EvalSymlinks(launcherSrc)
	rootReal, _ := filepath.EvalSymlinks(rootBin)
	if srcReal == "" || srcReal != rootReal {
		if err := copyFileAtomic(launcherSrc, rootBin, 0o755); err != nil {
			return err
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
	if err := out.Sync(); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	syncDir(filepath.Dir(dst))
	return nil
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
	if err := os.Chdir(resolved); err != nil {
		return err
	}
	return syscall.Exec(bin, argv, os.Environ())
}
