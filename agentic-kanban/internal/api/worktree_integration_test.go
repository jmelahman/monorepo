package api_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
)

func branchExists(t *testing.T, repo, branch string) bool {
	t.Helper()
	return exec.Command("git", "-C", repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch).Run() == nil
}

func findPruneEntry(res client.WorktreePruneResult, path string) *client.WorktreePruneEntry {
	for i := range res.Entries {
		if res.Entries[i].Path == path {
			return &res.Entries[i]
		}
	}
	return nil
}

func TestLandDoneRemovesWorktreeAndBranch(t *testing.T) {
	f := newLandFixture(t, "Cleanup Land")
	commitFile(t, f.wt(), "feature.txt", "feature\n", "feat(kanban): cleanup me")
	branch := f.sess.BranchName

	resp := f.postLand(t, map[string]any{"move_to_done": true}, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.LandResult](t, resp)

	if res.RemovedWorktree != f.wt() {
		t.Fatalf("removed_worktree = %q, want %q", res.RemovedWorktree, f.wt())
	}
	if _, err := os.Stat(f.wt()); !os.IsNotExist(err) {
		t.Fatalf("worktree %s still exists after land --done (err=%v)", f.wt(), err)
	}
	if branchExists(t, f.repo(), branch) {
		t.Fatalf("branch %s still exists after land --done", branch)
	}
	assertNoTempLandWorktrees(t, f.repo())

	sess, err := f.e.store.GetSession(context.Background(), f.sess.ID)
	if err != nil {
		t.Fatalf("session row should be kept: %v", err)
	}
	if sess.WorktreeCleanedAt == nil {
		t.Fatalf("session was not marked cleaned up: %+v", sess)
	}
	if sess.Status != db.SessionStatusStopped {
		t.Fatalf("session status = %q, want stopped", sess.Status)
	}

	for _, path := range []string{
		fmt.Sprintf("/api/sessions/%d/start", f.sess.ID),
		fmt.Sprintf("/api/sessions/%d/restart", f.sess.ID),
	} {
		resp := f.e.post(path, nil)
		body := readBody(t, resp)
		if resp.StatusCode == http.StatusOK {
			t.Fatalf("%s succeeded on cleaned-up session: %s", path, body)
		}
		if !strings.Contains(strings.ToLower(string(body)), "cleaned up") {
			t.Fatalf("%s error = %q, want mention of cleaned up", path, body)
		}
	}
}

func TestLandDoneBlocksRemovalOnDirtyTrackedChanges(t *testing.T) {
	f := newLandFixture(t, "Dirty Keep")
	commitFile(t, f.wt(), "feature.txt", "feature\n", "feat(kanban): dirty keep")
	branch := f.sess.BranchName
	writeFile(t, f.wt(), "tracked.txt", "uncommitted edit\n")

	resp := f.postLand(t, map[string]any{"move_to_done": true}, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.LandResult](t, resp)

	if res.RemovedWorktree != "" {
		t.Fatalf("removed_worktree = %q, want none", res.RemovedWorktree)
	}
	if len(res.Warnings) == 0 || !strings.Contains(strings.Join(res.Warnings, " "), "tracked changes") {
		t.Fatalf("warnings = %v, want tracked changes warning", res.Warnings)
	}
	if _, err := os.Stat(f.wt()); err != nil {
		t.Fatalf("dirty worktree should be kept: %v", err)
	}
	if !branchExists(t, f.repo(), branch) {
		t.Fatalf("branch %s should be kept", branch)
	}
	sess, err := f.e.store.GetSession(context.Background(), f.sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sess.WorktreeCleanedAt != nil {
		t.Fatalf("dirty session should not be marked cleaned up")
	}
}

func TestLandDoneBlocksRemovalOnUnmergedCommit(t *testing.T) {
	f := newLandFixture(t, "Unmerged Keep")
	commitFile(t, f.wt(), "feature.txt", "feature\n", "feat(kanban): landed later")
	original := f.sess.BranchName

	other := filepath.Join(f.e.dir, "other-unmerged")
	mustGit(t, f.repo(), "worktree", "add", "-q", "-b", "unmerged-extra", other, "master")
	commitFile(t, other, "extra.txt", "extra\n", "feat: unmerged commit")
	mustGit(t, f.repo(), "worktree", "remove", "--force", other)
	if err := f.e.store.RepointSessionBranch(context.Background(), f.sess.ID, "unmerged-extra"); err != nil {
		t.Fatal(err)
	}

	resp := f.postLand(t, map[string]any{"move_to_done": true, "branch": original}, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.LandResult](t, resp)

	if res.RemovedWorktree != "" {
		t.Fatalf("removed_worktree = %q, want none", res.RemovedWorktree)
	}
	if len(res.Warnings) == 0 || !strings.Contains(strings.Join(res.Warnings, " "), "not in master") {
		t.Fatalf("warnings = %v, want unmerged branch warning", res.Warnings)
	}
	if _, err := os.Stat(f.wt()); err != nil {
		t.Fatalf("worktree with unmerged branch should be kept: %v", err)
	}
	if !branchExists(t, f.repo(), "unmerged-extra") {
		t.Fatalf("unmerged branch should be kept")
	}
}

func TestLandDoneIgnoresUntrackedFilesAndRemovesWorktree(t *testing.T) {
	f := newLandFixture(t, "Untracked Ignored")
	commitFile(t, f.wt(), "feature.txt", "feature\n", "feat(kanban): untracked ignored")
	if err := os.MkdirAll(filepath.Join(f.wt(), ".shots"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, f.wt(), filepath.Join(".shots", "shot.txt"), "scratch\n")

	resp := f.postLand(t, map[string]any{"move_to_done": true}, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.LandResult](t, resp)
	if res.RemovedWorktree != f.wt() {
		t.Fatalf("removed_worktree = %q, want %q (warnings=%v)", res.RemovedWorktree, f.wt(), res.Warnings)
	}
	if _, err := os.Stat(f.wt()); !os.IsNotExist(err) {
		t.Fatalf("worktree with only untracked files should be removed (err=%v)", err)
	}
}

type pruneFixture struct {
	e      *testEnv
	board  *db.Board
	doneID int64
	ticket *db.Ticket
	sess   db.Session
	wt     string
	branch string
}

func newPruneFixture(t *testing.T, title string, done bool, merge bool) *pruneFixture {
	t.Helper()
	redirectUserConfig(t)
	e := newEnv(t)
	b := &db.Board{
		Name:         "Prune " + title,
		Slug:         "prune",
		RepoPath:     e.repoPath,
		WorktreeRoot: filepath.Join(e.dir, "worktrees", "prune"),
		BaseBranch:   "main",
	}
	if err := e.store.CreateBoard(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	tk := e.seedTicket(b, title)
	resp := e.post(fmt.Sprintf("/api/tickets/%d/session", tk.ID), nil)
	assertStatus(t, resp, http.StatusCreated)
	sess := decodeJSON[db.Session](t, resp)
	commitFile(t, sess.WorktreePath, "work.txt", "done\n", "feat: work for "+title)
	if merge {
		mustGit(t, e.repoPath, "merge", "--ff-only", sess.BranchName)
	}
	cols, err := e.store.ListColumns(context.Background(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	var doneID int64
	for _, c := range cols {
		if strings.EqualFold(c.Name, "Done") {
			doneID = c.ID
		}
	}
	if doneID == 0 {
		t.Fatal("default board has no Done column")
	}
	target := cols[0].ID
	if done {
		target = doneID
	}
	maxPos, err := e.store.MaxTicketPosition(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.MoveTicket(context.Background(), tk.ID, target, maxPos+1); err != nil {
		t.Fatal(err)
	}
	ticket, err := e.store.GetTicket(context.Background(), tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	return &pruneFixture{e: e, board: b, doneID: doneID, ticket: ticket, sess: sess, wt: sess.WorktreePath, branch: sess.BranchName}
}

func (p *pruneFixture) postPrune(t *testing.T, dryRun bool) client.WorktreePruneResult {
	t.Helper()
	resp := p.e.sendAs(http.MethodPost, "/api/worktrees/prune", client.PruneWorktreesArgs{Board: p.board.ID, DryRun: dryRun}, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusOK)
	return decodeJSON[client.WorktreePruneResult](t, resp)
}

func TestWorktreePruneDryRunRemovesNothingThenPrunes(t *testing.T) {
	p := newPruneFixture(t, "Dry Run", true, true)

	dry := p.postPrune(t, true)
	if !dry.DryRun {
		t.Fatalf("dry-run response should set dry_run=true")
	}
	entry := findPruneEntry(dry, p.wt)
	if entry == nil {
		t.Fatalf("dry-run entries missing %s: %+v", p.wt, dry.Entries)
	}
	if entry.Action != "remove" || entry.Removed {
		t.Fatalf("dry-run entry = %+v, want action remove and removed false", entry)
	}
	if entry.Size <= 0 {
		t.Fatalf("dry-run size = %d, want > 0", entry.Size)
	}
	if entry.Reason == "" {
		t.Fatalf("dry-run entry has no reason: %+v", entry)
	}
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("dry-run removed worktree: %v", err)
	}
	if !branchExists(t, p.e.repoPath, p.branch) {
		t.Fatalf("dry-run removed branch %s", p.branch)
	}
	sess, err := p.e.store.GetSession(context.Background(), p.sess.ID)
	if err != nil || sess.WorktreeCleanedAt != nil {
		t.Fatalf("dry-run marked session cleaned: %+v, %v", sess, err)
	}

	live := p.postPrune(t, false)
	entry = findPruneEntry(live, p.wt)
	if entry == nil || !entry.Removed || entry.Action != "remove" {
		t.Fatalf("prune entry = %+v, want removed remove", entry)
	}
	if _, err := os.Stat(p.wt); !os.IsNotExist(err) {
		t.Fatalf("worktree still exists after prune: %v", err)
	}
	if branchExists(t, p.e.repoPath, p.branch) {
		t.Fatalf("branch %s still exists after prune", p.branch)
	}
	sess, err = p.e.store.GetSession(context.Background(), p.sess.ID)
	if err != nil {
		t.Fatalf("session row should be kept: %v", err)
	}
	if sess.WorktreeCleanedAt == nil {
		t.Fatalf("session not marked cleaned up after prune")
	}
}

func TestWorktreePruneSkipsNonDoneTickets(t *testing.T) {
	p := newPruneFixture(t, "Not Done", false, true)

	res := p.postPrune(t, false)
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("prune touched a non-Done ticket worktree: %v", err)
	}
	if !branchExists(t, p.e.repoPath, p.branch) {
		t.Fatalf("prune deleted a non-Done ticket branch %s", p.branch)
	}
	entry := findPruneEntry(res, p.wt)
	if entry == nil || entry.Action != "keep" || !strings.Contains(entry.Reason, "not in Done") {
		t.Fatalf("entry = %+v, want keep with not in Done reason", entry)
	}
}

func TestWorktreePruneSafetyBlocksDirtyTrackedAndUnmerged(t *testing.T) {
	t.Run("dirty tracked changes", func(t *testing.T) {
		p := newPruneFixture(t, "Dirty Prune", true, true)
		writeFile(t, p.wt, "work.txt", "dirty\n")
		res := p.postPrune(t, false)
		if _, err := os.Stat(p.wt); err != nil {
			t.Fatalf("dirty worktree was removed: %v", err)
		}
		if !branchExists(t, p.e.repoPath, p.branch) {
			t.Fatalf("branch of dirty worktree was deleted")
		}
		entry := findPruneEntry(res, p.wt)
		if entry == nil || entry.Action != "keep" || !strings.Contains(entry.Reason, "tracked changes") {
			t.Fatalf("entry = %+v, want keep with tracked changes reason", entry)
		}
	})

	t.Run("unmerged commit", func(t *testing.T) {
		p := newPruneFixture(t, "Unmerged Prune", true, false)
		res := p.postPrune(t, false)
		if _, err := os.Stat(p.wt); err != nil {
			t.Fatalf("worktree with unmerged commit was removed: %v", err)
		}
		if !branchExists(t, p.e.repoPath, p.branch) {
			t.Fatalf("branch with unmerged commit was deleted")
		}
		entry := findPruneEntry(res, p.wt)
		if entry == nil || entry.Action != "keep" || !strings.Contains(entry.Reason, "not in main") {
			t.Fatalf("entry = %+v, want keep with unmerged reason", entry)
		}
	})
}

func TestWorktreePruneRemovesOrphanDirsAndWorktrees(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)
	b := &db.Board{
		Name:         "Prune Orphans",
		Slug:         "orphans",
		RepoPath:     e.repoPath,
		WorktreeRoot: filepath.Join(e.dir, "worktrees", "orphans"),
		BaseBranch:   "main",
	}
	if err := e.store.CreateBoard(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(b.WorktreeRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(b.WorktreeRoot, "stale-empty-dir")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, plain, "leftover.txt", "some bytes\n")
	orphanWT := filepath.Join(b.WorktreeRoot, "orphan-worktree")
	mustGit(t, e.repoPath, "worktree", "add", "-q", "-b", "orphan-branch", orphanWT, "main")

	resp := e.sendAs(http.MethodPost, "/api/worktrees/prune", map[string]any{"board": b.ID}, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.WorktreePruneResult](t, resp)
	for _, path := range []string{plain, orphanWT} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("orphan path %s still exists after prune (err=%v, entries=%+v)", path, err, res.Entries)
		}
		entry := findPruneEntry(res, path)
		if entry == nil || !entry.Removed || entry.Kind != "orphan" {
			t.Fatalf("orphan entry for %s = %+v, want removed orphan", path, entry)
		}
	}
	// Plain orphan directory has no branch; the orphan worktree branch is left alone.
	if !branchExists(t, e.repoPath, "orphan-branch") {
		t.Fatalf("orphan branch should not be deleted by orphan-dir cleanup")
	}
}

func TestWorktreePruneAuthorization(t *testing.T) {
	p := newPruneFixture(t, "Auth", true, true)
	for _, headers := range []map[string]string{
		{api.SessionIDHeader: "7"},
		{api.ActorHeader: "worker"},
	} {
		resp := p.e.sendAs(http.MethodPost, "/api/worktrees/prune", map[string]any{"board": p.board.ID}, headers)
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("headers %v status = %d, want 403", headers, resp.StatusCode)
		}
		_ = resp.Body.Close()
	}
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("forbidden prune removed worktree: %v", err)
	}
}
