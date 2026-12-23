package disk

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
)

// madeUp is a process in a made-up proc folder that cannot be inspected.
type madeUp struct {
	pid, parent           int
	name, cgroup, cmdline string
}

func (f *fixture) process(t *testing.T, p madeUp) {
	t.Helper()
	dir := filepath.Join(f.env.ProcRoot, strconv.Itoa(p.pid))
	f.write(filepath.Join(dir, "status"), "Name:\t"+p.name+"\nPPid:\t"+strconv.Itoa(max(p.parent, 1))+"\n")
	f.write(filepath.Join(dir, "comm"), p.name+"\n")
	f.write(filepath.Join(dir, "cgroup"), "0::/user.slice/"+p.cgroup+"\n")
	f.write(filepath.Join(dir, "cmdline"), p.cmdline)
	f.mkdir(dir, "fd")
	shut(t, filepath.Join(dir, "fd"))
}

func (f *fixture) end(pid int) {
	f.t.Helper()
	dir := filepath.Join(f.env.ProcRoot, strconv.Itoa(pid))
	if err := os.Chmod(filepath.Join(dir, "fd"), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		f.t.Fatal(err)
	}
}

func TestExcusedProcesses(t *testing.T) {
	f := newFixture(t, board.Clearable{Name: "c", Path: "~/.cache/builds/*", Busy: []string{"go"}})
	item := f.build("a")
	desktop := []madeUp{
		{pid: 10, name: ".gnome-keyring-", cgroup: "session-1.scope"},
		{pid: 11, name: "sway", cgroup: "session-1.scope"},
		{pid: 12, name: "sway", cgroup: "session-1.scope"},
	}
	never := []struct {
		p   madeUp
		why string
	}{
		{madeUp{pid: 20, name: "go"}, "busy"},
		{madeUp{pid: 21, name: "UnrealEditor"}, "Unreal"},
		{madeUp{pid: 22, name: "dotnet", cmdline: "dotnet\x00/x/Engine/Binaries/DotNET/b.dll"}, "Unreal"},
		{madeUp{pid: 23, name: "bwrap", cgroup: "app.slice/kanban-job-4-x.service"}, "job or session"},
		{madeUp{pid: 24, name: "rootlesskit", cgroup: "app.slice/kanban.service"}, "job or session"},
		{madeUp{pid: 25, name: "ssh-agent", cgroup: "app.slice/kanban.service"}, "job or session"},
		{madeUp{pid: 28, name: "sleep", cgroup: "app.slice/kanban-pty-4-agent-x.scope"}, "job or session"},
		// Below a session's terminal holder, by parent.
		{madeUp{pid: 27, parent: 26, name: "slirp4netns"}, "job or session"},
	}
	for _, p := range desktop {
		f.process(t, p)
	}
	f.write(filepath.Join(f.env.ProcRoot, "26", "status"), "PPid:\t1\nUid:\t999999999\n")
	f.write(filepath.Join(f.env.ProcRoot, "26", "cmdline"), "kanban\x00_pty-hold\x00")
	for _, n := range never {
		f.process(t, n.p)
	}

	// Every one is named once, on one line.
	res := f.clear(item)
	if res.Items[0].Removed {
		t.Fatal("cleared with uninspectable processes")
	}
	for _, want := range []string{".gnome-keyring- (pid 10)", "sway (pid 11, 12)", "kanban disk allow", "bwrap (pid 23"} {
		if strings.Count(res.Blocked, want) != 1 {
			t.Errorf("blocked line %q should name %q once", res.Blocked, want)
		}
	}
	if strings.Contains(res.Blocked, "\n") {
		t.Errorf("not one line: %q", res.Blocked)
	}

	recorded, added, refused, err := Excuse(f.env.Approvals, f.env.ProcRoot, f.projects[0].Places, false)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".gnome-keyring-", "sway"}
	if !slices.Equal(recorded, want) || !slices.Equal(added, want) {
		t.Fatalf("recorded %v, added %v", recorded, added)
	}
	for _, n := range never {
		i := slices.IndexFunc(refused, func(b Blocker) bool { return slices.Contains(b.PIDs, n.p.pid) })
		if i < 0 || !strings.Contains(refused[i].Never, n.why) {
			t.Errorf("%s (pid %d): refused = %v, want %q", n.p.name, n.p.pid, refused, n.why)
		}
	}
	// Still kept while the others run.
	if res := f.clear(item); res.Items[0].Removed || strings.Contains(res.Blocked, "sway") {
		t.Fatalf("clear = %+v", res)
	}

	// Editing the file by hand does not excuse them.
	a, err := loadApprovals(f.env.Approvals)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range never {
		a.Excused = append(a.Excused, n.p.name)
	}
	if err := a.save(f.env.Approvals); err != nil {
		t.Fatal(err)
	}
	for _, n := range never {
		f.end(n.p.pid)
	}
	for _, n := range never {
		f.process(t, n.p)
		reason := "cannot be inspected"
		if n.why == "busy" {
			reason = "uses this place"
		}
		f.refused(item, item, reason)
		f.end(n.p.pid)
	}

	// Only the recorded ones remain: cleared.
	if res := f.clear(item); !res.Items[0].Removed || res.Blocked != "" {
		t.Fatalf("clear = %+v", res)
	}

	if recorded, _, _, err := Excuse(f.env.Approvals, filepath.Join(f.home, ".cache"), nil, true); err != nil || len(recorded) != 0 {
		t.Fatalf("forget: %v, %v", recorded, err)
	}
}

// Each is shaped like a real folder the protections must not keep once the
// user has approved the place as tool-made, and must keep without that.
func TestToolMadeNames(t *testing.T) {
	cases := map[string]struct{ path, file, reason string }{
		"go module cache": {"~/go/pkg/mod", "go/pkg/mod/modernc.org/sqlite@v1.62.0/backup.go", "backup"},
		"bun cache":       {"~/.bun/install/cache", ".bun/install/cache/re-resizable@6.11.2@@@1/lib/.keep", ".keep"},
		"played game build": {
			"~/.cache/opencycle/out/package_*",
			".cache/opencycle/out/package_1/Linux/Veloverse/Saved/Logs/Veloverse-backup-2026.12.01.log", "backup",
		},
	}
	for name, tc := range cases {
		for _, toolMade := range []bool{false, true} {
			t.Run(name+" tool_made="+strconv.FormatBool(toolMade), func(t *testing.T) {
				f := newFixture(t, board.Clearable{Name: "c", Path: tc.path, ToolMade: toolMade})
				file := filepath.Join(f.home, tc.file)
				f.write(file, "x")
				f.approve()
				item := filepath.Join(f.home, strings.TrimPrefix(tc.path, "~/"))
				item = strings.Replace(item, "package_*", "package_1", 1)
				if !toolMade {
					f.refused(item, file, tc.reason)
				} else if res := f.clear(item); !res.Items[0].Removed {
					t.Fatalf("clear = %+v", res.Items)
				}
			})
		}
	}
}

// Being tool-made loosens nothing else, and nothing near the top.
func TestToolMadeStillProtects(t *testing.T) {
	cases := map[string]struct{ file, reason string }{
		"keep at the first level":   {".keep", ".keep"},
		"backup at the first level": {"backup-db", "backup"},
		"bak at the first level":    {"x.bak", "backup"},
		"deep repository":           {"a/b/c/.git/HEAD", "unlanded"},
		"deep board":                {"a/b/c/.board/board.json", "board"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, board.Clearable{Name: "c", Path: "~/.cache/builds/*", ToolMade: true})
			item := f.build("a")
			f.write(filepath.Join(item, tc.file), "x")
			f.refused(item, filepath.Join(item, tc.file), tc.reason)
		})
	}
	t.Run("keep above", func(t *testing.T) {
		f := newFixture(t, board.Clearable{Name: "c", Path: "~/.cache/builds/*", ToolMade: true})
		item := f.build("a")
		f.write(filepath.Join(f.home, ".cache", ".keep"), "")
		f.refused(item, item, ".keep")
	})
	t.Run("deep bare repository", func(t *testing.T) {
		f := newFixture(t, board.Clearable{Name: "c", Path: "~/.cache/builds/*", ToolMade: true})
		item := f.build("a")
		f.write(filepath.Join(item, "x", "r", "HEAD"), "")
		f.mkdir(item, "x", "r", "objects")
		f.mkdir(item, "x", "r", "refs")
		f.refused(item, item, "git repository")
	})
	t.Run("deep unreadable", func(t *testing.T) {
		f := newFixture(t, board.Clearable{Name: "c", Path: "~/.cache/builds/*", ToolMade: true})
		item := f.build("a")
		f.mkdir(item, "x", "shut")
		shut(t, filepath.Join(item, "x", "shut"))
		f.refused(item, item, "cannot read")
	})
	t.Run("approval without the field", func(t *testing.T) {
		f := newFixture(t)
		item := f.build("a")
		f.write(filepath.Join(item, "a", "b", ".keep"), "")
		f.projects[0].Places[0].ToolMade = true
		f.refused(item, item, "not approved")
	})
}
