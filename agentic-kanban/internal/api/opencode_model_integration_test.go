package api_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"

	_ "modernc.org/sqlite"
)

// startLocalOpenAI starts a local OpenAI-compatible SSE endpoint that records
// every requested model and never forwards outbound requests, plus a local
// HTTP proxy that rejects all traffic with 502 so OpenCode cannot reach real
// providers during tests.
func startLocalOpenAI(t *testing.T) (baseURL, proxyURL string, models func() []string) {
	t.Helper()
	var (
		mu   sync.Mutex
		seen []string
	)
	providerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var doc struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(body, &doc)
		mu.Lock()
		seen = append(seen, doc.Model)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w,
			"data: %s\n\ndata: %s\n\ndata: [DONE]\n\n",
			fmt.Sprintf(`{"id":"c1","object":"chat.completion.chunk","created":1,"model":%q,"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":null}]}`, doc.Model),
			fmt.Sprintf(`{"id":"c1","object":"chat.completion.chunk","created":1,"model":%q,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`, doc.Model),
		)
	}))
	t.Cleanup(providerSrv.Close)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(proxy.Close)
	return providerSrv.URL + "/v1", proxy.URL, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

// TestOpencodeWorkersIgnoreStaleModelJSON launches real OpenCode 2.5.0 worker
// processes concurrently in throwaway HOMEs whose ~/.local/state/opencode/model.json
// lists glm-local (variant high) first under recent. Every worker must run the
// configured deepseek-local model and leave the user's model.json untouched.
// Fails on master where --prompt races /api/model and shares model.json.
func TestOpencodeWorkersIgnoreStaleModelJSON(t *testing.T) {
	opencodeBin, err := exec.LookPath("opencode")
	if err != nil {
		t.Skip("opencode binary not on PATH")
	}
	providerURL, proxyURL, seenModels := startLocalOpenAI(t)
	e := newEnv(t)
	// Do not override KANBAN_AGENTS_BIN; use the resolved opencode binary.
	t.Setenv("KANBAN_AGENTS_BIN", "")

	// Configure a board with the local provider's deepseek-local model.
	const wantModel = "local/deepseek-local"
	if err := os.WriteFile(filepath.Join(e.repoPath, ".kanban.toml"),
		[]byte("[harness]\nopencode_model = \""+wantModel+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := e.seedBoard("OC Race")
	if _, err := board.Init(e.repoPath, board.Board{
		Name: "OC Race", Columns: []string{"Ready", "Doing"},
		Director: &board.Director{MaxSessions: 12},
	}); err != nil {
		t.Fatal(err)
	}

	const count = 8
	homes := make([]string, count)
	userModelPaths := make([]string, count)
	userModelOrig := []byte(`{"recent":[{"providerID":"local","modelID":"glm-local","variant":"high"}],"favorite":[],"variant":{"local/glm-local":"high"}}`)
	userCfgBytes, err := json.Marshal(map[string]any{
		"$schema": "https://opencode.ai/config.json",
		"provider": map[string]any{
			"local": map[string]any{
				"npm":     "@ai-sdk/openai-compatible",
				"name":    "Local",
				"options": map[string]any{"baseURL": providerURL},
				"models": map[string]any{
					"deepseek-local": map[string]any{
						"name":  "DeepSeek Local",
						"limit": map[string]any{"context": 128000, "output": 4096},
					},
					"glm-local": map[string]any{
						"name":     "GLM Local",
						"limit":    map[string]any{"context": 128000, "output": 4096},
						"variants": map[string]any{"high": map[string]any{"reasoningEffort": "high"}},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	userCfg := string(userCfgBytes)

	// Each concurrent worker gets its own throwaway HOME whose model.json lists
	// glm-stub#high first (simulating the user's last manual pick).
	sessions := make([]*db.Session, count)
	sbs := make([]*sandbox.Sandbox, count)
	workDirs := make([]string, count)
	for i := range count {
		hdir := t.TempDir()
		homes[i] = hdir
		for _, sub := range []string{".config/opencode", ".local/state/opencode", ".local/share/opencode", ".cache/opencode", "work"} {
			if err := os.MkdirAll(filepath.Join(hdir, sub), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(hdir, ".config/opencode/opencode.json"), []byte(userCfg), 0o600); err != nil {
			t.Fatal(err)
		}
		userModelPaths[i] = filepath.Join(hdir, ".local/state/opencode/model.json")
		if err := os.WriteFile(userModelPaths[i], userModelOrig, 0o600); err != nil {
			t.Fatal(err)
		}
		workDirs[i] = filepath.Join(hdir, "work")

		tk := e.seedTicket(b, fmt.Sprintf("oc-%d", i))
		sess := e.seedSession(tk)
		if err := e.store.UpdateSessionHarness(t.Context(), sess.ID, "opencode"); err != nil {
			t.Fatal(err)
		}
		sessions[i] = sess
		pluginDir := filepath.Join(hdir, ".cache", "kanban", "opencode-plugin")
		if err := harness.WriteOpencodePlugin(pluginDir); err != nil {
			t.Fatal(err)
		}
		cfg := harness.OpencodeConfig(wantModel, pluginDir)
		sbs[i] = &sandbox.Sandbox{
			ID: fmt.Sprintf("oc-race-%d", sess.ID),
			Spec: sandbox.Spec{
				Dir:    workDirs[i],
				Direct: true,
				Env: map[string]string{
					"HOME":                    hdir,
					"XDG_CONFIG_HOME":         filepath.Join(hdir, ".config"),
					"XDG_DATA_HOME":           filepath.Join(hdir, ".local/share"),
					"XDG_STATE_HOME":          filepath.Join(hdir, ".local/state"),
					"XDG_CACHE_HOME":          filepath.Join(hdir, ".cache"),
					"TERM":                    "xterm-256color",
					"HTTP_PROXY":              proxyURL,
					"HTTPS_PROXY":             proxyURL,
					"NO_PROXY":                "127.0.0.1,localhost",
					"KANBAN_API_URL":          e.srv.URL,
					"KANBAN_SESSION_ID":       strconv.FormatInt(sess.ID, 10),
					harness.OpencodeConfigEnv: cfg,
				},
			},
		}
	}

	// Start all workers concurrently to trigger OpenCode 2.5.0's startup race.
	hn := harness.Get("opencode")
	var wg sync.WaitGroup
	errs := make(chan error, count)
	for i := range count {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sb, cmd, err := session.ConfigureAgent(sbs[i], "opencode", []string{opencodeBin, "--standalone", "--auto"}, workDirs[i], board.Director{})
			if err != nil {
				errs <- fmt.Errorf("worker %d ConfigureAgent: %w", i, err)
				return
			}
			cmd, inArgv := hn.CommandWithPrompt(cmd, "say ok")
			started, err := e.sessions.StartStandalone(sessions[i].ID, sb, "opencode", cmd, workDirs[i])
			if err != nil {
				errs <- fmt.Errorf("worker %d StartStandalone: %w", i, err)
				return
			}
			if !started {
				errs <- fmt.Errorf("worker %d StartStandalone: not started", i)
				return
			}
			if !inArgv {
				if err := e.sessions.SendAgent(sessions[i].ID, "say ok"); err != nil {
					errs <- fmt.Errorf("worker %d SendAgent: %w", i, err)
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		for _, sess := range sessions {
			e.sessions.StopAgent(ctx, sess.ID)
		}
	})

	// Wait for every worker to create its session in opencode.db with a model.
	for i := range count {
		dbPath := filepath.Join(homes[i], ".local/share/opencode/opencode.db")
		var gotModel string
		var lastErr string
		var seenRows int
		deadline := time.Now().Add(25 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(dbPath); err != nil {
				lastErr = err.Error()
				time.Sleep(50 * time.Millisecond)
				continue
			}
			conn, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath)+"?mode=ro&_pragma=busy_timeout(2000)")
			if err != nil {
				lastErr = err.Error()
				time.Sleep(50 * time.Millisecond)
				continue
			}
			var m sql.NullString
			err = conn.QueryRow(`SELECT model FROM session_v2 LIMIT 1`).Scan(&m)
			_ = conn.QueryRow(`SELECT COUNT(*) FROM session_v2`).Scan(&seenRows)
			conn.Close()
			if err == nil && m.Valid && m.String != "" {
				gotModel = m.String
				break
			}
			if err != nil {
				lastErr = err.Error()
			} else {
				lastErr = "model column null/empty"
			}
			time.Sleep(50 * time.Millisecond)
		}
		if gotModel == "" {
			scr, _ := e.sessions.AgentScreen(sessions[i].ID)
			t.Fatalf("timed out waiting for worker %d (session %d) opencode session model: rows=%d err=%s screen=%q", i, sessions[i].ID, seenRows, lastErr, string(scr))
		}
		if !strings.Contains(gotModel, `"id":"deepseek-local"`) || !strings.Contains(gotModel, `"providerID":"local"`) {
			t.Errorf("worker %d ran model %s, want local/deepseek-local", i, gotModel)
		}
		// Ensure the user's own model.json was never modified.
		if got, err := os.ReadFile(userModelPaths[i]); err != nil || string(got) != string(userModelOrig) {
			t.Errorf("worker %d modified user model.json: got=%q err=%v", i, got, err)
		}
	}

	// Ensure no HTTP request ever asked for glm-local or anything other than deepseek-local.
	for _, m := range seenModels() {
		if m != "deepseek-local" {
			t.Errorf("local provider received unexpected model %q (all: %q)", m, seenModels())
		}
	}

	// The activity plugin must have reported the observed model for every session.
	for i, sess := range sessions {
		waitFor(t, 5*time.Second, fmt.Sprintf("worker %d observed model", i), func() bool {
			wm := decodeJSON[struct {
				ObservedModels []string `json:"observed_models"`
			}](t, e.get(fmt.Sprintf("/api/sessions/%d/worker-models", sess.ID)))
			return len(wm.ObservedModels) == 1 && wm.ObservedModels[0] == wantModel
		})
	}
}

func TestOpencodeObservedModelAndMismatchNotice(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	e := newEnvWith(t, kanbantest.Options{DirectorIO: rec})
	if err := os.WriteFile(filepath.Join(e.repoPath, ".kanban.toml"),
		[]byte("[harness]\nopencode_model = \"opencode-go/deepseek-v4.1-flash\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := e.seedBoard("OC Observed")
	fs, err := board.Init(e.repoPath, board.Board{
		Name: "OC Observed", Columns: []string{"Ready", "Doing"},
		Director: &board.Director{Mode: board.ModeOperator},
	})
	if err != nil {
		t.Fatal(err)
	}
	tk := e.seedTicket(b, "check-model")
	if _, err := fs.Create(board.Ticket{Slug: tk.Slug, Title: tk.Title, Column: "Doing"}, "director"); err != nil {
		t.Fatal(err)
	}
	sess := e.seedSession(tk)
	if err := e.store.UpdateSessionHarness(t.Context(), sess.ID, "opencode"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	if err := e.store.UpdateSessionLifecycle(t.Context(), sess.ID, db.SessionStatusWorking, nil, &now, nil, nil); err != nil {
		t.Fatal(err)
	}

	// Report a matching model: recorded on worker-models, no mismatch notice.
	resp := e.post(fmt.Sprintf("/api/sessions/%d/opencode-model", sess.ID), map[string]any{
		"phase":               "session.step.started",
		"opencode_session_id": "ses_abc",
		"turn_id":             "msg_1",
		"model":               "opencode-go/deepseek-v4.1-flash",
		"variant":             "default",
	})
	assertStatus(t, resp, http.StatusNoContent)

	wm := decodeJSON[struct {
		Harness        string   `json:"harness"`
		RequestedModel string   `json:"requested_model"`
		ObservedModels []string `json:"observed_models"`
	}](t, e.get(fmt.Sprintf("/api/sessions/%d/worker-models", sess.ID)))
	if wm.Harness != "opencode" || wm.RequestedModel != "opencode-go/deepseek-v4.1-flash" ||
		len(wm.ObservedModels) != 1 || wm.ObservedModels[0] != "opencode-go/deepseek-v4.1-flash" {
		t.Fatalf("worker-models after match = %+v", wm)
	}
	time.Sleep(300 * time.Millisecond)
	if got := rec.Notices(); len(got) != 0 {
		t.Fatalf("matching model queued unexpected notices: %q", got)
	}

	// Report a mismatching model twice: recorded AND queued as a single notice.
	for _, msgID := range []string{"msg_2", "msg_3"} {
		resp = e.post(fmt.Sprintf("/api/sessions/%d/opencode-model", sess.ID), map[string]any{
			"phase":               "session.step.started",
			"opencode_session_id": "ses_abc",
			"turn_id":             msgID,
			"model":               "opencode-go/glm-5.3",
			"variant":             "high",
		})
		assertStatus(t, resp, http.StatusNoContent)
	}
	waitFor(t, 5*time.Second, "model mismatch notice", func() bool {
		return len(rec.Notices()) >= 1
	})
	time.Sleep(300 * time.Millisecond)
	got := rec.Notices()
	want := fmt.Sprintf("[kanban] session %d (%s) model mismatch: requested opencode-go/deepseek-v4.1-flash, running opencode-go/glm-5.3#high", sess.ID, tk.Slug)
	if len(got) != 1 || got[0] != want {
		t.Fatalf("mismatch notices = %q, want single %q", got, want)
	}

	wm = decodeJSON[struct {
		Harness        string   `json:"harness"`
		RequestedModel string   `json:"requested_model"`
		ObservedModels []string `json:"observed_models"`
	}](t, e.get(fmt.Sprintf("/api/sessions/%d/worker-models", sess.ID)))
	if len(wm.ObservedModels) != 2 || wm.ObservedModels[0] != "opencode-go/deepseek-v4.1-flash" || wm.ObservedModels[1] != "opencode-go/glm-5.3#high" {
		t.Fatalf("worker-models after mismatch = %+v", wm)
	}

	// Completing the step records completion status and token totals without
	// dropping the observed model.
	inTok, outTok, cacheRead := int64(120), int64(30), int64(50)
	resp = e.post(fmt.Sprintf("/api/sessions/%d/opencode-model", sess.ID), map[string]any{
		"phase":               "session.step.ended",
		"opencode_session_id": "ses_abc",
		"turn_id":             "msg_2",
		"finish":              "stop",
		"tokens": map[string]any{
			"input":  inTok,
			"output": outTok,
			"cache":  map[string]any{"read": cacheRead},
		},
	})
	assertStatus(t, resp, http.StatusNoContent)
	turns, err := e.store.ListWorkerTurns(t.Context(), []int64{b.ID})
	if err != nil {
		t.Fatal(err)
	}
	foundCompleted := false
	for _, tr := range turns {
		if tr.TurnID == "opencode:ses_abc:msg_2" {
			foundCompleted = true
			if tr.Status != "completed" || tr.ObservedModel != "opencode-go/glm-5.3#high" ||
				tr.TotalTokens == nil || *tr.TotalTokens != 200 {
				t.Fatalf("completed turn = %+v, want completed glm#high with 200 tokens", tr)
			}
		}
	}
	if !foundCompleted {
		t.Fatalf("completed turn not found in %+v", turns)
	}
}

func TestRunTicketOpencodeModel(t *testing.T) {
	e := newEnv(t)
	binDir := t.TempDir()
	recDir := t.TempDir()
	t.Setenv("KANBAN_AGENTS_BIN", binDir)
	// Local opencode shim that records argv, OPENCODE_CONFIG_CONTENT and the
	// per-session model.json, prints the ready marker, signals ready to the
	// server plugin endpoint, and reads the typed prompt.
	opencodeShim := fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail
f="%s/launch-$(date +%%s%%N)-$$"
printf '%%s\0' "$@" > "$f.argv"
printf '%%s' "${OPENCODE_CONFIG_CONTENT:-}" > "$f.cfg"
printf '%%s' "${XDG_STATE_HOME:-}" > "$f.state"
if [[ -n "${XDG_STATE_HOME:-}" && -f "$XDG_STATE_HOME/opencode/model.json" ]]; then
  cp "$XDG_STATE_HOME/opencode/model.json" "$f.model.json"
fi
if [[ -n "${KANBAN_API_URL:-}" && -n "${KANBAN_SESSION_ID:-}" ]]; then
  curl -sf -X POST -H "Content-Type: application/json" -d "{\"phase\":\"ready\",\"pty_id\":\"${KANBAN_PTY_ID:-}\"}" "$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/opencode-model" >/dev/null || true
fi
printf 'ctrl+p commands\r\n'
IFS= read -r -t 10 _ || true
sleep 30
`, recDir)
	if err := os.WriteFile(filepath.Join(binDir, "opencode"), []byte(opencodeShim), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.repoPath, ".kanban.toml"),
		[]byte("[harness]\nopencode_model = \"opencode-go/deepseek-v4.1-flash\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := e.seedBoard("OC Override")
	tk := e.seedTicket(b, "Override OC model")
	runPath := fmt.Sprintf("/api/boards/%d/run", b.ID)
	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		if sess, err := e.store.GetSessionByTicket(ctx, tk.ID); err == nil {
			_ = e.sessions.Stop(ctx, sess.ID)
		}
	})

	type launch struct {
		argv      []string
		cfg       string
		stateHome string
		modelJSON string
	}
	clearLaunches := func() {
		matches, _ := filepath.Glob(filepath.Join(recDir, "launch-*"))
		for _, m := range matches {
			_ = os.Remove(m)
		}
	}
	waitLaunch := func() launch {
		t.Helper()
		var base string
		waitFor(t, 10*time.Second, "fake opencode launch", func() bool {
			matches, _ := filepath.Glob(filepath.Join(recDir, "launch-*.argv"))
			if len(matches) == 0 {
				return false
			}
			base = strings.TrimSuffix(matches[0], ".argv")
			return true
		})
		argvRaw, _ := os.ReadFile(base + ".argv")
		cfgRaw, _ := os.ReadFile(base + ".cfg")
		stateRaw, _ := os.ReadFile(base + ".state")
		modelRaw, _ := os.ReadFile(base + ".model.json")
		return launch{
			argv:      strings.Split(strings.TrimSuffix(string(argvRaw), "\x00"), "\x00"),
			cfg:       string(cfgRaw),
			stateHome: string(stateRaw),
			modelJSON: string(modelRaw),
		}
	}

	type runResp struct {
		Session db.Session `json:"session"`
		Started bool       `json:"started"`
	}
	run := func(body map[string]any) (runResp, launch) {
		t.Helper()
		clearLaunches()
		resp := e.post(runPath, body)
		assertStatus(t, resp, http.StatusOK)
		return decodeJSON[runResp](t, resp), waitLaunch()
	}

	// Default launch uses opencode_model and passes neither --model nor --prompt.
	res, got := run(map[string]any{"ticket": tk.Slug, "prompt": "first", "harness": "opencode"})
	if !res.Started || res.Session.Model != "" {
		t.Fatalf("default run = %+v, want started with no override", res.Session)
	}
	if _, ok := apiModelFlag(got.argv); ok {
		t.Fatalf("opencode argv should not contain --model: %q", got.argv)
	}
	for _, a := range got.argv {
		if a == "--prompt" {
			t.Fatalf("opencode argv should not contain --prompt: %q", got.argv)
		}
	}
	if harness.OpencodeConfigModel(got.cfg) != "opencode-go/deepseek-v4.1-flash" {
		t.Fatalf("default cfg model = %q", got.cfg)
	}
	if !strings.Contains(got.modelJSON, `"modelID":"deepseek-v4.1-flash"`) {
		t.Fatalf("default per-session model.json = %s", got.modelJSON)
	}
	sessID := res.Session.ID
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/stop", sessID), nil), http.StatusNoContent)

	// Per-session override is stored, shown on worker-models and sessions list,
	// applied to OPENCODE_CONFIG_CONTENT and model.json, and never passed as --model.
	res, got = run(map[string]any{"ticket": tk.Slug, "prompt": "second", "harness": "opencode", "model": "opencode-go/alt-model#low"})
	if !res.Started || res.Session.Model != "opencode-go/alt-model#low" {
		t.Fatalf("override run = %+v", res.Session)
	}
	if _, ok := apiModelFlag(got.argv); ok {
		t.Fatalf("opencode override argv should not contain --model: %q", got.argv)
	}
	if harness.OpencodeConfigModel(got.cfg) != "opencode-go/alt-model#low" {
		t.Fatalf("override cfg model = %q", got.cfg)
	}
	if !strings.Contains(got.modelJSON, `"modelID":"alt-model"`) || !strings.Contains(got.modelJSON, `"variant":"low"`) {
		t.Fatalf("override per-session model.json = %s", got.modelJSON)
	}
	wm := decodeJSON[struct {
		RequestedModel string `json:"requested_model"`
	}](t, e.get(fmt.Sprintf("/api/sessions/%d/worker-models", sessID)))
	if wm.RequestedModel != "opencode-go/alt-model#low" {
		t.Fatalf("worker-models requested_model = %q, want opencode-go/alt-model#low", wm.RequestedModel)
	}
	rows := decodeJSON[[]map[string]any](t, e.get(fmt.Sprintf("/api/boards/%d/sessions", b.ID)))
	if len(rows) != 1 || rows[0]["model"] != "opencode-go/alt-model#low" || rows[0]["agent_model"] != "opencode-go/alt-model#low" {
		t.Fatalf("session rows = %v", rows)
	}

	// "default" clears the override back to opencode_model.
	res, got = run(map[string]any{"ticket": tk.Slug, "prompt": "third", "model": "default"})
	if !res.Started || res.Session.Model != "" {
		t.Fatalf("cleared run = %+v", res.Session)
	}
	if harness.OpencodeConfigModel(got.cfg) != "opencode-go/deepseek-v4.1-flash" {
		t.Fatalf("cleared cfg model = %q", got.cfg)
	}
	wm = decodeJSON[struct {
		RequestedModel string `json:"requested_model"`
	}](t, e.get(fmt.Sprintf("/api/sessions/%d/worker-models", sessID)))
	if wm.RequestedModel != "opencode-go/deepseek-v4.1-flash" {
		t.Fatalf("cleared requested_model = %q, want opencode-go/deepseek-v4.1-flash", wm.RequestedModel)
	}
}

func TestOpencodeModelIgnoresStalePTYID(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	e := newEnvWith(t, kanbantest.Options{DirectorIO: rec})
	if err := os.WriteFile(filepath.Join(e.repoPath, ".kanban.toml"),
		[]byte("[harness]\nopencode_model = \"opencode-go/deepseek-v4.1-flash\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := e.seedBoard("OC Stale Run")
	fs, err := board.Init(e.repoPath, board.Board{
		Name: "OC Stale Run", Columns: []string{"Ready", "Doing"},
		Director: &board.Director{Mode: board.ModeOperator},
	})
	if err != nil {
		t.Fatal(err)
	}
	tk := e.seedTicket(b, "stale-pty-model")
	if _, err := fs.Create(board.Ticket{Slug: tk.Slug, Title: tk.Title, Column: "Doing"}, "director"); err != nil {
		t.Fatal(err)
	}
	sess := e.seedSession(tk)
	if err := e.store.UpdateSessionHarness(t.Context(), sess.ID, "opencode"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	if err := e.store.UpdateSessionLifecycle(t.Context(), sess.ID, db.SessionStatusWorking, nil, &now, nil, nil); err != nil {
		t.Fatal(err)
	}

	// Start a live OpenCode agent PTY with expectedModel so waitReady holds
	// SendAgent until the active run reports phase=ready.
	pluginDir := filepath.Join(e.dir, "oc-plugin")
	if err := harness.WriteOpencodePlugin(pluginDir); err != nil {
		t.Fatal(err)
	}
	cfg, err := harness.OpencodeSessionConfig(harness.OpencodeConfig("opencode-go/deepseek-v4.1-flash", pluginDir), pluginDir, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	sb := &sandbox.Sandbox{
		ID: "stale-pty-test",
		Spec: sandbox.Spec{
			Dir:    e.dir,
			Direct: true,
			Env: map[string]string{
				"KANBAN_API_URL":          e.srv.URL,
				"KANBAN_SESSION_ID":       strconv.FormatInt(sess.ID, 10),
				harness.OpencodeConfigEnv: cfg,
			},
		},
	}
	started, err := e.sessions.StartStandalone(sess.ID, sb, "opencode", []string{"bash", "-c", "printf 'ctrl+p commands\\r\\n'; sleep 30"}, e.dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v", started, err)
	}
	t.Cleanup(func() { e.sessions.StopAgent(context.WithoutCancel(t.Context()), sess.ID) })

	activeMarker, ok := e.sessions.AgentMarker(sess.ID)
	if !ok || activeMarker == "" {
		t.Fatal("expected running agent marker")
	}

	// A stale ready report must not release SendAgent.
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/opencode-model", sess.ID), map[string]any{
		"phase":  "ready",
		"pty_id": "stale-run-id",
		"model":  "opencode-go/deepseek-v4.1-flash",
	}), http.StatusNoContent)

	sent := make(chan error, 1)
	go func() {
		sent <- e.sessions.SendAgent(sess.ID, "hello active run")
	}()
	select {
	case err := <-sent:
		t.Fatalf("stale ready report unblocked SendAgent: %v", err)
	case <-time.After(700 * time.Millisecond):
	}

	// A stale step.started with a mismatching model must neither be recorded
	// nor notify the director.
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/opencode-model", sess.ID), map[string]any{
		"phase":               "session.step.started",
		"pty_id":              "stale-run-id",
		"opencode_session_id": "ses_stale",
		"turn_id":             "msg_stale",
		"model":               "opencode-go/glm-5.3",
		"variant":             "high",
	}), http.StatusNoContent)
	time.Sleep(200 * time.Millisecond)
	wm := decodeJSON[struct {
		ObservedModels []string `json:"observed_models"`
	}](t, e.get(fmt.Sprintf("/api/sessions/%d/worker-models", sess.ID)))
	if len(wm.ObservedModels) != 0 {
		t.Fatalf("stale pty_id recorded observed models: %+v", wm.ObservedModels)
	}
	if got := rec.Notices(); len(got) != 0 {
		t.Fatalf("stale pty_id queued notices: %q", got)
	}

	// Reporting phase=ready with the active marker releases SendAgent.
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/opencode-model", sess.ID), map[string]any{
		"phase":  "ready",
		"pty_id": activeMarker,
		"model":  "opencode-go/deepseek-v4.1-flash",
	}), http.StatusNoContent)
	select {
	case err := <-sent:
		if err != nil {
			t.Fatalf("SendAgent failed after active ready report: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("active ready report did not unblock SendAgent")
	}

	// A stale session.step.ended must not complete an active turn.
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/opencode-model", sess.ID), map[string]any{
		"phase":               "session.step.started",
		"pty_id":              activeMarker,
		"opencode_session_id": "ses_active",
		"turn_id":             "msg_active",
		"model":               "opencode-go/deepseek-v4.1-flash",
	}), http.StatusNoContent)
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/opencode-model", sess.ID), map[string]any{
		"phase":               "session.step.ended",
		"pty_id":              "stale-run-id",
		"opencode_session_id": "ses_active",
		"turn_id":             "msg_active",
	}), http.StatusNoContent)
	turns, err := e.store.ListWorkerTurns(t.Context(), []int64{b.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range turns {
		if tr.TurnID == "opencode:ses_active:msg_active" && tr.Status != "running" {
			t.Fatalf("stale step.ended changed active turn status to %q", tr.Status)
		}
	}
}
