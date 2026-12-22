package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// cargoSeedDirs are the parts of target/debug that hold compiled dependencies.
// .fingerprint is copied first: Cargo writes a unit's fingerprint after its
// outputs, so a build running in the source cannot leave a copied fingerprint
// describing a half-written output.
var cargoSeedDirs = []string{".fingerprint", "build", "deps"}

const cargoCacheDirTag = "Signature: 8a477f597d28d172789f06886806bc55\n"

// PrepareCargoTargets gives a new worktree a warm Cargo build without sharing
// outputs. For each tracked Cargo.lock whose ignored target/debug is missing,
// it copies the compiled dependencies (preserving mtimes) from the most
// recently built sibling worktree with the same lockfile, or else from the
// board checkout. Workspace crates are left out because their fingerprints are
// not tied to the source path, so they always compile from this worktree's
// source. The copy lives inside the worktree and is removed with it.
func PrepareCargoTargets(ctx context.Context, repoPath, worktreePath string) error {
	if repoPath == "" || worktreePath == "" {
		return nil
	}
	repoAbs, err := filepath.Abs(repoPath)
	if err != nil {
		return err
	}
	worktreeAbs, err := filepath.Abs(worktreePath)
	if err != nil {
		return err
	}
	if repoAbs == worktreeAbs {
		return nil
	}
	lsCtx, cancel := context.WithTimeout(ctx, cacheGitCommandTimeout)
	defer cancel()
	out, err := exec.CommandContext(lsCtx, "git", "-C", worktreeAbs, "ls-files", "-z", "--", "*Cargo.lock").Output()
	if err != nil {
		return fmt.Errorf("list tracked Cargo.lock files: %w", err)
	}
	if len(out) == 0 {
		return nil
	}
	worktreeFd, err := openDirPathNoFollow(worktreeAbs)
	if err != nil {
		return err
	}
	defer closeFD(worktreeFd)
	gitDir, err := trustedGitDirPath(repoAbs)
	if err != nil {
		return err
	}
	for rel := range strings.SplitSeq(string(out), "\x00") {
		if path.Base(rel) != "Cargo.lock" {
			continue
		}
		dirRel := path.Dir(rel)
		ignored, err := gitCheckIgnored(ctx, gitDir, worktreeAbs, path.Join(dirRel, "target")+"/")
		if err != nil {
			return err
		}
		if !ignored {
			continue
		}
		if err := seedCargoTarget(repoAbs, worktreeAbs, filepath.FromSlash(dirRel), worktreeFd); err != nil {
			return fmt.Errorf("seed %s: %w", path.Join(dirRel, "target"), err)
		}
	}
	return nil
}

// seedCargoTarget fills <dirRel>/target/debug unless it already exists. The
// copy is staged beside it and renamed into place, so a failed seed is retried.
func seedCargoTarget(repoAbs, worktreeAbs, dirRel string, worktreeFd int) error {
	dirFd, err := openDirRelAt(worktreeFd, dirRel)
	if err != nil {
		return err
	}
	defer closeFD(dirFd)
	if _, err := lstatAt(dirFd, filepath.Join("target", "debug")); !errors.Is(err, syscall.ENOENT) {
		return err
	}
	lock, ok, err := readSmallRegularAt(dirFd, "Cargo.lock")
	if err != nil || !ok {
		return err
	}
	srcFd := openCargoSeed(repoAbs, worktreeAbs, dirRel, string(lock))
	if srcFd < 0 {
		return nil
	}
	defer closeFD(srcFd)
	local, err := localCargoPackages(lock)
	if err != nil {
		return err
	}
	// Cargo names per-unit entries <name>-<hash>, with a lib prefix on
	// libraries and underscores for dashes in compiled outputs.
	isLocal := func(name string) bool {
		unit, _, hashed := strings.CutLast(name, "-")
		if !hashed {
			return false
		}
		unit = strings.ReplaceAll(unit, "-", "_")
		return local[unit] || local[strings.TrimPrefix(unit, "lib")]
	}

	targetFd, err := ensureDirAt(dirFd, "target")
	if err != nil {
		return err
	}
	defer closeFD(targetFd)
	const tmpName = "debug.seed-tmp"
	if err := removePathAt(targetFd, tmpName); err != nil {
		return err
	}
	tmpFd, err := ensureDirAt(targetFd, tmpName)
	if err != nil {
		return err
	}
	defer closeFD(tmpFd)
	for _, name := range cargoSeedDirs {
		if err := cloneCargoDir(srcFd, tmpFd, name, isLocal); err != nil {
			_ = removePathAt(targetFd, tmpName)
			return err
		}
	}
	if err := syscall.Renameat(targetFd, tmpName, targetFd, "debug"); err != nil {
		_ = removePathAt(targetFd, tmpName)
		return fmt.Errorf("install seeded target: %w", err)
	}
	return writeCargoCacheDirTag(targetFd)
}

func cloneCargoDir(srcFd, dstFd int, name string, skip func(string) bool) error {
	src, err := openDirAt(srcFd, name)
	if errors.Is(err, syscall.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	defer closeFD(src)
	dst, err := ensureDirAt(dstFd, name)
	if err != nil {
		return err
	}
	defer closeFD(dst)
	return cloneDirContentsExcept(src, dst, skip)
}

// writeCargoCacheDirTag marks target/ as a cache, as Cargo does when it
// creates the directory itself.
func writeCargoCacheDirTag(targetFd int) error {
	fd, err := syscall.Openat(targetFd, "CACHEDIR.TAG", syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o644)
	if errors.Is(err, syscall.EEXIST) {
		return nil
	}
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "CACHEDIR.TAG")
	_, err = f.WriteString(cargoCacheDirTag)
	return errors.Join(err, f.Close())
}

// openCargoSeed returns an open target/debug to seed from, or -1. Siblings are
// preferred over the board checkout, which is often built with a different
// toolchain than sessions use and then saves nothing. Symlinked or unreadable
// candidates are passed over.
func openCargoSeed(repoAbs, worktreeAbs, dirRel, lock string) int {
	type candidate struct {
		root  string
		built time.Time
	}
	var candidates []candidate
	parent := filepath.Dir(worktreeAbs)
	entries, _ := os.ReadDir(parent)
	for _, e := range entries {
		root := filepath.Join(parent, e.Name())
		if !e.IsDir() || root == worktreeAbs || root == repoAbs {
			continue
		}
		info, err := os.Lstat(filepath.Join(root, dirRel, "target", "debug", ".fingerprint"))
		if err == nil && info.IsDir() {
			candidates = append(candidates, candidate{root, info.ModTime()})
		}
	}
	slices.SortFunc(candidates, func(a, b candidate) int { return b.built.Compare(a.built) })
	candidates = append(candidates, candidate{root: repoAbs})

	for _, c := range candidates {
		rootFd, err := openRootDir(c.root)
		if err != nil {
			continue
		}
		dirFd, err := openDirRelAt(rootFd, dirRel)
		closeFD(rootFd)
		if err != nil {
			continue
		}
		data, ok, err := readSmallRegularAt(dirFd, "Cargo.lock")
		if err != nil || !ok || string(data) != lock {
			closeFD(dirFd)
			continue
		}
		debugFd, err := openDirRelAt(dirFd, filepath.Join("target", "debug"))
		closeFD(dirFd)
		if err == nil {
			return debugFd
		}
	}
	return -1
}

// localCargoPackages returns the lockfile's workspace and path packages (those
// without a registry or git source), with dashes normalised to underscores.
func localCargoPackages(lock []byte) (map[string]bool, error) {
	var parsed struct {
		Package []struct {
			Name   string `toml:"name"`
			Source string `toml:"source"`
		} `toml:"package"`
	}
	if err := toml.Unmarshal(lock, &parsed); err != nil {
		return nil, fmt.Errorf("parse Cargo.lock: %w", err)
	}
	local := map[string]bool{}
	for _, p := range parsed.Package {
		if p.Source == "" {
			local[strings.ReplaceAll(p.Name, "-", "_")] = true
		}
	}
	return local, nil
}
