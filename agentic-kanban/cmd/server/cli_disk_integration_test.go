package server

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/disk"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

type allowEnv struct {
	t         *testing.T
	server    *kanbantest.Env
	home      string
	approvals string
}

// newAllowEnv points the CLI at a real server and a made-up home.
func newAllowEnv(t *testing.T) *allowEnv {
	t.Helper()
	server := kanbantest.New(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("KANBAN_CONFIG", "")
	t.Setenv("KANBAN_URL", server.Server.URL)
	t.Setenv("KANBAN_API_URL", "")
	t.Setenv("KANBAN_SESSION_ID", "")
	t.Setenv("KANBAN_ACTOR", "")
	return &allowEnv{t: t, server: server, home: home, approvals: filepath.Join(home, ".config", "kanban", "clearable.json")}
}

// board adds a board whose board.json declares a place of each name, and
// returns its project folder.
func (e *allowEnv) board(slug string, places ...string) string {
	e.t.Helper()
	root, err := filepath.EvalSymlinks(e.t.TempDir())
	if err != nil {
		e.t.Fatal(err)
	}
	b := &db.Board{Name: slug, Slug: slug, RepoPath: root, WorktreeRoot: filepath.Join(e.server.Dir, "wt", slug), BaseBranch: "main"}
	if err := e.server.Store.CreateBoard(context.Background(), b); err != nil {
		e.t.Fatal(err)
	}
	e.declare(root, places...)
	return root
}

func (e *allowEnv) declare(root string, places ...string) {
	e.t.Helper()
	list := make([]string, 0, len(places))
	for _, p := range places {
		list = append(list, `{"name":"`+p+`","path":"~/.cache/`+p+`/*"}`)
	}
	file := filepath.Join(root, ".board", "board.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		e.t.Fatal(err)
	}
	data := `{"version":1,"name":"b","columns":["Backlog"],"clearable":[` + strings.Join(list, ",") + `]}`
	if err := os.WriteFile(file, []byte(data), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *allowEnv) allow(args ...string) (string, error) {
	cmd := diskCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append([]string{"allow"}, args...))
	err := cmd.Execute()
	return out.String(), err
}

// approved lists the approved place names of each project.
func (e *allowEnv) approved() map[string][]string {
	e.t.Helper()
	var file struct {
		Places map[string][]struct {
			Name string `json:"name"`
		} `json:"places"`
	}
	data, err := os.ReadFile(e.approvals)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := json.Unmarshal(data, &file); err != nil {
		e.t.Fatal(err)
	}
	out := map[string][]string{}
	for root, places := range file.Places {
		for _, p := range places {
			out[root] = append(out[root], p.Name)
		}
	}
	return out
}

func wantOutput(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

// Approving is the user's: a session is refused and writes nothing, with or
// without a folder.
func TestDiskAllowRefusesSessions(t *testing.T) {
	e := newAllowEnv(t)
	root := e.board("one", "builds")
	for _, v := range []string{"KANBAN_SESSION_ID", "KANBAN_ACTOR"} {
		t.Setenv("KANBAN_SESSION_ID", "")
		t.Setenv("KANBAN_ACTOR", "")
		t.Setenv(v, "x")
		for _, args := range [][]string{{root}, nil} {
			if _, err := e.allow(args...); err == nil {
				t.Fatalf("allowed %v with %s set", args, v)
			}
			if _, err := os.Stat(e.approvals); !os.IsNotExist(err) {
				t.Fatalf("approvals written: %v", err)
			}
		}
	}
}

// report prints what is left to do before anything else.
func TestDiskReportSaysFirstWhatIsLeft(t *testing.T) {
	e := newAllowEnv(t)
	root := e.board("one")
	report := func() string {
		cmd := diskCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"report"})
		if err := cmd.Execute(); err != nil {
			t.Fatal(err, out.String())
		}
		first, _, _ := strings.Cut(out.String(), "\n")
		return first
	}
	if got := report(); !strings.Contains(got, "no board declares") || !strings.HasSuffix(got, "kanban disk allow") {
		t.Fatalf("first line = %q", got)
	}
	e.declare(root, "builds")
	if got := report(); !strings.Contains(got, "await your approval") || !strings.HasSuffix(got, "kanban disk allow") {
		t.Fatalf("first line = %q", got)
	}
}

// With nothing declared, allow says so, names what it read and writes nothing:
// it used to write empty places and excuse processes, and look like it worked.
func TestDiskAllowNothingDeclared(t *testing.T) {
	e := newAllowEnv(t)
	root := e.board("one")
	file := filepath.Join(root, ".board", "board.json")
	for _, args := range [][]string{{root}, nil, {"--forget-processes"}} {
		out, err := e.allow(args...)
		if err == nil || !strings.Contains(err.Error(), "nothing was approved") {
			t.Fatalf("allow %v: %v", args, err)
		}
		wantOutput(t, out, file, `under "clearable"`, "docs/guide/disk.md")
		if _, err := os.Stat(e.approvals); !os.IsNotExist(err) {
			t.Fatalf("approvals written: %v", err)
		}
	}
}

func TestDiskAllowOneBoard(t *testing.T) {
	e := newAllowEnv(t)
	root := e.board("one", "builds")
	out, err := e.allow()
	if err != nil {
		t.Fatal(err, out)
	}
	wantOutput(t, out, root, "builds: ~/.cache/builds/*")
	if got := e.approved(); len(got) != 1 || strings.Join(got[root], " ") != "builds" {
		t.Fatalf("approved = %v", got)
	}

	// Taking the list away withdraws the approval, and says so.
	e.declare(root)
	out, err = e.allow()
	if err == nil {
		t.Fatal("nothing declared, but it succeeded")
	}
	wantOutput(t, out, "withdrawn")
	if got := e.approved(); len(got) != 0 {
		t.Fatalf("approved = %v", got)
	}
}

func TestDiskAllowEveryBoard(t *testing.T) {
	e := newAllowEnv(t)
	one := e.board("one", "builds")
	two := e.board("two", "packages", "derived")
	none := e.board("none")
	out, err := e.allow()
	if err != nil {
		t.Fatal(err, out)
	}
	wantOutput(t, out, "builds: ~/.cache/builds/*", "packages: ~/.cache/packages/*", "derived: ~/.cache/derived/*",
		filepath.Join(one, ".board", "board.json"), filepath.Join(two, ".board", "board.json"),
		filepath.Join(none, ".board", "board.json")+" declares no clearable places")
	got := e.approved()
	if len(got) != 2 || strings.Join(got[one], " ") != "builds" || strings.Join(got[two], " ") != "packages derived" {
		t.Fatalf("approved = %v", got)
	}

	// A board that cannot be read is reported; the others are still approved.
	if err := os.WriteFile(filepath.Join(none, ".board", "board.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.declare(one, "newer")
	out, err = e.allow()
	if err == nil {
		t.Fatal("an unreadable board went unreported")
	}
	wantOutput(t, out, "not approved", none)
	if got := e.approved(); strings.Join(got[one], " ") != "newer" {
		t.Fatalf("approved = %v", got)
	}
}

func TestDiskAllowFolder(t *testing.T) {
	e := newAllowEnv(t)
	one := e.board("one", "builds")
	e.board("two", "packages")
	// No server is needed for one project.
	t.Setenv("KANBAN_URL", "http://127.0.0.1:1")
	if _, err := e.allow(); err == nil || !strings.Contains(err.Error(), "project folder") {
		t.Fatalf("allow without a server: %v", err)
	}
	out, err := e.allow(one)
	if err != nil {
		t.Fatal(err, out)
	}
	if got := e.approved(); len(got) != 1 || strings.Join(got[one], " ") != "builds" {
		t.Fatalf("approved = %v", got)
	}
	if strings.Contains(out, "packages") {
		t.Fatalf("another board was shown:\n%s", out)
	}
}

func TestDiskClearHelpReportAndCostlyItem(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	proc := filepath.Join(tmp, "proc")
	if err := os.MkdirAll(proc, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/proc/self", filepath.Join(proc, "self")); err != nil {
		t.Fatal(err)
	}
	server := kanbantest.NewWithOptions(t, kanbantest.Options{ProcRoot: proc})
	home := filepath.Join(tmp, "home")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("KANBAN_CONFIG", "")
	t.Setenv("KANBAN_URL", server.Server.URL)
	t.Setenv("KANBAN_API_URL", "")
	t.Setenv("KANBAN_SESSION_ID", "")
	t.Setenv("KANBAN_ACTOR", "")
	e := &allowEnv{t: t, server: server, home: home, approvals: filepath.Join(home, ".config", "kanban", "clearable.json")}

	run := func(args ...string) (string, error) {
		cmd := diskCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}

	// Help text states that --until leaves high rebuild cost items alone.
	help, err := run("clear", "--help")
	if err != nil {
		t.Fatal(err, help)
	}
	wantOutput(t, help, "high rebuild cost", "rebuild_cost >= "+strconv.Itoa(disk.HighRebuildCost))

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &db.Board{Name: "costly", Slug: "costly", RepoPath: root, WorktreeRoot: filepath.Join(server.Dir, "wt", "costly"), BaseBranch: "main"}
	if err := server.Store.CreateBoard(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	declare := `{"version":1,"name":"costly","columns":["Backlog"],"clearable":[` +
		`{"name":"cheap","path":"~/.cache/cheap/*","rebuild_cost":1},` +
		`{"name":"ddc","path":"~/.cache/ddc/*","rebuild_cost":8}]}`
	file := filepath.Join(root, ".board", "board.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(declare), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := e.allow(root); err != nil {
		t.Fatal(err, out)
	}

	cheap := filepath.Join(home, ".cache", "cheap", "a")
	ddc := filepath.Join(home, ".cache", "ddc", "cache")
	for p, content := range map[string]string{
		filepath.Join(cheap, "f"): "1234",
		filepath.Join(ddc, "f"):   "0123456789",
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Report marks costly items with their rebuild cost.
	reportOut, err := run("report")
	if err != nil {
		t.Fatal(err, reportOut)
	}
	wantOutput(t, reportOut, ddc, "costly: rebuild cost 8")

	// --until skips costly items and --dry-run matches the real run's choice.
	dryOut, err := run("clear", "--until", "999999", "--dry-run")
	if err != nil {
		t.Fatal(err, dryOut)
	}
	wantOutput(t, dryOut, "would remove", cheap, "keep", ddc, "high rebuild cost (8)", "GB", "warning:")

	realOut, err := run("clear", "--until", "999999")
	if err != nil {
		t.Fatal(err, realOut)
	}
	wantOutput(t, realOut, "removed", cheap, "keep", ddc, "high rebuild cost (8)", "GB", "warning:")
	if _, err := os.Stat(cheap); !os.IsNotExist(err) {
		t.Fatalf("cheap item should be removed: %v", err)
	}
	if _, err := os.Stat(ddc); err != nil {
		t.Fatalf("costly item should still exist: %v", err)
	}

	// Naming the costly item clears it.
	namedOut, err := run("clear", ddc)
	if err != nil {
		t.Fatal(err, namedOut)
	}
	wantOutput(t, namedOut, "removed", ddc)
	if _, err := os.Stat(ddc); !os.IsNotExist(err) {
		t.Fatalf("named costly item should be removed: %v", err)
	}
}
