package disk

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
)

// fixture is a made-up home and project: nothing outside its temp folder is
// named by any place.
type fixture struct {
	t        *testing.T
	home     string
	root     string
	env      *Env
	projects []Project
	free     int64
}

func newFixture(t *testing.T, places ...board.Clearable) *fixture {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, home: filepath.Join(tmp, "home"), root: filepath.Join(tmp, "project")}
	f.mkdir(f.home, ".cache", "builds")
	f.mkdir(f.root)
	// Only this test's own processes are listed: the machine's others may
	// well be unreadable from where tests run, which keeps everything.
	f.mkdir(tmp, "proc")
	if err := os.Symlink("/proc/self", filepath.Join(tmp, "proc", "self")); err != nil {
		t.Fatal(err)
	}
	if len(places) == 0 {
		places = []board.Clearable{{Name: "test builds", Path: "~/.cache/builds/*"}}
	}
	f.env = &Env{
		Home:      f.home,
		Approvals: filepath.Join(tmp, "config", "clearable.json"),
		Log:       filepath.Join(tmp, "clear.log"),
		ProcRoot:  filepath.Join(tmp, "proc"),
		Live:      func() ([]Guard, []string, error) { return nil, nil, nil },
		Free:      func() (int64, error) { return f.free, nil },
		Dir:       tmp,
	}
	f.projects = []Project{{Root: f.root, Places: places}}
	f.approve()
	return f
}

func (f *fixture) approve() {
	f.t.Helper()
	if err := Approve(f.env.Approvals, f.root, f.home, f.projects[0].Places); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) mkdir(parts ...string) string {
	f.t.Helper()
	p := filepath.Join(parts...)
	if err := os.MkdirAll(p, 0o755); err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f *fixture) write(path, content string) {
	f.t.Helper()
	f.mkdir(filepath.Dir(path))
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// build makes an item with one file in it.
func (f *fixture) build(name string) string {
	f.t.Helper()
	p := filepath.Join(f.home, ".cache", "builds", name)
	f.write(filepath.Join(p, "out", "bin"), "data")
	return p
}

func (f *fixture) clear(items ...string) Result {
	f.t.Helper()
	res, err := Clear(f.env, f.projects, Request{Items: items, Who: "director"})
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

// refused asks for arg and requires that it stays, with reason in the answer,
// and that keep still exists.
func (f *fixture) refused(arg, keep, reason string) {
	f.t.Helper()
	res := f.clear(arg)
	if len(res.Items) != 1 || res.Items[0].Removed || res.Items[0].Clearable || !strings.Contains(res.Items[0].Reason, reason) {
		f.t.Fatalf("clear %s = %+v, want a refusal mentioning %q", arg, res.Items, reason)
	}
	if _, err := os.Lstat(keep); err != nil {
		f.t.Fatalf("%s is gone: %v", keep, err)
	}
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func TestClearRemovesAndLogs(t *testing.T) {
	f := newFixture(t)
	item := f.build("a")
	// Read-only folders, as in Go's module cache, go too.
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(item, "out"), 0o755) })
	if err := os.Chmod(filepath.Join(item, "out"), 0o555); err != nil {
		t.Fatal(err)
	}

	dry, err := Clear(f.env, f.projects, Request{Items: []string{item}, DryRun: true})
	if err != nil || len(dry.Items) != 1 || !dry.Items[0].Clearable || dry.Items[0].Removed || !exists(item) {
		t.Fatalf("dry run = %+v, %v", dry, err)
	}
	res := f.clear(item)
	if !res.Items[0].Removed || exists(item) || res.FreedBytes != 4 {
		t.Fatalf("clear = %+v", res)
	}
	log, err := os.ReadFile(f.env.Log)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{item, `"who":"director"`, `"size":4`, `"outcome":"removed"`} {
		if !strings.Contains(string(log), want) {
			t.Errorf("log %s lacks %s", log, want)
		}
	}
}

func TestProtectedContentIsKept(t *testing.T) {
	cases := map[string]struct {
		setup  func(f *fixture, item string)
		reason string
	}{
		"keep marker":        {func(f *fixture, item string) { f.write(filepath.Join(item, "deep", ".keep"), "") }, ".keep"},
		"keep marker above":  {func(f *fixture, item string) { f.write(filepath.Join(filepath.Dir(item), ".keep"), "") }, ".keep"},
		"repository":         {func(f *fixture, item string) { f.mkdir(item, "src", ".git") }, "unlanded"},
		"worktree link file": {func(f *fixture, item string) { f.write(filepath.Join(item, ".git"), "gitdir: x") }, "unlanded"},
		"bare repository": {func(f *fixture, item string) {
			f.write(filepath.Join(item, "r", "HEAD"), "")
			f.mkdir(item, "r", "objects")
			f.mkdir(item, "r", "refs")
		}, "git repository"},
		"board":        {func(f *fixture, item string) { f.mkdir(item, ".board") }, "board"},
		"backup":       {func(f *fixture, item string) { f.write(filepath.Join(item, "db-Backup.sql"), "") }, "backup"},
		"bak file":     {func(f *fixture, item string) { f.write(filepath.Join(item, "x.bak"), "") }, "backup"},
		"unreadable":   {func(f *fixture, item string) { shut(f.t, filepath.Join(item, "out")) }, "cannot read"},
		"server data":  {func(f *fixture, item string) { f.env.Closed = []Guard{{item, "server data"}} }, "server data"},
		"holds data":   {func(f *fixture, item string) { f.env.Closed = []Guard{{filepath.Join(item, "out"), "server data"}} }, "holds"},
		"inside data":  {func(f *fixture, item string) { f.env.Closed = []Guard{{filepath.Dir(item), "server data"}} }, "inside"},
		"holds a root": {func(f *fixture, item string) { f.env.Roots = []Guard{{filepath.Join(item, "out"), "a checkout"}} }, "holds"},
		"running work": {func(f *fixture, item string) {
			f.env.Live = func() ([]Guard, []string, error) { return []Guard{{item, "a running worker"}}, nil, nil }
		}, "running worker"},
		"job command": {func(f *fixture, item string) {
			f.env.Live = func() ([]Guard, []string, error) { return nil, []string{"run " + item + "/out/bin"}, nil }
		}, "job"},
		"liveness unknown": {func(f *fixture, _ string) {
			f.env.Live = func() ([]Guard, []string, error) { return nil, nil, os.ErrPermission }
		}, "cannot tell"},
		"no process list": {func(f *fixture, _ string) { f.env.ProcRoot = filepath.Join(f.home, "noproc") }, "cannot read the mount table"},
		"log unwritable":  {func(f *fixture, _ string) { f.env.Log = f.home }, "removal log"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			item := f.build("a")
			tc.setup(f, item)
			f.refused(item, item, tc.reason)
		})
	}
}

func shut(t *testing.T, p string) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
}

// A process that cannot be inspected keeps the item, unless it is one of the
// known login daemons.
func TestUnreadableProcessKeeps(t *testing.T) {
	f := newFixture(t)
	item := f.build("a")
	proc := filepath.Join(f.home, "proc")
	f.write(filepath.Join(proc, "self", "mountinfo"), "")
	f.write(filepath.Join(proc, "7", "status"), "Name:\tx\n")
	f.write(filepath.Join(proc, "7", "comm"), "mystery\n")
	f.mkdir(proc, "7", "fd")
	shut(t, filepath.Join(proc, "7", "fd"))
	f.env.ProcRoot = proc
	f.refused(item, item, "cannot be inspected")

	f.write(filepath.Join(proc, "7", "comm"), "ssh-agent\n")
	if res := f.clear(item); !res.Items[0].Removed {
		t.Fatalf("clear = %+v", res.Items)
	}
}

// child runs a shell that holds something and waits to be told to stop, and
// lists it among the fixture's processes.
func (f *fixture) child(t *testing.T, dir, script string, args ...string) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{"-c", script + "; echo ready; read _", "sh"}, args...)...)
	cmd.Dir = dir
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		_ = cmd.Wait()
	})
	if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	pid := strconv.Itoa(cmd.Process.Pid)
	if err := os.Symlink(filepath.Join("/proc", pid), filepath.Join(f.env.ProcRoot, pid)); err != nil {
		t.Fatal(err)
	}
}

// The caller names what it clears: the CLI and the shell around it are not
// users of the item, or nothing could be cleared by name.
func TestCallersCommandLineIsNotUse(t *testing.T) {
	for name, line := range map[string]string{
		"the CLI":         "/home/u/.local/bin/kanban disk clear ",
		"a shell":         "eval 'kanban disk clear --json ",
		"with root flags": "kanban --server http://x disk clear ",
		"timeout around":  "timeout 60 kanban disk clear --dry-run ",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			item := f.build("a")
			f.child(t, f.home, ":", line+item)
			if res := f.clear(item); !res.Items[0].Removed {
				t.Fatalf("clear = %+v", res.Items)
			}
		})
	}
	t.Run("still working in it", func(t *testing.T) {
		f := newFixture(t)
		item := f.build("a")
		f.child(t, filepath.Join(item, "out"), ":", "kanban disk clear "+item)
		f.refused(item, item, "is using it")
	})
}

func TestInUseIsKept(t *testing.T) {
	cases := map[string]func(t *testing.T, f *fixture, item string){
		"working directory": func(t *testing.T, f *fixture, item string) { f.child(t, filepath.Join(item, "out"), ":") },
		"open file": func(t *testing.T, f *fixture, item string) {
			f.child(t, f.home, `exec 3< "$1"`, filepath.Join(item, "out", "bin"))
		},
		"open through a symlink": func(t *testing.T, f *fixture, item string) {
			link := filepath.Join(f.home, "route")
			if err := os.Symlink(item, link); err != nil {
				t.Fatal(err)
			}
			f.child(t, f.home, `exec 3< "$1"`, filepath.Join(link, "out", "bin"))
		},
		"command line": func(t *testing.T, f *fixture, item string) { f.child(t, f.home, ":", "--dir="+item) },
	}
	for name, start := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			item := f.build("a")
			start(t, f, item)
			f.refused(item, item, "process")
		})
		// The same, starting after the first checks have passed.
		t.Run(name+" after the check", func(t *testing.T) {
			f := newFixture(t)
			item := f.build("a")
			started := false
			f.env.BeforeRename = func(string) {
				started = true
				start(t, f, item)
			}
			f.refused(item, filepath.Join(item, "out", "bin"), "process")
			if !started {
				t.Fatal("the process was never started")
			}
		})
	}
}

func TestBusyProgramKeeps(t *testing.T) {
	f := newFixture(t, board.Clearable{Name: "c", Path: "~/.cache/builds/*", Busy: []string{"sh"}})
	item := f.build("a")
	f.child(t, f.home, ":")
	f.refused(item, item, "uses this place")
}

func TestKeepMarkerAddedAfterTheCheck(t *testing.T) {
	f := newFixture(t)
	item := f.build("a")
	f.env.BeforeRename = func(p string) { f.write(filepath.Join(p, ".keep"), "") }
	f.refused(item, filepath.Join(item, "out", "bin"), ".keep")
}

// An item swapped between the check and the removal is not the one that
// passed.
func TestSwapAfterTheCheck(t *testing.T) {
	f := newFixture(t)
	item := f.build("a")
	precious := f.mkdir(f.home, "precious")
	f.write(filepath.Join(precious, "work"), "w")
	f.env.BeforeRename = func(p string) {
		if err := os.Rename(p, p+".moved"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(precious, p); err != nil {
			t.Fatal(err)
		}
	}
	f.refused(item, filepath.Join(precious, "work"), "symlink")
	if !exists(item+".moved/out/bin") || !exists(item) {
		t.Fatal("something was removed")
	}
}

func TestParentSwapAfterTheCheck(t *testing.T) {
	f := newFixture(t)
	item := f.build("a")
	elsewhere := f.mkdir(f.home, "elsewhere")
	f.write(filepath.Join(elsewhere, "a", "work"), "w")
	builds := filepath.Dir(item)
	f.env.BeforeRename = func(string) {
		if err := os.Rename(builds, builds+".moved"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, builds); err != nil {
			t.Fatal(err)
		}
	}
	res := f.clear(item)
	if res.Items[0].Removed || !exists(filepath.Join(elsewhere, "a", "work")) {
		t.Fatalf("clear = %+v", res.Items)
	}
}

func TestSymlinksAndDotDot(t *testing.T) {
	f := newFixture(t)
	item := f.build("a")
	builds := filepath.Dir(item)
	outside := f.mkdir(f.home, "work")
	f.write(filepath.Join(outside, "file"), "w")
	link := filepath.Join(builds, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	f.refused(link, filepath.Join(outside, "file"), "symlink")
	f.refused(link+"/", filepath.Join(outside, "file"), "symlink")
	f.refused(outside, outside, "not an item")
	f.refused(builds+"/../../work", outside, "not an item")
	// "link/.." is the parent of the link's target, not of the link.
	f.refused(link+"/../work", outside, "not an item")
	f.refused(builds, builds, "not an item")
	f.refused("a", item, "absolute")

	// A link inside an item is removed as a link; its target stays.
	if err := os.Symlink(outside, filepath.Join(item, "out", "link")); err != nil {
		t.Fatal(err)
	}
	if res := f.clear(builds + "/../builds/a"); !res.Items[0].Removed || !exists(filepath.Join(outside, "file")) {
		t.Fatalf("clear = %+v", res.Items)
	}
}

// The director can move folders inside its caches, so the folder a place
// starts in must still be the one the user approved.
func TestPlaceRepointedAfterApproval(t *testing.T) {
	f := newFixture(t)
	builds := filepath.Join(f.home, ".cache", "builds")
	f.write(filepath.Join(f.home, "work", "a", "file"), "w")
	if err := os.Remove(builds); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.home, "work"), builds); err != nil {
		t.Fatal(err)
	}
	f.refused(filepath.Join(builds, "a"), filepath.Join(f.home, "work", "a", "file"), "as approved")
}

func TestOnlyApprovedEntries(t *testing.T) {
	f := newFixture(t)
	item := f.build("a")
	f.write(filepath.Join(f.home, "work", "a", "file"), "w")
	// board.json changes after the user's approval.
	f.projects[0].Places = []board.Clearable{{Name: "test builds", Path: "~/work/*"}}
	f.refused(filepath.Join(f.home, "work", "a"), filepath.Join(f.home, "work", "a"), "not approved")
	f.projects[0].Places = []board.Clearable{{Name: "test builds", Path: "~/.cache/builds/*", Busy: []string{"x"}}}
	f.refused(item, item, "not approved")
	// A broken list permits nothing.
	f.write(f.env.Approvals, "{")
	if _, err := Clear(f.env, f.projects, Request{Items: []string{item}}); err == nil || !exists(item) {
		t.Fatalf("broken list: %v", err)
	}
}

func TestGitCheckoutRules(t *testing.T) {
	f := newFixture(t, board.Clearable{Name: "targets", Path: "target*"})
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", f.root}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q")
	f.write(filepath.Join(f.root, ".gitignore"), "target/\ntarget-tracked/\n")
	for _, name := range []string{"target", "target-tracked", "target-new"} {
		f.write(filepath.Join(f.root, name, "f"), "x")
	}
	git("add", "-f", "target-tracked/f")

	f.refused(filepath.Join(f.root, "target-tracked"), filepath.Join(f.root, "target-tracked", "f"), "uncommitted")
	f.refused(filepath.Join(f.root, "target-new"), filepath.Join(f.root, "target-new", "f"), "uncommitted")
	ignored := filepath.Join(f.root, "target")
	if res := f.clear(ignored); !res.Items[0].Removed {
		t.Fatalf("ignored build output = %+v", res.Items)
	}

	// git that cannot answer keeps the item.
	f.write(ignored+"/f", "x")
	f.write(filepath.Join(f.root, ".git", "index"), "junk")
	f.refused(ignored, ignored, "cannot ask git")
}

func TestKeepNewestAndUntil(t *testing.T) {
	f := newFixture(t,
		board.Clearable{Name: "dear", Path: "~/.cache/dear/*", RebuildCost: 9},
		board.Clearable{Name: "builds", Path: "~/.cache/builds/*", RebuildCost: 1, KeepNewest: 1},
	)
	dear := filepath.Join(f.home, ".cache", "dear", "d")
	f.write(filepath.Join(dear, "f"), "0123456789")
	old, newer := f.build("old"), f.build("new")
	past := time.Now().Add(-time.Hour)
	for _, p := range []string{old, filepath.Join(old, "out"), filepath.Join(old, "out", "bin")} {
		if err := os.Chtimes(p, past, past); err != nil {
			t.Fatal(err)
		}
	}
	f.refused(newer, newer, "newest")
	// Free space rises as things go.
	f.env.Free = func() (int64, error) {
		if exists(old) {
			return 0, nil
		}
		return 4, nil
	}

	res, err := Clear(f.env, f.projects, Request{UntilFree: 4})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Path != old || exists(old) || !exists(dear) || !exists(newer) {
		t.Fatalf("until = %+v", res)
	}
	res, err = Clear(f.env, f.projects, Request{UntilFree: GB})
	if err != nil {
		t.Fatal(err)
	}
	if !exists(dear) || !exists(newer) || len(res.Warnings) == 0 {
		t.Fatalf("until more = %+v", res)
	}
	if len(res.Items) != 1 || res.Items[0].Path != dear || res.Items[0].Clearable || !res.Items[0].Costly || res.Items[0].Cost != 9 {
		t.Fatalf("until more items = %+v", res.Items)
	}
}

func TestUntilSkipsCostlyAndMatchesDryRun(t *testing.T) {
	f := newFixture(t,
		board.Clearable{Name: "cheap", Path: "~/.cache/builds/*", RebuildCost: 1},
		board.Clearable{Name: "mid", Path: "~/.cache/mid/*", RebuildCost: HighRebuildCost - 1},
		board.Clearable{Name: "dear", Path: "~/.cache/dear/*", RebuildCost: HighRebuildCost},
	)
	cheap := f.build("c")
	mid := filepath.Join(f.home, ".cache", "mid", "m")
	f.write(filepath.Join(mid, "f"), "01234567") // 8 bytes
	dear := filepath.Join(f.home, ".cache", "dear", "d")
	f.write(filepath.Join(dear, "f"), "0123456789abcdef") // 16 bytes

	// Report marks costly items while leaving them clearable when named.
	report, err := Report(f.env, f.projects)
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]Item{}
	for _, it := range report {
		byPath[it.Path] = it
	}
	if !byPath[dear].Clearable || !byPath[dear].Costly || byPath[dear].Cost != HighRebuildCost {
		t.Fatalf("report dear = %+v", byPath[dear])
	}
	if byPath[mid].Costly || byPath[cheap].Costly {
		t.Fatalf("report marked non-costly item as costly: mid=%+v cheap=%+v", byPath[mid], byPath[cheap])
	}

	// Target reached with cheap items alone: costly item is not touched or warned.
	reached, err := Clear(f.env, f.projects, Request{UntilFree: 4, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(reached.Items) != 1 || reached.Items[0].Path != cheap || len(reached.Warnings) != 0 {
		t.Fatalf("reached dry-run = %+v", reached)
	}

	// Target unreachable without the costly item: dry-run and real run pick the
	// same items, clear cheap + mid, skip and report dear with size and cost.
	f.env.Free = func() (int64, error) {
		var freed int64
		if !exists(cheap) {
			freed += 4
		}
		if !exists(mid) {
			freed += 8
		}
		if !exists(dear) {
			freed += 16
		}
		return freed, nil
	}
	dry, err := Clear(f.env, f.projects, Request{UntilFree: 20, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !exists(cheap) || !exists(mid) || !exists(dear) {
		t.Fatalf("dry-run removed something")
	}
	realRes, err := Clear(f.env, f.projects, Request{UntilFree: 20, Who: "director"})
	if err != nil {
		t.Fatal(err)
	}
	if exists(cheap) || exists(mid) || !exists(dear) {
		t.Fatalf("after real --until: cheap=%v mid=%v dear=%v", exists(cheap), exists(mid), exists(dear))
	}
	if dry.FreedBytes != 12 || realRes.FreedBytes != 12 {
		t.Fatalf("freed dry=%d real=%d, want 12", dry.FreedBytes, realRes.FreedBytes)
	}
	if len(dry.Items) != 3 || len(realRes.Items) != 3 {
		t.Fatalf("items dry=%+v real=%+v", dry.Items, realRes.Items)
	}
	for i := range dry.Items {
		if dry.Items[i].Path != realRes.Items[i].Path ||
			dry.Items[i].Size != realRes.Items[i].Size ||
			dry.Items[i].Cost != realRes.Items[i].Cost ||
			dry.Items[i].Costly != realRes.Items[i].Costly ||
			dry.Items[i].Clearable != realRes.Items[i].Clearable ||
			dry.Items[i].Reason != realRes.Items[i].Reason {
			t.Fatalf("dry-run mismatch at %d: dry=%+v real=%+v", i, dry.Items[i], realRes.Items[i])
		}
	}
	skipped := realRes.Items[2]
	if skipped.Path != dear || skipped.Removed || skipped.Clearable || !skipped.Costly || skipped.Size != 16 || skipped.Cost != HighRebuildCost {
		t.Fatalf("skipped costly item = %+v", skipped)
	}
	if !strings.Contains(skipped.Reason, "rebuild cost") || !strings.Contains(skipped.Reason, "8") {
		t.Fatalf("skipped reason = %q", skipped.Reason)
	}
	if len(realRes.Warnings) != 1 || realRes.Warnings[0] != dry.Warnings[0] || !strings.Contains(realRes.Warnings[0], "costly") {
		t.Fatalf("warnings dry=%q real=%q", dry.Warnings, realRes.Warnings)
	}

	// Naming the costly item explicitly still clears it.
	named := f.clear(dear)
	if len(named.Items) != 1 || !named.Items[0].Removed || exists(dear) {
		t.Fatalf("named clear = %+v", named)
	}
}
