package kanbantoml

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestEditFileRoundTripPreservesCollections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := EditFile(path, map[string]any{
		"task":                []TaskEntry{{Label: "web", ContainerPort: 3000}},
		"sandbox.binds":       []string{"/data"},
		"sandbox.inherit_env": []string{"CUSTOM_ENV"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	// A second, unrelated edit must leave the collections intact even though
	// go-toml re-reads them as untyped maps/slices.
	if err := EditFile(path, map[string]any{"harness.id": "claude"}, nil); err != nil {
		t.Fatal(err)
	}

	f := readFileAt(path)
	if f.Harness == nil || f.Harness.ID == nil || *f.Harness.ID != "claude" {
		t.Fatalf("harness.id not set: %+v", f.Harness)
	}
	if len(f.Tasks) != 1 || f.Tasks[0].Label != "web" || f.Tasks[0].ContainerPort != 3000 {
		t.Fatalf("task block lost: %+v", f.Tasks)
	}
	if f.Sandbox == nil || len(f.Sandbox.Binds) != 1 || f.Sandbox.Binds[0] != "/data" {
		t.Fatalf("binds lost: %+v", f.Sandbox)
	}
	if len(f.Sandbox.InheritEnv) != 1 || f.Sandbox.InheritEnv[0] != "CUSTOM_ENV" {
		t.Fatalf("inherit_env lost: %+v", f.Sandbox)
	}
}

func TestEditFileUnsetPrunesEmptySection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := EditFile(path, map[string]any{
		"sync.allow_rebase": true,
		"plans.dir":         "notes/plans",
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := EditFile(path, nil, []string{"sync.allow_rebase"}); err != nil {
		t.Fatal(err)
	}
	f := readFileAt(path)
	if f.Sync != nil {
		t.Errorf("empty [sync] section not pruned: %+v", f.Sync)
	}
	if f.Plans == nil || f.Plans.Dir == nil || *f.Plans.Dir != "notes/plans" {
		t.Fatalf("unrelated key lost: %+v", f.Plans)
	}
	// Removing the last key should delete the file entirely.
	if err := EditFile(path, nil, []string{"plans.dir"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("empty file should be removed, stat err = %v", err)
	}
}

func TestEditFileConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	keys := []string{
		"worktrees.root", "board.default", "sandbox.nix_develop",
		"branches.prefix", "plans.dir",
		"errors.board_name", "harness.id",
	}
	var wg sync.WaitGroup
	for _, k := range keys {
		wg.Add(1)
		go func(k string) {
			defer wg.Done()
			if err := EditFile(path, map[string]any{k: "v-" + k}, nil); err != nil {
				t.Errorf("EditFile %s: %v", k, err)
			}
		}(k)
	}
	wg.Wait()

	f := readFileAt(path)
	for _, k := range keys {
		if _, ok := GetValue(f, k); !ok {
			t.Errorf("key %q lost after concurrent writes; file = %+v", k, f)
		}
	}
}

func TestEditFileEmptyPath(t *testing.T) {
	if err := EditFile("", map[string]any{"harness.id": "claude"}, nil); err == nil {
		t.Error("expected error for empty path")
	}
}

func TestNormalizeValue(t *testing.T) {
	t.Run("bool", func(t *testing.T) {
		v, err := NormalizeValue("sync.allow_rebase", json.RawMessage("true"))
		if err != nil || v != true {
			t.Fatalf("got %v, %v", v, err)
		}
	})
	t.Run("type mismatch", func(t *testing.T) {
		if _, err := NormalizeValue("sync.allow_rebase", json.RawMessage(`"nope"`)); err == nil {
			t.Fatal("expected type error")
		}
	})
	t.Run("null rejected", func(t *testing.T) {
		if _, err := NormalizeValue("sync.allow_rebase", json.RawMessage("null")); err == nil {
			t.Fatal("expected null error")
		}
	})
	t.Run("unknown key", func(t *testing.T) {
		if _, err := NormalizeValue("bogus.key", json.RawMessage("1")); err == nil {
			t.Fatal("expected unknown-key error")
		}
	})
	t.Run("merge default strategy", func(t *testing.T) {
		v, err := NormalizeValue("merge.default_strategy", json.RawMessage(`"squash"`))
		if err != nil || v != "squash" {
			t.Fatalf("got %v, %v", v, err)
		}
	})
	t.Run("merge default strategy rejects unknown", func(t *testing.T) {
		// "merge" is a sync strategy — the merge spelling is "merge-commit",
		// and a typo here would only surface at merge time.
		if _, err := NormalizeValue("merge.default_strategy", json.RawMessage(`"merge"`)); err == nil {
			t.Fatal("expected strategy validation error")
		}
	})
	t.Run("task missing label", func(t *testing.T) {
		if _, err := NormalizeValue("task", json.RawMessage(`[{"container_port":3000}]`)); err == nil {
			t.Fatal("expected missing-label error")
		}
	})
	t.Run("task ok", func(t *testing.T) {
		v, err := NormalizeValue("task", json.RawMessage(`[{"label":"web","container_port":3000}]`))
		ts, _ := v.([]TaskEntry)
		if err != nil || len(ts) != 1 || ts[0].Label != "web" || ts[0].ContainerPort != 3000 {
			t.Fatalf("got %#v, %v", v, err)
		}
	})
	t.Run("sandbox profile", func(t *testing.T) {
		for _, want := range []string{"", "default", "restricted"} {
			v, err := NormalizeValue("sandbox.profile", json.RawMessage(`"`+want+`"`))
			if err != nil || v != want {
				t.Fatalf("profile %q: got %v, %v", want, v, err)
			}
		}
		if _, err := NormalizeValue("sandbox.profile", json.RawMessage(`"open"`)); err == nil {
			t.Fatal("expected unknown profile validation error")
		}
	})
	t.Run("inherit env", func(t *testing.T) {
		v, err := NormalizeValue("sandbox.inherit_env", json.RawMessage(`["MY_VAR","OTHER_VAR"]`))
		arr, _ := v.([]string)
		if err != nil || len(arr) != 2 || arr[0] != "MY_VAR" || arr[1] != "OTHER_VAR" {
			t.Fatalf("got %#v, %v", v, err)
		}
	})
	t.Run("map entry", func(t *testing.T) {
		v, err := NormalizeValue("sandbox.env.FOO", json.RawMessage(`"bar"`))
		if err != nil || v != "bar" {
			t.Fatalf("got %v, %v", v, err)
		}
	})
	t.Run("map entry non-string", func(t *testing.T) {
		if _, err := NormalizeValue("sandbox.env.FOO", json.RawMessage("123")); err == nil {
			t.Fatal("expected string error for map entry")
		}
	})
}

func TestCoerceCLIValue(t *testing.T) {
	if v, err := CoerceCLIValue("sync.allow_rebase", "true"); err != nil || v != true {
		t.Errorf("bool: %v, %v", v, err)
	}
	if _, err := CoerceCLIValue("sync.allow_rebase", "nope"); err == nil {
		t.Error("expected bool parse error")
	}
	if v, err := CoerceCLIValue("plans.dir", "notes/plans"); err != nil || v != "notes/plans" {
		t.Errorf("string: %v, %v", v, err)
	}
	if v, err := CoerceCLIValue("sandbox.binds", `["--a","--b"]`); err != nil {
		t.Errorf("array: %v, %v", v, err)
	}
	if _, err := CoerceCLIValue("sandbox.binds", "not json"); err == nil {
		t.Error("expected JSON parse error for array")
	}
	if v, err := CoerceCLIValue("sandbox.env.FOO", "bar"); err != nil || v != "bar" {
		t.Errorf("map entry: %v, %v", v, err)
	}
	if _, err := CoerceCLIValue("bogus.key", "x"); err == nil {
		t.Error("expected unknown-key error")
	}
}

func TestLookup(t *testing.T) {
	if _, sub, ok := Lookup("sync.allow_rebase"); !ok || sub != "" {
		t.Errorf("scalar: sub=%q ok=%v", sub, ok)
	}
	if spec, sub, ok := Lookup("sandbox.env.FOO"); !ok || sub != "FOO" || spec.Key != "sandbox.env" {
		t.Errorf("map entry: spec=%q sub=%q ok=%v", spec.Key, sub, ok)
	}
	if _, _, ok := Lookup("nope.nope"); ok {
		t.Error("unknown key resolved")
	}
}

func TestGetValue(t *testing.T) {
	rebase := true
	prefix := "feat"
	devToolbar := true
	agyWorkerModel := "gemini-helium-high"
	codexModel := "gpt-5.2-codex"
	codexWorkerModel := "worker-model"
	codexDirectorModel := "director-model"
	f := File{
		Sync:     &SyncSection{AllowRebase: &rebase},
		Branches: &BranchesSection{Prefix: &prefix},
		Harness: &HarnessSection{
			AgyWorkerModel:     &agyWorkerModel,
			CodexModel:         &codexModel,
			CodexWorkerModel:   &codexWorkerModel,
			CodexDirectorModel: &codexDirectorModel,
		},
		DevToolbar: &DevToolbarSection{Enabled: &devToolbar},
		Tasks:      []TaskEntry{{Label: "web", ContainerPort: 3000}},
	}
	if v, ok := GetValue(f, "sync.allow_rebase"); !ok || v != true {
		t.Errorf("scalar: %v, %v", v, ok)
	}
	if v, ok := GetValue(f, "dev_toolbar.enabled"); !ok || v != true {
		t.Errorf("dev_toolbar.enabled: %v, %v", v, ok)
	}
	if v, ok := GetValue(f, "branches.prefix"); !ok || v != "feat" {
		t.Errorf("string: %v, %v", v, ok)
	}
	if v, ok := GetValue(f, "harness.codex_model"); !ok || v != "gpt-5.2-codex" {
		t.Errorf("harness.codex_model: %v, %v", v, ok)
	}
	if v, ok := GetValue(f, "harness.agy_worker_model"); !ok || v != agyWorkerModel {
		t.Errorf("harness.agy_worker_model: %v, %v", v, ok)
	}
	if v, ok := GetValue(f, "harness.codex_worker_model"); !ok || v != "worker-model" {
		t.Errorf("harness.codex_worker_model: %v, %v", v, ok)
	}
	if v, ok := GetValue(f, "harness.codex_director_model"); !ok || v != "director-model" {
		t.Errorf("harness.codex_director_model: %v, %v", v, ok)
	}
	for key, want := range map[string]string{
		"harness.agy_worker_model":     agyWorkerModel,
		"harness.codex_model":          "gpt-5.2-codex",
		"harness.codex_worker_model":   "worker-model",
		"harness.codex_director_model": "director-model",
	} {
		if v, err := NormalizeValue(key, json.RawMessage(`"`+want+`"`)); err != nil || v != want {
			t.Errorf("NormalizeValue(%s) = %v, %v; want %q", key, v, err, want)
		}
	}
	profile := "restricted"
	if v, ok := GetValue(File{Sandbox: &SandboxSection{Profile: &profile}}, "sandbox.profile"); !ok || v != profile {
		t.Errorf("sandbox.profile: %v, %v", v, ok)
	}
	if v, ok := GetValue(f, "task"); !ok {
		t.Errorf("task: %v, %v", v, ok)
	}
	if _, ok := GetValue(f, "worktrees.root"); ok {
		t.Error("unset key reported as set")
	}
}
