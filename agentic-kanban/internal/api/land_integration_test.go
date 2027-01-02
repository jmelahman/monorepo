package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/git"
)

type landFixture struct {
	e     *testEnv
	board *db.Board
	tk    *db.Ticket
	sess  db.Session
}

func newLandFixture(t *testing.T, title string) *landFixture {
	t.Helper()
	redirectUserConfig(t)
	e := newEnv(t)
	// Rename the default branch to master to exercise the exact master flow.
	mustGit(t, e.repoPath, "branch", "-M", "master")
	commitFile(t, e.repoPath, "tracked.txt", "original\n", "add tracked.txt")
	b := &db.Board{
		Name:         "Land " + title,
		Slug:         "myproj",
		RepoPath:     e.repoPath,
		WorktreeRoot: filepath.Join(e.dir, "worktrees", "myproj"),
		BaseBranch:   "master",
	}
	if err := e.store.CreateBoard(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	tk := e.seedTicket(b, title)
	resp := e.post(fmt.Sprintf("/api/tickets/%d/session", tk.ID), nil)
	assertStatus(t, resp, http.StatusCreated)
	f := &landFixture{e: e, board: b, tk: tk, sess: decodeJSON[db.Session](t, resp)}
	mustGit(t, f.wt(), "add", "-A")
	mustGit(t, f.wt(), "commit", "-q", "-m", "session files")
	return f
}

func (f *landFixture) repo() string { return f.e.repoPath }
func (f *landFixture) wt() string   { return f.sess.WorktreePath }

func (f *landFixture) postLand(t *testing.T, body any, headers map[string]string) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	path := fmt.Sprintf("/api/boards/%d/tickets/%s/land", f.board.ID, f.tk.Slug)
	req, err := http.NewRequest(http.MethodPost, f.e.srv.URL+path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func assertNoTempLandWorktrees(t *testing.T, repoPath string) {
	t.Helper()
	out := gitOut(t, repoPath, "worktree", "list", "--porcelain")
	if strings.Contains(out, "kanban-land-") {
		t.Fatalf("leftover temporary land worktree found:\n%s", out)
	}
}

func TestLandCleanLinearFastForward(t *testing.T) {
	f := newLandFixture(t, "Add Feature")

	// Advance master with a non-conflicting commit so rebase is required.
	commitFile(t, f.repo(), "master-only.txt", "from master\n", "master advances")
	prevMaster := gitOut(t, f.repo(), "rev-parse", "refs/heads/master")

	// Add two commits on the ticket branch.
	commitFile(t, f.wt(), "feat1.txt", "one\n", "feat(kanban): first change")
	commitFile(t, f.wt(), "feat2.txt", "two\n", "feat(kanban): second change")

	// Dry-run first: should report commits without touching master.
	dryResp := f.postLand(t, map[string]any{"dry_run": true}, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, dryResp, http.StatusOK)
	dryRes := decodeJSON[client.LandResult](t, dryResp)
	if !dryRes.DryRun {
		t.Fatalf("expected dry_run=true, got false")
	}
	if len(dryRes.Commits) != 3 { // session files + 2 feature commits
		t.Fatalf("expected 3 commits in dry-run, got %d: %+v", len(dryRes.Commits), dryRes.Commits)
	}
	assertGitOut(t, f.repo(), prevMaster, "rev-parse", "refs/heads/master")
	assertNoTempLandWorktrees(t, f.repo())

	// Real land as director.
	resp := f.postLand(t, nil, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.LandResult](t, resp)

	if res.PreviousSHA != prevMaster {
		t.Fatalf("previous_sha = %q, want %q", res.PreviousSHA, prevMaster)
	}
	if res.MasterSHA == "" || res.MasterSHA == prevMaster {
		t.Fatalf("expected master_sha to advance from %q, got %q", prevMaster, res.MasterSHA)
	}
	if len(res.Commits) != 3 {
		t.Fatalf("expected 3 landed commits, got %d: %+v", len(res.Commits), res.Commits)
	}
	if res.Commits[1].Subject != "feat(kanban): first change" || res.Commits[2].Subject != "feat(kanban): second change" {
		t.Fatalf("unexpected commit subjects: %+v", res.Commits)
	}

	// Verify master fast-forwarded linearly with zero merge commits.
	assertGitOut(t, f.repo(), res.MasterSHA, "rev-parse", "refs/heads/master")
	assertGitOut(t, f.repo(), res.MasterSHA, "rev-parse", "HEAD")
	assertGitOut(t, f.repo(), "", "rev-list", "--merges", prevMaster+".."+res.MasterSHA)
	assertFileExists(t, f.repo(), "master-only.txt")
	assertFileExists(t, f.repo(), "feat1.txt")
	assertFileExists(t, f.repo(), "feat2.txt")
	assertNoTempLandWorktrees(t, f.repo())
}

func TestLandWhenMasterNotCheckedOut(t *testing.T) {
	f := newLandFixture(t, "Detached Target")
	commitFile(t, f.wt(), "newfile.txt", "hello\n", "feat(kanban): add newfile")

	prevMaster := gitOut(t, f.repo(), "rev-parse", "refs/heads/master")

	// Switch the main checkout to another branch so master is not checked out.
	mustGit(t, f.repo(), "checkout", "-q", "-b", "user-wip")
	writeFile(t, f.repo(), "newfile.txt", "user uncommitted file on wip\n")

	resp := f.postLand(t, nil, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.LandResult](t, resp)

	// master ref advanced via update-ref, while main checkout stays on user-wip untouched.
	assertGitOut(t, f.repo(), res.MasterSHA, "rev-parse", "refs/heads/master")
	assertGitOut(t, f.repo(), "user-wip", "symbolic-ref", "--short", "HEAD")
	assertGitOut(t, f.repo(), "", "rev-list", "--merges", prevMaster+".."+res.MasterSHA)

	got, err := os.ReadFile(filepath.Join(f.repo(), "newfile.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "user uncommitted file on wip\n" {
		t.Fatalf("main checkout file was modified: %q", string(got))
	}
	assertNoTempLandWorktrees(t, f.repo())
}

func TestLandConflictRefusedAndUntouched(t *testing.T) {
	f := newLandFixture(t, "Conflict Land")
	commitFile(t, f.wt(), "shared.txt", "ticket version\n", "ticket edits shared")
	commitFile(t, f.repo(), "shared.txt", "master version\n", "master edits shared")

	beforeMaster := gitOut(t, f.repo(), "rev-parse", "refs/heads/master")

	resp := f.postLand(t, nil, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusConflict)

	var errResp struct {
		Error     string   `json:"error"`
		Conflicts []string `json:"conflicts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&errResp); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	if !strings.Contains(errResp.Error, "shared.txt") {
		t.Fatalf("expected error to mention shared.txt, got %q", errResp.Error)
	}
	if len(errResp.Conflicts) != 1 || errResp.Conflicts[0] != "shared.txt" {
		t.Fatalf("expected conflicts=[shared.txt], got %v", errResp.Conflicts)
	}

	// Master and checkout must be completely untouched, no leftover worktree.
	assertGitOut(t, f.repo(), beforeMaster, "rev-parse", "refs/heads/master")
	assertTrackedClean(t, f.repo())
	assertNoOperationInProgress(t, f.repo())
	assertNoTempLandWorktrees(t, f.repo())
}

func TestLandReportsSigningFailure(t *testing.T) {
	signer, err := exec.LookPath("ssh-keygen")
	if err != nil {
		t.Skip("ssh-keygen is required to reproduce Git's empty SSH key error")
	}
	f := newLandFixture(t, "Signing Failure")
	commitFile(t, f.repo(), "base-only.txt", "base\n", "advance base")
	baseTip := gitOut(t, f.repo(), "rev-parse", "HEAD")
	ticketTip := gitOut(t, f.wt(), "rev-parse", "HEAD")

	// Reproduce the default key command's output when ssh-add -L has no
	// identities. Git passes an empty inline public key to the real signer.
	mustGit(t, f.repo(), "config", "commit.gpgsign", "true")
	mustGit(t, f.repo(), "config", "gpg.format", "ssh")
	mustGit(t, f.repo(), "config", "gpg.ssh.defaultKeyCommand", "echo key::")
	mustGit(t, f.repo(), "config", "gpg.ssh.program", signer)
	t.Setenv("SSH_AUTH_SOCK", "")
	git.SetCommitSigning(true)
	t.Cleanup(func() { git.SetCommitSigning(false) })
	resp := f.postLand(t, nil, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusInternalServerError)
	body := decodeJSON[map[string]json.RawMessage](t, resp)
	if msg := string(body["error"]); !strings.Contains(msg, "failed to sign a commit") ||
		!strings.Contains(msg, "ssh-add -l") || !strings.Contains(msg, ".git_signing_key_tmp") {
		t.Fatalf("expected signing diagnostic, got %s", msg)
	}
	if _, ok := body["conflicts"]; ok {
		t.Fatalf("signing failure returned a conflict response: %v", body)
	}
	assertGitOut(t, f.repo(), baseTip, "rev-parse", "HEAD")
	assertGitOut(t, f.wt(), ticketTip, "rev-parse", "HEAD")
	assertNoTempLandWorktrees(t, f.repo())
}

func TestLandDirtyCheckoutRefused(t *testing.T) {
	f := newLandFixture(t, "Dirty Checkout")
	commitFile(t, f.wt(), "tracked.txt", "ticket change\n", "ticket edits tracked.txt")

	beforeMaster := gitOut(t, f.repo(), "rev-parse", "refs/heads/master")

	// User has uncommitted changes in the same file on master.
	writeFile(t, f.repo(), "tracked.txt", "user uncommitted work\n")

	resp := f.postLand(t, nil, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusConflict)
	var errResp struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&errResp); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if !strings.Contains(strings.ToLower(errResp.Error), "uncommitted") && !strings.Contains(strings.ToLower(errResp.Error), "overwritten") {
		t.Fatalf("expected clear dirty-checkout refusal, got %q", errResp.Error)
	}

	// Master must not move and user's uncommitted edits must be preserved.
	assertGitOut(t, f.repo(), beforeMaster, "rev-parse", "refs/heads/master")
	got, err := os.ReadFile(filepath.Join(f.repo(), "tracked.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "user uncommitted work\n" {
		t.Fatalf("user uncommitted edit was lost: %q", string(got))
	}
	assertNoTempLandWorktrees(t, f.repo())
}

func TestLandAuthorization(t *testing.T) {
	f := newLandFixture(t, "Auth Check")
	commitFile(t, f.wt(), "auth.txt", "ok\n", "feat(kanban): auth test")
	beforeMaster := gitOut(t, f.repo(), "rev-parse", "refs/heads/master")

	// Worker session header -> 403.
	resp := f.postLand(t, nil, map[string]string{
		api.SessionIDHeader: "7",
	})
	assertStatus(t, resp, http.StatusForbidden)
	_ = resp.Body.Close()

	// Worker session header even with spoofed director actor -> 403.
	resp = f.postLand(t, nil, map[string]string{
		api.SessionIDHeader: "7",
		api.ActorHeader:     director.Actor,
	})
	assertStatus(t, resp, http.StatusForbidden)
	_ = resp.Body.Close()

	// Explicit worker actor -> 403.
	resp = f.postLand(t, nil, map[string]string{
		api.ActorHeader: "worker",
	})
	assertStatus(t, resp, http.StatusForbidden)
	_ = resp.Body.Close()

	// Master still untouched after all forbidden calls.
	assertGitOut(t, f.repo(), beforeMaster, "rev-parse", "refs/heads/master")

	// User (no actor / no session header) -> 200.
	resp = f.postLand(t, nil, nil)
	assertStatus(t, resp, http.StatusOK)
	_ = resp.Body.Close()
}

func TestLandMoveToDoneWithNote(t *testing.T) {
	f := newLandFixture(t, "Move Done")

	// Initialize a .board/ file store in the repo so note + move are verified on disk too.
	fs, err := board.Init(f.repo(), board.Board{
		Name:    "Land Move Done",
		Columns: []string{"Backlog", "In Progress", "Done"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Create(board.Ticket{Title: f.tk.Title, Column: "In Progress"}, director.Actor); err != nil {
		t.Fatal(err)
	}
	// Commit .board/ so the main checkout is clean on master.
	mustGit(t, f.repo(), "add", ".board")
	mustGit(t, f.repo(), "commit", "-q", "-m", "chore: init board")

	commitFile(t, f.wt(), "done-feature.txt", "done\n", "feat(kanban): implement done feature")

	resp := f.postLand(t, map[string]any{"move_to_done": true}, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.LandResult](t, resp)

	if !res.MovedToDone {
		t.Fatalf("expected moved_to_done=true")
	}

	// Verify file-backed ticket moved to Done and has a note naming master SHA and commits.
	ft, err := fs.Get(f.tk.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(ft.Column, "Done") {
		t.Fatalf("file ticket column = %q, want Done", ft.Column)
	}
	if len(ft.Notes) == 0 {
		t.Fatalf("expected landing note on file ticket, got none")
	}
	// The last note records the worktree's removal.
	note := ft.Notes[len(ft.Notes)-2].Text
	if !strings.Contains(note, res.MasterSHA[:8]) || !strings.Contains(note, "feat(kanban): implement done feature") {
		t.Fatalf("landing note %q missing master sha %q or commit subject", note, res.MasterSHA[:8])
	}

	// Verify DB ticket also moved to Done.
	updated, err := f.e.store.GetTicket(context.Background(), f.tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	cols, err := f.e.store.ListColumns(context.Background(), f.board.ID)
	if err != nil {
		t.Fatal(err)
	}
	doneCol := cols[len(cols)-1]
	if updated.ColumnID != doneCol.ID {
		t.Fatalf("db ticket column_id = %d, want Done column %d", updated.ColumnID, doneCol.ID)
	}
}

// A branch that is behind master, where master added files the branch lacks,
// must land even when the repo has a file committed raw under a filter
// attribute (as git-lfs files are when committed without git-lfs installed).
// Such a file reads as modified in every fresh checkout, and its smudge fails
// when the object was never fetched, so the rebase in the temporary worktree
// used to autostash it or fail to check it out. The landed files must be
// on disk in the main checkout afterwards.
func TestLandBranchBehindMasterWithRawFilteredFile(t *testing.T) {
	f := newLandFixture(t, "Behind Master")
	// A clean filter that rewrites content makes the raw blob look modified,
	// like a raw file under `filter=lfs`; a failing smudge is git-lfs with
	// the object never fetched. Autostash and updateRefs on, like the user's
	// global config.
	mustGit(t, f.repo(), "config", "filter.rawlfs.clean", "sed s/raw/cleaned/")
	mustGit(t, f.repo(), "config", "filter.rawlfs.smudge", "false")
	mustGit(t, f.repo(), "config", "filter.rawlfs.required", "true")
	mustGit(t, f.repo(), "config", "rebase.autoStash", "true")
	mustGit(t, f.repo(), "config", "rebase.updateRefs", "true")
	writeFile(t, f.repo(), ".gitattributes", "*.png filter=rawlfs -text\n")
	writeFile(t, f.repo(), "img.png", "raw image bytes\n")
	mustGit(t, f.repo(), "-c", "filter.rawlfs.clean=cat", "add", ".gitattributes", "img.png")
	mustGit(t, f.repo(), "-c", "filter.rawlfs.clean=cat", "commit", "-q", "-m", "add raw png")

	// Master adds files the ticket branch doesn't have.
	commitFile(t, f.repo(), "master-new-1.txt", "m1\n", "master adds file 1")
	commitFile(t, f.repo(), "master-new-2.txt", "m2\n", "master adds file 2")
	prevMaster := gitOut(t, f.repo(), "rev-parse", "refs/heads/master")
	commitFile(t, f.wt(), "feature.txt", "feature\n", "feat(kanban): feature")
	ticketTip := gitOut(t, f.wt(), "rev-parse", "HEAD")

	resp := f.postLand(t, nil, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.LandResult](t, resp)
	if res.PreviousSHA != prevMaster || res.MasterSHA == prevMaster {
		t.Fatalf("master did not advance: %+v", res)
	}
	assertGitOut(t, f.repo(), res.MasterSHA, "rev-parse", "refs/heads/master")
	assertGitOut(t, f.repo(), res.MasterSHA, "rev-parse", "HEAD")
	assertGitOut(t, f.repo(), "", "rev-list", "--merges", prevMaster+".."+res.MasterSHA)
	// The ticket branch is not moved by rebase.updateRefs.
	assertGitOut(t, f.repo(), ticketTip, "rev-parse", "refs/heads/"+f.sess.BranchName)

	// The files on disk match the landed commit, not the old master.
	for path, want := range map[string]string{
		"feature.txt":      "feature\n",
		"master-new-1.txt": "m1\n",
		"master-new-2.txt": "m2\n",
		"tracked.txt":      "original\n",
	} {
		got, err := os.ReadFile(filepath.Join(f.repo(), path))
		if err != nil {
			t.Fatalf("landed file %s not on disk: %v", path, err)
		}
		if string(got) != want {
			t.Fatalf("%s = %q, want %q", path, got, want)
		}
	}
	assertGitOut(t, f.repo(), "", "stash", "list")
	assertNoOperationInProgress(t, f.repo())
	assertNoTempLandWorktrees(t, f.repo())
}

// core.worktree set in the shared config (by `git config` rather than
// `git config --worktree` in a linked worktree) makes git in the main checkout
// act on another directory. Land must refuse instead of moving master's ref
// and index while the checkout's files stay behind.
func TestLandRefusesSharedCoreWorktree(t *testing.T) {
	f := newLandFixture(t, "Core Worktree")
	commitFile(t, f.repo(), "master-new.txt", "m\n", "master adds a file")
	commitFile(t, f.wt(), "feature.txt", "feature\n", "feat(kanban): feature")
	prevMaster := gitOut(t, f.repo(), "rev-parse", "refs/heads/master")

	mustGit(t, f.repo(), "config", "core.worktree", f.wt())
	resp := f.postLand(t, nil, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusConflict)
	var errResp struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&errResp); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if !strings.Contains(errResp.Error, "core.worktree") {
		t.Fatalf("expected the refusal to name core.worktree, got %q", errResp.Error)
	}
	mustGit(t, f.repo(), "config", "--unset", "core.worktree")

	assertGitOut(t, f.repo(), prevMaster, "rev-parse", "refs/heads/master")
	if _, err := os.Stat(filepath.Join(f.repo(), "feature.txt")); !os.IsNotExist(err) {
		t.Fatalf("feature.txt should not be in the main checkout: %v", err)
	}
	assertNoTempLandWorktrees(t, f.repo())

	// With the config fixed, the same land goes through.
	resp = f.postLand(t, nil, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusOK)
	if got, err := os.ReadFile(filepath.Join(f.repo(), "feature.txt")); err != nil || string(got) != "feature\n" {
		t.Fatalf("feature.txt after land = %q, %v", got, err)
	}
}

// A board that lists a harness in director.review_required_for refuses to
// land that harness's work until the ticket carries a "Review:" note, and
// still lets the director preview it with a dry run.
func TestLandRequiresReviewForListedHarness(t *testing.T) {
	f := newLandFixture(t, "Cheap Worker")
	ctx := context.Background()
	fs, err := board.Init(f.repo(), board.Board{
		Name:     "Land Review",
		Columns:  []string{"Backlog", "In Progress", "Done"},
		Director: &board.Director{ReviewRequiredFor: []string{"opencode"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Create(board.Ticket{Title: f.tk.Title, Column: "In Progress"}, director.Actor); err != nil {
		t.Fatal(err)
	}
	mustGit(t, f.repo(), "add", ".board")
	mustGit(t, f.repo(), "commit", "-q", "-m", "chore: init board")
	if err := f.e.store.UpdateSessionHarness(ctx, f.sess.ID, "opencode"); err != nil {
		t.Fatal(err)
	}
	commitFile(t, f.wt(), "cheap.txt", "cheap\n", "feat(kanban): trivial change")
	prevMaster := gitOut(t, f.repo(), "rev-parse", "refs/heads/master")
	asDirector := map[string]string{api.ActorHeader: director.Actor}

	assertStatus(t, f.postLand(t, map[string]any{"dry_run": true}, asDirector), http.StatusOK)

	resp := f.postLand(t, nil, asDirector)
	assertStatus(t, resp, http.StatusConflict)
	var body struct{ Error string }
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body.Error, "review_required_for") {
		t.Fatalf("refusal = %q, want it to name review_required_for", body.Error)
	}
	assertGitOut(t, f.repo(), prevMaster, "rev-parse", "refs/heads/master")

	// A note that merely mentions a review doesn't count.
	if _, err := fs.AddNote(f.tk.Slug, board.Note{Author: director.Actor, Text: "needs a review"}); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, f.postLand(t, nil, asDirector), http.StatusConflict)

	tip := gitOut(t, f.wt(), "rev-parse", "HEAD")
	for _, note := range []board.Note{
		{Author: director.Actor, Text: "Review: legacy"},
		{Author: "worker", Text: "Review: wrong actor", ReviewedSHA: tip},
	} {
		if _, err := fs.AddNote(f.tk.Slug, note); err != nil {
			t.Fatal(err)
		}
		assertStatus(t, f.postLand(t, nil, asDirector), http.StatusConflict)
	}
	path := fmt.Sprintf("/api/boards/%d/files/%s/note", f.board.ID, f.tk.Slug)
	for _, header := range []string{api.ActorHeader, api.SessionIDHeader} {
		req, err := http.NewRequest(http.MethodPost, f.e.srv.URL+path, strings.NewReader(`{"as":"director","text":"Review: worker"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(header, "123")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		assertStatus(t, resp, http.StatusOK)
		assertStatus(t, f.postLand(t, nil, asDirector), http.StatusConflict)
	}
	approve := func() {
		assertStatus(t, f.e.post(path, map[string]string{"as": "director", "text": "Review: tests pass"}), http.StatusOK)
		ft, err := fs.Get(f.tk.Slug)
		if err != nil || !ft.HasReview(gitOut(t, f.wt(), "rev-parse", "HEAD")) {
			t.Fatalf("review not recorded: %+v, %v", ft, err)
		}
	}
	approve()
	commitFile(t, f.wt(), "second.txt", "second\n", "second change")
	assertStatus(t, f.postLand(t, nil, asDirector), http.StatusConflict)
	assertGitOut(t, f.repo(), prevMaster, "rev-parse", "refs/heads/master")
	assertStatus(t, f.postLand(t, map[string]any{"dry_run": true}, asDirector), http.StatusOK)
	approve()
	// .board/ changes would leave the main checkout dirty; commit them.
	mustGit(t, f.repo(), "add", ".board")
	mustGit(t, f.repo(), "commit", "-q", "-m", "chore: review note")
	assertStatus(t, f.postLand(t, nil, asDirector), http.StatusOK)
	assertFileExists(t, f.repo(), "cheap.txt")
}

// A harness the board doesn't list lands without a review note.
func TestLandSkipsReviewForUnlistedHarness(t *testing.T) {
	f := newLandFixture(t, "Claude Worker")
	if _, err := board.Init(f.repo(), board.Board{
		Name:     "Land Review",
		Columns:  []string{"Backlog", "Done"},
		Director: &board.Director{ReviewRequiredFor: []string{"opencode"}},
	}); err != nil {
		t.Fatal(err)
	}
	mustGit(t, f.repo(), "add", ".board")
	mustGit(t, f.repo(), "commit", "-q", "-m", "chore: init board")
	if err := f.e.store.UpdateSessionHarness(context.Background(), f.sess.ID, "claude"); err != nil {
		t.Fatal(err)
	}
	commitFile(t, f.wt(), "ok.txt", "ok\n", "feat(kanban): reviewed elsewhere")
	assertStatus(t, f.postLand(t, nil, map[string]string{api.ActorHeader: director.Actor}), http.StatusOK)
}

// An empty session harness still resolves to the board's default harness
// (claude unless configured otherwise), so a review requirement naming that
// default must not be bypassed.
func TestLandRequiresReviewForEmptyHarnessDefault(t *testing.T) {
	f := newLandFixture(t, "Default Harness Worker")
	ctx := context.Background()
	fs, err := board.Init(f.repo(), board.Board{
		Name:     "Land Review Default",
		Columns:  []string{"Backlog", "In Progress", "Done"},
		Director: &board.Director{ReviewRequiredFor: []string{"claude"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Create(board.Ticket{Title: f.tk.Title, Column: "In Progress"}, director.Actor); err != nil {
		t.Fatal(err)
	}
	mustGit(t, f.repo(), "add", ".board")
	mustGit(t, f.repo(), "commit", "-q", "-m", "chore: init board")
	if err := f.e.store.UpdateSessionHarness(ctx, f.sess.ID, ""); err != nil {
		t.Fatal(err)
	}
	commitFile(t, f.wt(), "default-worker.txt", "work\n", "feat(kanban): default harness change")
	prevMaster := gitOut(t, f.repo(), "rev-parse", "refs/heads/master")
	asDirector := map[string]string{api.ActorHeader: director.Actor}

	resp := f.postLand(t, nil, asDirector)
	assertStatus(t, resp, http.StatusConflict)
	var body struct{ Error string }
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body.Error, "review_required_for") || !strings.Contains(body.Error, "claude") {
		t.Fatalf("refusal = %q, want it to name review_required_for and resolved harness claude", body.Error)
	}
	assertGitOut(t, f.repo(), prevMaster, "rev-parse", "refs/heads/master")

	if _, err := fs.AddNote(f.tk.Slug, board.Note{Author: director.Actor, Text: "Review: looks good", ReviewedSHA: gitOut(t, f.wt(), "rev-parse", "HEAD")}); err != nil {
		t.Fatal(err)
	}
	mustGit(t, f.repo(), "add", ".board")
	mustGit(t, f.repo(), "commit", "-q", "-m", "chore: review note")
	assertStatus(t, f.postLand(t, nil, asDirector), http.StatusOK)
	assertFileExists(t, f.repo(), "default-worker.txt")
}

func TestLandTipChangesDuringReviewCheck(t *testing.T) {
	f := newLandFixture(t, "Changing Tip")
	before := gitOut(t, f.repo(), "rev-parse", "master")
	reviewed := gitOut(t, f.wt(), "rev-parse", "HEAD")
	_, err := git.Land(f.repo(), f.sess.BranchName, "master", git.LandOptions{CheckTip: func(tip string) error {
		if tip != reviewed {
			t.Fatalf("checking %s, want %s", tip, reviewed)
		}
		commitFile(t, f.wt(), "later.txt", "later", "later change")
		return nil
	}})
	if err == nil || !strings.Contains(err.Error(), "changed during landing") {
		t.Fatalf("land error = %v", err)
	}
	assertGitOut(t, f.repo(), before, "rev-parse", "master")
}
