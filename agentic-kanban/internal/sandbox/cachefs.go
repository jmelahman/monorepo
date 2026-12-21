package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

// Linux openat/unlinkat constants not exported by the syscall package.
const (
	oPath        = 0x200000 // O_PATH
	atRemoveDir  = 0x200    // AT_REMOVEDIR
	dirOpenFlags = syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
)

func closeFD(fd int) {
	if fd >= 0 {
		_ = syscall.Close(fd)
	}
}

func openRootDir(path string) (int, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	return fd, nil
}

// openDirPathNoFollow opens path as a directory, refusing a symlink at the
// final component. The trusted ancestors are opened once and held by the fd.
func openDirPathNoFollow(path string) (int, error) {
	fd, err := syscall.Open(path, dirOpenFlags, 0)
	if err != nil {
		return -1, err
	}
	return fd, nil
}

func openDirAt(parentFd int, name string) (int, error) {
	fd, err := syscall.Openat(parentFd, name, dirOpenFlags, 0)
	if err != nil {
		return -1, err
	}
	return fd, nil
}

// ensureDirAt opens name under parentFd without following symlinks, creating a
// real directory with mkdirat if missing. It returns a new fd for that dir.
func ensureDirAt(parentFd int, name string) (int, error) {
	fd, err := openDirAt(parentFd, name)
	if err == nil {
		return fd, nil
	}
	if errors.Is(err, syscall.ENOENT) {
		if mkErr := syscall.Mkdirat(parentFd, name, 0o755); mkErr != nil && !errors.Is(mkErr, syscall.EEXIST) {
			return -1, mkErr
		}
		fd, err = openDirAt(parentFd, name)
	}
	if err == nil {
		return fd, nil
	}
	if errors.Is(err, syscall.ELOOP) {
		return -1, fmt.Errorf("refusing symlinked directory %q", name)
	}
	if errors.Is(err, syscall.ENOTDIR) {
		return -1, fmt.Errorf("path %q is not a directory", name)
	}
	return -1, err
}

func splitCleanRel(rel string) ([]string, error) {
	rel, err := cleanRelativeUnderRoot(rel)
	if err != nil {
		return nil, err
	}
	if rel == "" {
		return nil, nil
	}
	var parts []string
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		parts = append(parts, part)
	}
	return parts, nil
}

// openDirRelAt opens rel below rootFd one component at a time with no-follow
// openat, returning a fresh fd for the target (even when rel is empty).
func openDirRelAt(rootFd int, rel string) (int, error) {
	parts, err := splitCleanRel(rel)
	if err != nil {
		return -1, err
	}
	cur, err := syscall.Openat(rootFd, ".", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	for _, part := range parts {
		next, err := openDirAt(cur, part)
		closeFD(cur)
		if err != nil {
			if errors.Is(err, syscall.ELOOP) {
				return -1, fmt.Errorf("refusing symlinked path %q", part)
			}
			if errors.Is(err, syscall.ENOTDIR) {
				return -1, fmt.Errorf("path %q is not a directory", part)
			}
			return -1, err
		}
		cur = next
	}
	return cur, nil
}

// ensureDirRelAt creates rel below rootFd component by component with
// no-follow openat/mkdirat, returning a fresh fd for the target.
func ensureDirRelAt(rootFd int, rel string) (int, error) {
	parts, err := splitCleanRel(rel)
	if err != nil {
		return -1, err
	}
	cur, err := syscall.Openat(rootFd, ".", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	for _, part := range parts {
		next, err := ensureDirAt(cur, part)
		closeFD(cur)
		if err != nil {
			return -1, err
		}
		cur = next
	}
	return cur, nil
}

// openDirUnderRoot opens a directory under a trusted root path using
// descriptor-based no-follow traversal.
func openDirUnderRoot(root, rel string, create bool) (int, error) {
	rootFd, err := openRootDir(root)
	if err != nil {
		return -1, err
	}
	if create {
		fd, err := ensureDirRelAt(rootFd, rel)
		closeFD(rootFd)
		return fd, err
	}
	fd, err := openDirRelAt(rootFd, rel)
	closeFD(rootFd)
	return fd, err
}

// ensureRealDirUnder creates rel under root without traversing symlinks.
func ensureRealDirUnder(root, rel string) error {
	fd, err := openDirUnderRoot(root, rel, true)
	if err != nil {
		return err
	}
	closeFD(fd)
	return nil
}

func lstatAt(dirfd int, name string) (syscall.Stat_t, error) {
	var st syscall.Stat_t
	fd, err := syscall.Openat(dirfd, name, oPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return st, err
	}
	defer closeFD(fd)
	if err := syscall.Fstat(fd, &st); err != nil {
		return st, err
	}
	return st, nil
}

func readlinkAt(dirfd int, name string) (string, error) {
	namePtr, err := syscall.BytePtrFromString(name)
	if err != nil {
		return "", err
	}
	defer runtime.KeepAlive(namePtr)
	buf := make([]byte, 256)
	for {
		n, _, errno := syscall.Syscall6(syscall.SYS_READLINKAT,
			uintptr(dirfd), uintptr(unsafe.Pointer(namePtr)),
			uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)
		runtime.KeepAlive(buf)
		if errno != 0 {
			return "", errno
		}
		if int(n) < len(buf) {
			return string(buf[:n]), nil
		}
		buf = make([]byte, len(buf)*2)
	}
}

func symlinkAt(target string, dirfd int, linkName string) error {
	targetPtr, err := syscall.BytePtrFromString(target)
	if err != nil {
		return err
	}
	linkPtr, err := syscall.BytePtrFromString(linkName)
	if err != nil {
		return err
	}
	defer runtime.KeepAlive(targetPtr)
	defer runtime.KeepAlive(linkPtr)
	_, _, errno := syscall.Syscall(syscall.SYS_SYMLINKAT,
		uintptr(unsafe.Pointer(targetPtr)), uintptr(dirfd), uintptr(unsafe.Pointer(linkPtr)))
	if errno != 0 {
		return errno
	}
	return nil
}

func unlinkAt(dirfd int, name string, flags int) error {
	namePtr, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	defer runtime.KeepAlive(namePtr)
	_, _, errno := syscall.Syscall(syscall.SYS_UNLINKAT,
		uintptr(dirfd), uintptr(unsafe.Pointer(namePtr)), uintptr(flags))
	if errno != 0 {
		return errno
	}
	return nil
}

// ensureSymlinkAt points linkName at target, replacing a stale symlink but
// never replacing an existing real file or directory.
func ensureSymlinkAt(parentFd int, linkName, target string) error {
	st, err := lstatAt(parentFd, linkName)
	switch {
	case err == nil:
		if st.Mode&syscall.S_IFMT != syscall.S_IFLNK {
			return nil
		}
		current, rerr := readlinkAt(parentFd, linkName)
		if rerr == nil && current == target {
			return nil
		}
		if uerr := unlinkAt(parentFd, linkName, 0); uerr != nil && !errors.Is(uerr, syscall.ENOENT) {
			return uerr
		}
	case errors.Is(err, syscall.ENOENT):
	default:
		return err
	}
	return symlinkAt(target, parentFd, linkName)
}

// removeRealDirUnder deletes rel under root without ever traversing a symlink:
// every directory is opened with no-follow openat and children are unlinked
// relative to held directory fds. Missing components and non-directory final
// paths are a no-op; a symlink anywhere is an error.
func removeRealDirUnder(root, rel string) error {
	parts, err := splitCleanRel(rel)
	if err != nil {
		return err
	}
	if len(parts) == 0 {
		return errors.New("refusing to remove the root directory")
	}
	rootFd, err := openRootDir(root)
	if err != nil {
		return err
	}
	cur := rootFd
	defer func() { closeFD(cur) }()
	for i, part := range parts {
		st, err := lstatAt(cur, part)
		if err != nil {
			if errors.Is(err, syscall.ENOENT) {
				return nil
			}
			return err
		}
		if st.Mode&syscall.S_IFMT == syscall.S_IFLNK {
			return fmt.Errorf("refusing to traverse symlink %q under %q", filepath.Join(parts[:i+1]...), root)
		}
		if st.Mode&syscall.S_IFMT != syscall.S_IFDIR {
			return nil
		}
		child, err := openDirAt(cur, part)
		if err != nil {
			if errors.Is(err, syscall.ENOENT) {
				return nil
			}
			if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR) {
				return fmt.Errorf("path %q under %q changed to a non-directory", filepath.Join(parts[:i+1]...), root)
			}
			return err
		}
		if i < len(parts)-1 {
			closeFD(cur)
			cur = child
			continue
		}
		removeErr := removeDirContents(child)
		closeErr := syscall.Close(child)
		if removeErr != nil {
			return removeErr
		}
		if closeErr != nil {
			return closeErr
		}
		if err := unlinkAt(cur, part, atRemoveDir); err != nil && !errors.Is(err, syscall.ENOENT) {
			return err
		}
		return nil
	}
	return nil
}

func removeDirContents(dirfd int) error {
	dup, err := syscall.Dup(dirfd)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(dup), "dir")
	entries, err := f.ReadDir(-1)
	_ = f.Close()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		child, err := openDirAt(dirfd, name)
		if err == nil {
			removeErr := removeDirContents(child)
			closeErr := syscall.Close(child)
			if removeErr != nil {
				return removeErr
			}
			if closeErr != nil {
				return closeErr
			}
			if err := unlinkAt(dirfd, name, atRemoveDir); err != nil && !errors.Is(err, syscall.ENOENT) {
				return err
			}
			continue
		}
		if errors.Is(err, syscall.ENOENT) {
			continue
		}
		if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR) {
			if err := unlinkAt(dirfd, name, 0); err != nil && !errors.Is(err, syscall.ENOENT) {
				return err
			}
			continue
		}
		return err
	}
	return nil
}

// openTrustedGitDir opens repoPath/.git as a real directory, without trusting
// a worktree's .git file or commondir redirection.
func openTrustedGitDir(repoPath string) (int, error) {
	if repoPath == "" {
		return -1, errors.New("trusted repo path is empty")
	}
	repoFd, err := openRootDir(repoPath)
	if err != nil {
		return -1, fmt.Errorf("open trusted repo %q: %w", repoPath, err)
	}
	defer closeFD(repoFd)
	gitFd, err := openDirAt(repoFd, ".git")
	if err != nil {
		gitPath := filepath.Join(repoPath, ".git")
		switch {
		case errors.Is(err, syscall.ELOOP):
			return -1, fmt.Errorf("trusted repo git dir %q is a symlink", gitPath)
		case errors.Is(err, syscall.ENOTDIR):
			return -1, fmt.Errorf("trusted repo git dir %q is not a real directory", gitPath)
		default:
			return -1, fmt.Errorf("open trusted repo git dir %q: %w", gitPath, err)
		}
	}
	return gitFd, nil
}

func trustedGitDirPath(repoPath string) (string, error) {
	abs, err := filepath.Abs(repoPath)
	if err != nil {
		return "", err
	}
	fd, err := openTrustedGitDir(abs)
	if err != nil {
		return "", err
	}
	closeFD(fd)
	return filepath.Join(abs, ".git"), nil
}
