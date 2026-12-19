package session

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/sandbox"
)

func restrictedRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `[sandbox]
profile = "restricted"
binds = ["/should-not-bind"]
ro_binds = ["/should-not-ro"]
`
	if err := os.WriteFile(filepath.Join(repo, ".kanban.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestRestrictedProfileWorkerSpec(t *testing.T) {
	repo := restrictedRepo(t)
	worktree := t.TempDir()
	stateRoot := t.TempDir()
	m := &Manager{stateDir: stateRoot}
	home, _ := os.UserHomeDir()
	paths := ResolvedPaths{RepoPath: repo, MountPath: worktree, HasRepo: true}
	ctx := context.Background()

	sess := &db.Session{ID: 12, WorktreePath: worktree}
	spec, err := m.sandboxSpec(ctx, nil, sess, paths, worktree)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Direct {
		t.Fatal("restricted profile should still use bwrap")
	}
	if spec.StateHome == "" || !strings.HasPrefix(spec.StateHome, stateRoot+string(filepath.Separator)) {
		t.Fatalf("StateHome = %q; want dedicated dir under %q", spec.StateHome, stateRoot)
	}
	if info, err := os.Stat(spec.StateHome); err != nil || !info.IsDir() {
		t.Fatalf("StateHome not created: %v", err)
	}
	if !slices.Contains(spec.Binds, worktree) {
		t.Errorf("worker missing worktree bind: %v", spec.Binds)
	}
	if gitDir := filepath.Join(repo, ".git"); !slices.Contains(spec.Binds, gitDir) {
		t.Errorf("worker missing git bind %q: %v", gitDir, spec.Binds)
	}
	for _, shared := range sandbox.HomeBinds(home) {
		if slices.Contains(spec.Binds, shared) {
			t.Errorf("restricted worker still mounts shared home path %q", shared)
		}
	}
	for _, forbidden := range []string{"/should-not-bind", "/should-not-ro"} {
		if slices.Contains(spec.Binds, forbidden) || slices.Contains(spec.ROBinds, forbidden) {
			t.Errorf("restricted worker honored [sandbox] bind %q: binds=%v ro=%v", forbidden, spec.Binds, spec.ROBinds)
		}
	}
	if got, want := spec.Env["CLAUDE_CONFIG_DIR"], filepath.Join(home, ".claude"); got != want {
		t.Errorf("CLAUDE_CONFIG_DIR = %q; want %q", got, want)
	}
	pluginTarget := filepath.Join(home, ".cache", "kanban", "opencode-plugin")
	if cfg := spec.Env["OPENCODE_CONFIG_CONTENT"]; !strings.Contains(cfg, pluginTarget) {
		t.Errorf("OPENCODE_CONFIG_CONTENT missing plugin target %q: %s", pluginTarget, cfg)
	}
	if _, err := os.Stat(filepath.Join(spec.StateHome, ".cache", "kanban", "opencode-plugin", "index.js")); err != nil {
		t.Errorf("opencode plugin not written into dedicated state home: %v", err)
	}

	same, err := m.sandboxSpec(ctx, nil, sess, paths, worktree)
	if err != nil {
		t.Fatal(err)
	}
	if same.StateHome != spec.StateHome {
		t.Errorf("state home changed across restart: %q vs %q", same.StateHome, spec.StateHome)
	}
	other, err := m.sandboxSpec(ctx, nil, &db.Session{ID: 13, WorktreePath: worktree}, paths, worktree)
	if err != nil {
		t.Fatal(err)
	}
	if other.StateHome == spec.StateHome {
		t.Errorf("sessions 12 and 13 share state home %q", spec.StateHome)
	}
}

func TestRestrictedProfileReviewerSpec(t *testing.T) {
	repo := restrictedRepo(t)
	worktree := t.TempDir()
	stateRoot := t.TempDir()
	m := &Manager{stateDir: stateRoot}
	b := &db.Board{ID: 4, RepoPath: repo, BaseBranch: "main"}

	spec, err := m.ReviewerSpec(b, worktree, "auto-review-12")
	if err != nil {
		t.Fatal(err)
	}
	if spec.StateHome == "" || !strings.HasPrefix(spec.StateHome, stateRoot+string(filepath.Separator)) {
		t.Fatalf("reviewer StateHome = %q; want dedicated dir under %q", spec.StateHome, stateRoot)
	}
	if len(spec.Binds) != 0 {
		t.Errorf("restricted reviewer got writable binds: %v", spec.Binds)
	}
	if !slices.Contains(spec.ROBinds, repo) || !slices.Contains(spec.ROBinds, worktree) {
		t.Errorf("reviewer missing read-only repo/worktree: %v", spec.ROBinds)
	}
	if slices.Contains(spec.ROBinds, "/should-not-ro") {
		t.Errorf("restricted reviewer honored [sandbox].ro_binds: %v", spec.ROBinds)
	}
	if !slices.Contains(spec.UnsetPrefixes, "KANBAN_") {
		t.Errorf("reviewer UnsetPrefixes = %v; want KANBAN_", spec.UnsetPrefixes)
	}
}

func TestRestrictedProfileStandaloneSpec(t *testing.T) {
	repo := restrictedRepo(t)
	stateRoot := t.TempDir()
	m := &Manager{stateDir: stateRoot, store: &db.Store{}}
	home, _ := os.UserHomeDir()
	b := &db.Board{ID: 4, RepoPath: repo, BaseBranch: "main"}
	boardDir := filepath.Join(repo, ".board")
	if err := os.MkdirAll(boardDir, 0o755); err != nil {
		t.Fatal(err)
	}

	director, err := m.StandaloneSpec(context.Background(), b, repo, []string{boardDir}, map[string]string{
		"KANBAN_ACTOR": "director",
	}, "director-4")
	if err != nil {
		t.Fatal(err)
	}
	staff, err := m.StandaloneSpec(context.Background(), b, repo, []string{boardDir}, map[string]string{
		"KANBAN_ACTOR": "sre",
	}, "staff-4-sre")
	if err != nil {
		t.Fatal(err)
	}
	for name, spec := range map[string]sandbox.Spec{"director": director, "staff": staff} {
		if spec.StateHome == "" || !strings.HasPrefix(spec.StateHome, stateRoot+string(filepath.Separator)) {
			t.Errorf("%s StateHome = %q; want dedicated dir under %q", name, spec.StateHome, stateRoot)
		}
		if !slices.Contains(spec.Binds, boardDir) {
			t.Errorf("%s missing board bind: %v", name, spec.Binds)
		}
		for _, shared := range sandbox.HomeBinds(home) {
			if slices.Contains(spec.Binds, shared) {
				t.Errorf("%s still mounts shared home path %q", name, shared)
			}
		}
		if slices.Contains(spec.Binds, "/should-not-bind") || slices.Contains(spec.ROBinds, "/should-not-ro") {
			t.Errorf("%s honored config binds: binds=%v ro=%v", name, spec.Binds, spec.ROBinds)
		}
	}
	if director.StateHome == staff.StateHome {
		t.Errorf("director and staff share state home %q", director.StateHome)
	}
	if got := m.StandaloneStateHome(b, repo, "director-4"); got != director.StateHome {
		t.Errorf("StandaloneStateHome = %q; want %q", got, director.StateHome)
	}
}

func TestUnknownSandboxProfileIsConfigError(t *testing.T) {
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".kanban.toml"), []byte("[sandbox]\nprofile = \"typo\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &Manager{stateDir: t.TempDir(), store: &db.Store{}}
	b := &db.Board{ID: 4, RepoPath: repo, BaseBranch: "main"}
	worktree := t.TempDir()
	paths := ResolvedPaths{RepoPath: repo, MountPath: worktree, HasRepo: true}
	ctx := context.Background()

	if _, err := m.sandboxSpec(ctx, nil, &db.Session{ID: 12, WorktreePath: worktree}, paths, worktree); err == nil {
		t.Error("sandboxSpec accepted unknown [sandbox].profile")
	}
	if _, err := m.StandaloneSpec(ctx, b, repo, nil, nil, "director-4"); err == nil {
		t.Error("StandaloneSpec accepted unknown [sandbox].profile")
	}
	if _, err := m.ReviewerSpec(b, repo, "auto-review-12"); err == nil {
		t.Error("ReviewerSpec accepted unknown [sandbox].profile")
	}
}

func TestRestrictedProfileRejectsBindsOverlappingHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KANBAN_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	link := filepath.Join(t.TempDir(), "home-link")
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}
	// The repo can live anywhere for these checks; the role's own bind path
	// is what overlaps home.
	tests := []struct {
		name string
		path string
	}{
		{"home", home},
		{"ancestor", filepath.Dir(home)},
		{"symlink_to_home", link},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := restrictedRepo(t)
			m := &Manager{stateDir: t.TempDir(), store: &db.Store{}}
			b := &db.Board{ID: 4, RepoPath: repo, BaseBranch: "main"}
			ctx := context.Background()

			paths := ResolvedPaths{RepoPath: repo, MountPath: tc.path, HasRepo: true}
			sess := &db.Session{ID: 12, WorktreePath: tc.path}
			if _, err := m.sandboxSpec(ctx, nil, sess, paths, tc.path); err == nil {
				t.Errorf("sandboxSpec accepted bind %q overlapping $HOME %q", tc.path, home)
			}
			if _, err := m.StandaloneSpec(ctx, b, repo, []string{tc.path}, nil, "director-4"); err == nil {
				t.Errorf("StandaloneSpec accepted bind %q overlapping $HOME %q", tc.path, home)
			}
			if _, err := m.ReviewerSpec(b, tc.path, "auto-review-12"); err == nil {
				t.Errorf("ReviewerSpec accepted bind %q overlapping $HOME %q", tc.path, home)
			}
		})
	}
}

func TestRestrictedStateHomeCreationFailureFailsClosed(t *testing.T) {
	repo := restrictedRepo(t)
	notDir := filepath.Join(t.TempDir(), "state-root-file")
	if err := os.WriteFile(notDir, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Manager{stateDir: notDir, store: &db.Store{}}
	b := &db.Board{ID: 4, RepoPath: repo, BaseBranch: "main"}
	if _, err := m.StandaloneSpec(context.Background(), b, repo, nil, nil, "director-4"); err == nil {
		t.Fatal("expected restricted state-home creation failure, got nil")
	}
	if _, err := m.ReviewerSpec(b, repo, "auto-review-1"); err == nil {
		t.Fatal("expected reviewer restricted state-home creation failure, got nil")
	}
}

func TestRestrictedSandboxStateIncludesEnvOverrides(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no home directory")
	}
	inside := filepath.Join(home, "custom-data")
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "[sandbox]\nprofile = \"restricted\"\n[sandbox.env]\nXDG_DATA_HOME = \"" + inside + "\"\n"
	if err := os.WriteFile(filepath.Join(repo, ".kanban.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", filepath.Join(t.TempDir(), "host-data"))
	m := &Manager{stateDir: t.TempDir()}
	b := &db.Board{ID: 4, RepoPath: repo, BaseBranch: "main"}
	state := m.StandaloneSandboxState(context.Background(), b, repo, "director-4")
	if state.Home == "" {
		t.Fatal("restricted sandbox state home is empty")
	}
	if got := state.Env["XDG_DATA_HOME"]; got != inside {
		t.Fatalf("state env XDG_DATA_HOME = %q; want config override %q", got, inside)
	}
	wantDB := filepath.Join(state.Home, "custom-data", "opencode", "opencode.db")
	if got := harness.OpencodeDBPathFor(state.Home, state.Env); got != wantDB {
		t.Fatalf("OpencodeDBPathFor = %q; want %q", got, wantDB)
	}
	if got := harness.OpencodeDBPathFor(state.Home, nil); got != "" {
		t.Fatalf("OpencodeDBPathFor with host outside XDG_DATA_HOME = %q; want unavailable", got)
	}
}

func TestPrepareClaudeRestrictedHonorsConfigDirOverride(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	work := t.TempDir()

	t.Run("under home", func(t *testing.T) {
		stateHome := t.TempDir()
		configDir := filepath.Join(home, ".claude-custom")
		sb := &sandbox.Sandbox{Spec: sandbox.Spec{
			StateHome: stateHome,
			Env:       map[string]string{"CLAUDE_CONFIG_DIR": configDir},
		}}
		prepareClaude(sb, work)
		trusted := filepath.Join(stateHome, ".claude-custom", ".claude.json")
		data, err := os.ReadFile(trusted)
		if err != nil {
			t.Fatalf("read overridden claude config %q: %v", trusted, err)
		}
		var cfg struct {
			Projects map[string]struct {
				Trusted bool `json:"hasTrustDialogAccepted"`
			} `json:"projects"`
		}
		if err := json.Unmarshal(data, &cfg); err != nil {
			t.Fatal(err)
		}
		if !cfg.Projects[work].Trusted {
			t.Fatalf("work dir %q not trusted in %s: %s", work, trusted, data)
		}
		if _, err := os.Stat(filepath.Join(stateHome, ".claude")); !os.IsNotExist(err) {
			t.Fatalf("prepareClaude wrote default .claude instead of override: stat err = %v", err)
		}
	})

	t.Run("outside home unavailable", func(t *testing.T) {
		stateHome := t.TempDir()
		outside := filepath.Join(t.TempDir(), "outside-claude")
		sb := &sandbox.Sandbox{Spec: sandbox.Spec{
			StateHome: stateHome,
			Env:       map[string]string{"CLAUDE_CONFIG_DIR": outside},
		}}
		prepareClaude(sb, work)
		if _, err := os.Stat(outside); !os.IsNotExist(err) {
			t.Fatalf("prepareClaude wrote outside-home override %q: stat err = %v", outside, err)
		}
		if _, err := os.Stat(filepath.Join(stateHome, ".claude")); !os.IsNotExist(err) {
			t.Fatalf("prepareClaude fell back to default .claude: stat err = %v", err)
		}
	})
}
