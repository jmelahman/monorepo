package api_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/db"
)

type cfgEntry struct {
	Key      string `json:"key"`
	Value    any    `json:"value"`
	Source   string `json:"source"`
	Writable bool   `json:"writable"`
}

type cfgView struct {
	Scope   string     `json:"scope"`
	Board   string     `json:"board"`
	Entries []cfgEntry `json:"entries"`
}

func (v cfgView) find(key string) (cfgEntry, bool) {
	for _, e := range v.Entries {
		if e.Key == key {
			return e, true
		}
	}
	return cfgEntry{}, false
}

// redirectUserConfig points $KANBAN_CONFIG at a throwaway file so global-scope
// writes never touch the developer's real ~/.config/kanban/config.toml.
func redirectUserConfig(t *testing.T) {
	t.Helper()
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
}

func TestConfig_GlobalSetGetUnset(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)

	assertStatus(t, e.patch("/api/config", map[string]any{
		"scope": "global",
		"set":   map[string]any{"plans.dir": "notes/plans"},
	}), 200)

	view := decodeJSON[cfgView](t, e.get("/api/config?scope=global"))
	if entry, ok := view.find("plans.dir"); !ok || entry.Value != "notes/plans" || entry.Source != "global" {
		t.Fatalf("global view missing key: %+v", view)
	}

	assertStatus(t, e.patch("/api/config", map[string]any{
		"scope": "global",
		"unset": []string{"plans.dir"},
	}), 200)

	view = decodeJSON[cfgView](t, e.get("/api/config?scope=global"))
	if _, ok := view.find("plans.dir"); ok {
		t.Fatalf("key still present after unset: %+v", view)
	}
}

func TestConfig_EffectiveIncludesRuntime(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)

	assertStatus(t, e.patch("/api/config", map[string]any{
		"scope": "global",
		"set":   map[string]any{"sync.allow_rebase": true},
	}), 200)

	view := decodeJSON[cfgView](t, e.get("/api/config"))
	if view.Scope != "effective" {
		t.Fatalf("default scope = %q", view.Scope)
	}
	if entry, ok := view.find("sync.allow_rebase"); !ok || entry.Value != true || entry.Source != "global" {
		t.Fatalf("effective view: %+v", entry)
	}
	if entry, ok := view.find("data_dir"); !ok || entry.Writable {
		t.Fatalf("runtime data_dir entry: %+v ok=%v", entry, ok)
	}
}

func TestConfig_LocalScope(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)
	b := e.seedBoard("Local Board")

	assertStatus(t, e.patch("/api/config", map[string]any{
		"scope": "local",
		"board": b.Slug,
		"set":   map[string]any{"branches.prefix": "feat"},
	}), 200)

	data, err := os.ReadFile(filepath.Join(e.repoPath, ".kanban.toml"))
	if err != nil {
		t.Fatalf("project .kanban.toml not written: %v", err)
	}
	if !strings.Contains(string(data), "feat") {
		t.Fatalf("prefix not in file: %s", data)
	}

	view := decodeJSON[cfgView](t, e.get("/api/config?scope=local&board="+b.Slug))
	if entry, ok := view.find("branches.prefix"); !ok || entry.Value != "feat" || entry.Source != "local" {
		t.Fatalf("local view: %+v", view)
	}
}

func TestConfig_Collections(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)

	assertStatus(t, e.patch("/api/config", map[string]any{
		"scope": "global",
		"set": map[string]any{
			"sandbox.binds":   []string{"--a", "--b"},
			"sandbox.env.FOO": "bar",
			"task":            []map[string]any{{"label": "web", "container_port": 3000}},
		},
	}), 200)

	view := decodeJSON[cfgView](t, e.get("/api/config?scope=global"))

	if entry, ok := view.find("sandbox.binds"); !ok {
		t.Fatalf("run_args missing: %+v", view)
	} else if arr, _ := entry.Value.([]any); len(arr) != 2 || arr[0] != "--a" {
		t.Fatalf("run_args value: %#v", entry.Value)
	}
	if entry, ok := view.find("sandbox.env"); !ok {
		t.Fatalf("container_env missing: %+v", view)
	} else if m, _ := entry.Value.(map[string]any); m["FOO"] != "bar" {
		t.Fatalf("container_env value: %#v", entry.Value)
	}
	if entry, ok := view.find("task"); !ok {
		t.Fatalf("task missing: %+v", view)
	} else if arr, _ := entry.Value.([]any); len(arr) != 1 {
		t.Fatalf("task value: %#v", entry.Value)
	}
}

func TestConfig_Errors(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)

	assertStatus(t, e.patch("/api/config", map[string]any{
		"scope": "global", "set": map[string]any{"bogus.key": 1},
	}), 400)

	assertStatus(t, e.patch("/api/config", map[string]any{
		"scope": "global", "set": map[string]any{"sync.allow_rebase": "nope"},
	}), 400)

	assertStatus(t, e.patch("/api/config", map[string]any{
		"scope": "global", "set": map[string]any{"harness.id": "definitely-not-a-harness"},
	}), 400)

	// JSON null in set is rejected (callers must use unset).
	assertStatus(t, e.patch("/api/config",
		`{"scope":"global","set":{"sync.allow_rebase":null}}`), 400)

	assertStatus(t, e.patch("/api/config", map[string]any{
		"scope": "local", "set": map[string]any{"branches.prefix": "x"},
	}), 400)

	assertStatus(t, e.patch("/api/config", map[string]any{
		"scope": "weird", "set": map[string]any{"sync.allow_rebase": true},
	}), 400)

	// A mount-path-only board has no repo to host a local .kanban.toml.
	mb := &db.Board{Name: "Mount Only", Slug: "mount-only", MountPath: "/x", BaseBranch: "main"}
	if err := e.store.CreateBoard(context.Background(), mb); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, e.patch("/api/config", map[string]any{
		"scope": "local", "board": "mount-only", "set": map[string]any{"branches.prefix": "x"},
	}), 422)
}

// A repo can carry symlinks kanban writes through. Local config edits follow
// one only while it stays inside the repo (an undot link into .config/),
// and never write through a planted temp-file name.
func TestConfig_LocalScopeSymlinks(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)
	b := e.seedBoard("Link Board")
	set := func() *http.Response {
		return e.patch("/api/config", map[string]any{
			"scope": "local",
			"board": b.Slug,
			"set":   map[string]any{"branches.prefix": "feat"},
		})
	}
	link := filepath.Join(e.repoPath, ".kanban.toml")
	victim := filepath.Join(t.TempDir(), "victim.toml")
	const victimBody = "[branches]\nprefix = \"victim\"\n"

	// Escaping link: refused, outside file untouched, and not read either.
	if err := os.WriteFile(victim, []byte(victimBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, link); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, set(), 422)
	if data, _ := os.ReadFile(victim); string(data) != victimBody {
		t.Fatalf("outside file changed: %q", data)
	}
	view := decodeJSON[cfgView](t, e.get("/api/config?scope=local&board="+b.Slug))
	if _, ok := view.find("branches.prefix"); ok {
		t.Fatalf("local view read through an escaping link: %+v", view)
	}

	// Dangling escaping link: refused rather than creating the target.
	missing := filepath.Join(t.TempDir(), "created.toml")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(missing, link); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, set(), 422)
	if _, err := os.Lstat(missing); !os.IsNotExist(err) {
		t.Fatalf("dangling link target was created: %v", err)
	}

	// undot-style link into .config/, plus a planted fixed temp name
	// pointing outside: the write lands in the repo's target and the
	// outside file is untouched.
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(e.repoPath, ".config", ".kanban.toml")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(".config", ".kanban.toml"), link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, target+".tmp"); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, set(), 200)
	if data, err := os.ReadFile(target); err != nil || !strings.Contains(string(data), "feat") {
		t.Fatalf("undot target not written: %q, %v", data, err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("root link replaced (err=%v)", err)
	}
	if data, _ := os.ReadFile(victim); string(data) != victimBody {
		t.Fatalf("outside file changed through planted temp link: %q", data)
	}
}

// Worker sessions and the director may not change global config or the
// sandbox/host keys even in a board's local config; the user still can.
func TestConfig_UserOnlyWrites(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)
	b := e.seedBoard("Guarded Config")
	session := map[string]string{api.SessionIDHeader: "7"}
	director := map[string]string{api.ActorHeader: "director"}

	// Global writes are user-only, including sandbox.enabled.
	assertStatus(t, e.sendAs("PATCH", "/api/config", map[string]any{
		"scope": "global",
		"set":   map[string]any{"sandbox.enabled": false},
	}, session), http.StatusForbidden)
	assertStatus(t, e.sendAs("PATCH", "/api/config", map[string]any{
		"scope": "global",
		"set":   map[string]any{"sync.allow_rebase": true},
	}, director), http.StatusForbidden)

	assertStatus(t, e.patch("/api/config", map[string]any{
		"scope": "global",
		"set":   map[string]any{"sandbox.enabled": false},
	}), http.StatusOK)
	view := decodeJSON[cfgView](t, e.get("/api/config?scope=global"))
	if entry, ok := view.find("sandbox.enabled"); !ok || entry.Value != false {
		t.Fatalf("user global sandbox.enabled = %+v ok=%v", entry, ok)
	}

	// Refused unsets leave the value alone.
	assertStatus(t, e.sendAs("PATCH", "/api/config", map[string]any{
		"scope": "global",
		"unset": []string{"sandbox.enabled"},
	}, session), http.StatusForbidden)
	view = decodeJSON[cfgView](t, e.get("/api/config?scope=global"))
	if entry, ok := view.find("sandbox.enabled"); !ok || entry.Value != false {
		t.Fatalf("refused unset changed sandbox.enabled: %+v ok=%v", entry, ok)
	}

	// Local writes to sandbox keys are user-only, but the user may still set
	// them in the board's checkout config ([sandbox] is read from there).
	localSandbox := []map[string]any{
		{"sandbox.enabled": false},
		{"sandbox.binds": []string{"/tmp"}},
		{"sandbox.ro_binds": []string{"/tmp"}},
		{"sandbox.inherit_env": []string{"SECRET_FOO"}},
		{"sandbox.env.FOO": "bar"},
	}
	for _, set := range localSandbox {
		body := map[string]any{"scope": "local", "board": b.Slug, "set": set}
		assertStatus(t, e.sendAs("PATCH", "/api/config", body, session), http.StatusForbidden)
		assertStatus(t, e.sendAs("PATCH", "/api/config", body, director), http.StatusForbidden)
		assertStatus(t, e.patch("/api/config", body), http.StatusOK)
	}

	// Keys read from the user file only are rejected in local scope for
	// everyone, so a project write can't appear to succeed and be ignored.
	userFileOnly := []map[string]any{
		{"agents.bin_dir": "/tmp/bin"},
		{"plans.dir": "/tmp/plans"},
		{"worktrees.root": "/tmp/wt"},
	}
	for _, set := range userFileOnly {
		body := map[string]any{"scope": "local", "board": b.Slug, "set": set}
		assertStatus(t, e.sendAs("PATCH", "/api/config", body, session), http.StatusForbidden)
		assertStatus(t, e.sendAs("PATCH", "/api/config", body, director), http.StatusForbidden)
		assertStatus(t, e.patch("/api/config", body), http.StatusUnprocessableEntity)
	}
	assertStatus(t, e.sendAs("PATCH", "/api/config", map[string]any{
		"scope": "local",
		"board": b.Slug,
		"unset": []string{"sandbox.binds"},
	}, session), http.StatusForbidden)
	assertStatus(t, e.patch("/api/config", map[string]any{
		"scope": "local",
		"board": b.Slug,
		"unset": []string{"plans.dir"},
	}), http.StatusUnprocessableEntity)

	// Non-sensitive local config remains editable.
	assertStatus(t, e.sendAs("PATCH", "/api/config", map[string]any{
		"scope": "local",
		"board": b.Slug,
		"set":   map[string]any{"branches.prefix": "feat"},
	}, session), http.StatusOK)
}

func TestConfig_ServerAllowedHostsGlobalOnly(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)
	b := e.seedBoard("Host Board")

	assertStatus(t, e.patch("/api/config", map[string]any{
		"scope": "global",
		"set":   map[string]any{"server.allowed_hosts": []string{"kanban.example.com"}},
	}), 200)
	view := decodeJSON[cfgView](t, e.get("/api/config?scope=global"))
	if entry, ok := view.find("server.allowed_hosts"); !ok {
		t.Fatalf("server.allowed_hosts missing: %+v", view)
	} else if arr, _ := entry.Value.([]any); len(arr) != 1 || arr[0] != "kanban.example.com" {
		t.Fatalf("server.allowed_hosts value = %#v", entry.Value)
	}

	assertStatus(t, e.patch("/api/config", map[string]any{
		"scope": "local",
		"board": b.Slug,
		"set":   map[string]any{"server.allowed_hosts": []string{"evil.example"}},
	}), 422)
}
