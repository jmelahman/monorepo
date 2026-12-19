package director_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

func TestMain(m *testing.M) {
	kanbantest.IsolateEnv()
	os.Exit(m.Run())
}

// A repo-root director that is started, stopped and started again must get
// the current director skill, Projects section and all, on the resumed
// launch too, and must tell Claude Code to send it rather than replay the
// system prompt it recorded on the first launch.
func TestResumedDirectorGetsCurrentSkill(t *testing.T) {
	e := kanbantest.New(t)
	ctx := context.Background()

	// A HOME of its own: the director looks for its Claude transcript and
	// writes Claude's folder trust there.
	home := t.TempDir()
	t.Setenv("HOME", home)

	// `claude` on PATH is a script that records the argv it was started
	// with, one file per launch, and then waits to be stopped.
	bin := t.TempDir()
	argvDir := t.TempDir()
	script := "#!/bin/sh\nf=" + argvDir + "/argv-$$\nprintf '%s\\0' \"$@\" > $f.tmp && mv $f.tmp $f\nexec sleep 60\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	cols := []string{"Ready", "Doing", "Done"}
	if _, err := board.Init(e.RepoPath, board.Board{Name: "Root", Columns: cols}); err != nil {
		t.Fatal(err)
	}
	if _, err := board.Init(filepath.Join(e.RepoPath, "game"), board.Board{Name: "Game", Columns: cols}); err != nil {
		t.Fatal(err)
	}
	root := &db.Board{Name: "Root", Slug: "root", RepoPath: e.RepoPath, BaseBranch: "main"}
	if err := e.Store.CreateBoard(ctx, root); err != nil {
		t.Fatal(err)
	}
	game := &db.Board{Name: "Game", Slug: "game", RepoPath: e.RepoPath, ProjectDir: "game", BaseBranch: "main"}
	if err := e.Store.CreateBoard(ctx, game); err != nil {
		t.Fatal(err)
	}

	stateDir := filepath.Join(e.Dir, "director")
	d := director.New(director.Config{
		Store: e.Store, Sessions: e.Sessions, StateDir: stateDir, APIBase: e.Server.URL,
	})
	t.Cleanup(func() { _, _ = d.Stop(context.Background(), root.ID) })
	// Directors default to Antigravity; this is about Claude Code's resume.
	if _, err := d.SetAgent(ctx, root.ID, "claude"); err != nil {
		t.Fatal(err)
	}

	skill, err := os.ReadFile(filepath.Join("..", "skills", "director", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(skill), "\n## Projects") {
		t.Fatal("internal/skills/director/SKILL.md has no Projects section to look for")
	}
	_, body, _ := strings.Cut(strings.TrimPrefix(string(skill), "---\n"), "\n---\n")
	body = strings.TrimSpace(body)

	checkSkill := func(t *testing.T, argv []string) {
		t.Helper()
		i := slices.Index(argv, "--append-system-prompt")
		if i < 0 || i+1 >= len(argv) {
			t.Fatalf("no --append-system-prompt in %q", argv)
		}
		if argv[i+1] != body {
			t.Errorf("--append-system-prompt isn't the current SKILL.md body")
		}
		if !strings.Contains(argv[i+1], "## Projects") {
			t.Errorf("--append-system-prompt has no Projects section")
		}
		j := slices.Index(argv, "--system-prompt-snapshot")
		if j < 0 || j+1 >= len(argv) || argv[j+1] != "off" {
			t.Errorf("want --system-prompt-snapshot off, so a resume sends this skill instead of the recorded one; argv %q", argv[:i])
		}
	}

	// Fresh launch.
	st, err := d.Start(ctx, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	argv := waitArgv(t, argvDir)
	if !slices.Contains(argv, "--session-id") {
		t.Fatalf("first launch isn't a fresh conversation: %q", argv)
	}
	checkSkill(t, argv)
	if !strings.Contains(argv[0], "game (board ") {
		t.Errorf("first prompt doesn't name the game project: %q", argv[0])
	}

	// The conversation now exists on disk, as Claude Code would leave it.
	id := st.ClaudeSessionID
	if id == "" {
		t.Fatal("no Claude session id saved")
	}
	transcript := filepath.Join(home, ".claude", "projects", "repo", id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcript, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := d.Stop(ctx, root.ID); err != nil {
		t.Fatal(err)
	}
	clearArgv(t, argvDir)

	// Resumed launch.
	if _, err := d.Start(ctx, root.ID); err != nil {
		t.Fatal(err)
	}
	argv = waitArgv(t, argvDir)
	if i := slices.Index(argv, "--resume"); i < 0 || i+1 >= len(argv) || argv[i+1] != id {
		t.Fatalf("second launch doesn't resume %s: %q", id, argv)
	}
	// An interactive director resumes with no prompt, so the skill is what
	// carries the Projects section.
	checkSkill(t, argv)
}

// waitArgv returns the argv of the one launch recorded in dir.
func waitArgv(t *testing.T, dir string) []string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		matches, _ := filepath.Glob(filepath.Join(dir, "argv-*[0-9]"))
		if len(matches) == 1 {
			data, err := os.ReadFile(matches[0])
			if err != nil {
				t.Fatal(err)
			}
			return strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
		}
		if len(matches) > 1 {
			t.Fatalf("%d launches recorded, want 1", len(matches))
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("agent was never launched")
	return nil
}

func clearArgv(t *testing.T, dir string) {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(dir, "argv-*"))
	for _, m := range matches {
		if err := os.Remove(m); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCodexDirector(t *testing.T) {
	e := kanbantest.New(t)
	ctx := context.Background()
	home, bin, args := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", home)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := "#!/bin/sh\nf=" + args + "/argv-$$\nprintf '%s\\0' \"$@\" > $f.tmp && mv $f.tmp $f\nexec sleep 60\n"
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.RepoPath, ".kanban.toml"), []byte("[harness]\ncodex_worker_model='worker-model'\ncodex_director_model='director-model'\ncodex_model='legacy-model'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := board.Init(e.RepoPath, board.Board{Name: "Root", Columns: []string{"Ready", "Doing", "Done"}}); err != nil {
		t.Fatal(err)
	}
	b := &db.Board{Name: "Root", Slug: "root", RepoPath: e.RepoPath, BaseBranch: "main"}
	if err := e.Store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cfg := director.Config{Store: e.Store, Sessions: e.Sessions, StateDir: filepath.Join(e.Dir, "director"), APIBase: e.Server.URL}
	d := director.New(cfg)
	t.Cleanup(func() { _, _ = d.Stop(ctx, b.ID) })
	if _, err := d.SetAgent(ctx, b.ID, "codex"); err != nil {
		t.Fatal(err)
	}
	launch := func() []string {
		t.Helper()
		clearArgv(t, args)
		if _, err := d.Start(ctx, b.ID); err != nil {
			t.Fatal(err)
		}
		argv := waitArgv(t, args)
		if !slices.Contains(argv, "model_auto_compact_token_limit=200000") {
			t.Fatalf("missing default live context threshold: %q", argv)
		}
		if i := slices.Index(argv, "--model"); i < 0 || i+1 >= len(argv) || argv[i+1] != "director-model" {
			t.Fatalf("missing model: %q", argv)
		}
		return argv
	}
	stop := func() string {
		t.Helper()
		st, err := d.Stop(ctx, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		return st.CodexSessionID
	}
	now := time.Now().UTC()
	day := filepath.Join(home, "sessions", now.Format("2006"), now.Format("01"), now.Format("02"))
	if err := os.MkdirAll(day, 0755); err != nil {
		t.Fatal(err)
	}
	rollout := func(id, cwd, events string) string {
		t.Helper()
		path := filepath.Join(day, "rollout-"+id+".jsonl")
		if err := os.WriteFile(path, []byte(`{"type":"session_meta","payload":{"id":"`+id+`","cwd":"`+cwd+`"}}`+"\n"+events), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	rollout("old", e.RepoPath, "")
	if argv := launch(); slices.Contains(argv, "resume") || !strings.Contains(argv[len(argv)-1], "## Projects") {
		t.Fatal("expected fresh director skill")
	}
	rollout("live", e.RepoPath, "")
	rollout("other", bin, "")
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, err := d.Status(ctx, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		if st.CodexSessionID == "live" && st.LastActive != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("rollout not captured: %+v", st)
		}
		time.Sleep(25 * time.Millisecond)
	}
	stop()
	d = director.New(cfg)
	argv := launch()
	if !slices.Equal(argv[len(argv)-2:], []string{"resume", "live"}) {
		t.Fatalf("expected live resume: %q", argv)
	}
	stop()
	rollout("live", e.RepoPath, `{"type":"event_msg","payload":{"type":"agent_message","message":"pending review"}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":200000}}}}
`)
	argv = launch()
	if slices.Contains(argv, "resume") || !strings.Contains(argv[len(argv)-1], "Assistant: pending review") {
		t.Fatal("expected handover at threshold")
	}
	path := rollout("replacement", e.RepoPath, "")
	if id := stop(); id != "replacement" {
		t.Fatalf("replacement id %q", id)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	argv = launch()
	if slices.Contains(argv, "resume") || stop() != "" {
		t.Fatal("dead rollout retained")
	}
}

// A Codex director falls back from its role key to the legacy codex_model,
// and passes no --model flag when neither is configured (Codex CLI default).
func TestCodexDirectorModelLegacyAndDefault(t *testing.T) {
	e := kanbantest.New(t)
	ctx := context.Background()
	home, bin, args := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", home)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := "#!/bin/sh\nf=" + args + "/argv-$$\nprintf '%s\\0' \"$@\" > $f.tmp && mv $f.tmp $f\nexec sleep 60\n"
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(e.RepoPath, ".kanban.toml")
	if err := os.WriteFile(cfgPath, []byte("[harness]\ncodex_model = 'legacy-director'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := board.Init(e.RepoPath, board.Board{Name: "Root", Columns: []string{"Ready", "Doing", "Done"}}); err != nil {
		t.Fatal(err)
	}
	b := &db.Board{Name: "Root", Slug: "root", RepoPath: e.RepoPath, BaseBranch: "main"}
	if err := e.Store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	d := director.New(director.Config{Store: e.Store, Sessions: e.Sessions, StateDir: filepath.Join(e.Dir, "director"), APIBase: e.Server.URL})
	t.Cleanup(func() { _, _ = d.Stop(ctx, b.ID) })
	if _, err := d.SetAgent(ctx, b.ID, "codex"); err != nil {
		t.Fatal(err)
	}
	launch := func() []string {
		t.Helper()
		clearArgv(t, args)
		if _, err := d.Start(ctx, b.ID); err != nil {
			t.Fatal(err)
		}
		return waitArgv(t, args)
	}
	checkModel := func(argv []string, want string) {
		t.Helper()
		i := slices.Index(argv, "--model")
		if want == "" {
			if i >= 0 {
				t.Fatalf("unexpected --model in argv: %q", argv)
			}
			return
		}
		if i < 0 || i+1 >= len(argv) || argv[i+1] != want {
			t.Fatalf("--model = %q, want %q; argv=%q", argv, want, argv)
		}
	}
	checkModel(launch(), "legacy-director")
	if _, err := d.Stop(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	// Role-specific key beats the legacy fallback.
	if err := os.WriteFile(cfgPath, []byte("[harness]\ncodex_model = 'legacy-director'\ncodex_director_model = 'role-director'\ncodex_worker_model = 'worker-model'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	checkModel(launch(), "role-director")
	if _, err := d.Stop(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	// No configured model passes no flag, leaving the Codex CLI default.
	if err := os.WriteFile(cfgPath, []byte("[harness]\nid = 'codex'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	checkModel(launch(), "")
}

// The global pause stops every board's director, refuses starts, persists
// across a fresh Director over the same state dir, and resumes the directors
// that were enabled.
func TestGlobalPauseStopsAndResumesDirectors(t *testing.T) {
	e := kanbantest.New(t)
	ctx := context.Background()
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := "#!/bin/sh\nexec sleep 60\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	cols := []string{"Ready", "Doing", "Done"}
	ids := make([]int64, 0, 2)
	for _, dir := range []string{"one", "two"} {
		root := filepath.Join(e.RepoPath, dir)
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := board.Init(root, board.Board{Name: dir, Columns: cols}); err != nil {
			t.Fatal(err)
		}
		b := &db.Board{Name: dir, Slug: dir, RepoPath: e.RepoPath, ProjectDir: dir, BaseBranch: "main"}
		if err := e.Store.CreateBoard(ctx, b); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, b.ID)
	}
	stateDir := filepath.Join(e.Dir, "director")
	cfg := director.Config{Store: e.Store, Sessions: e.Sessions, StateDir: stateDir}
	d := director.New(cfg)
	for _, id := range ids {
		if _, err := d.SetAgent(ctx, id, "claude"); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Start(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range ids {
		if st, err := d.Status(ctx, id); err != nil || !st.Running {
			t.Fatalf("board %d not running before pause: %+v, %v", id, st, err)
		}
	}

	if st, err := d.SetPaused(ctx, true); err != nil || !st.Paused {
		t.Fatalf("SetPaused(true) = %+v, %v", st, err)
	}
	for _, id := range ids {
		st, err := d.Status(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if st.Running || !st.Enabled {
			t.Fatalf("board %d after pause = %+v, want stopped but enabled", id, st)
		}
	}
	if _, err := d.Start(ctx, ids[0]); !errors.Is(err, director.ErrPaused) {
		t.Fatalf("Start while paused = %v, want ErrPaused", err)
	}

	d2 := director.New(cfg)
	t.Cleanup(func() { _, _ = d2.Stop(context.Background(), ids[0]); _, _ = d2.Stop(context.Background(), ids[1]) })
	if !d2.Paused() {
		t.Fatal("a fresh Director did not remember the global pause")
	}
	d2.Autostart(ctx)
	for _, id := range ids {
		if st, _ := d2.Status(ctx, id); st.Running {
			t.Fatalf("board %d started while paused after Restore", id)
		}
	}
	if st, err := d2.SetPaused(ctx, false); err != nil || st.Paused {
		t.Fatalf("SetPaused(false) = %+v, %v", st, err)
	}
	for _, id := range ids {
		st, err := d2.Status(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if !st.Running {
			t.Fatalf("board %d did not resume: %+v", id, st)
		}
	}
}
