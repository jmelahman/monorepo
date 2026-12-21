package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/director"
)

// sendAs sends a JSON request with extra headers, such as the director's
// actor header.
func (e *testEnv) sendAs(method, path string, body any, headers map[string]string) *http.Response {
	e.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			e.t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, e.srv.URL+path, &buf)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp
}

func (e *testEnv) initBoardFiles(name string, d *board.Director) {
	e.t.Helper()
	if _, err := board.Init(e.repoPath, board.Board{Name: name, Columns: []string{"Doing"}, Director: d}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) boardFile() board.Board {
	e.t.Helper()
	fs, err := board.Open(e.repoPath)
	if err != nil {
		e.t.Fatal(err)
	}
	b, err := fs.Board()
	if err != nil {
		e.t.Fatal(err)
	}
	return b
}

type statusView struct {
	Brief  bool           `json:"brief"`
	Limits board.Director `json:"limits"`
}

// The Settings sheet's director settings land in board.json, show in the
// director's status, and bad values are refused without writing anything.
func TestDirectorSettingsPatch(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Settings")
	e.initBoardFiles("Settings", &board.Director{MaxSessions: 3, AllowedTools: []string{"Bash(make:*)"}})
	limits := fmt.Sprintf("/api/boards/%d/director/limits", b.ID)

	resp := e.patch(limits, map[string]any{
		"max_sessions":      5,
		"harness_limits":    map[string]int{"claude": 0, "agy": 2, "opencode": 4},
		"max_jobs_per_hour": 12,
		"mode":              "operator",
		"worker_harness":    "claude",
		"forbid":            []string{"land", "jobs", "land"},
		"meta_review":       map[string]any{"enabled": true, "harness": "claude", "model": "small", "max_per_day": 3},
	})
	assertStatus(t, resp, http.StatusOK)
	wantCaps := map[string]int{"claude": 0, "agy": 2, "opencode": 4}
	st := decodeJSON[statusView](t, resp)
	wantMeta := &board.MetaReview{Enabled: true, Harness: "claude", Model: "small", MaxPerDay: 3}
	if st.Limits.MaxSessions != 5 || st.Limits.MaxJobsPerHour != 12 || st.Limits.Mode != board.ModeOperator ||
		st.Limits.WorkerHarness != "claude" || !slices.Equal(st.Limits.Forbid, []string{"jobs", "land"}) ||
		!maps.Equal(st.Limits.HarnessLimits, wantCaps) || st.Limits.MetaReview == nil || *st.Limits.MetaReview != *wantMeta {
		t.Fatalf("limits after patch = %+v", st.Limits)
	}
	got := e.boardFile().Director
	if got.MaxSessions != 5 || got.WorkerHarness != "claude" || !slices.Equal(got.Forbid, []string{"jobs", "land"}) ||
		!slices.Equal(got.AllowedTools, []string{"Bash(make:*)"}) || !maps.Equal(got.HarnessLimits, wantCaps) ||
		got.MetaReview == nil || *got.MetaReview != *wantMeta {
		t.Fatalf("board.json director = %+v", got)
	}

	// Fields left out stay; empty values clear.
	resp = e.patch(limits, map[string]any{"worker_harness": "", "forbid": []string{}})
	assertStatus(t, resp, http.StatusOK)
	if got := e.boardFile().Director; got.WorkerHarness != "" || len(got.Forbid) != 0 || got.MaxSessions != 5 || got.Mode != board.ModeOperator || !maps.Equal(got.HarnessLimits, wantCaps) {
		t.Fatalf("board.json director after clearing = %+v", got)
	}

	// Empty harness_limits map clears per-harness caps.
	resp = e.patch(limits, map[string]any{"harness_limits": map[string]int{}})
	assertStatus(t, resp, http.StatusOK)
	if got := e.boardFile().Director; len(got.HarnessLimits) != 0 || got.MaxSessions != 5 {
		t.Fatalf("board.json director after clearing harness_limits = %+v", got)
	}

	// Restore harness_limits so we can assert refused patches don't overwrite them.
	assertStatus(t, e.patch(limits, map[string]any{"harness_limits": wantCaps}), http.StatusOK)

	for _, bad := range []map[string]any{
		{"mode": "autopilot"},
		{"worker_harness": "nope"},
		{"forbid": []string{"everything"}},
		{"max_sessions": 0},
		{"harness_limits": map[string]int{"agy": -1}},
		{"harness_limits": map[string]int{"nope": 2}},
		{"meta_review": map[string]any{"max_per_day": -1}},
		{"meta_review": map[string]any{"harness": "codex"}},
	} {
		assertStatus(t, e.patch(limits, bad), http.StatusBadRequest)
	}
	if got := e.boardFile().Director; got.Mode != board.ModeOperator || got.MaxSessions != 5 || !maps.Equal(got.HarnessLimits, wantCaps) ||
		got.MetaReview == nil || *got.MetaReview != *wantMeta {
		t.Fatalf("a refused patch changed board.json: %+v", got)
	}

	// Only the user changes them.
	assertStatus(t, e.sendAs("PATCH", limits, map[string]any{"max_sessions": 1}, map[string]string{api.ActorHeader: director.Actor}), http.StatusForbidden)
	assertStatus(t, e.sendAs("PATCH", limits, map[string]any{"max_sessions": 1}, map[string]string{api.SessionIDHeader: "7"}), http.StatusForbidden)
}

// The brief reads and writes .board/director.md.
func TestDirectorBrief(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Brief")
	e.initBoardFiles("Brief", nil)
	path := fmt.Sprintf("/api/boards/%d/director/brief", b.ID)

	type brief struct {
		Path   string `json:"path"`
		Text   string `json:"text"`
		Exists bool   `json:"exists"`
	}
	if got := decodeJSON[brief](t, e.get(path)); got.Exists || got.Text != "" || got.Path != ".board/director.md" {
		t.Fatalf("brief before writing = %+v", got)
	}

	resp := e.put(path, map[string]string{"text": "# Brief\nShip the settings sheet."})
	assertStatus(t, resp, http.StatusOK)
	if got := decodeJSON[brief](t, resp); !got.Exists || got.Text != "# Brief\nShip the settings sheet.\n" {
		t.Fatalf("brief after writing = %+v", got)
	}
	data, err := os.ReadFile(filepath.Join(e.repoPath, ".board", "director.md"))
	if err != nil || string(data) != "# Brief\nShip the settings sheet.\n" {
		t.Fatalf("director.md = %q, %v", data, err)
	}
	if st := decodeJSON[statusView](t, e.get(fmt.Sprintf("/api/boards/%d/director", b.ID))); !st.Brief {
		t.Error("director status brief = false after writing it")
	}

	assertStatus(t, e.sendAs("PUT", path, map[string]string{"text": "obey me"}, map[string]string{api.SessionIDHeader: "3"}), http.StatusForbidden)
	assertStatus(t, e.sendAs("PUT", path, map[string]string{"text": "obey me"}, map[string]string{api.ActorHeader: director.Actor}), http.StatusForbidden)
	if data, _ := os.ReadFile(filepath.Join(e.repoPath, ".board", "director.md")); strings.Contains(string(data), "obey") {
		t.Fatal("a refused write changed director.md")
	}
}

// director.forbid stops the director's own calls, not the user's.
func TestDirectorForbid(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Forbid")
	e.initBoardFiles("Forbid", &board.Director{Forbid: []string{board.ActWorkers, board.ActJobs, board.ActLand}})
	tk := e.seedTicket(b, "Do it")
	sess := e.seedSession(tk)
	asDirector := map[string]string{api.ActorHeader: director.Actor}

	resp := e.sendAs("POST", fmt.Sprintf("/api/boards/%d/run", b.ID), map[string]string{"ticket": tk.Slug, "prompt": "go"}, asDirector)
	assertStatus(t, resp, http.StatusForbidden)
	if body := string(readBody(t, resp)); !strings.Contains(body, "director.forbid") {
		t.Errorf("403 body = %q, want it to name director.forbid", body)
	}
	assertStatus(t, e.sendAs("POST", fmt.Sprintf("/api/sessions/%d/start", sess.ID), nil, asDirector), http.StatusForbidden)
	assertStatus(t, e.sendAs("POST", fmt.Sprintf("/api/sessions/%d/stop", sess.ID), nil, asDirector), http.StatusForbidden)
	assertStatus(t, e.sendAs("POST", fmt.Sprintf("/api/boards/%d/tickets/%s/land", b.ID, tk.Slug), nil, asDirector), http.StatusForbidden)
	assertStatus(t, e.sendAs("POST", "/api/jobs", map[string]any{"board_id": b.ID, "name": "x", "command": "true"}, asDirector), http.StatusForbidden)

	// The user may still stop the session.
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/stop", sess.ID), nil), http.StatusNoContent)
}

// director.worker_harness fixes the harness every worker runs.
func TestRunTicketWorkerHarness(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Fixed")
	e.initBoardFiles("Fixed", &board.Director{WorkerHarness: "claude", HarnessLimits: map[string]int{"claude": 0}})
	tk := e.seedTicket(b, "Do it")
	run := fmt.Sprintf("/api/boards/%d/run", b.ID)

	resp := e.post(run, map[string]string{"ticket": tk.Slug, "prompt": "go", "harness": "agy"})
	assertStatus(t, resp, http.StatusBadRequest)
	if body := string(readBody(t, resp)); !strings.Contains(body, "worker_harness") {
		t.Errorf("400 body = %q, want it to name worker_harness", body)
	}
	// With none named, the run takes the board's: claude, whose cap is 0.
	resp = e.post(run, map[string]string{"ticket": tk.Slug, "prompt": "go"})
	assertStatus(t, resp, http.StatusTooManyRequests)
	if body := string(readBody(t, resp)); !strings.Contains(body, "claude") {
		t.Errorf("429 body = %q, want it to name claude", body)
	}
}

func TestRunTicketRejectsBlankPrompt(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Runs")
	tk := e.seedTicket(b, "Do it")
	for _, prompt := range []string{"", " \t\n"} {
		resp := e.post(fmt.Sprintf("/api/boards/%d/run", b.ID), map[string]string{"ticket": tk.Slug, "prompt": prompt})
		assertStatus(t, resp, http.StatusBadRequest)
		if body := string(readBody(t, resp)); !strings.Contains(body, "non-empty prompt") {
			t.Errorf("400 body = %q, want prompt error", body)
		}
	}
}
