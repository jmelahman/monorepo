// Package attachstore keeps durable copies of ticket attachments.
//
// A worker usually attaches a still it rendered inside its session worktree,
// and the worktree is deleted once the ticket lands. So an image attachment is
// copied into <data dir>/attachments/<board>/<slug>/ when it is attached, and
// the ticket records the copy. Worktree removal rescues any attachment that
// still points inside the worktree, for tickets attached before this existed
// or by a path that skipped the copy.
//
// See REGRESSIONS.md: "Ticket attachments must not live in a worktree".
package attachstore

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
)

// MaxBytes caps the size of an attachment copied into the store. A bigger
// file keeps its original path.
const MaxBytes = 25 << 20

// Store is the attachment store under a kanban data directory.
type Store struct {
	// Dir is <data dir>/attachments. An empty Dir keeps nothing.
	Dir string
}

// New returns the store under dataDir; an empty dataDir gives a store that
// keeps nothing.
func New(dataDir string) Store {
	if dataDir == "" {
		return Store{}
	}
	return Store{Dir: filepath.Join(dataDir, "attachments")}
}

// IsImage reports whether path has an image extension the server serves.
func IsImage(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif":
		return true
	default:
		return false
	}
}

// Contains reports whether path is already inside the store.
func (s Store) Contains(path string) bool {
	return s.Dir != "" && Within(s.Dir, path)
}

var unsafeKey = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// Key turns a board id or name into a directory name.
func Key(s string) string {
	k := strings.Trim(unsafeKey.ReplaceAllString(s, "-"), "-.")
	if k == "" {
		return "board"
	}
	return k
}

// Keep copies the image at src into the store for a board's ticket and
// returns the copy's path. It returns src unchanged, with no error, when
// there is nothing to keep: no store, not an image, too big, or already in
// the store. The copy is named by a hash of its bytes, so attaching the same
// file twice reuses one copy.
func (s Store) Keep(boardKey, slug, src string) (string, error) {
	if s.Dir == "" || !IsImage(src) || s.Contains(src) {
		return src, nil
	}
	if !board.ValidSlug(slug) {
		return "", fmt.Errorf("%w: %q", board.ErrInvalidSlug, slug)
	}
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer func() { _ = in.Close() }()
	fi, err := in.Stat()
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", src)
	}
	if fi.Size() > MaxBytes {
		return src, nil
	}
	dir := filepath.Join(s.Dir, Key(boardKey), slug)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".keep-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(in, MaxBytes+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	if n > MaxBytes {
		return src, nil // grew while copying
	}
	dst := filepath.Join(dir, hex.EncodeToString(h.Sum(nil))[:12]+"-"+safeName(filepath.Base(src)))
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return "", err
	}
	return dst, nil
}

func safeName(name string) string {
	ext := filepath.Ext(name)
	stem := Key(strings.TrimSuffix(name, ext))
	return stem + strings.ToLower(ext)
}

// Rescue copies every attachment of fs's tickets that points inside dir into
// the store and repoints the ticket at the copy, before dir is deleted. It
// returns how many it moved. A file that is already gone or cannot be kept
// is left as it is, and its error joined into the result.
func (s Store) Rescue(fs *board.Store, boardKey, dir, actor string) (int, error) {
	if s.Dir == "" || fs == nil || dir == "" {
		return 0, nil
	}
	tickets, _, err := fs.List(true)
	if err != nil {
		return 0, err
	}
	var errs []error
	moved := 0
	for _, t := range tickets {
		for _, a := range t.Attachments {
			if !Within(dir, a.Path) {
				continue
			}
			if _, err := os.Stat(a.Path); err != nil {
				if !errors.Is(err, os.ErrNotExist) {
					errs = append(errs, err)
				}
				continue
			}
			kept, err := s.Keep(boardKey, t.Slug, a.Path)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: keep %s: %w", t.Slug, a.Path, err))
				continue
			}
			if kept == a.Path {
				continue
			}
			if _, err := fs.Repoint(t.Slug, a.Path, kept, actor); err != nil {
				errs = append(errs, fmt.Errorf("%s: repoint %s: %w", t.Slug, a.Path, err))
				continue
			}
			moved++
		}
	}
	return moved, errors.Join(errs...)
}

// RescueBoard runs Rescue over b's .board/ files before dir is removed. It
// never blocks the removal: failures are logged.
func (s Store) RescueBoard(b *db.Board, dir string) {
	if s.Dir == "" || b == nil {
		return
	}
	root := filesync.Root(b)
	if root == "" {
		return
	}
	fs, err := board.Open(root)
	if err != nil {
		return // no files board: nothing attached
	}
	n, err := s.Rescue(fs, strconv.FormatInt(b.ID, 10), dir, "kanban")
	if err != nil {
		log.Printf("board %d: keep attachments from %s: %v", b.ID, dir, err)
	}
	if n > 0 {
		log.Printf("board %d: kept %d attachment(s) from %s before removing it", b.ID, n, dir)
	}
}

// BoardDir is the store directory holding one board's attachments; empty
// when the store keeps nothing.
func (s Store) BoardDir(boardKey string) string {
	if s.Dir == "" {
		return ""
	}
	return filepath.Join(s.Dir, Key(boardKey))
}

// Delete removes the stored copy at path once nothing on fs's board names it
// any more. It reports whether it removed a file. It never touches a file
// outside this board's directory in the store (a repo or worktree file, or
// another board's copy), a symlink, or a copy another attachment still uses:
// Keep names copies by content, so one copy can back several attachments.
// Emptied ticket directories are tidied away.
func (s Store) Delete(fs *board.Store, boardKey, path string) (bool, error) {
	dir := s.BoardDir(boardKey)
	if dir == "" || path == "" || !filepath.IsAbs(path) {
		return false, nil
	}
	path = filepath.Clean(path)
	if !Within(dir, path) || resolve(path) == resolve(dir) {
		return false, nil
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !fi.Mode().IsRegular() {
		return false, nil
	}
	if fs != nil {
		tickets, _, err := fs.List(true)
		if err != nil {
			return false, err
		}
		for _, t := range tickets {
			for _, a := range t.Attachments {
				if a.Path != "" && resolve(a.Path) == resolve(path) {
					return false, nil
				}
			}
		}
	}
	if err := os.Remove(path); err != nil {
		return false, err
	}
	pruneEmptyDirs(resolve(dir), filepath.Dir(resolve(path)))
	return true, nil
}

// pruneEmptyDirs removes d and its parents while they are empty, stopping
// at root, which it keeps.
func pruneEmptyDirs(root, d string) {
	for ; d != root && Within(root, d); d = filepath.Dir(d) {
		if err := os.Remove(d); err != nil {
			return // not empty, or not ours to remove
		}
	}
}

// Within reports whether path is dir or lies under it, after resolving
// symlinks where it can.
func Within(dir, path string) bool {
	if dir == "" || path == "" {
		return false
	}
	d, p := resolve(dir), resolve(path)
	rel, err := filepath.Rel(d, p)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func resolve(p string) string {
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	// The file may be gone; resolve its directory instead.
	if r, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		return filepath.Join(r, filepath.Base(p))
	}
	return p
}
