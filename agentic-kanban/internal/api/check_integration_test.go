package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/check"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/jobs"
)

func assertNoTempCheckWorktrees(t *testing.T, repoPath string) {
	t.Helper()
	out := gitOut(t, repoPath, "worktree", "list", "--porcelain")
	if strings.Contains(out, "kanban-check-") || strings.Contains(out, "kanban-land-") {
		t.Fatalf("leftover temporary worktree found:\n%s", out)
	}
}

func waitJobDone(t *testing.T, e *testEnv, id int64) (jobs.Job, string) {
	t.Helper()
	var j jobs.Job
	waitFor(t, 15*time.Second, fmt.Sprintf("job %d to finish", id), func() bool {
		j = decodeJSON[jobs.Job](t, e.get(fmt.Sprintf("/api/jobs/%d", id)))
		return j.State.Done()
	})
	resp := e.get(fmt.Sprintf("/api/jobs/%d/log?offset=0", id))
	defer resp.Body.Close()
	assertStatus(t, resp, http.StatusOK)
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return j, string(data)
}

func TestTicketCheckPassAndUntouchedRepo(t *testing.T) {
	f := newLandFixture(t, "Check Pass")
	f.e.initBoardFiles("Check Pass", &board.Director{Check: board.CheckCommands{"test -f master-only.txt && test -f feat.txt"}})

	// Advance master so rebase is required.
	commitFile(t, f.repo(), "master-only.txt", "from master\n", "master advances")
	prevMaster := gitOut(t, f.repo(), "rev-parse", "refs/heads/master")
	commitFile(t, f.wt(), "feat.txt", "feature\n", "add feat")
	writeFile(t, f.repo(), "untracked-user.txt", "keep me\n")

	resp := f.e.sendAs(http.MethodPost, fmt.Sprintf("/api/boards/%d/tickets/%s/check", f.board.ID, f.tk.Slug), nil, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusCreated)
	start := decodeJSON[client.CheckTicketResult](t, resp)

	j, logText := waitJobDone(t, f.e, start.Job.ID)
	if j.State != jobs.Succeeded {
		t.Fatalf("job state = %s (err=%q)\nlog:\n%s", j.State, j.Error, logText)
	}
	if start.BaseSHA != prevMaster || start.CommitSHA == prevMaster {
		t.Fatalf("unexpected SHAs: base=%s commit=%s prevMaster=%s", start.BaseSHA, start.CommitSHA, prevMaster)
	}
	results := check.ParseLog(start.Commands, strings.NewReader(logText), string(j.State))
	if len(results) != 1 || results[0].Status != check.CmdPass {
		t.Fatalf("results = %+v", results)
	}
	// Master and user checkout stay untouched and temp worktree is gone.
	assertGitOut(t, f.repo(), prevMaster, "rev-parse", "refs/heads/master")
	if got, err := os.ReadFile(f.repo() + "/untracked-user.txt"); err != nil || string(got) != "keep me\n" {
		t.Fatalf("user file changed: %q, %v", got, err)
	}
	assertNoTempCheckWorktrees(t, f.repo())
}

func TestTicketCheckUnsetCommandAndAuth(t *testing.T) {
	f := newLandFixture(t, "Check Unset")
	f.e.initBoardFiles("Check Unset", nil)
	commitFile(t, f.wt(), "feat.txt", "feature\n", "add feat")

	// Unset director.check fails clearly.
	resp := f.e.sendAs(http.MethodPost, fmt.Sprintf("/api/boards/%d/tickets/%s/check", f.board.ID, f.tk.Slug), nil, nil)
	assertStatus(t, resp, http.StatusBadRequest)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(body), "director.check") {
		t.Fatalf("body = %q, want mention of director.check", body)
	}

	// Worker session rejected.
	resp = f.e.sendAs(http.MethodPost, fmt.Sprintf("/api/boards/%d/tickets/%s/check", f.board.ID, f.tk.Slug), nil, map[string]string{
		api.SessionIDHeader: strconv.FormatInt(f.sess.ID, 10),
	})
	assertStatus(t, resp, http.StatusForbidden)
	_ = resp.Body.Close()

	// Director forbidden when forbid includes jobs.
	fs, err := board.Open(f.repo())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.UpdateDirector(func(d *board.Director) {
		d.Check = board.CheckCommands{"true"}
		d.Forbid = []string{board.ActJobs}
	}); err != nil {
		t.Fatal(err)
	}
	resp = f.e.sendAs(http.MethodPost, fmt.Sprintf("/api/boards/%d/tickets/%s/check", f.board.ID, f.tk.Slug), nil, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusForbidden)
	_ = resp.Body.Close()
	assertNoTempCheckWorktrees(t, f.repo())
}

func TestTicketCheckFailureWithNamesAndCleanup(t *testing.T) {
	f := newLandFixture(t, "Check Fail")
	f.e.initBoardFiles("Check Fail", &board.Director{
		Check: board.CheckCommands{
			"true",
			`printf 'FAILED tests/test_widget.py::test_spin - AssertionError: nope\n'; exit 1`,
		},
	})
	commitFile(t, f.wt(), "feat.txt", "feature\n", "add feat")

	resp := f.e.sendAs(http.MethodPost, fmt.Sprintf("/api/boards/%d/tickets/%s/check", f.board.ID, f.tk.Slug), nil, nil)
	assertStatus(t, resp, http.StatusCreated)
	start := decodeJSON[client.CheckTicketResult](t, resp)

	j, logText := waitJobDone(t, f.e, start.Job.ID)
	if j.State != jobs.Failed {
		t.Fatalf("job state = %s, want failed\nlog:\n%s", j.State, logText)
	}
	results := check.ParseLog(start.Commands, strings.NewReader(logText), string(j.State))
	if len(results) != 2 || results[0].Status != check.CmdPass || results[1].Status != check.CmdFail {
		t.Fatalf("results = %+v", results)
	}
	if len(results[1].Tests) != 1 || results[1].Tests[0].Name != "tests/test_widget.py::test_spin" {
		t.Fatalf("tests = %+v", results[1].Tests)
	}
	assertNoTempCheckWorktrees(t, f.repo())
	if _, err := os.Stat(j.Dir); !os.IsNotExist(err) {
		t.Fatalf("temp worktree dir %s still exists after failure", j.Dir)
	}
}

func TestTicketCheckWithStacksBranches(t *testing.T) {
	f := newLandFixture(t, "Primary Ticket")
	f.e.initBoardFiles("Primary Ticket", &board.Director{
		Check: board.CheckCommands{"test -f primary.txt && test -f secondary.txt && test -f master-base.txt"},
	})
	// Advance master after creating primary session so secondary diverges too.
	commitFile(t, f.wt(), "primary.txt", "one\n", "primary change")

	tk2 := f.e.seedTicket(f.board, "Secondary Ticket")
	resp2 := f.e.post(fmt.Sprintf("/api/tickets/%d/session", tk2.ID), nil)
	assertStatus(t, resp2, http.StatusCreated)
	sess2 := decodeJSON[struct {
		WorktreePath string `json:"worktree_path"`
	}](t, resp2)
	commitFile(t, sess2.WorktreePath, "secondary.txt", "two\n", "secondary change")

	commitFile(t, f.repo(), "master-base.txt", "base\n", "master moves")

	resp := f.e.sendAs(http.MethodPost, fmt.Sprintf("/api/boards/%d/tickets/%s/check", f.board.ID, f.tk.Slug), map[string]any{
		"with": []string{tk2.Slug},
	}, nil)
	assertStatus(t, resp, http.StatusCreated)
	start := decodeJSON[client.CheckTicketResult](t, resp)

	j, logText := waitJobDone(t, f.e, start.Job.ID)
	if j.State != jobs.Succeeded {
		t.Fatalf("stacked check state = %s (err=%q)\nlog:\n%s", j.State, j.Error, logText)
	}
	if len(start.With) != 1 || start.With[0] != tk2.Slug {
		t.Fatalf("with = %v, want [%s]", start.With, tk2.Slug)
	}
	assertNoTempCheckWorktrees(t, f.repo())
}

func TestTicketCheckWithConflictCleansUp(t *testing.T) {
	f := newLandFixture(t, "Primary Ok")
	f.e.initBoardFiles("Primary Ok", &board.Director{Check: board.CheckCommands{"true"}})
	commitFile(t, f.wt(), "tracked.txt", "primary edit\n", "primary change")

	tk2 := f.e.seedTicket(f.board, "Conflicting Secondary")
	resp2 := f.e.post(fmt.Sprintf("/api/tickets/%d/session", tk2.ID), nil)
	assertStatus(t, resp2, http.StatusCreated)
	sess2 := decodeJSON[struct {
		WorktreePath string `json:"worktree_path"`
	}](t, resp2)
	commitFile(t, sess2.WorktreePath, "tracked.txt", "secondary edit\n", "secondary conflict")

	resp := f.e.sendAs(http.MethodPost, fmt.Sprintf("/api/boards/%d/tickets/%s/check", f.board.ID, f.tk.Slug), map[string]any{
		"with": []string{tk2.Slug},
	}, nil)
	assertStatus(t, resp, http.StatusConflict)
	var conflict struct {
		Error     string   `json:"error"`
		Conflicts []string `json:"conflicts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&conflict); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(conflict.Conflicts) == 0 || conflict.Conflicts[0] != "tracked.txt" {
		t.Fatalf("conflicts = %+v, want [tracked.txt]", conflict)
	}
	assertNoTempCheckWorktrees(t, f.repo())
}

func TestTicketCheckRebaseConflictCleansUp(t *testing.T) {
	f := newLandFixture(t, "Check Conflict")
	f.e.initBoardFiles("Check Conflict", &board.Director{Check: board.CheckCommands{"true"}})

	commitFile(t, f.repo(), "tracked.txt", "master edit\n", "master conflict")
	commitFile(t, f.wt(), "tracked.txt", "worker edit\n", "worker conflict")

	resp := f.e.sendAs(http.MethodPost, fmt.Sprintf("/api/boards/%d/tickets/%s/check", f.board.ID, f.tk.Slug), nil, nil)
	assertStatus(t, resp, http.StatusConflict)
	var conflict struct {
		Error     string   `json:"error"`
		Conflicts []string `json:"conflicts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&conflict); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(conflict.Conflicts) == 0 || conflict.Conflicts[0] != "tracked.txt" {
		t.Fatalf("conflicts = %+v, want [tracked.txt]", conflict)
	}
	assertNoTempCheckWorktrees(t, f.repo())
}

func TestTicketCheckTimeoutCleansUp(t *testing.T) {
	f := newLandFixture(t, "Check Timeout")
	f.e.initBoardFiles("Check Timeout", &board.Director{Check: board.CheckCommands{"sleep 30"}})
	commitFile(t, f.wt(), "feat.txt", "feature\n", "add feat")

	resp := f.e.sendAs(http.MethodPost, fmt.Sprintf("/api/boards/%d/tickets/%s/check", f.board.ID, f.tk.Slug), map[string]any{
		"timeout_sec": 1,
	}, nil)
	assertStatus(t, resp, http.StatusCreated)
	start := decodeJSON[client.CheckTicketResult](t, resp)

	j, _ := waitJobDone(t, f.e, start.Job.ID)
	if j.State != jobs.TimedOut {
		t.Fatalf("job state = %s, want timed_out", j.State)
	}
	assertNoTempCheckWorktrees(t, f.repo())
	if _, err := os.Stat(j.Dir); !os.IsNotExist(err) {
		t.Fatalf("temp worktree dir %s still exists after timeout", j.Dir)
	}
}

func TestTicketCheckRespectsDirectorHourlyLimit(t *testing.T) {
	f := newLandFixture(t, "Check Budget")
	f.e.initBoardFiles("Check Budget", &board.Director{Check: board.CheckCommands{"true"}, MaxJobsPerHour: 1})
	commitFile(t, f.wt(), "feat.txt", "feature\n", "add feat")

	resp := f.e.sendAs(http.MethodPost, fmt.Sprintf("/api/boards/%d/tickets/%s/check", f.board.ID, f.tk.Slug), nil, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusCreated)
	start := decodeJSON[client.CheckTicketResult](t, resp)
	waitJobDone(t, f.e, start.Job.ID)

	resp2 := f.e.sendAs(http.MethodPost, fmt.Sprintf("/api/boards/%d/tickets/%s/check", f.board.ID, f.tk.Slug), nil, map[string]string{
		api.ActorHeader: director.Actor,
	})
	defer resp2.Body.Close()
	assertStatus(t, resp2, http.StatusTooManyRequests)
	assertNoTempCheckWorktrees(t, f.repo())
	_ = context.Background()
}
