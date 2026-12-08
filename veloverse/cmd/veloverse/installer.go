package main

import (
	"archive/tar"
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ulikunitz/xz"
)

func syncDir(path string) {
	if d, err := os.Open(path); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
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
	return downloadPartsWithUI(dlDir, parts, allowLocalHTTP, "", noopUI{})
}

type downloadProgressCtx struct {
	ui         progressUI
	version    string
	totalBytes int64
	doneBefore int64
}

func downloadPartsWithUI(dlDir string, parts []Part, allowLocalHTTP bool, version string, ui progressUI) ([]string, error) {
	if ui == nil {
		ui = noopUI{}
	}
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		return nil, err
	}
	var totalBytes int64
	for _, p := range parts {
		totalBytes += p.Bytes
	}
	client := newSecureHTTPClient(0, allowLocalHTTP, nil)
	paths := make([]string, 0, len(parts))
	var doneBefore int64

	for i, part := range parts {
		if ui.Canceled() {
			return nil, errCanceled
		}
		dest := filepath.Join(dlDir, part.Name)
		paths = append(paths, dest)

		pctx := &downloadProgressCtx{
			ui:         ui,
			version:    version,
			totalBytes: totalBytes,
			doneBefore: doneBefore,
		}
		if err := downloadVerifiedPartWithUI(client, part, dest, i+1, len(parts), pctx); err != nil {
			return nil, err
		}
		doneBefore += part.Bytes
	}
	return paths, nil
}

func downloadVerifiedPart(client *http.Client, part Part, dest string, idx, total int) error {
	return downloadVerifiedPartWithUI(client, part, dest, idx, total, nil)
}

func downloadVerifiedPartWithUI(client *http.Client, part Part, dest string, idx, total int, pctx *downloadProgressCtx) error {
	var existingSize int64
	if st, err := os.Stat(dest); err == nil {
		if pctx != nil {
			pctx.ui.SetStatus(
				fmt.Sprintf("Checking cached part %d of %d...", idx, total),
				part.Name,
			)
		}
		if got, err := sha256File(dest); err == nil && got == part.SHA256 {
			fmt.Printf("  [%d/%d] verified cached %s\n", idx, total, part.Name)
			if pctx != nil && pctx.totalBytes > 0 {
				frac := float64(pctx.doneBefore+part.Bytes) / float64(pctx.totalBytes)
				pctx.ui.SetProgress(frac * 0.75)
			}
			return nil
		}
		if st.Size() >= part.Bytes {
			_ = os.Remove(dest)
		} else {
			existingSize = st.Size()
		}
	}

	err := downloadOnePart(client, part, dest, existingSize, idx, total, pctx)
	if err == nil {
		if pctx != nil {
			pctx.ui.SetStatus(
				fmt.Sprintf("Verifying part %d of %d...", idx, total),
				fmt.Sprintf("Checking SHA-256 for %s", part.Name),
			)
		}
		if got, herr := sha256File(dest); herr == nil && got == part.SHA256 {
			return nil
		}
	}
	if err == errCanceled {
		return err
	}
	// If resuming failed (e.g. HTTP 416 or stale prefix after --clobber), retry once from zero.
	if existingSize > 0 {
		_ = os.Remove(dest)
		if err = downloadOnePart(client, part, dest, 0, idx, total, pctx); err != nil {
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

func downloadOnePart(client *http.Client, part Part, dest string, offset int64, idx, total int, pctx *downloadProgressCtx) error {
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
		if pctx != nil && pctx.ui.Canceled() {
			return errCanceled
		}
		n, rerr := limited.Read(buf)
		if n > 0 {
			if written+int64(n) > part.Bytes {
				return fmt.Errorf("part %s exceeded declared size %d bytes", part.Name, part.Bytes)
			}
			if _, werr := out.Write(buf[:n]); werr != nil {
				return werr
			}
			written += int64(n)
			if time.Since(lastPrint) >= 250*time.Millisecond || rerr == io.EOF {
				elapsed := time.Since(start).Seconds()
				mbps := 0.0
				if elapsed > 0.05 {
					mbps = float64(written-offset) / (1024 * 1024) / elapsed
				}
				pct := float64(written) * 100 / float64(part.Bytes)
				fmt.Printf("\r  [%d/%d] %s  %5.1f%% (%.1f / %.1f MB)  %.1f MB/s   ",
					idx, total, part.Name, pct, float64(written)/(1024*1024), float64(part.Bytes)/(1024*1024), mbps)
				if pctx != nil && pctx.totalBytes > 0 {
					overallDone := pctx.doneBefore + written
					frac := float64(overallDone) / float64(pctx.totalBytes)
					pctx.ui.SetProgress(frac * 0.75)
					head := fmt.Sprintf("Downloading part %d of %d...", idx, total)
					if pctx.version != "" {
						head = fmt.Sprintf("Downloading Veloverse %s — part %d of %d", pctx.version, idx, total)
					}
					detail := fmt.Sprintf("%.2f / %.2f GB · %.1f MB/s",
						float64(overallDone)/(1024*1024*1024),
						float64(pctx.totalBytes)/(1024*1024*1024),
						mbps,
					)
					pctx.ui.SetStatus(head, detail)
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
	return out.Sync()
}

// extractParts extracts split .tar.xz (or .zip) parts strictly inside destDir using os.OpenRoot.
func extractParts(partFiles []string, expectedArchiveSHA, destDir string) error {
	return extractPartsWithUI(partFiles, expectedArchiveSHA, destDir, "", noopUI{})
}

func extractPartsWithUI(partFiles []string, expectedArchiveSHA, destDir, version string, ui progressUI) error {
	if ui == nil {
		ui = noopUI{}
	}
	if len(partFiles) > 0 && strings.Contains(filepath.Base(partFiles[0]), ".zip") {
		return extractZipParts(partFiles, expectedArchiveSHA, destDir, version, ui)
	}
	return extractTarXZParts(partFiles, expectedArchiveSHA, destDir)
}

func extractTarXZParts(partFiles []string, expectedArchiveSHA, destDir string) error {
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
		default:
			return fmt.Errorf("unsupported tar entry type %q for %q", hdr.Typeflag, hdr.Name)
		}
	}

	_, _ = io.Copy(io.Discard, stream)
	if expectedArchiveSHA != "" {
		got := hex.EncodeToString(archiveHash.Sum(nil))
		if got != expectedArchiveSHA {
			return fmt.Errorf("assembled archive SHA-256 mismatch (expected %s, got %s)", expectedArchiveSHA, got)
		}
	}
	return nil
}

// multiReaderAt concatenates split part files into a single io.ReaderAt so archive/zip can read
// them without writing an assembled multi-GB .zip copy to disk.
type multiReaderAt struct {
	files   []*os.File
	offsets []int64
	total   int64
}

func (m *multiReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= m.total {
		return 0, io.EOF
	}
	totalRead := 0
	for len(p) > 0 && off < m.total {
		idx := len(m.files) - 1
		for i := 0; i < len(m.files)-1; i++ {
			if off < m.offsets[i+1] {
				idx = i
				break
			}
		}
		localOff := off - m.offsets[idx]
		chunkEnd := m.total
		if idx+1 < len(m.files) {
			chunkEnd = m.offsets[idx+1]
		}
		want := int64(len(p))
		if avail := chunkEnd - off; avail < want {
			want = avail
		}
		n, err := m.files[idx].ReadAt(p[:want], localOff)
		totalRead += n
		off += int64(n)
		p = p[n:]
		if err != nil && err != io.EOF {
			return totalRead, err
		}
		if n == 0 {
			break
		}
	}
	if len(p) > 0 {
		return totalRead, io.EOF
	}
	return totalRead, nil
}

func extractZipParts(partFiles []string, expectedArchiveSHA, destDir, version string, ui progressUI) error {
	m := &multiReaderAt{}
	defer func() {
		for _, f := range m.files {
			_ = f.Close()
		}
	}()
	h := sha256.New()
	for i, p := range partFiles {
		if ui.Canceled() {
			return errCanceled
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			return err
		}
		if expectedArchiveSHA != "" {
			ui.SetStatus(
				fmt.Sprintf("Verifying archive integrity (%d/%d)...", i+1, len(partFiles)),
				"Checking SHA-256 checksum",
			)
			ui.SetProgress(0.75 + 0.08*float64(i)/float64(max(len(partFiles), 1)))
			if _, err := io.Copy(h, f); err != nil {
				f.Close()
				return err
			}
		}
		m.offsets = append(m.offsets, m.total)
		m.files = append(m.files, f)
		m.total += st.Size()
	}
	if expectedArchiveSHA != "" {
		got := hex.EncodeToString(h.Sum(nil))
		if got != expectedArchiveSHA {
			return fmt.Errorf("assembled zip SHA-256 mismatch (expected %s, got %s)", expectedArchiveSHA, got)
		}
	}

	zr, err := zip.NewReader(m, m.total)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	root, err := os.OpenRoot(destDir)
	if err != nil {
		return fmt.Errorf("open staging root: %w", err)
	}
	defer root.Close()

	var totalUnpacked uint64
	for _, zf := range zr.File {
		totalUnpacked += zf.UncompressedSize64
	}
	var unpackedDone uint64
	lastUI := time.Time{}

	for i, zf := range zr.File {
		if ui.Canceled() {
			return errCanceled
		}
		rel := filepath.Clean(filepath.FromSlash(strings.TrimPrefix(zf.Name, "./")))
		if rel == "." || !filepath.IsLocal(rel) {
			return fmt.Errorf("unsafe zip path %q", zf.Name)
		}
		if zf.FileInfo().IsDir() {
			if err := root.MkdirAll(rel, 0o755); err != nil {
				return err
			}
			continue
		}
		if parent := filepath.Dir(rel); parent != "." {
			if err := root.MkdirAll(parent, 0o755); err != nil {
				return err
			}
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		out, err := root.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			rc.Close()
			return err
		}
		n, copyErr := io.Copy(out, rc)
		rc.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		unpackedDone += uint64(n)
		if time.Since(lastUI) >= 200*time.Millisecond || i == len(zr.File)-1 {
			var frac float64
			if totalUnpacked > 0 {
				frac = float64(unpackedDone) / float64(totalUnpacked)
			} else if len(zr.File) > 0 {
				frac = float64(i+1) / float64(len(zr.File))
			}
			ui.SetProgress(0.83 + 0.15*frac)
			head := "Extracting Veloverse..."
			if version != "" {
				head = fmt.Sprintf("Extracting Veloverse %s...", version)
			}
			ui.SetStatus(head, fmt.Sprintf("Unpacking files (%d%%)", int(frac*100)))
			lastUI = time.Now()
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
