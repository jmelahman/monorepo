package api_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/disk"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

func decodeDisk(t *testing.T, resp *http.Response, status int, res *disk.Result) {
	t.Helper()
	defer resp.Body.Close()
	if resp.StatusCode != status {
		t.Fatalf("status = %d, want %d", resp.StatusCode, status)
	}
	if status == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(res); err != nil {
			t.Fatal(err)
		}
	}
}

// The clearing routes against made-up folders in a temporary home.
func TestDiskClearRoutes(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("KANBAN_CONFIG", "")
	// Only this process is listed: others may be unreadable where tests run,
	// which keeps everything.
	proc := filepath.Join(tmp, "proc")
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(proc, ".keep"), "")
	if err := os.Symlink("/proc/self", filepath.Join(proc, "self")); err != nil {
		t.Fatal(err)
	}
	e := newEnvWith(t, kanbantest.Options{ProcRoot: proc})
	b := e.seedBoard("Disk")

	item := filepath.Join(home, ".cache", "builds", "a")
	write(filepath.Join(item, "bin"), "data")
	places := []board.Clearable{
		{Name: "builds", Path: "~/.cache/builds/*"},
		{Name: "data", Path: filepath.Join(e.dir, "*")},
	}
	declare := `{"version":1,"name":"Disk","columns":["Backlog"],"clearable":[{"name":"builds","path":"~/.cache/builds/*"},{"name":"data","path":"` + e.dir + `/*"}]}`
	write(filepath.Join(b.RepoPath, ".board", "board.json"), declare)

	post := func(body map[string]any, headers map[string]string, status int) disk.Result {
		t.Helper()
		var res disk.Result
		decodeDisk(t, e.sendAs(http.MethodPost, "/api/disk/clear", body, headers), status, &res)
		return res
	}
	ask := map[string]any{"items": []string{item}}

	// Declared but not approved by the user: kept.
	res := post(ask, nil, http.StatusOK)
	if res.Items[0].Removed || !strings.Contains(res.Items[0].Reason, "not approved") {
		t.Fatalf("unapproved = %+v", res)
	}
	approvals, err := disk.ApprovalsPath()
	if err != nil || !strings.HasPrefix(approvals, home) {
		t.Fatalf("approvals path %q: %v", approvals, err)
	}
	if err := disk.Approve(approvals, b.RepoPath, home, places); err != nil {
		t.Fatal(err)
	}

	post(ask, map[string]string{api.SessionIDHeader: "1"}, http.StatusForbidden)
	post(ask, map[string]string{api.ActorHeader: "worker"}, http.StatusForbidden)
	post(map[string]any{}, nil, http.StatusBadRequest)

	// The server's data stays, though declared and approved.
	log := filepath.Join(e.dir, "kept.txt")
	write(log, "x")
	res = post(map[string]any{"items": []string{log}}, nil, http.StatusOK)
	if res.Items[0].Removed || !strings.Contains(res.Items[0].Reason, "server's data") {
		t.Fatalf("server data = %+v", res)
	}

	var report disk.Result
	decodeDisk(t, e.get("/api/disk"), http.StatusOK, &report)
	found := map[string]bool{}
	for _, it := range report.Items {
		found[it.Path] = it.Clearable
	}
	if clearable, ok := found[item]; !ok || !clearable {
		t.Fatalf("report lacks %s as clearable: %+v", item, report)
	}
	if clearable, ok := found[log]; !ok || clearable {
		t.Fatalf("report should list %s as kept: %+v", log, report)
	}

	res = post(ask, map[string]string{api.ActorHeader: "director"}, http.StatusOK)
	if !res.Items[0].Removed {
		t.Fatalf("clear = %+v", res)
	}
	if _, err := os.Stat(item); !os.IsNotExist(err) {
		t.Fatalf("item still there: %v", err)
	}
	removed, err := os.ReadFile(filepath.Join(e.dir, "disk-clear.log"))
	if err != nil || !strings.Contains(string(removed), `"who":"director"`) {
		t.Fatalf("log = %s, %v", removed, err)
	}
}

// The report says what the user still has to do.
func TestDiskReportNotice(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("KANBAN_CONFIG", "")
	e := newEnv(t)
	b := e.seedBoard("Disk")
	declare := func(clearable string) {
		t.Helper()
		file := filepath.Join(b.RepoPath, ".board", "board.json")
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		data := `{"version":1,"name":"Disk","columns":["Backlog"],"clearable":[` + clearable + `]}`
		if err := os.WriteFile(file, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	notice := func() string {
		t.Helper()
		var res disk.Result
		decodeDisk(t, e.sendAs(http.MethodGet, "/api/disk", nil, nil), http.StatusOK, &res)
		return res.Notice
	}

	declare("")
	if got := notice(); !strings.Contains(got, "no board declares") || !strings.HasSuffix(got, "kanban disk allow") {
		t.Fatalf("notice with nothing declared = %q", got)
	}
	declare(`{"name":"builds","path":"~/.cache/builds/*"}`)
	if got := notice(); !strings.Contains(got, `1 of 1 declared places await your approval`) || !strings.Contains(got, `"builds"`) || !strings.HasSuffix(got, "kanban disk allow") {
		t.Fatalf("notice before approval = %q", got)
	}
	approvals, err := disk.ApprovalsPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := disk.Approve(approvals, b.RepoPath, home, []board.Clearable{{Name: "builds", Path: "~/.cache/builds/*"}}); err != nil {
		t.Fatal(err)
	}
	if got := notice(); got != "" {
		t.Fatalf("notice after approval = %q", got)
	}
	// A folder that now resolves elsewhere needs approving again.
	if err := os.MkdirAll(filepath.Join(home, "moved"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "moved"), filepath.Join(home, ".cache", "builds")); err != nil {
		t.Fatal(err)
	}
	if got := notice(); !strings.Contains(got, "await your approval") {
		t.Fatalf("notice after the folder moved = %q", got)
	}
}
