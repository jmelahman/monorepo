package server

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

func TestTicketVerdictCommand(t *testing.T) {
	f := setupReviewFixture(t, "fix-login")
	raw, err := exec.Command("git", "-C", f.env.RepoPath, "rev-parse", "kanban/review-board/fix-login").Output()
	if err != nil {
		t.Fatal(err)
	}
	tip := strings.TrimSpace(string(raw))
	url, ident := f.env.Server.URL, strconv.FormatInt(f.board.ID, 10)
	run := func(args ...string) (string, error) {
		cmd := ticketVerdictCmd(&url, &ident)
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		err := cmd.ExecuteContext(t.Context())
		return out.String(), err
	}
	if out, err := run("fix-login", "changes", "it loops"); err == nil || !strings.Contains(err.Error(), "missed-requirement") {
		t.Errorf("changes without a reason = %q, %v; want the reasons listed", out, err)
	}
	out, err := run("fix-login", "changes", "--reason", "bug", "it loops")
	if err != nil || !strings.HasPrefix(out, "Review: changes needed (bug): it loops") || strings.Contains(out, "approved commit") {
		t.Errorf("changes = %q, %v", out, err)
	}
	out, err = run("fix-login", "approve", "tests pass")
	if err != nil || !strings.Contains(out, "Review: approved — tests pass") || !strings.Contains(out, "approved commit "+tip) {
		t.Errorf("approve = %q, %v; want commit %s", out, err, tip)
	}
}

func TestFilesDifficulty(t *testing.T) {
	root := t.TempDir()
	mustFiles(t, root, "init", "--name", "Demo")
	mustFiles(t, root, "new", "Sized", "--difficulty", "s")
	mustFiles(t, root, "difficulty", "sized", "L")
	if out, err := runFiles(t, root, "difficulty", "sized", "XL"); err == nil {
		t.Errorf("XL was accepted: %s", out)
	}
	if out := mustFiles(t, root, "show", "sized"); !strings.Contains(out, "difficulty: L") {
		t.Errorf("show = %s", out)
	}
	var got struct {
		Difficulty string `json:"difficulty"`
	}
	if err := json.Unmarshal([]byte(mustFiles(t, root, "show", "sized", "--json")), &got); err != nil || got.Difficulty != "L" {
		t.Errorf("show --json difficulty = %q, %v", got.Difficulty, err)
	}
}
