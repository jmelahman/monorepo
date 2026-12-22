package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

// repeat the tiny helper so this test doesn't depend on director_test package
func apiModelFlag(argv []string) (string, bool) {
	for i := range len(argv) - 1 {
		if argv[i] == "--model" {
			return argv[i+1], true
		}
	}
	return "", false
}

func apiWaitArgv(t *testing.T, dir string) []string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		matches, _ := filepath.Glob(filepath.Join(dir, "argv-*"))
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

func apiClearArgv(t *testing.T, dir string) {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(dir, "argv-*"))
	for _, m := range matches {
		if err := os.Remove(m); err != nil {
			t.Fatal(err)
		}
	}
}

// Codex worker launches take their model from the per-session override or
// the layered worker config, reject incompatible harnesses, restart a running
// agent when its model changes, and clear the override on a harness switch.
func TestRunTicketCodexModel(t *testing.T) {
	e := newEnv(t)
	args := kanbantest.RecordAgentArgv(t, "codex")
	if err := os.WriteFile(filepath.Join(e.repoPath, ".kanban.toml"), []byte("[harness]\ncodex_worker_model = \"config-worker\"\ncodex_director_model = \"config-director\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	b := e.seedBoard("Models")
	lean := false
	fs, err := board.Init(e.repoPath, board.Board{
		Name: "Models", Columns: []string{"Ready", "Doing", "Done"},
		Director: &board.Director{AutocompactTokens: 150000, LeanContext: &lean},
	})
	if err != nil {
		t.Fatal(err)
	}
	tk := e.seedTicket(b, "Use model")
	if _, err := fs.Create(board.Ticket{Slug: tk.Slug, Title: tk.Title, Column: "Ready"}, "director"); err != nil {
		t.Fatal(err)
	}
	runPath := fmt.Sprintf("/api/boards/%d/run", b.ID)
	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		if sess, err := e.store.GetSessionByTicket(ctx, tk.ID); err == nil {
			_ = e.sessions.Stop(ctx, sess.ID)
		}
	})

	type runResp struct {
		Session db.Session `json:"session"`
		Started bool       `json:"started"`
	}
	run := func(body map[string]any) runResp {
		t.Helper()
		apiClearArgv(t, args)
		resp := e.post(runPath, body)
		assertStatus(t, resp, http.StatusOK)
		return decodeJSON[runResp](t, resp)
	}

	// Fresh launch: no override uses codex_worker_model, not the director key.
	res := run(map[string]any{"ticket": tk.Slug, "prompt": "first", "harness": "codex"})
	if res.Session.Model != "" || !res.Started {
		t.Fatalf("fresh session = %+v, started %v; want no override and started", res.Session, res.Started)
	}
	argv := apiWaitArgv(t, args)
	if !slices.Contains(argv, "model_auto_compact_token_limit=150000") || slices.Contains(argv, "--disable") {
		t.Fatalf("worker should get the board cap with lean mode off: %q", argv)
	}
	if got, ok := apiModelFlag(argv); !ok || got != "config-worker" {
		t.Fatalf("fresh argv --model = (%q, %v), want config-worker; argv=%q", got, ok, argv)
	}
	ft, err := fs.Get(tk.Slug)
	if err != nil {
		t.Fatal(err)
	}
	dispatches := 0
	for _, event := range ft.History {
		if event.Kind == board.EventDispatched && event.Harness == "codex" && !event.At.IsZero() {
			dispatches++
		}
	}
	if dispatches != 1 {
		t.Fatalf("want one recorded Codex dispatch; history: %+v", ft.History)
	}
	sessID := res.Session.ID
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/stop", sessID), nil), http.StatusNoContent)

	// Fresh launch with --model stores the override and uses it.
	res = run(map[string]any{"ticket": tk.Slug, "prompt": "second", "harness": "codex", "model": "override-a"})
	if res.Session.Model != "override-a" || !res.Started {
		t.Fatalf("override session = %+v, started %v; want override-a", res.Session, res.Started)
	}
	argv = apiWaitArgv(t, args)
	if got, ok := apiModelFlag(argv); !ok || got != "override-a" {
		t.Fatalf("override argv --model = (%q, %v), want override-a; argv=%q", got, ok, argv)
	}
	stored, err := e.store.GetSession(t.Context(), sessID)
	if err != nil || stored.Model != "override-a" {
		t.Fatalf("stored session = %+v, %v; want model override-a", stored, err)
	}
	rows := decodeJSON[[]map[string]any](t, e.get(fmt.Sprintf("/api/boards/%d/sessions", b.ID)))
	if len(rows) != 1 || rows[0]["model"] != "override-a" || rows[0]["agent_model"] != "override-a" {
		t.Fatalf("session rows = %v, want model and agent_model override-a", rows)
	}

	// Changing the model of a running agent stops it and starts a fresh agent
	// on the new model rather than relabeling the old one.
	res = run(map[string]any{"ticket": tk.Slug, "prompt": "third", "model": "override-b"})
	if res.Session.Model != "override-b" || !res.Started {
		t.Fatalf("changed model session = %+v, started %v; want override-b and a new launch", res.Session, res.Started)
	}
	argv = apiWaitArgv(t, args)
	if got, ok := apiModelFlag(argv); !ok || got != "override-b" {
		t.Fatalf("changed argv --model = (%q, %v), want override-b; argv=%q", got, ok, argv)
	}

	// A persisted override survives container stop/start on a resumed launch.
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/stop", sessID), nil), http.StatusNoContent)
	res = run(map[string]any{"ticket": tk.Slug, "prompt": "fourth"})
	if res.Session.Model != "override-b" || !res.Started {
		t.Fatalf("resumed session = %+v, started %v; want persisted override-b", res.Session, res.Started)
	}
	argv = apiWaitArgv(t, args)
	if got, ok := apiModelFlag(argv); !ok || got != "override-b" {
		t.Fatalf("resumed argv --model = (%q, %v), want override-b; argv=%q", got, ok, argv)
	}

	// OpenCode accepts provider/model overrides via config and refuses values
	// without a provider prefix before changing the session.
	for _, body := range []map[string]any{
		{"ticket": tk.Slug, "prompt": "no", "harness": "opencode", "model": "override-c"},
	} {
		resp := e.post(runPath, body)
		assertStatus(t, resp, http.StatusBadRequest)
		if text := string(readBody(t, resp)); !strings.Contains(text, "provider/model") {
			t.Errorf("400 body = %q, want provider/model error", text)
		}
	}
	stored, _ = e.store.GetSession(t.Context(), sessID)
	if stored.Model != "override-b" || stored.Harness != "codex" {
		t.Fatalf("refused model request changed session = %+v", stored)
	}

	// A model that starts with "-" or contains whitespace is refused before
	// changing the session.
	for _, bad := range []string{"-relay", "gpt 5.2", "gpt\t5.2"} {
		resp := e.post(runPath, map[string]any{"ticket": tk.Slug, "prompt": "no", "model": bad})
		assertStatus(t, resp, http.StatusBadRequest)
		if text := string(readBody(t, resp)); !strings.Contains(text, "model") {
			t.Errorf("400 body for %q = %q, want model validation error", bad, text)
		}
	}
	stored, _ = e.store.GetSession(t.Context(), sessID)
	if stored.Model != "override-b" {
		t.Fatalf("invalid model request changed session = %+v", stored)
	}

	// A brand-new ticket on OpenCode refuses an invalid model without creating
	// a session.
	tk2 := e.seedTicket(b, "Invalid opencode model")
	resp := e.post(runPath, map[string]any{"ticket": tk2.Slug, "prompt": "no", "harness": "opencode", "model": "override-c"})
	assertStatus(t, resp, http.StatusBadRequest)
	if _, err := e.store.GetSessionByTicket(t.Context(), tk2.ID); err == nil {
		t.Error("refused model run created a session")
	}

	// Switching harness away from Codex clears the override; switching back
	// and running without --model uses the configured worker default.
	resp = e.put(fmt.Sprintf("/api/sessions/%d/harness", sessID), map[string]string{"harness": "claude"})
	assertStatus(t, resp, http.StatusOK)
	if got := decodeJSON[db.Session](t, resp); got.Model != "" {
		t.Fatalf("harness switch kept model override %q", got.Model)
	}
	assertStatus(t, e.put(fmt.Sprintf("/api/sessions/%d/harness", sessID), map[string]string{"harness": "codex"}), http.StatusOK)
	res = run(map[string]any{"ticket": tk.Slug, "prompt": "fifth"})
	if res.Session.Model != "" {
		t.Fatalf("session after harness switch = %+v, want cleared model", res.Session)
	}
	argv = apiWaitArgv(t, args)
	if got, ok := apiModelFlag(argv); !ok || got != "config-worker" {
		t.Fatalf("argv after harness switch --model = (%q, %v), want config-worker; argv=%q", got, ok, argv)
	}
	if slices.Contains(argv, "override-b") {
		t.Fatalf("old override leaked into argv: %q", argv)
	}
	// JSON body round-trip sanity: the response session carries no stale field.
	raw, _ := json.Marshal(res.Session)
	if strings.Contains(string(raw), "override-") {
		t.Errorf("session JSON still advertises override: %s", raw)
	}

	// model "default" clears the override; the next launch uses the
	// configured worker default.
	res = run(map[string]any{"ticket": tk.Slug, "prompt": "sixth", "model": "override-d"})
	if res.Session.Model != "override-d" {
		t.Fatalf("re-overridden session = %+v, want override-d", res.Session)
	}
	argv = apiWaitArgv(t, args)
	if got, ok := apiModelFlag(argv); !ok || got != "override-d" {
		t.Fatalf("re-override argv --model = (%q, %v), want override-d; argv=%q", got, ok, argv)
	}
	res = run(map[string]any{"ticket": tk.Slug, "prompt": "seventh", "model": "default"})
	if res.Session.Model != "" {
		t.Fatalf("cleared session = %+v, want empty model", res.Session)
	}
	argv = apiWaitArgv(t, args)
	if got, ok := apiModelFlag(argv); !ok || got != "config-worker" {
		t.Fatalf("argv after clear --model = (%q, %v), want config-worker; argv=%q", got, ok, argv)
	}
	if slices.Contains(argv, "override-d") {
		t.Fatalf("cleared override leaked into argv: %q", argv)
	}
}

func TestRunTicketClaudeModel(t *testing.T) {
	e := newEnv(t)
	args := kanbantest.RecordAgentArgv(t, "claude")
	b := e.seedBoard("Claude Models")
	tk := e.seedTicket(b, "Use claude model")
	runPath := fmt.Sprintf("/api/boards/%d/run", b.ID)
	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		if sess, err := e.store.GetSessionByTicket(ctx, tk.ID); err == nil {
			_ = e.sessions.Stop(ctx, sess.ID)
		}
	})

	type runResp struct {
		Session db.Session `json:"session"`
		Started bool       `json:"started"`
	}
	run := func(body map[string]any) runResp {
		t.Helper()
		apiClearArgv(t, args)
		resp := e.post(runPath, body)
		assertStatus(t, resp, http.StatusOK)
		return decodeJSON[runResp](t, resp)
	}

	// The default Claude harness accepts --model and passes the value through.
	res := run(map[string]any{"ticket": tk.Slug, "prompt": "first", "model": "opus"})
	if res.Session.Model != "opus" || !res.Started {
		t.Fatalf("override session = %+v, started %v; want claude override opus and started", res.Session, res.Started)
	}
	argv := apiWaitArgv(t, args)
	if got, ok := apiModelFlag(argv); !ok || got != "opus" {
		t.Fatalf("override argv --model = (%q, %v), want opus; argv=%q", got, ok, argv)
	}
	sessID := res.Session.ID
	stored, err := e.store.GetSession(t.Context(), sessID)
	if err != nil || stored.Model != "opus" {
		t.Fatalf("stored session = %+v, %v; want model override opus", stored, err)
	}

	// Changing the model of a running agent restarts it on the new model.
	res = run(map[string]any{"ticket": tk.Slug, "prompt": "second", "model": "claude-sonnet-5-6"})
	if res.Session.Model != "claude-sonnet-5-6" || !res.Started {
		t.Fatalf("changed model session = %+v, started %v; want a new launch", res.Session, res.Started)
	}
	argv = apiWaitArgv(t, args)
	if got, ok := apiModelFlag(argv); !ok || got != "claude-sonnet-5-6" {
		t.Fatalf("changed argv --model = (%q, %v), want claude-sonnet-5-6; argv=%q", got, ok, argv)
	}

	// The override survives a stop/start launch without --model.
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/stop", sessID), nil), http.StatusNoContent)
	res = run(map[string]any{"ticket": tk.Slug, "prompt": "third"})
	if res.Session.Model != "claude-sonnet-5-6" || !res.Started {
		t.Fatalf("resumed session = %+v, started %v; want persisted override", res.Session, res.Started)
	}
	argv = apiWaitArgv(t, args)
	if got, ok := apiModelFlag(argv); !ok || got != "claude-sonnet-5-6" {
		t.Fatalf("resumed argv --model = (%q, %v), want claude-sonnet-5-6; argv=%q", got, ok, argv)
	}

	// "default" clears the override and starts Claude without --model.
	res = run(map[string]any{"ticket": tk.Slug, "prompt": "fourth", "model": "default"})
	if res.Session.Model != "" || !res.Started {
		t.Fatalf("cleared session = %+v, started %v; want empty model and a fresh launch", res.Session, res.Started)
	}
	argv = apiWaitArgv(t, args)
	if got, ok := apiModelFlag(argv); ok || slices.Contains(argv, "--model") {
		t.Fatalf("cleared argv --model = (%q, %v); want no --model flag; argv=%q", got, ok, argv)
	}

	// Switching harness clears the override; switching back starts without one.
	res = run(map[string]any{"ticket": tk.Slug, "prompt": "fifth", "model": "haiku"})
	if res.Session.Model != "haiku" {
		t.Fatalf("re-overridden session = %+v, want override haiku", res.Session)
	}
	resp := e.put(fmt.Sprintf("/api/sessions/%d/harness", sessID), map[string]string{"harness": "opencode"})
	assertStatus(t, resp, http.StatusOK)
	if got := decodeJSON[db.Session](t, resp); got.Model != "" {
		t.Fatalf("harness switch kept model override %q", got.Model)
	}
	assertStatus(t, e.put(fmt.Sprintf("/api/sessions/%d/harness", sessID), map[string]string{"harness": "claude"}), http.StatusOK)
	res = run(map[string]any{"ticket": tk.Slug, "prompt": "sixth"})
	if res.Session.Model != "" || !res.Started {
		t.Fatalf("session after harness switch = %+v, started %v; want cleared model", res.Session, res.Started)
	}
	argv = apiWaitArgv(t, args)
	if _, ok := apiModelFlag(argv); ok || slices.Contains(argv, "--model") {
		t.Fatalf("argv after harness switch = %q; want no --model flag", argv)
	}
}

func TestRunTicketAgyModel(t *testing.T) {
	e := newEnv(t)
	args := kanbantest.RecordAgentArgv(t, "agy")
	cfg := filepath.Join(e.repoPath, ".kanban.toml")
	writeModel := func(model string) {
		t.Helper()
		if err := os.WriteFile(cfg, []byte(fmt.Sprintf("[harness]\nagy_worker_model = %q\n", model)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	b := e.seedBoard("Models")
	tk := e.seedTicket(b, "Use agy model")
	runPath := fmt.Sprintf("/api/boards/%d/run", b.ID)
	sessionsPath := fmt.Sprintf("/api/boards/%d/sessions", b.ID)
	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		if sess, err := e.store.GetSessionByTicket(ctx, tk.ID); err == nil {
			_ = e.sessions.Stop(ctx, sess.ID)
		}
	})

	run := func(override, wantOverride, wantModel string) int64 {
		t.Helper()
		apiClearArgv(t, args)
		resp := e.post(runPath, map[string]string{
			"ticket": tk.Slug, "prompt": "work the ticket", "harness": "agy", "model": override,
		})
		assertStatus(t, resp, http.StatusOK)
		result := decodeJSON[struct {
			Session db.Session `json:"session"`
			Started bool       `json:"started"`
		}](t, resp)
		if !result.Started || result.Session.Model != wantOverride {
			t.Fatalf("run = %+v, want a launch with override %q", result, wantOverride)
		}
		argv := apiWaitArgv(t, args)
		if got, ok := apiModelFlag(argv); got != wantModel || ok != (wantModel != "") {
			t.Fatalf("argv --model = (%q, %v), want %q (empty means absent); argv=%q", got, ok, wantModel, argv)
		}
		rows := decodeJSON[[]struct {
			Harness  string `json:"agent_harness"`
			Override string `json:"model"`
			Model    string `json:"agent_model"`
		}](t, e.get(sessionsPath))
		if len(rows) != 1 || rows[0].Harness != "agy" || rows[0].Override != wantOverride || rows[0].Model != wantModel {
			t.Fatalf("session rows = %+v, want agy, override %q, agent_model %q", rows, wantOverride, wantModel)
		}
		models := decodeJSON[struct {
			Requested string   `json:"requested_model"`
			Observed  []string `json:"observed_models"`
		}](t, e.get(fmt.Sprintf("/api/sessions/%d/worker-models", result.Session.ID)))
		if models.Requested != wantModel || len(models.Observed) != 0 {
			t.Fatalf("worker models = %+v, want requested %q and no observations", models, wantModel)
		}
		return result.Session.ID
	}

	writeModel("gemini-helium-high")
	run("", "", "gemini-helium-high")
	run("gemini-helium-low", "gemini-helium-low", "gemini-helium-low")
	writeModel("")
	run("default", "", "")
	sessID := run("gemini-helium-high", "gemini-helium-high", "gemini-helium-high")
	resp := e.put(fmt.Sprintf("/api/sessions/%d/harness", sessID), map[string]string{"harness": "codex"})
	assertStatus(t, resp, http.StatusOK)
	if got := decodeJSON[db.Session](t, resp); got.Model != "" {
		t.Fatalf("harness switch leaked the agy override to Codex: %q", got.Model)
	}
}
