package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/session"
)

// TestRestrictedProfileSessionLogReadsStateHomeAfterRestart drives the real
// server config lookup, a restart of the session manager, and the transcript
// API: a restricted worker's Claude transcript is read from its dedicated
// state home rather than the host's ~/.claude.
func TestRestrictedProfileSessionLogReadsStateHomeAfterRestart(t *testing.T) {
	env := kanbantest.NewWithOptions(t, kanbantest.Options{Sandbox: true})
	ctx := context.Background()
	cfg := "[sandbox]\nprofile = \"restricted\"\n"
	if err := os.WriteFile(filepath.Join(env.RepoPath, ".kanban.toml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &db.Board{Name: "Restricted", Slug: "restricted", RepoPath: env.RepoPath, BaseBranch: "main"}
	if err := env.Store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, err := env.Store.ListColumns(ctx, b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("list columns: %v", err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Restricted log", Slug: "restricted-log"}
	if err := env.Store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(env.Dir, "wt", "restricted")
	if err := os.MkdirAll(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	const uuid = "abcdef01-2345-6789-abcd-0123456789ab"
	sess := &db.Session{
		TicketID: tk.ID, WorktreePath: worktree,
		BranchName: "kanban/test/restricted", Status: db.SessionStatusStopped,
		ClaudeSessionID: uuid,
	}
	if err := env.Store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	stateHome := env.Sessions.SessionStateHome(ctx, sess)
	if stateHome == "" || !strings.HasPrefix(stateHome, filepath.Join(env.Dir, "sandbox-state")+string(filepath.Separator)) {
		t.Fatalf("SessionStateHome = %q; want dedicated dir under %s", stateHome, filepath.Join(env.Dir, "sandbox-state"))
	}
	transcript := filepath.Join(stateHome, ".claude", "projects", "-workspace", uuid+".jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"type":"user","message":{"role":"user","content":"restricted hello"}}` + "\n" +
		`{"type":"assistant","message":{"role":"assistant","content":"restricted done"}}` + "\n"
	if err := os.WriteFile(transcript, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	// A fresh manager on the same store and state root resolves the same
	// dedicated home, so restarts resume and read the same state.
	restarted := session.NewManager(env.Store, hooks.NewRunner(env.Store))
	restarted.SetSandboxStateDir(filepath.Join(env.Dir, "sandbox-state"))
	restarted.SetDirect(false)
	if got := restarted.SessionStateHome(ctx, sess); got != stateHome {
		t.Fatalf("state home after restart = %q; want %q", got, stateHome)
	} else if p := harness.ClaudeTranscriptFor(got, nil, uuid); p != transcript {
		t.Fatalf("transcript lookup after restart = %q; want %q", p, transcript)
	}

	resp, err := http.Get(env.Server.URL + fmt.Sprintf("/api/sessions/%d/log?n=10", sess.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("session log status = %s", resp.Status)
	}
	var turns []harness.Turn
	if err := json.NewDecoder(resp.Body).Decode(&turns); err != nil {
		t.Fatal(err)
	}
	if len(turns) != 2 || turns[0].Text != "restricted hello" || turns[1].Text != "restricted done" {
		t.Fatalf("turns = %+v; want state-home transcript", turns)
	}
}
