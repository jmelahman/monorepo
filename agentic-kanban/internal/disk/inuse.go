package disk

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// unreadableOK are per-login daemons that refuse inspection (they are not
// dumpable) and never use build files. Without this list every desktop would
// keep everything.
var unreadableOK = []string{"(sd-pam)", "ssh-agent", "gpg-agent", "fusermount", "fusermount3"}

// clearCall matches the command line of someone asking to clear: the CLI
// itself, or the shell that runs it. They name the item without using it, so
// only there is a mention ignored; open files and working folders still count.
var clearCall = regexp.MustCompile(`\bkanban( --?[a-z-]+([ =][^ -]\S*)?)* disk clear\b`)

type inode struct{ dev, ino uint64 }

func inodeOf(info fs.FileInfo) (inode, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return inode{}, false
	}
	return inode{uint64(st.Dev), st.Ino}, true //nolint:unconvert // Dev is uint32 on some arches
}

// gone reports an error that means the process or descriptor no longer exists.
func gone(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}

// processUses returns why some process of this user keeps the item: it has
// its working directory, an open or mapped file, or an argument in it, or it
// is one of busy. Any process that cannot be inspected also keeps the item.
// Files are matched by inode as well as by name, so a renamed item, a bind
// mount or a symlinked route still counts.
func processUses(procRoot string, names []string, inodes map[inode]bool, busy []string, excused excuses) error {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return fmt.Errorf("cannot list running processes: %w", err)
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		if err := oneProcessUses(filepath.Join(procRoot, e.Name()), names, inodes, busy, excused); err != nil {
			return fmt.Errorf("process %d %w", pid, err)
		}
	}
	return nil
}

func oneProcessUses(dir string, names []string, inodes map[inode]bool, busy []string, excused excuses) error {
	status, err := os.ReadFile(filepath.Join(dir, "status"))
	if gone(err) {
		return nil
	}
	if err != nil {
		return &blockedError{err: err}
	}
	if !ownedBy(status, os.Getuid()) || zombie(status) {
		return nil
	}
	comm, err := os.ReadFile(filepath.Join(dir, "comm"))
	if gone(err) {
		return nil
	}
	if err != nil {
		return &blockedError{err: err}
	}
	name := strings.TrimSpace(string(comm))
	if slices.Contains(busy, name) {
		return fmt.Errorf("(%s) is running and uses this place", name)
	}
	cannot := func(err error) error {
		if gone(err) || excused(dir, name) {
			return nil
		}
		return &blockedError{name: name, err: err}
	}
	uses := func() error { return fmt.Errorf("(%s) is using it", name) }
	under := func(p string) bool {
		return slices.ContainsFunc(names, func(item string) bool { return within(item, p) })
	}

	links := []string{filepath.Join(dir, "cwd"), filepath.Join(dir, "root"), filepath.Join(dir, "exe")}
	fds, err := os.ReadDir(filepath.Join(dir, "fd"))
	if err != nil {
		if err := cannot(err); err != nil {
			return err
		}
	}
	for _, fd := range fds {
		links = append(links, filepath.Join(dir, "fd", fd.Name()))
	}
	for _, link := range links {
		target, err := os.Readlink(link)
		if err != nil {
			if err := cannot(err); err != nil {
				return err
			}
			continue
		}
		if under(strings.TrimSuffix(target, " (deleted)")) {
			return uses()
		}
		// Stat follows the magic link to the file itself. Sockets and pipes
		// have no name to stat; their inodes never match.
		info, err := os.Stat(link)
		if err != nil {
			if err := cannot(err); err != nil {
				return err
			}
			continue
		}
		if id, ok := inodeOf(info); ok && inodes[id] {
			return uses()
		}
	}
	maps, err := os.ReadFile(filepath.Join(dir, "maps"))
	if err != nil {
		if err := cannot(err); err != nil {
			return err
		}
	}
	for line := range strings.SplitSeq(string(maps), "\n") {
		if i := strings.IndexByte(line, '/'); i >= 0 && under(line[i:]) {
			return uses()
		}
	}
	cmdline, err := os.ReadFile(filepath.Join(dir, "cmdline"))
	if err != nil {
		if err := cannot(err); err != nil {
			return err
		}
	}
	if clearCall.Match(bytes.ReplaceAll(cmdline, []byte{0}, []byte{' '})) {
		return nil
	}
	for arg := range bytes.SplitSeq(cmdline, []byte{0}) {
		if slices.ContainsFunc(names, func(item string) bool { return mentions(string(arg), item) }) {
			return fmt.Errorf("(%s) names it on its command line", name)
		}
	}
	return nil
}

// mentions reports whether text names item or something below it.
func mentions(text, item string) bool {
	for {
		i := strings.Index(text, item)
		if i < 0 {
			return false
		}
		text = text[i+len(item):]
		if text == "" || strings.ContainsRune("/ \t\n\"':;=,)", rune(text[0])) {
			return true
		}
	}
}

func ownedBy(status []byte, uid int) bool {
	want := strconv.Itoa(uid)
	for line := range strings.SplitSeq(string(status), "\n") {
		if rest, ok := strings.CutPrefix(line, "Uid:"); ok {
			return slices.Contains(strings.Fields(rest), want)
		}
	}
	return true // no Uid line: inspect it rather than assume it is not ours
}

func zombie(status []byte) bool {
	return bytes.Contains(status, []byte("\nState:\tZ"))
}

// mountsUnder returns an error when something is mounted at or below item:
// removing it would reach into another tree.
func mountsUnder(procRoot, item string) error {
	data, err := os.ReadFile(filepath.Join(procRoot, "self", "mountinfo"))
	if err != nil {
		return fmt.Errorf("cannot read the mount table: %w", err)
	}
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for line := range strings.SplitSeq(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) > 4 && within(item, unescape.Replace(f[4])) {
			return fmt.Errorf("something is mounted at %s", unescape.Replace(f[4]))
		}
	}
	return nil
}
