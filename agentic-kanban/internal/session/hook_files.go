package session

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// hookFile is a validated path under a worktree for a host-written hook file.
// The worktree is agent-controlled, so every component is checked before use
// and writes go through an os.Root that cannot leave the worktree even if a
// symlink is swapped in after the check.
type hookFile struct {
	root     *os.Root
	realRoot string
	relDir   string
	relPath  string
	path     string
	exists   bool
}

// prepareHookFile validates worktreePath/<dirName>/<fileName>, creating real
// directories as needed. It rejects symlinks at every component and confirms
// the resolved directory and existing target stay within the worktree.
func prepareHookFile(worktreePath, dirName, fileName string) (*hookFile, error) {
	realRoot, err := filepath.EvalSymlinks(worktreePath)
	if err != nil {
		return nil, fmt.Errorf("resolve worktree %s: %w", worktreePath, err)
	}
	cur := worktreePath
	relDir := ""
	for part := range strings.SplitSeq(filepath.ToSlash(dirName), "/") {
		if part == "" || part == "." || part == ".." {
			return nil, fmt.Errorf("invalid hook directory %q", dirName)
		}
		cur = filepath.Join(cur, part)
		relDir = filepath.Join(relDir, part)
		info, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			if mkErr := os.Mkdir(cur, 0o755); mkErr != nil && !errors.Is(mkErr, fs.ErrExist) {
				return nil, mkErr
			}
			info, err = os.Lstat(cur)
		}
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%s is a symlink; refusing to write %s", cur, fileName)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s is not a directory; refusing to write %s", cur, fileName)
		}
	}
	realDir, err := filepath.EvalSymlinks(cur)
	if err != nil {
		return nil, err
	}
	if !withinRoot(realRoot, realDir) {
		return nil, fmt.Errorf("%s resolves to %s, outside worktree %s", cur, realDir, worktreePath)
	}
	path := filepath.Join(cur, fileName)
	relPath := filepath.Join(relDir, fileName)
	exists := false
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%s is a symlink; refusing to write it", path)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file; refusing to write it", path)
		}
		realFile, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, err
		}
		if !withinRoot(realRoot, realFile) {
			return nil, fmt.Errorf("%s resolves to %s, outside worktree %s", path, realFile, worktreePath)
		}
		exists = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	root, err := os.OpenRoot(worktreePath)
	if err != nil {
		return nil, err
	}
	return &hookFile{root: root, realRoot: realRoot, relDir: relDir, relPath: relPath, path: path, exists: exists}, nil
}

func (h *hookFile) Close() error { return h.root.Close() }

func (h *hookFile) read() ([]byte, error) { return h.root.ReadFile(h.relPath) }

// write atomically replaces the hook file with content through the worktree
// root, then confirms the real path still sits inside the worktree.
func (h *hookFile) write(content []byte) error {
	var buf [8]byte
	for attempt := 0; ; attempt++ {
		if _, err := rand.Read(buf[:]); err != nil {
			return err
		}
		tmp := filepath.Join(h.relDir, fmt.Sprintf(".%s.%x.tmp", filepath.Base(h.relPath), buf))
		f, err := h.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) && attempt < 10 {
			continue
		}
		if err != nil {
			return err
		}
		_, werr := f.Write(content)
		cerr := f.Close()
		if err := errors.Join(werr, cerr); err != nil {
			_ = h.root.Remove(tmp)
			return err
		}
		if err := h.root.Rename(tmp, h.relPath); err != nil {
			_ = h.root.Remove(tmp)
			return err
		}
		break
	}
	realFile, err := filepath.EvalSymlinks(h.path)
	if err != nil {
		return err
	}
	if !withinRoot(h.realRoot, realFile) {
		return fmt.Errorf("%s resolves to %s, outside worktree", h.path, realFile)
	}
	return nil
}

func withinRoot(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}
