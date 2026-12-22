package session

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// worktreeHookSpec describes one host-written hook/settings file kanban may
// drop into a session worktree under projectDir. Both the writers and
// KanbanHookFiles read worktreeHookSpecs so the list lives in one place.
type worktreeHookSpec struct {
	dirName        string
	fileName       string
	content        string
	legacyContents []string
}

var worktreeHookSpecs = []worktreeHookSpec{
	claudeSettingsSpec,
	agyHooksSpec,
}

// KanbanHookFiles returns the slash-separated, worktree-relative paths of
// kanban-managed hook/settings files under worktreePath/<projectDir> whose
// current contents byte-for-byte match a template kanban writes (current or
// legacy). Files that are absent, replaced by user content, modified, or
// reached through a symlink are omitted so the review diff and worktree
// cleanup never hide or remove user work.
func KanbanHookFiles(worktreePath, projectDir string) []string {
	if worktreePath == "" {
		return nil
	}
	projectParts, err := hookDirParts(projectDir)
	if err != nil {
		return nil
	}
	realRoot, err := filepath.EvalSymlinks(worktreePath)
	if err != nil {
		return nil
	}
	root, err := os.OpenRoot(worktreePath)
	if err != nil {
		return nil
	}
	defer root.Close()

	var projectRel string
	for _, part := range projectParts {
		projectRel = filepath.Join(projectRel, part)
		info, err := root.Lstat(projectRel)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return nil
		}
	}

	var matched []string
	for _, spec := range worktreeHookSpecs {
		if rel, ok := matchHookSpec(root, realRoot, worktreePath, projectRel, spec); ok {
			matched = append(matched, rel)
		}
	}
	return matched
}

func matchHookSpec(root *os.Root, realRoot, worktreePath, projectRel string, spec worktreeHookSpec) (string, bool) {
	dirParts, err := hookDirParts(spec.dirName)
	if err != nil {
		return "", false
	}
	rel := projectRel
	for _, part := range dirParts {
		rel = filepath.Join(rel, part)
		info, err := root.Lstat(rel)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", false
		}
	}
	rel = filepath.Join(rel, spec.fileName)
	info, err := root.Lstat(rel)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", false
	}
	realFile, err := filepath.EvalSymlinks(filepath.Join(worktreePath, rel))
	if err != nil || !withinRoot(realRoot, realFile) {
		return "", false
	}
	size := info.Size()
	maxLen := len(spec.content)
	sizeMatches := size == int64(len(spec.content))
	for _, legacy := range spec.legacyContents {
		maxLen = max(maxLen, len(legacy))
		if size == int64(len(legacy)) {
			sizeMatches = true
		}
	}
	if !sizeMatches {
		return "", false
	}
	f, err := root.Open(rel)
	if err != nil {
		return "", false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(maxLen)+1))
	if err != nil {
		return "", false
	}
	text := string(data)
	if text == spec.content || slices.Contains(spec.legacyContents, text) {
		return filepath.ToSlash(rel), true
	}
	return "", false
}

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

// hookDirParts validates and splits a relative directory path beneath the
// worktree. Empty means the worktree root.
func hookDirParts(dir string) ([]string, error) {
	if dir == "" {
		return nil, nil
	}
	if filepath.IsAbs(dir) || strings.HasPrefix(dir, "/") {
		return nil, fmt.Errorf("hook directory %q must be relative to the worktree", dir)
	}
	var parts []string
	for part := range strings.SplitSeq(filepath.ToSlash(dir), "/") {
		if part == "" || part == "." || part == ".." {
			return nil, fmt.Errorf("invalid hook directory %q", dir)
		}
		parts = append(parts, part)
	}
	return parts, nil
}

// prepareHookFile validates worktreePath/<projectDir>/<dirName>/<fileName>.
// projectDir must already exist and, like dirName, every component is Lstat'd
// from the actual worktree root so a symlinked project directory can't become
// the containment root. dirName is created when absent. The resolved
// directory and existing target must stay within the worktree.
func prepareHookFile(worktreePath, projectDir, dirName, fileName string) (*hookFile, error) {
	realRoot, err := filepath.EvalSymlinks(worktreePath)
	if err != nil {
		return nil, fmt.Errorf("resolve worktree %s: %w", worktreePath, err)
	}
	projectParts, err := hookDirParts(projectDir)
	if err != nil {
		return nil, err
	}
	dirParts, err := hookDirParts(dirName)
	if err != nil {
		return nil, err
	}
	cur := worktreePath
	relDir := ""
	walk := func(parts []string, create bool) error {
		for _, part := range parts {
			cur = filepath.Join(cur, part)
			relDir = filepath.Join(relDir, part)
			info, err := os.Lstat(cur)
			if errors.Is(err, fs.ErrNotExist) && create {
				if mkErr := os.Mkdir(cur, 0o755); mkErr != nil && !errors.Is(mkErr, fs.ErrExist) {
					return mkErr
				}
				info, err = os.Lstat(cur)
			}
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("%s is a symlink; refusing to write %s", cur, fileName)
			}
			if !info.IsDir() {
				return fmt.Errorf("%s is not a directory; refusing to write %s", cur, fileName)
			}
		}
		return nil
	}
	if err := walk(projectParts, false); err != nil {
		return nil, err
	}
	if err := walk(dirParts, true); err != nil {
		return nil, err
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
