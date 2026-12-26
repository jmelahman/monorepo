// Package disk reports and removes rebuildable files in the places a user has
// approved. The protections live here, not in callers: whatever is asked, an
// item is removed only when every check passes, and a check that cannot read
// something fails.
package disk

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
)

// GB is the unit of --until, the same as [disk].warn_free_gb.
const GB = int64(1) << 30

// HighRebuildCost is the minimum rebuild_cost that --until leaves alone
// unless the item is named explicitly. Matches docs/guide/disk.md, where
// build and package caches are 1–5 and Unreal derived data is 8.
const HighRebuildCost = 8

// tombPrefix names an item while it is being removed.
const tombPrefix = ".kanban-clearing-"

// Project is one board's declared places.
type Project struct {
	// Root is the project root that holds .board/.
	Root   string
	Places []board.Clearable
}

// Guard is a path the server protects.
type Guard struct {
	Path string
	Why  string
}

// Env is what the checks are made against.
type Env struct {
	Home      string
	Approvals string
	// Log receives one JSON line per removal; nothing is removed if it cannot
	// be written.
	Log string
	// ProcRoot is /proc.
	ProcRoot string
	// NixStore is /nix/store when empty.
	NixStore string
	// Closed paths may not be removed, nor anything in them or holding them.
	Closed []Guard
	// Roots may not be removed, nor anything holding them; files inside them
	// may be.
	Roots []Guard
	// Active are folders of running sessions and jobs, closed like Closed.
	// Live is called for each check, so it sees work that started since.
	Live func() (active []Guard, commands []string, err error)
	// Kept is listed by Report and refused by Clear.
	Kept []Kept
	// Free is the free bytes on the filesystem the warning watches, and Dir a
	// path on it.
	Free func() (int64, error)
	Dir  string
	// BeforeRename, when set, runs between the checks and the removal.
	BeforeRename func(path string)

	// excuse says which uninspectable processes may be passed over. Report
	// sets it from the user's file.
	excuse excuser
}

// Item is one file or folder that was found.
type Item struct {
	Path      string    `json:"path"`
	Size      int64     `json:"size"`
	Modified  time.Time `json:"modified"`
	Made      string    `json:"made_by"`
	Clearable bool      `json:"clearable"`
	// Reason says why the item is kept.
	Reason  string `json:"reason,omitempty"`
	Cost    int    `json:"rebuild_cost,omitempty"`
	Costly  bool   `json:"costly,omitempty"`
	Removed bool   `json:"removed,omitempty"`

	busy     []string
	toolMade bool
}

// Result is the answer to a clear.
type Result struct {
	DryRun     bool     `json:"dry_run,omitempty"`
	Items      []Item   `json:"items"`
	FreedBytes int64    `json:"freed_bytes"`
	FreeBytes  int64    `json:"free_bytes"`
	Warnings   []string `json:"warnings,omitempty"`
	// Blocked is one line naming the processes that cannot be inspected.
	Blocked string `json:"blocked,omitempty"`
	// Notice says what the user has to do before declared places can go.
	Notice string `json:"notice,omitempty"`
}

// within reports whether p is base or below it.
func within(base, p string) bool {
	return p == base || strings.HasPrefix(p, strings.TrimSuffix(base, "/")+"/")
}

// resolved is p with symlinks followed, or p cleaned when it does not exist.
// ok is false when it cannot be told.
func resolved(p string) (string, bool) {
	r, err := filepath.EvalSymlinks(p)
	if err == nil {
		return r, true
	}
	if errors.Is(err, fs.ErrNotExist) {
		return filepath.Clean(p), true
	}
	return "", false
}

// Kept is something the report lists that no declaration can make clearable.
type Kept struct{ Path, Made, Reason string }

// kept sizes one for the report. What it cannot read it leaves out of the size.
func kept(k Kept) (Item, bool) {
	it := Item{Path: k.Path, Made: k.Made, Reason: k.Reason}
	if _, err := os.Lstat(k.Path); err != nil {
		return it, false
	}
	_ = filepath.WalkDir(k.Path, func(_ string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fs.SkipDir
		}
		if info, err := d.Info(); err == nil {
			if info.ModTime().After(it.Modified) {
				it.Modified = info.ModTime()
			}
			if info.Mode().IsRegular() {
				it.Size += info.Size()
			}
		}
		return nil
	})
	return it, true
}

// Report lists what the declared places hold, biggest first.
func Report(env *Env, projects []Project) ([]Item, error) {
	a, err := loadApprovals(env.Approvals)
	if err != nil {
		return nil, fmt.Errorf("read the approved places: %w", err)
	}
	env.excuse = newExcuser(env.ProcRoot, a, declared(projects))
	seen := map[string]int{}
	var items []Item
	add := func(it Item) {
		i, ok := seen[it.Path]
		switch {
		case !ok:
			seen[it.Path] = len(items)
			items = append(items, it)
		// Two declarations of one path: any refusal wins.
		case items[i].Clearable && !it.Clearable:
			items[i] = it
		}
	}
	for _, p := range projects {
		root, ok := resolved(p.Root)
		if !ok {
			continue
		}
		for _, c := range p.Places {
			for _, it := range env.place(a, root, c) {
				add(it)
			}
		}
	}
	for _, k := range env.Kept {
		if it, ok := kept(k); ok {
			add(it)
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Size > items[j].Size })
	return items, nil
}

// place lists the matches of one declared entry, checked.
func (env *Env) place(a approvals, root string, c board.Clearable) []Item {
	refused := func(path, why string) []Item {
		return []Item{{Path: path, Made: c.Name, Reason: why}}
	}
	pattern, err := expand(c.Path, root, env.Home)
	if err != nil {
		return refused(c.Path, err.Error())
	}
	prefix, rest := split(pattern)
	dest, err := filepath.EvalSymlinks(prefix)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return refused(pattern, "cannot resolve "+prefix+": "+err.Error())
	}
	ok, isApproved := a.find(root, c)
	matches, err := filepath.Glob(filepath.Join(escapeGlob(dest), rest))
	if err != nil {
		return refused(pattern, "bad pattern: "+err.Error())
	}
	var items []Item
	for _, m := range matches {
		it := Item{Path: m, Made: c.Name, Cost: c.RebuildCost, Costly: c.RebuildCost >= HighRebuildCost, busy: c.Busy, toolMade: c.ToolMade}
		t, err := inspect(m, c.ToolMade)
		it.Size, it.Modified = t.size, t.modified
		switch r, rerr := filepath.EvalSymlinks(m); {
		case rerr != nil:
			it.Reason = "cannot resolve it: " + rerr.Error()
		case r != m:
			it.Reason = "it is, or is reached through, a symlink to " + r
		case !isApproved:
			it.Reason = "this entry is not approved: the user runs \"kanban disk allow\""
		case ok.Prefix != dest:
			it.Reason = prefix + " now resolves to " + dest + ", not " + ok.Prefix + " as approved"
		case err != nil:
			it.Reason = err.Error()
		}
		items = append(items, it)
	}
	keepNewest(items, c.KeepNewest)
	for i := range items {
		if items[i].Reason == "" {
			if err := env.check(items[i].Path, items[i], true); err != nil {
				items[i].Reason = err.Error()
				// Named once, at the top, rather than against each item.
				if _, ok := errors.AsType[*blockedError](err); ok {
					items[i].Reason = "a running process cannot be inspected (see the top line)"
				}
			}
		}
		items[i].Clearable = items[i].Reason == ""
	}
	return items
}

func escapeGlob(p string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(p)
}

// keepNewest marks the n most recently modified items as kept. If any item's
// age is unknown, all are kept.
func keepNewest(items []Item, n int) {
	if n <= 0 {
		return
	}
	order := make([]int, len(items))
	unknown := false
	for i := range items {
		order[i] = i
		unknown = unknown || items[i].Modified.IsZero()
	}
	sort.SliceStable(order, func(a, b int) bool { return items[order[a]].Modified.After(items[order[b]].Modified) })
	for rank, i := range order {
		if items[i].Reason == "" && (unknown || rank < n) {
			items[i].Reason = fmt.Sprintf("one of the newest %d, which this place keeps", n)
		}
	}
}

type tree struct {
	size     int64
	modified time.Time
	inodes   map[inode]bool
}

// inspect walks path without following symlinks and returns an error for
// anything in it that protects it, or that cannot be read. The size and age
// cover what could be read. In a toolMade item, ".keep" and backup names
// count only for the item and its first level; everything else counts at any
// depth.
func inspect(path string, toolMade bool) (tree, error) {
	t := tree{inodes: map[inode]bool{}}
	var why error
	protect := func(format string, args ...any) {
		if why == nil {
			why = fmt.Errorf(format, args...)
		}
	}
	var dev uint64
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			protect("cannot read %s: %v", p, err)
			return nil
		}
		info, err := d.Info()
		if err != nil {
			protect("cannot read %s: %v", p, err)
			return nil
		}
		if info.ModTime().After(t.modified) {
			t.modified = info.ModTime()
		}
		id, ok := inodeOf(info)
		if !ok {
			protect("cannot identify %s", p)
			return nil
		}
		t.inodes[id] = true
		if p == path {
			dev = id.dev
		} else if id.dev != dev && d.IsDir() {
			protect("%s is on another filesystem", p)
			return fs.SkipDir
		}
		if info.Mode().IsRegular() {
			t.size += info.Size()
		}
		below, err := filepath.Rel(path, p)
		if err != nil {
			protect("cannot identify %s: %v", p, err)
			return nil
		}
		deep := toolMade && strings.ContainsRune(below, filepath.Separator)
		switch name := strings.ToLower(d.Name()); {
		case name == ".git":
			protect("it holds a git repository or worktree (%s), which may have unlanded work", p)
		case name == ".keep" && !deep:
			protect("it is marked with %s", p)
		case name == ".board":
			protect("it holds a board (%s)", p)
		case !deep && (strings.Contains(name, "backup") || strings.HasSuffix(name, ".bak")):
			protect("it holds a backup (%s)", p)
		case d.IsDir() && bareRepo(p):
			protect("it holds a git repository (%s)", p)
		}
		return nil
	})
	if err != nil {
		protect("cannot read %s: %v", path, err)
	}
	return t, why
}

// bareRepo reports whether dir looks like a git directory.
func bareRepo(dir string) bool {
	for _, name := range []string{"HEAD", "objects", "refs"} {
		// An unreadable folder fails the walk itself.
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			return false
		}
	}
	return true
}

// check returns why the item may not be removed. path is where it is now and
// it.Path what it was declared as; they differ only while it is set aside, when
// git is not asked again because its ignore rules go by name.
func (env *Env) check(path string, it Item, askGit bool) error {
	name := it.Path
	dest, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("cannot resolve it: %w", err)
	}
	if dest != path {
		return fmt.Errorf("it is, or is reached through, a symlink to %s", dest)
	}
	active, commands, err := env.Live()
	if err != nil {
		return fmt.Errorf("cannot tell what is running: %w", err)
	}
	closed := slices.Concat(env.Closed, active)
	for _, g := range slices.Concat(closed, env.Roots) {
		p, ok := resolved(g.Path)
		if !ok {
			return fmt.Errorf("cannot resolve the protected path %s", g.Path)
		}
		if within(name, p) || within(name, g.Path) {
			return fmt.Errorf("it is, or holds, %s (%s)", g.Why, g.Path)
		}
		if slices.Contains(closed, g) && (within(p, name) || within(g.Path, name)) {
			return fmt.Errorf("it is inside %s (%s)", g.Why, g.Path)
		}
	}
	for _, c := range commands {
		if mentions(c, name) {
			return errors.New("a queued or running job names it")
		}
	}
	for part := range strings.SplitSeq(name, "/") {
		if l := strings.ToLower(part); l == ".git" || l == ".board" || strings.Contains(l, "backup") || strings.HasSuffix(l, ".bak") {
			return fmt.Errorf("%q in its path is protected (git data, a board or a backup)", part)
		}
	}
	for dir := filepath.Dir(name); ; dir = filepath.Dir(dir) {
		if err := env.keepAbove(dir); err != nil {
			return err
		}
		if bareRepo(dir) && dir != "/" {
			return fmt.Errorf("it is inside the git repository %s", dir)
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, fs.ErrNotExist) && askGit {
			if err != nil {
				return fmt.Errorf("cannot check %s for a git repository: %w", dir, err)
			}
			if err := gitKnows(dir, name); err != nil {
				return err
			}
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	t, err := inspect(path, it.toolMade)
	if err != nil {
		return err
	}
	if err := mountsUnder(env.ProcRoot, path); err != nil {
		return err
	}
	// A process may still know a set-aside item by its declared name.
	return processUses(env.ProcRoot, slices.Compact([]string{path, name}), t.inodes, it.busy, env.excuse.excuses)
}

// keepAbove returns why a .keep in dir, a folder above an item, keeps it. The
// one exception is the link home-manager makes so that a folder such as
// ~/.cache exists: nobody put that there to protect anything. Keep every part
// of the test, and never use it for a .keep in an item or below one (inspect).
func (env *Env) keepAbove(dir string) error {
	marker := filepath.Join(dir, ".keep")
	info, err := os.Lstat(marker)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	unchecked := func(err error) error { return fmt.Errorf("%s cannot be checked: %w", marker, err) }
	if err != nil {
		return unchecked(err)
	}
	kept := fmt.Errorf("%s has a .keep file", dir)
	if info.Mode()&fs.ModeSymlink == 0 {
		return kept
	}
	hop, err := os.Readlink(marker)
	if err != nil {
		return unchecked(err)
	}
	dest, err := filepath.EvalSymlinks(marker)
	if err != nil {
		return unchecked(err)
	}
	store := env.NixStore
	if store == "" {
		store = "/nix/store"
	}
	// The first hop, as written: <store>/<hash>-home-manager-files/...
	rest, inStore := strings.CutPrefix(hop, store+string(filepath.Separator))
	top, _, below := strings.Cut(rest, string(filepath.Separator))
	if !inStore || !below || hop != filepath.Clean(hop) || !strings.HasSuffix(top, "-home-manager-files") || !within(store, dest) {
		return kept
	}
	return nil
}

// gitKnows refuses an item with anything git has not been told to ignore:
// tracked files, and untracked ones that would be uncommitted work.
func gitKnows(repo, item string) error {
	rel, err := filepath.Rel(repo, item)
	if err != nil {
		return err
	}
	cmd := exec.Command("git", "-c", "core.fsmonitor=false", "-C", repo,
		"--literal-pathspecs", "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", rel)
	// An inherited GIT_DIR would ask some other repository.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") })
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("cannot ask git about %s: %w", repo, err)
	}
	if len(out) > 0 {
		return fmt.Errorf("it has files that are tracked or uncommitted in %s", repo)
	}
	return nil
}

// Request is what to clear: named items, or enough to reach UntilFree.
type Request struct {
	Items     []string
	UntilFree int64
	DryRun    bool
	Who       string
}

// Clear removes the requested items that pass every check.
func Clear(env *Env, projects []Project, req Request) (Result, error) {
	res := Result{DryRun: req.DryRun, Items: []Item{}}
	if (len(req.Items) == 0) == (req.UntilFree <= 0) {
		return res, errors.New("name items, or give a free space target, not both")
	}
	found, err := Report(env, projects)
	if err != nil {
		return res, err
	}
	// Without a process list every item is already refused.
	if res.Blocked, err = env.Blocked(); err != nil {
		res.Blocked = err.Error()
	}
	free, err := env.Free()
	if err != nil {
		return res, fmt.Errorf("read free space: %w", err)
	}
	var todo, costly []Item
	for _, arg := range req.Items {
		todo = append(todo, pick(found, arg))
	}
	if req.UntilFree > 0 {
		dir, err := os.Stat(env.Dir)
		if err != nil {
			return res, err
		}
		disk, _ := inodeOf(dir)
		for _, it := range found {
			// Only what is on the watched filesystem brings the target closer.
			if info, err := os.Lstat(it.Path); err == nil && it.Clearable {
				if id, ok := inodeOf(info); ok && id.dev == disk.dev {
					if it.Cost >= HighRebuildCost {
						costly = append(costly, it)
					} else {
						todo = append(todo, it)
					}
				}
			}
		}
		sort.SliceStable(todo, func(i, j int) bool { return todo[i].Cost < todo[j].Cost })
	}
	for _, it := range todo {
		if req.UntilFree > 0 && free >= req.UntilFree {
			break
		}
		if it.Clearable && !req.DryRun {
			if err := env.remove(it, req.Who); err != nil {
				it.Clearable, it.Reason = false, err.Error()
			} else {
				it.Removed = true
			}
		}
		if it.Clearable {
			res.FreedBytes += it.Size
			free += it.Size
			if !req.DryRun {
				if now, err := env.Free(); err == nil {
					free = now
				}
			}
		}
		res.Items = append(res.Items, it)
	}
	res.FreeBytes = free
	if req.UntilFree > 0 && free < req.UntilFree {
		if len(costly) > 0 {
			for _, it := range costly {
				it.Clearable = false
				it.Costly = true
				it.Reason = fmt.Sprintf("high rebuild cost (%d); skipped by --until, name it to clear", it.Cost)
				res.Items = append(res.Items, it)
			}
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"target is not reached; %d costly item(s) (rebuild_cost >= %d) were left alone — name them to clear",
				len(costly), HighRebuildCost,
			))
		} else {
			res.Warnings = append(res.Warnings, "nothing else may be cleared and the target is not reached")
		}
	}
	return res, nil
}

// pick finds the listed item an argument names. The argument is resolved
// first, so ".." and symlinked folders cannot name one thing and mean another.
func pick(found []Item, arg string) Item {
	no := func(why string) Item { return Item{Path: arg, Reason: why} }
	if !filepath.IsAbs(arg) {
		return no("give an absolute path")
	}
	if info, err := os.Lstat(strings.TrimRight(arg, "/")); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return no("it is a symlink")
	}
	dest, err := filepath.EvalSymlinks(arg)
	if err != nil {
		return no("cannot resolve it: " + err.Error())
	}
	for _, it := range found {
		if it.Path == dest {
			return it
		}
	}
	return no("it is not an item of a declared place")
}

// remove sets the item aside under a new name, checks it again there, and
// deletes it. Nothing can newly open it by its old path once it has moved, and
// whatever opened it before is found by inode. All steps go through one handle
// on the parent folder, so swapping a parent for a symlink redirects nothing.
func (env *Env) remove(it Item, who string) error {
	parent, name := filepath.Dir(it.Path), filepath.Base(it.Path)
	root, err := os.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil {
		return err
	}
	if now, err := os.Lstat(parent); err != nil || !os.SameFile(now, opened) {
		return fmt.Errorf("%s changed while being checked", parent)
	}
	before, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if err := env.check(it.Path, it, true); err != nil {
		return err
	}
	log, err := os.OpenFile(env.Log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("cannot write the removal log, so nothing is removed: %w", err)
	}
	defer log.Close()
	record := func(outcome string) error {
		return json.NewEncoder(log).Encode(map[string]any{
			"time": time.Now().UTC(), "who": who, "path": it.Path, "size": it.Size, "outcome": outcome,
		})
	}
	if env.BeforeRename != nil {
		env.BeforeRename(it.Path)
	}
	tomb := fmt.Sprintf("%s%d-%s", tombPrefix, time.Now().UnixNano(), name)
	if err := root.Rename(name, tomb); err != nil {
		return err
	}
	aside := filepath.Join(parent, tomb)
	err = env.check(aside, it, false)
	if err == nil {
		if now, serr := root.Lstat(tomb); serr != nil || !os.SameFile(now, before) {
			err = errors.New("it changed while being checked")
		}
	}
	if err == nil {
		err = record("removing")
	}
	if err != nil {
		if _, serr := root.Lstat(name); errors.Is(serr, fs.ErrNotExist) {
			if rerr := root.Rename(tomb, name); rerr == nil {
				return err
			}
		}
		return fmt.Errorf("%w; it is kept at %s", err, aside)
	}
	makeWritable(root, tomb)
	if err := root.RemoveAll(tomb); err != nil {
		_ = record("failed: " + err.Error())
		return fmt.Errorf("partly removed, the rest is at %s: %w", aside, err)
	}
	_ = record("removed")
	return nil
}

// makeWritable lets folders such as Go's read-only module cache be removed.
// Failures show up in the removal.
func makeWritable(root *os.Root, name string) {
	_ = fs.WalkDir(root.FS(), name, func(p string, d fs.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			if info, err := d.Info(); err == nil && info.Mode().Perm()&0o700 != 0o700 {
				_ = root.Chmod(p, info.Mode().Perm()|0o700)
			}
		}
		return nil
	})
}
