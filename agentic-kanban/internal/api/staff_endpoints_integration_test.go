package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

func seedStaffBoard(t *testing.T, e *testEnv, name, root string, staff []board.StaffAgent) *db.Board {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ".board"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, s := range staff {
		path := filepath.Join(root, s.BriefFile)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("# "+s.Name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var dir *board.Director
	if len(staff) > 0 {
		dir = &board.Director{Staff: staff}
	}
	if _, err := board.Init(root, board.Board{Name: name, Columns: []string{"Doing"}, Director: dir}); err != nil {
		t.Fatal(err)
	}
	b := &db.Board{
		Name:       name,
		Slug:       strings.ToLower(strings.ReplaceAll(name, " ", "-")),
		RepoPath:   root,
		BaseBranch: "main",
	}
	if err := e.store.CreateBoard(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	return b
}

func dialStaffSocket(t *testing.T, e *testEnv, boardID int64, name string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(e.srv.URL, "http") + fmt.Sprintf("/ws/boards/%d/staff/%s", boardID, name)
	return websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {e.srv.URL}})
}

func TestBoardResponsesListDirectorStaffNames(t *testing.T) {
	e := newEnv(t)
	staffRoot := t.TempDir()
	staffBoard := seedStaffBoard(t, e, "Staff Board", staffRoot, []board.StaffAgent{
		{Name: "scout", Harness: "claude", BriefFile: ".board/scout.md"},
		{Name: "sre", Harness: "claude", BriefFile: ".board/sre.md"},
	})
	plainBoard := seedStaffBoard(t, e, "Plain Board", t.TempDir(), nil)

	type boardView struct {
		ID    int64    `json:"id"`
		Staff []string `json:"staff"`
	}

	resp := e.get("/api/boards")
	assertStatus(t, resp, http.StatusOK)
	byID := map[int64]boardView{}
	for _, b := range decodeJSON[[]boardView](t, resp) {
		byID[b.ID] = b
	}
	if got := byID[staffBoard.ID].Staff; len(got) != 2 || got[0] != "scout" || got[1] != "sre" {
		t.Fatalf("list boards staff = %v, want [scout sre]", got)
	}
	if got := byID[plainBoard.ID].Staff; got == nil || len(got) != 0 {
		t.Fatalf("plain board staff = %#v, want empty array", got)
	}

	resp = e.get(fmt.Sprintf("/api/boards/%d", staffBoard.ID))
	assertStatus(t, resp, http.StatusOK)
	if got := decodeJSON[boardView](t, resp).Staff; len(got) != 2 || got[0] != "scout" || got[1] != "sre" {
		t.Fatalf("get board staff = %v, want [scout sre]", got)
	}

	resp = e.get(fmt.Sprintf("/api/boards/%d/state", staffBoard.ID))
	assertStatus(t, resp, http.StatusOK)
	state := decodeJSON[struct {
		Board boardView `json:"board"`
	}](t, resp)
	if got := state.Board.Staff; len(got) != 2 || got[0] != "scout" || got[1] != "sre" {
		t.Fatalf("board state staff = %v, want [scout sre]", got)
	}
}

func TestStaffEndpointsUnknownAndNotRunning(t *testing.T) {
	e := newEnv(t)
	b := seedStaffBoard(t, e, "Staff Offline", t.TempDir(), []board.StaffAgent{
		{Name: "scout", Harness: "claude", BriefFile: ".board/scout.md"},
	})

	screen := func(name string) *http.Response {
		return e.get(fmt.Sprintf("/api/boards/%d/staff/%s/screen", b.ID, name))
	}
	assertStatus(t, screen("nobody"), http.StatusNotFound)
	assertStatus(t, screen("scout"), http.StatusConflict)

	log := func(name string) *http.Response {
		return e.get(fmt.Sprintf("/api/boards/%d/staff/%s/log?n=5", b.ID, name))
	}
	assertStatus(t, log("nobody"), http.StatusNotFound)
	resp := log("scout")
	assertStatus(t, resp, http.StatusOK)
	if body := strings.TrimSpace(string(readBody(t, resp))); body != "[]" {
		t.Fatalf("stopped staff log body = %s, want []", body)
	}

	_, wsResp, err := dialStaffSocket(t, e, b.ID, "nobody")
	if err == nil {
		t.Fatal("unknown staff websocket connected")
	}
	if wsResp == nil || wsResp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown staff websocket status = %v, want 404", wsResp)
	}
	_, wsResp, err = dialStaffSocket(t, e, b.ID, "scout")
	if err == nil {
		t.Fatal("stopped staff websocket connected")
	}
	if wsResp == nil || wsResp.StatusCode != http.StatusConflict {
		t.Fatalf("stopped staff websocket status = %v, want 409", wsResp)
	}
}

func TestStaffEndpointsRunning(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := t.TempDir()
	script := "#!/bin/sh\necho \"${KANBAN_ACTOR}_READY\"\nexec sleep 60\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("KANBAN_AGENTS_BIN", bin)

	e := newEnv(t)
	b := seedStaffBoard(t, e, "Staff Running", e.repoPath, []board.StaffAgent{
		{Name: "scout", Harness: "claude", BriefFile: ".board/scout.md"},
		{Name: "sre", Harness: "claude", BriefFile: ".board/sre.md"},
	})
	ctx := context.Background()
	if _, err := e.directors.SetAgent(ctx, b.ID, "claude"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.directors.Start(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.directors.Stop(context.Background(), b.ID) })

	files, err := board.Open(e.repoPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.UpdateDirector(func(cfg *board.Director) {
		cfg.Staff[0], cfg.Staff[1] = cfg.Staff[1], cfg.Staff[0]
	}); err != nil {
		t.Fatal(err)
	}

	screenURL := fmt.Sprintf("%s/api/boards/%d/staff/scout/screen?lines=40", e.srv.URL, b.ID)
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := http.Get(screenURL)
		if err != nil {
			t.Fatalf("GET staff screen: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK && strings.Contains(string(body), "scout_READY") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("staff screen never showed output; last status %d body %q", resp.StatusCode, body)
		}
		time.Sleep(50 * time.Millisecond)
	}

	conn, _, err := dialStaffSocket(t, e, b.ID, "scout")
	if err != nil {
		t.Fatalf("dial staff websocket: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var out strings.Builder
	for !strings.Contains(out.String(), "scout_READY") {
		_, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read staff websocket waiting for output: %v (got %q)", err, out.String())
		}
		out.Write(data)
	}

	// The staff send route still lands in the running terminal.
	assertStatus(t, e.post(fmt.Sprintf("/api/boards/%d/staff/scout/send", b.ID), map[string]string{"text": "hello scout"}), http.StatusNoContent)

	// Create a Claude transcript for the staff conversation saved at start;
	// log returns its user/assistant turns but not the server's start prompt.
	stateData, err := os.ReadFile(filepath.Join(e.dir, "director", fmt.Sprintf("%d.json", b.ID)))
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Staff map[string]struct {
			ClaudeSessionID string `json:"claude_session_id"`
		} `json:"staff"`
	}
	if err := json.Unmarshal(stateData, &state); err != nil {
		t.Fatal(err)
	}
	sessionID := state.Staff["scout"].ClaudeSessionID
	if sessionID == "" {
		t.Fatalf("staff state has no claude_session_id: %s", stateData)
	}
	transcript := filepath.Join(home, ".claude", "projects", "repo", sessionID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o755); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"type":"user","message":{"role":"user","content":"You are this board's scout staff agent. Read .board/scout.md (if present) and wait for messages. Do not start worker sessions or submit jobs unless the user explicitly asks you to."}}`,
		`{"type":"user","message":{"role":"user","content":"scope fix-bug"}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Here is the brief."}]}}`,
	}
	if err := os.WriteFile(transcript, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	resp := e.get(fmt.Sprintf("/api/boards/%d/staff/scout/log?n=10", b.ID))
	assertStatus(t, resp, http.StatusOK)
	turns := decodeJSON[[]struct {
		Role string `json:"role"`
		Text string `json:"text"`
	}](t, resp)
	if len(turns) != 2 || turns[0].Role != "user" || turns[0].Text != "scope fix-bug" || turns[1].Role != "assistant" || turns[1].Text != "Here is the brief." {
		t.Fatalf("staff log turns = %+v, want [scope fix-bug, Here is the brief.]", turns)
	}
}
