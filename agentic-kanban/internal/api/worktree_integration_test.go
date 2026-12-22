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
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/testenv"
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
	if len(res.Warnings) == 0 || !strings.Contains(strings.Join(res.Warnings, " "), "uncommitted changes or untracked files") {
		t.Fatalf("warnings = %v, want uncommitted/untracked warning", res.Warnings)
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

func TestLandDoneKeepsUntrackedFiles(t *testing.T) {
	f := newLandFixture(t, "Untracked Kept")
	commitFile(t, f.wt(), "feature.txt", "feature\n", "feat(kanban): untracked kept")
	branch := f.sess.BranchName
	if err := os.MkdirAll(filepath.Join(f.wt(), ".shots"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, f.wt(), filepath.Join(".shots", "shot.txt"), "scratch\n")

	resp := f.postLand(t, map[string]any{"move_to_done": true}, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.LandResult](t, resp)
	if res.RemovedWorktree != "" {
		t.Fatalf("removed_worktree = %q, want none for untracked files (warnings=%v)", res.RemovedWorktree, res.Warnings)
	}
	if len(res.Warnings) == 0 || !strings.Contains(strings.Join(res.Warnings, " "), "untracked files") {
		t.Fatalf("warnings = %v, want untracked warning", res.Warnings)
	}
	if _, err := os.Stat(f.wt()); err != nil {
		t.Fatalf("worktree with untracked files should be kept: %v", err)
	}
	if !branchExists(t, f.repo(), branch) {
		t.Fatalf("branch %s should be kept with untracked worktree", branch)
	}
	sess, err := f.e.store.GetSession(context.Background(), f.sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sess.WorktreeCleanedAt != nil {
		t.Fatalf("session with untracked worktree was marked cleaned up")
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
	// Sessions write hook files into every worktree; ignore them as a real
	// repository does so they are not untracked work that cleanup preserves.
	writeFile(t, e.repoPath, ".gitignore", ".claude/settings.local.json\n.agents/hooks.json\n")
	mustGit(t, e.repoPath, "add", "--", ".gitignore")
	mustGit(t, e.repoPath, "commit", "-q", "-m", "ignore agent hooks")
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

func TestWorktreePruneRemovesDoneWorktreeWhenHeadLandBranchIsMerged(t *testing.T) {
	p := newPruneFixture(t, "Land Branch", true, false)
	landBranch := p.branch + "-land"

	// Check out a separate -land branch from main and land it, leaving the
	// original ticket branch on its stale pre-rebase commit.
	mustGit(t, p.wt, "checkout", "-q", "-b", landBranch, "main")
	commitFile(t, p.wt, "landed.txt", "landed\n", "feat: landed via -land")
	mustGit(t, p.e.repoPath, "merge", "--ff-only", landBranch)

	res := p.postPrune(t, false)
	entry := findPruneEntry(res, p.wt)
	if entry == nil || !entry.Removed || entry.Action != "remove" {
		t.Fatalf("prune entry = %+v, want removed remove (warnings=%v)", entry, res.Warnings)
	}
	if _, err := os.Stat(p.wt); !os.IsNotExist(err) {
		t.Fatalf("worktree with merged -land HEAD should be removed: %v", err)
	}
	if branchExists(t, p.e.repoPath, landBranch) {
		t.Fatalf("HEAD branch %s should be removed", landBranch)
	}
	if !branchExists(t, p.e.repoPath, p.branch) {
		t.Fatalf("original branch %s has commits not in main or %s and should be kept", p.branch, landBranch)
	}
}

func TestWorktreeReportWarnsWhenBranchWillBeKept(t *testing.T) {
	p := newPruneFixture(t, "Report Kept Branch", true, false)
	landBranch := p.branch + "-land"

	// The checked-out HEAD is merged, while the original ticket branch still
	// has its unmerged commit. The report should say the worktree would be
	// removed but warn that the original branch will be kept.
	mustGit(t, p.wt, "checkout", "-q", "-b", landBranch, "main")
	commitFile(t, p.wt, "landed.txt", "landed\n", "feat: landed via -land")
	mustGit(t, p.e.repoPath, "merge", "--ff-only", landBranch)

	resp := p.e.sendAs(http.MethodGet, fmt.Sprintf("/api/worktrees/report?board=%d", p.board.ID), nil, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.WorktreePruneResult](t, resp)
	entry := findPruneEntry(res, p.wt)
	if entry == nil || entry.Action != "remove" || entry.Removed {
		t.Fatalf("report entry = %+v, want would-remove entry (warnings=%v)", entry, res.Warnings)
	}
	if !strings.Contains(strings.Join(res.Warnings, " "), "keep branch "+p.branch) {
		t.Fatalf("report warnings = %v, want warning that branch %s will be kept", res.Warnings, p.branch)
	}
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("report removed worktree: %v", err)
	}
	if !branchExists(t, p.e.repoPath, p.branch) {
		t.Fatalf("report removed original branch %s", p.branch)
	}
}

func TestWorktreePruneRemovesOriginalBranchWhenContainedInMergedHead(t *testing.T) {
	p := newPruneFixture(t, "Contained Original", true, false)
	landBranch := p.branch + "-land"

	// The -land branch descends from the original, so all original commits are
	// contained in it and it can be removed along with the HEAD branch.
	mustGit(t, p.wt, "checkout", "-q", "-b", landBranch)
	commitFile(t, p.wt, "landed.txt", "landed\n", "feat: landed via -land")
	mustGit(t, p.e.repoPath, "merge", "--ff-only", landBranch)

	res := p.postPrune(t, false)
	entry := findPruneEntry(res, p.wt)
	if entry == nil || !entry.Removed || entry.Action != "remove" {
		t.Fatalf("prune entry = %+v, want removed remove (warnings=%v)", entry, res.Warnings)
	}
	if _, err := os.Stat(p.wt); !os.IsNotExist(err) {
		t.Fatalf("worktree with merged -land HEAD should be removed: %v", err)
	}
	if branchExists(t, p.e.repoPath, landBranch) {
		t.Fatalf("HEAD branch %s should be removed", landBranch)
	}
	if branchExists(t, p.e.repoPath, p.branch) {
		t.Fatalf("original branch %s is contained in base/HEAD and should be removed", p.branch)
	}
}

func TestWorktreePruneBlocksUnmergedWorktreeHeadEvenWhenOriginalMerged(t *testing.T) {
	p := newPruneFixture(t, "Unmerged Head", true, true)
	headBranch := "unmerged-head"
	mustGit(t, p.wt, "checkout", "-q", "-b", headBranch, "main")
	commitFile(t, p.wt, "extra.txt", "extra\n", "feat: unmerged head commit")

	res := p.postPrune(t, false)
	entry := findPruneEntry(res, p.wt)
	if entry == nil || entry.Action != "keep" || !strings.Contains(entry.Reason, "not in main") {
		t.Fatalf("entry = %+v, want keep with unmerged reason", entry)
	}
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("worktree with unmerged HEAD was removed: %v", err)
	}
	if !branchExists(t, p.e.repoPath, headBranch) {
		t.Fatalf("unmerged HEAD branch %s was deleted", headBranch)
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
		if entry == nil || entry.Action != "keep" || !strings.Contains(entry.Reason, "uncommitted changes or untracked files") {
			t.Fatalf("entry = %+v, want keep with uncommitted changes reason", entry)
		}
	})

	t.Run("untracked files", func(t *testing.T) {
		p := newPruneFixture(t, "Untracked Prune", true, true)
		writeFile(t, p.wt, "untracked.txt", "scratch\n")
		res := p.postPrune(t, false)
		if _, err := os.Stat(p.wt); err != nil {
			t.Fatalf("worktree with untracked files was removed: %v", err)
		}
		if !branchExists(t, p.e.repoPath, p.branch) {
			t.Fatalf("branch of worktree with untracked files was deleted")
		}
		entry := findPruneEntry(res, p.wt)
		if entry == nil || entry.Action != "keep" || !strings.Contains(entry.Reason, "untracked files") {
			t.Fatalf("entry = %+v, want keep with untracked files reason", entry)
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

func agePath(t *testing.T, path string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatalf("backdate %s: %v", path, err)
	}
}

func ageTree(t *testing.T, root string, when time.Time) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, when, when)
	})
	if err != nil {
		t.Fatalf("backdate tree %s: %v", root, err)
	}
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

	// Old empty dir from a failed start: removed.
	empty := filepath.Join(b.WorktreeRoot, "stale-empty-dir")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	agePath(t, empty)

	// Old registered worktree of this repo with no session: removed.
	orphanWT := filepath.Join(b.WorktreeRoot, "orphan-worktree")
	mustGit(t, e.repoPath, "worktree", "add", "-q", "-b", "orphan-branch", orphanWT, "main")
	ageTree(t, orphanWT, time.Now().Add(-time.Hour))

	// Fresh empty dir (session may be starting): kept.
	fresh := filepath.Join(b.WorktreeRoot, "fresh-dir")
	if err := os.MkdirAll(fresh, 0o755); err != nil {
		t.Fatal(err)
	}

	// Non-empty plain dir: kept as not a worktree.
	nonempty := filepath.Join(b.WorktreeRoot, "shared-data")
	if err := os.MkdirAll(nonempty, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, nonempty, "keep.txt", "important\n")
	agePath(t, nonempty)

	// Unrelated git repo sitting under worktree_root: kept.
	unrelated := filepath.Join(b.WorktreeRoot, "unrelated-repo")
	mustGit(t, "", "init", "-q", "-b", "main", unrelated)
	mustGit(t, unrelated, "config", "user.email", "test@example.com")
	mustGit(t, unrelated, "config", "user.name", "Test")
	writeFile(t, unrelated, "README.md", "unrelated\n")
	mustGit(t, unrelated, "add", "-A")
	mustGit(t, unrelated, "commit", "-q", "-m", "init")
	agePath(t, unrelated)

	// Worktree registered to a different repo: kept.
	otherRepo := filepath.Join(e.dir, "other-repo")
	mustGit(t, "", "init", "-q", "-b", "main", otherRepo)
	mustGit(t, otherRepo, "config", "user.email", "test@example.com")
	mustGit(t, otherRepo, "config", "user.name", "Test")
	commitFile(t, otherRepo, "other.txt", "other\n", "init other")
	otherWT := filepath.Join(b.WorktreeRoot, "other-repo-worktree")
	mustGit(t, otherRepo, "worktree", "add", "-q", "-b", "other-branch", otherWT, "main")
	agePath(t, otherWT)

	// Worktree whose branch belongs to a ticket not in Done: kept.
	ticket := e.seedTicket(b, "Keep Orphan")
	nonDoneWT := filepath.Join(b.WorktreeRoot, "keep-orphan")
	nonDoneBranch := "kanban/orphans/" + ticket.Slug
	mustGit(t, e.repoPath, "worktree", "add", "-q", "-b", nonDoneBranch, nonDoneWT, "main")
	agePath(t, nonDoneWT)

	resp := e.sendAs(http.MethodPost, "/api/worktrees/prune", map[string]any{"board": b.ID}, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.WorktreePruneResult](t, resp)

	for _, path := range []string{empty, orphanWT} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("orphan path %s still exists after prune (err=%v, entries=%+v)", path, err, res.Entries)
		}
		entry := findPruneEntry(res, path)
		if entry == nil || !entry.Removed || entry.Kind != "orphan" {
			t.Fatalf("orphan entry for %s = %+v, want removed orphan", path, entry)
		}
	}
	for path, wantReason := range map[string]string{
		fresh:     "10 minutes",
		nonempty:  "not a worktree of " + e.repoPath,
		unrelated: "not a worktree of " + e.repoPath,
		otherWT:   "not a worktree of " + e.repoPath,
		nonDoneWT: "not in Done",
	} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("path %s should be kept: %v", path, err)
		}
		entry := findPruneEntry(res, path)
		if entry == nil || entry.Action != "keep" || !strings.Contains(entry.Reason, wantReason) {
			t.Fatalf("entry for %s = %+v, want keep with reason containing %q", path, entry, wantReason)
		}
	}
	// Plain orphan directory has no branch; the orphan worktree branch is left alone.
	if !branchExists(t, e.repoPath, "orphan-branch") {
		t.Fatalf("orphan branch should not be deleted by orphan-dir cleanup")
	}
}

func TestArchiveTicketRemovesMergedWorktree(t *testing.T) {
	p := newPruneFixture(t, "Archive Cleanup", false, true)
	resp := p.e.post(fmt.Sprintf("/api/tickets/%d/archive", p.ticket.ID), nil)
	assertStatus(t, resp, http.StatusNoContent)
	if _, err := os.Stat(p.wt); !os.IsNotExist(err) {
		t.Fatalf("archived merged worktree still exists: %v", err)
	}
	if branchExists(t, p.e.repoPath, p.branch) {
		t.Fatalf("archived merged branch %s still exists", p.branch)
	}
	sess, err := p.e.store.GetSession(context.Background(), p.sess.ID)
	if err != nil {
		t.Fatalf("session row should be kept after archive cleanup: %v", err)
	}
	if sess.WorktreeCleanedAt == nil {
		t.Fatalf("archived session was not marked cleaned up: %+v", sess)
	}
}

func TestArchiveTicketKeepsUntrackedFiles(t *testing.T) {
	p := newPruneFixture(t, "Archive Untracked", false, true)
	writeFile(t, p.wt, "scratch.txt", "keep me\n")
	resp := p.e.post(fmt.Sprintf("/api/tickets/%d/archive", p.ticket.ID), nil)
	assertStatus(t, resp, http.StatusNoContent)
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("archived worktree with untracked files was removed: %v", err)
	}
	if !branchExists(t, p.e.repoPath, p.branch) {
		t.Fatalf("archived branch with untracked files was deleted")
	}
}

func TestArchiveTicketKeepsSwitchedUnmergedHead(t *testing.T) {
	p := newPruneFixture(t, "Archive Switched", false, true)
	headBranch := "unmerged-head"
	mustGit(t, p.wt, "checkout", "-q", "-b", headBranch, "main")
	commitFile(t, p.wt, "extra.txt", "extra\n", "feat: unmerged switched head")

	resp := p.e.post(fmt.Sprintf("/api/tickets/%d/archive", p.ticket.ID), nil)
	assertStatus(t, resp, http.StatusNoContent)
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("archived worktree with unmerged switched HEAD was removed: %v", err)
	}
	if !branchExists(t, p.e.repoPath, headBranch) {
		t.Fatalf("archived unmerged switched HEAD branch %s was deleted", headBranch)
	}
	sess, err := p.e.store.GetSession(context.Background(), p.sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sess.WorktreeCleanedAt != nil {
		t.Fatalf("archived session with unmerged switched HEAD was marked cleaned up: %v", sess.WorktreeCleanedAt)
	}
}

func TestWorktreeCleanupRemovesBunStoreWhenPathMissing(t *testing.T) {
	t.Run("archive", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		p := newPruneFixture(t, "Archive Missing Store", false, true)
		store := sandbox.BunNodeModulesStore(home, p.wt)
		if err := os.MkdirAll(filepath.Join(store, "node_modules"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(p.wt); err != nil {
			t.Fatal(err)
		}
		resp := p.e.post(fmt.Sprintf("/api/tickets/%d/archive", p.ticket.ID), nil)
		assertStatus(t, resp, http.StatusNoContent)
		if _, err := os.Stat(store); !os.IsNotExist(err) {
			t.Fatalf("archive cleanup left Bun store for missing worktree %s: %v", p.wt, err)
		}
	})
	t.Run("prune", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		p := newPruneFixture(t, "Prune Missing Store", true, true)
		store := sandbox.BunNodeModulesStore(home, p.wt)
		if err := os.MkdirAll(filepath.Join(store, "node_modules"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(p.wt); err != nil {
			t.Fatal(err)
		}
		p.postPrune(t, false)
		if _, err := os.Stat(store); !os.IsNotExist(err) {
			t.Fatalf("prune left Bun store for missing worktree %s: %v", p.wt, err)
		}
	})
}

func TestArchiveTicketKeepsUnmergedCommits(t *testing.T) {
	p := newPruneFixture(t, "Archive Unmerged", false, false)
	resp := p.e.post(fmt.Sprintf("/api/tickets/%d/archive", p.ticket.ID), nil)
	assertStatus(t, resp, http.StatusNoContent)
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("archived worktree with unmerged commits was removed: %v", err)
	}
	if !branchExists(t, p.e.repoPath, p.branch) {
		t.Fatalf("archived branch with unmerged commits was deleted")
	}
	resp = p.e.sendAs(http.MethodGet, fmt.Sprintf("/api/worktrees/report?board=%d", p.board.ID), nil, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.WorktreePruneResult](t, resp)
	entry := findPruneEntry(res, p.wt)
	if entry == nil || entry.Action != "keep" || !strings.Contains(entry.Reason, "commits not in main") {
		t.Fatalf("report entry = %+v, want keep with unmerged branch reason", entry)
	}
}

func TestWorktreeReportAndPruneIdleDays(t *testing.T) {
	p := newPruneFixture(t, "Idle Worktree", false, true)
	oldTime := time.Now().Add(-40 * 24 * time.Hour)
	ageTree(t, p.wt, oldTime)
	old := oldTime.Unix()
	if err := p.e.store.UpdateSessionLifecycle(context.Background(), p.sess.ID, db.SessionStatusStopped, nil, &old, &old, nil); err != nil {
		t.Fatal(err)
	}

	// Without idle_days a non-Done worktree is not selected.
	resp := p.e.sendAs(http.MethodPost, "/api/worktrees/prune", map[string]any{"board": p.board.ID}, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusOK)
	noIdle := decodeJSON[client.WorktreePruneResult](t, resp)
	if entry := findPruneEntry(noIdle, p.wt); entry == nil || entry.Action != "keep" || !strings.Contains(entry.Reason, "not in Done") {
		t.Fatalf("without idle_days entry = %+v, want keep not in Done", entry)
	}
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("prune without idle_days removed worktree: %v", err)
	}

	// The GET report endpoint lists it as a would-remove entry without deleting it.
	resp = p.e.sendAs(http.MethodGet, fmt.Sprintf("/api/worktrees/report?board=%d&idle_days=30", p.board.ID), nil, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusOK)
	report := decodeJSON[client.WorktreePruneResult](t, resp)
	if !report.DryRun {
		t.Fatalf("report did not set dry_run: %+v", report)
	}
	entry := findPruneEntry(report, p.wt)
	if entry == nil || entry.Action != "remove" || !strings.Contains(entry.Reason, "idle since") {
		t.Fatalf("report entry = %+v, want would remove idle worktree", entry)
	}
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("report removed worktree: %v", err)
	}

	// Prune with idle_days removes it now that it is merged and stopped.
	resp = p.e.sendAs(http.MethodPost, "/api/worktrees/prune", map[string]any{"board": p.board.ID, "idle_days": 30}, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusOK)
	pruned := decodeJSON[client.WorktreePruneResult](t, resp)
	entry = findPruneEntry(pruned, p.wt)
	if entry == nil || !entry.Removed || entry.Action != "remove" {
		t.Fatalf("prune entry = %+v, want removed idle worktree", entry)
	}
	if _, err := os.Stat(p.wt); !os.IsNotExist(err) {
		t.Fatalf("idle worktree still exists: %v", err)
	}
}

func TestWorktreeIdleDaysRejectsInvalidAndOverflowingValues(t *testing.T) {
	p := newPruneFixture(t, "Invalid Idle", false, true)
	auth := map[string]string{api.ActorHeader: director.Actor}
	for _, body := range []map[string]any{
		{"board": p.board.ID, "idle_days": -1},
		{"board": p.board.ID, "idle_days": 3651},
	} {
		resp := p.e.sendAs(http.MethodPost, "/api/worktrees/prune", body, auth)
		assertStatus(t, resp, http.StatusBadRequest)
	}
	for _, query := range []string{"idle_days=-1", "idle_days=3651", "idle_days=notanint"} {
		for _, path := range []string{
			fmt.Sprintf("/api/worktrees/report?board=%d&%s", p.board.ID, query),
			fmt.Sprintf("/api/worktrees/prune?board=%d&%s", p.board.ID, query),
		} {
			method := http.MethodGet
			if strings.Contains(path, "/prune") {
				method = http.MethodPost
			}
			resp := p.e.sendAs(method, path, nil, auth)
			assertStatus(t, resp, http.StatusBadRequest)
		}
	}
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("invalid idle_days request removed worktree: %v", err)
	}
}

func TestWorktreeIdlePruneKeepsUnmergedCommits(t *testing.T) {
	p := newPruneFixture(t, "Idle Unmerged", false, false)
	oldTime := time.Now().Add(-40 * 24 * time.Hour)
	ageTree(t, p.wt, oldTime)
	old := oldTime.Unix()
	if err := p.e.store.UpdateSessionLifecycle(context.Background(), p.sess.ID, db.SessionStatusStopped, nil, &old, &old, nil); err != nil {
		t.Fatal(err)
	}
	resp := p.e.sendAs(http.MethodPost, "/api/worktrees/prune", map[string]any{"board": p.board.ID, "idle_days": 30}, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.WorktreePruneResult](t, resp)
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("idle worktree with unmerged commits was removed: %v", err)
	}
	if !branchExists(t, p.e.repoPath, p.branch) {
		t.Fatalf("idle branch with unmerged commits was deleted")
	}
	entry := findPruneEntry(res, p.wt)
	if entry == nil || entry.Action != "keep" || !strings.Contains(entry.Reason, "commits not in main") {
		t.Fatalf("idle unmerged entry = %+v, want keep with unmerged reason", entry)
	}
}

func TestWorktreeIdlePruneConsidersNewerFileActivity(t *testing.T) {
	p := newPruneFixture(t, "Idle Newer File", false, true)
	oldTime := time.Now().Add(-40 * 24 * time.Hour)
	ageTree(t, p.wt, oldTime)
	old := oldTime.Unix()
	if err := p.e.store.UpdateSessionLifecycle(context.Background(), p.sess.ID, db.SessionStatusStopped, nil, &old, &old, nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := os.Chtimes(filepath.Join(p.wt, "work.txt"), now, now); err != nil {
		t.Fatal(err)
	}
	resp := p.e.sendAs(http.MethodPost, "/api/worktrees/prune", map[string]any{"board": p.board.ID, "idle_days": 30}, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.WorktreePruneResult](t, resp)
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("worktree with newer file activity was removed: %v", err)
	}
	entry := findPruneEntry(res, p.wt)
	if entry == nil || entry.Action != "keep" || entry.Removed {
		t.Fatalf("entry = %+v, want keep for recently modified file", entry)
	}
	if !branchExists(t, p.e.repoPath, p.branch) {
		t.Fatalf("branch with newer file activity was deleted")
	}
}

func TestWorktreeIdlePruneKeepsUntrackedFiles(t *testing.T) {
	p := newPruneFixture(t, "Idle Untracked", false, true)
	writeFile(t, p.wt, "scratch.txt", "keep me\n")
	oldTime := time.Now().Add(-40 * 24 * time.Hour)
	ageTree(t, p.wt, oldTime)
	old := oldTime.Unix()
	if err := p.e.store.UpdateSessionLifecycle(context.Background(), p.sess.ID, db.SessionStatusStopped, nil, &old, &old, nil); err != nil {
		t.Fatal(err)
	}
	resp := p.e.sendAs(http.MethodPost, "/api/worktrees/prune", map[string]any{"board": p.board.ID, "idle_days": 30}, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.WorktreePruneResult](t, resp)
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("idle worktree with untracked files was removed: %v", err)
	}
	entry := findPruneEntry(res, p.wt)
	if entry == nil || entry.Action != "keep" || !strings.Contains(entry.Reason, "untracked files") {
		t.Fatalf("entry = %+v, want keep with untracked reason", entry)
	}
	if !branchExists(t, p.e.repoPath, p.branch) {
		t.Fatalf("branch of idle worktree with untracked files was deleted")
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

// setupPatchIDChanged gives the ticket a commit whose patch changes identity
// when rebased onto master: the ticket edits the middle of a file while master
// advances an earlier line in the same hunk, changing the diff's context.
func setupPatchIDChanged(t *testing.T, f *landFixture) {
	t.Helper()
	writeFile(t, f.repo(), "context.txt", "one\ntwo\nthree\nfour\nfive\n")
	mustGit(t, f.repo(), "add", "context.txt")
	mustGit(t, f.repo(), "commit", "-q", "-m", "add context")
	mustGit(t, f.wt(), "reset", "--hard", "master")
	writeFile(t, f.wt(), "context.txt", "one\ntwo\nthree-ticket\nfour\nfive\n")
	mustGit(t, f.wt(), "add", "context.txt")
	mustGit(t, f.wt(), "commit", "-q", "-m", "feat(kanban): edit middle")
	writeFile(t, f.repo(), "context.txt", "one-master\ntwo\nthree\nfour\nfive\n")
	mustGit(t, f.repo(), "add", "context.txt")
	mustGit(t, f.repo(), "commit", "-q", "-m", "master edits first")
}

func TestLandDoneRemovesWorktreeWhenRebaseChangesPatchID(t *testing.T) {
	f := newLandFixture(t, "Patch ID Changed")
	setupPatchIDChanged(t, f)
	branch := f.sess.BranchName
	sourceTip := gitOut(t, f.wt(), "rev-parse", "HEAD")

	resp := f.postLand(t, map[string]any{"move_to_done": true}, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.LandResult](t, resp)
	if res.SourceSHA != sourceTip {
		t.Fatalf("source_sha = %q, want %q", res.SourceSHA, sourceTip)
	}
	if res.RemovedWorktree != f.wt() {
		t.Fatalf("removed_worktree = %q, want %q (warnings=%v)", res.RemovedWorktree, f.wt(), res.Warnings)
	}
	if _, err := os.Stat(f.wt()); !os.IsNotExist(err) {
		t.Fatalf("worktree still exists after patch-id-changed land: %v", err)
	}
	if branchExists(t, f.repo(), branch) {
		t.Fatalf("branch %s still exists after patch-id-changed land", branch)
	}
	assertFileExists(t, f.repo(), "context.txt")
}

func TestLandDoneKeepsWorktreeWhenPatchIDChangedAndUntrackedFiles(t *testing.T) {
	f := newLandFixture(t, "Patch ID Untracked")
	setupPatchIDChanged(t, f)
	branch := f.sess.BranchName
	if got := gitOut(t, f.repo(), "cherry", "master", branch); !strings.HasPrefix(got, "+") {
		t.Fatalf("setup did not change patch id: git cherry = %q", got)
	}
	writeFile(t, f.wt(), "scratch.txt", "untracked work\n")

	resp := f.postLand(t, map[string]any{"move_to_done": true}, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.LandResult](t, resp)
	if res.RemovedWorktree != "" {
		t.Fatalf("removed_worktree = %q, want none with untracked files", res.RemovedWorktree)
	}
	if !strings.Contains(strings.Join(res.Warnings, " "), "untracked files") {
		t.Fatalf("warnings = %v, want untracked files warning", res.Warnings)
	}
	if _, err := os.Stat(f.wt()); err != nil {
		t.Fatalf("worktree with untracked files should be kept: %v", err)
	}
	if !branchExists(t, f.repo(), branch) {
		t.Fatalf("branch %s should be kept", branch)
	}
}

func TestLandDoneKeepsWorktreeWhenBranchMovesDuringLanding(t *testing.T) {
	f := newLandFixture(t, "Moved During Land")
	commitFile(t, f.wt(), "feature.txt", "feature\n", "feat(kanban): landed feature")
	branch := f.sess.BranchName
	sourceTip := gitOut(t, f.wt(), "rev-parse", "HEAD")
	hook := fmt.Sprintf(`#!/bin/sh
cd '%s' || exit 0
echo late > late.txt
env -u GIT_DIR -u GIT_WORK_TREE -u GIT_INDEX_FILE -u GIT_PREFIX git add late.txt
env -u GIT_DIR -u GIT_WORK_TREE -u GIT_INDEX_FILE -u GIT_PREFIX git -c user.name=Test -c user.email=test@example.com commit -q -m "late change"
`, strings.ReplaceAll(f.wt(), "'", "'\\''"))
	hookPath := filepath.Join(f.repo(), ".git", "hooks", "post-merge")
	if err := os.MkdirAll(filepath.Dir(hookPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hookPath, []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}

	resp := f.postLand(t, map[string]any{"move_to_done": true}, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.LandResult](t, resp)
	if res.SourceSHA != sourceTip {
		t.Fatalf("source_sha = %q, want %q", res.SourceSHA, sourceTip)
	}
	if res.RemovedWorktree != "" {
		t.Fatalf("removed_worktree = %q, want none after branch moved during landing", res.RemovedWorktree)
	}
	if !strings.Contains(strings.Join(res.Warnings, " "), "moved after landing started") {
		t.Fatalf("warnings = %v, want moved-after-landing warning", res.Warnings)
	}
	if got := gitOut(t, f.wt(), "rev-parse", "HEAD"); got == sourceTip {
		t.Fatalf("post-merge hook did not add a commit to the ticket branch")
	}
	if !branchExists(t, f.repo(), branch) {
		t.Fatalf("branch %s should be kept after moving during landing", branch)
	}
	if _, err := os.Stat(f.wt()); err != nil {
		t.Fatalf("worktree should be kept after branch moved: %v", err)
	}
	assertFileExists(t, f.repo(), "feature.txt")
}

func TestLandDoneDryRunRemovesNothingWithChangedPatchID(t *testing.T) {
	f := newLandFixture(t, "Dry Run Patch ID")
	setupPatchIDChanged(t, f)
	branch := f.sess.BranchName
	beforeMaster := gitOut(t, f.repo(), "rev-parse", "refs/heads/master")

	resp := f.postLand(t, map[string]any{"dry_run": true, "move_to_done": true}, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.LandResult](t, resp)
	if !res.DryRun || res.MovedToDone || res.RemovedWorktree != "" {
		t.Fatalf("dry-run result = %+v, want dry_run with no move or removal", res)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("dry-run warnings = %v, want none", res.Warnings)
	}
	assertGitOut(t, f.repo(), beforeMaster, "rev-parse", "refs/heads/master")
	if _, err := os.Stat(f.wt()); err != nil {
		t.Fatalf("dry-run removed worktree: %v", err)
	}
	if !branchExists(t, f.repo(), branch) {
		t.Fatalf("dry-run deleted branch %s", branch)
	}
	sess, err := f.e.store.GetSession(context.Background(), f.sess.ID)
	if err != nil || sess.WorktreeCleanedAt != nil {
		t.Fatalf("dry-run marked session cleaned: %+v, %v", sess, err)
	}
}

func TestLandDoneRemovesWorktreeWhenIdleAgentAndSandboxAlive(t *testing.T) {
	f := newLandFixture(t, "Idle Live Agent")
	commitFile(t, f.wt(), "feature.txt", "feature\n", "feat(kanban): idle live agent work")
	branch := f.sess.BranchName
	ctx := context.Background()

	// Start the session and a real agent process so both SandboxRunning and
	// AgentRunning genuinely return true while the session sits at idle.
	resp := f.e.post(fmt.Sprintf("/api/sessions/%d/start", f.sess.ID), nil)
	assertStatus(t, resp, http.StatusOK)
	started := decodeJSON[db.Session](t, resp)
	t.Cleanup(func() { _ = f.e.sessions.Stop(context.Background(), started.ID) })

	ok, err := f.e.sessions.StartAgent(ctx, &started, "opencode", []string{"sleep", "60"}, f.wt())
	if err != nil || !ok {
		t.Fatalf("StartAgent = %v, %v; want true, nil", ok, err)
	}
	if started.Status != db.SessionStatusIdle {
		t.Fatalf("started status = %q, want idle", started.Status)
	}
	if started.ContainerID == nil || *started.ContainerID == "" {
		t.Fatalf("started session has no container id: %+v", started)
	}
	if !f.e.sessions.SandboxRunning(*started.ContainerID) {
		t.Fatalf("expected SandboxRunning(%q) to be true", *started.ContainerID)
	}
	if !f.e.sessions.AgentRunning(started.ID) {
		t.Fatalf("expected AgentRunning(%d) to be true", started.ID)
	}

	resp = f.postLand(t, map[string]any{"move_to_done": true}, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.LandResult](t, resp)
	if res.RemovedWorktree != f.wt() {
		t.Fatalf("removed_worktree = %q, want %q (warnings=%v)", res.RemovedWorktree, f.wt(), res.Warnings)
	}
	if _, err := os.Stat(f.wt()); !os.IsNotExist(err) {
		t.Fatalf("worktree still exists after landing idle session: %v", err)
	}
	if branchExists(t, f.repo(), branch) {
		t.Fatalf("branch %s still exists after landing idle session", branch)
	}
	if f.e.sessions.AgentRunning(started.ID) {
		t.Fatalf("agent should be stopped after landing idle session")
	}
	if f.e.sessions.SandboxRunning(*started.ContainerID) {
		t.Fatalf("sandbox should be stopped after landing idle session")
	}
	sess, err := f.e.store.GetSession(ctx, started.ID)
	if err != nil {
		t.Fatalf("session row should be kept: %v", err)
	}
	if sess.Status != db.SessionStatusStopped {
		t.Fatalf("session status = %q, want stopped", sess.Status)
	}
	if sess.WorktreeCleanedAt == nil {
		t.Fatalf("idle session was not marked cleaned up")
	}
}

func TestLandDoneKeepsWorktreeWhenSessionBusy(t *testing.T) {
	for _, status := range []string{
		db.SessionStatusStarting,
		db.SessionStatusWorking,
		db.SessionStatusAwaitingPerm,
	} {
		t.Run(status, func(t *testing.T) {
			f := newLandFixture(t, "Busy "+status)
			commitFile(t, f.wt(), "feature.txt", "feature\n", "feat(kanban): busy session work")
			branch := f.sess.BranchName
			if err := f.e.store.UpdateSessionLifecycle(context.Background(), f.sess.ID, status, nil, nil, nil, nil); err != nil {
				t.Fatal(err)
			}

			resp := f.postLand(t, map[string]any{"move_to_done": true}, map[string]string{
				api.ActorHeader: director.Actor,
			})
			assertStatus(t, resp, http.StatusOK)
			res := decodeJSON[client.LandResult](t, resp)
			if res.RemovedWorktree != "" {
				t.Fatalf("removed_worktree = %q, want none while session is %s", res.RemovedWorktree, status)
			}
			wantWarn := "session is " + status
			if !strings.Contains(strings.Join(res.Warnings, " "), wantWarn) {
				t.Fatalf("warnings = %v, want %q", res.Warnings, wantWarn)
			}
			if _, err := os.Stat(f.wt()); err != nil {
				t.Fatalf("worktree of %s session should be kept: %v", status, err)
			}
			if !branchExists(t, f.repo(), branch) {
				t.Fatalf("branch %s of %s session should be kept", branch, status)
			}
			sess, err := f.e.store.GetSession(context.Background(), f.sess.ID)
			if err != nil {
				t.Fatal(err)
			}
			if sess.WorktreeCleanedAt != nil {
				t.Fatalf("busy (%s) session was marked cleaned up", status)
			}
		})
	}
}

func TestLandDoneKeepsWorktreeWhenSessionReviewing(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	started := filepath.Join(a.e.dir, "review-started")
	release := filepath.Join(a.e.dir, "review-release")
	pidFile := filepath.Join(a.e.dir, "review.pids")
	t.Cleanup(func() {
		// Release the fake reviewer and wait for it to exit before t.TempDir removes a.e.dir.
		_ = os.WriteFile(release, []byte("go\n"), 0o644)
		testenv.StopPIDsFromFile(t, pidFile, 2*time.Second)
	})
	writeReviewerScript(t, `
`+testenv.RecordPIDShell(pidFile)+`
cat > /dev/null
: > `+shellQuote(started)+`
`+testenv.WaitForFileShell(release)+`
printf 'LGTM\nlooks good\n'
`)

	a.put(t, "Doing")
	resp := a.e.post(fmt.Sprintf("/api/tickets/%d/session", a.tk.ID), nil)
	assertStatus(t, resp, http.StatusCreated)
	sess := decodeJSON[db.Session](t, resp)
	mustGit(t, sess.WorktreePath, "add", "-A")
	mustGit(t, sess.WorktreePath, "commit", "-q", "-m", "session files")
	commitFile(t, sess.WorktreePath, "feature.txt", "feature\n", "feat(kanban): reviewed work")
	useHarness(t, a, &sess)
	if err := a.e.store.UpdateSessionLifecycle(t.Context(), sess.ID, db.SessionStatusWorking, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	a.activity(t, &sess, "finished")

	waitFor(t, 5*time.Second, "reviewer to start", func() bool {
		_, err := os.Stat(started)
		return err == nil
	})
	// Confirm the DB row stays idle while the reviewing overlay is active.
	stored, err := a.e.store.GetSession(t.Context(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != db.SessionStatusIdle {
		t.Fatalf("stored status = %q, want idle while reviewing overlay is active", stored.Status)
	}
	foundReviewing := false
	for _, s := range autoReviewStateSessions(t, a) {
		if s.ID == sess.ID && s.Status == db.SessionStatusReviewing {
			foundReviewing = true
		}
	}
	if !foundReviewing {
		t.Fatalf("board state did not expose session %d as reviewing", sess.ID)
	}

	landPath := fmt.Sprintf("/api/boards/%d/tickets/%s/land", a.board.ID, a.tk.Slug)
	resp = a.e.sendAs(http.MethodPost, landPath, map[string]any{"move_to_done": true}, map[string]string{
		api.ActorHeader: director.Actor,
	})
	assertStatus(t, resp, http.StatusOK)
	res := decodeJSON[client.LandResult](t, resp)
	if res.RemovedWorktree != "" {
		t.Fatalf("removed_worktree = %q, want none while session is reviewing", res.RemovedWorktree)
	}
	if !strings.Contains(strings.Join(res.Warnings, " "), "session is reviewing") {
		t.Fatalf("warnings = %v, want %q", res.Warnings, "session is reviewing")
	}
	if _, err := os.Stat(sess.WorktreePath); err != nil {
		t.Fatalf("worktree of reviewing session should be kept: %v", err)
	}
	if !branchExists(t, a.e.repoPath, sess.BranchName) {
		t.Fatalf("branch %s of reviewing session should be kept", sess.BranchName)
	}
	stored, err = a.e.store.GetSession(t.Context(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.WorktreeCleanedAt != nil {
		t.Fatalf("reviewing session was marked cleaned up")
	}
}

func TestLandDoneKeepsWorktreeWhenWorktreeHeadDiffersFromSource(t *testing.T) {
	t.Run("detached HEAD with extra commit", func(t *testing.T) {
		f := newLandFixture(t, "Detached Head")
		setupPatchIDChanged(t, f)
		branch := f.sess.BranchName
		sourceTip := gitOut(t, f.wt(), "rev-parse", "HEAD")

		// Detach HEAD at the source commit and leave an extra commit there while
		// the ticket branch stays at sourceTip.
		mustGit(t, f.wt(), "checkout", "-q", "--detach", sourceTip)
		commitFile(t, f.wt(), "detached.txt", "extra\n", "detached commit")
		detachedHead := gitOut(t, f.wt(), "rev-parse", "HEAD")

		resp := f.postLand(t, map[string]any{"move_to_done": true}, map[string]string{
			api.ActorHeader: director.Actor,
		})
		assertStatus(t, resp, http.StatusOK)
		res := decodeJSON[client.LandResult](t, resp)
		if res.SourceSHA != sourceTip {
			t.Fatalf("source_sha = %q, want %q", res.SourceSHA, sourceTip)
		}
		if res.RemovedWorktree != "" {
			t.Fatalf("removed_worktree = %q, want none with detached HEAD commit", res.RemovedWorktree)
		}
		warnings := strings.Join(res.Warnings, " ")
		if !strings.Contains(warnings, "worktree HEAD") || !strings.Contains(warnings, detachedHead) {
			t.Fatalf("warnings = %v, want worktree HEAD warning naming %s", res.Warnings, detachedHead)
		}
		if _, err := os.Stat(f.wt()); err != nil {
			t.Fatalf("worktree with detached HEAD commit should be kept: %v", err)
		}
		if !branchExists(t, f.repo(), branch) {
			t.Fatalf("branch %s should be kept", branch)
		}
		sess, err := f.e.store.GetSession(context.Background(), f.sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		if sess.WorktreeCleanedAt != nil {
			t.Fatalf("session with detached HEAD commit was marked cleaned up")
		}
	})

	t.Run("different branch checked out", func(t *testing.T) {
		f := newLandFixture(t, "Other Branch Checked Out")
		setupPatchIDChanged(t, f)
		branch := f.sess.BranchName
		sourceTip := gitOut(t, f.wt(), "rev-parse", "HEAD")

		// Check out a different branch in the worktree while the ticket branch
		// remains at sourceTip.
		mustGit(t, f.wt(), "checkout", "-q", "-b", "other-work", "master")
		otherHead := gitOut(t, f.wt(), "rev-parse", "HEAD")

		resp := f.postLand(t, map[string]any{"move_to_done": true}, map[string]string{
			api.ActorHeader: director.Actor,
		})
		assertStatus(t, resp, http.StatusOK)
		res := decodeJSON[client.LandResult](t, resp)
		if res.SourceSHA != sourceTip {
			t.Fatalf("source_sha = %q, want %q", res.SourceSHA, sourceTip)
		}
		if res.RemovedWorktree != "" {
			t.Fatalf("removed_worktree = %q, want none with different branch checked out", res.RemovedWorktree)
		}
		warnings := strings.Join(res.Warnings, " ")
		if !strings.Contains(warnings, "worktree HEAD") || !strings.Contains(warnings, otherHead) {
			t.Fatalf("warnings = %v, want worktree HEAD warning naming %s", res.Warnings, otherHead)
		}
		if _, err := os.Stat(f.wt()); err != nil {
			t.Fatalf("worktree with different branch checked out should be kept: %v", err)
		}
		if !branchExists(t, f.repo(), branch) {
			t.Fatalf("branch %s should be kept", branch)
		}
		sess, err := f.e.store.GetSession(context.Background(), f.sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		if sess.WorktreeCleanedAt != nil {
			t.Fatalf("session with different branch checked out was marked cleaned up")
		}
	})
}

func TestWorktreeCleanupWithKanbanHookFilesInSubproject(t *testing.T) {
	const projectDir = "services/api"
	const hooksRel = "services/api/.agents/hooks.json"

	setup := func(t *testing.T, title string, trackHooks bool) (*testEnv, *db.Board, *db.Ticket, db.Session, int64) {
		t.Helper()
		redirectUserConfig(t)
		e := newEnv(t)
		mustGit(t, e.repoPath, "branch", "-M", "master")
		if err := os.MkdirAll(filepath.Join(e.repoPath, filepath.FromSlash(projectDir)), 0o755); err != nil {
			t.Fatal(err)
		}
		commitFile(t, e.repoPath, projectDir+"/main.go", "package api\n", "add subproject")
		if trackHooks {
			if err := os.MkdirAll(filepath.Join(e.repoPath, projectDir, ".agents"), 0o755); err != nil {
				t.Fatal(err)
			}
			commitFile(t, e.repoPath, hooksRel, "{\"tracked\":true}\n", "track hooks")
		}
		if _, err := os.Stat(filepath.Join(e.repoPath, ".gitignore")); !os.IsNotExist(err) {
			t.Fatalf("expected repo without .gitignore, stat err = %v", err)
		}
		b := &db.Board{
			Name:         "Hooks " + title,
			Slug:         "hooks-subproj",
			RepoPath:     e.repoPath,
			WorktreeRoot: filepath.Join(e.dir, "worktrees", "hooks-subproj"),
			BaseBranch:   "master",
			ProjectDir:   projectDir,
		}
		if err := e.store.CreateBoard(context.Background(), b); err != nil {
			t.Fatal(err)
		}
		tk := e.seedTicket(b, title)
		resp := e.post(fmt.Sprintf("/api/tickets/%d/session", tk.ID), nil)
		assertStatus(t, resp, http.StatusCreated)
		sess := decodeJSON[db.Session](t, resp)

		// Commit work without staging kanban's hook files so they stay untracked.
		commitFile(t, sess.WorktreePath, projectDir+"/work.txt", "work for "+title+"\n", "feat: "+title)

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
		return e, b, tk, sess, doneID
	}

	cases := []struct {
		name       string
		trackHooks bool
		mutate     func(t *testing.T, wt string)
		wantRemove bool
	}{
		{
			name:       "only kanban hook files",
			wantRemove: true,
		},
		{
			name: "edited hooks.json",
			mutate: func(t *testing.T, wt string) {
				writeFile(t, wt, hooksRel, "{\"edited\":true}\n")
			},
			wantRemove: false,
		},
		{
			name: "extra file in .agents",
			mutate: func(t *testing.T, wt string) {
				writeFile(t, wt, projectDir+"/.agents/extra.txt", "keep me\n")
			},
			wantRemove: false,
		},
		{
			name:       "tracked hooks.json with changes",
			trackHooks: true,
			mutate: func(t *testing.T, wt string) {
				writeFile(t, wt, hooksRel, "{\"tracked\":false}\n")
			},
			wantRemove: false,
		},
	}

	for _, tc := range cases {
		t.Run("land/"+tc.name, func(t *testing.T) {
			e, b, tk, sess, _ := setup(t, "Land "+tc.name, tc.trackHooks)
			if tc.mutate != nil {
				tc.mutate(t, sess.WorktreePath)
			}
			// Sanity check: the repo truly has no .gitignore.
			if _, err := os.Stat(filepath.Join(sess.WorktreePath, ".gitignore")); !os.IsNotExist(err) {
				t.Fatalf("expected worktree without .gitignore, stat err = %v", err)
			}
			path := fmt.Sprintf("/api/boards/%d/tickets/%s/land", b.ID, tk.Slug)
			resp := e.sendAs(http.MethodPost, path, map[string]any{"move_to_done": true}, map[string]string{
				api.ActorHeader: director.Actor,
			})
			assertStatus(t, resp, http.StatusOK)
			res := decodeJSON[client.LandResult](t, resp)

			if tc.wantRemove {
				if res.RemovedWorktree != sess.WorktreePath {
					t.Fatalf("removed_worktree = %q, want %q (warnings=%v)", res.RemovedWorktree, sess.WorktreePath, res.Warnings)
				}
				if len(res.Warnings) != 0 {
					t.Fatalf("expected no warnings on clean removal with kanban hook files, got %v", res.Warnings)
				}
				if _, err := os.Stat(sess.WorktreePath); !os.IsNotExist(err) {
					t.Fatalf("worktree still exists after land: %v", err)
				}
				if branchExists(t, e.repoPath, sess.BranchName) {
					t.Fatalf("branch %s still exists after land", sess.BranchName)
				}
			} else {
				if res.RemovedWorktree != "" {
					t.Fatalf("removed_worktree = %q, want empty (warnings=%v)", res.RemovedWorktree, res.Warnings)
				}
				if !strings.Contains(strings.Join(res.Warnings, " "), "uncommitted changes or untracked files") {
					t.Fatalf("warnings = %v, want uncommitted/untracked warning", res.Warnings)
				}
				if _, err := os.Stat(sess.WorktreePath); err != nil {
					t.Fatalf("worktree should be kept: %v", err)
				}
				if !branchExists(t, e.repoPath, sess.BranchName) {
					t.Fatalf("branch %s should be kept", sess.BranchName)
				}
			}
			fresh, err := e.store.GetSession(context.Background(), sess.ID)
			if err != nil {
				t.Fatal(err)
			}
			if (fresh.WorktreeCleanedAt != nil) != tc.wantRemove {
				t.Fatalf("WorktreeCleanedAt = %v, wantRemoved = %v", fresh.WorktreeCleanedAt, tc.wantRemove)
			}
		})

		t.Run("prune/"+tc.name, func(t *testing.T) {
			e, b, tk, sess, doneID := setup(t, "Prune "+tc.name, tc.trackHooks)
			mustGit(t, e.repoPath, "merge", "--ff-only", sess.BranchName)
			maxPos, err := e.store.MaxTicketPosition(context.Background(), doneID)
			if err != nil {
				t.Fatal(err)
			}
			if err := e.store.MoveTicket(context.Background(), tk.ID, doneID, maxPos+1); err != nil {
				t.Fatal(err)
			}
			if tc.mutate != nil {
				tc.mutate(t, sess.WorktreePath)
			}

			postPrune := func(dryRun bool) client.WorktreePruneResult {
				resp := e.sendAs(http.MethodPost, "/api/worktrees/prune", client.PruneWorktreesArgs{
					Board:  b.ID,
					DryRun: dryRun,
				}, map[string]string{api.ActorHeader: director.Actor})
				assertStatus(t, resp, http.StatusOK)
				return decodeJSON[client.WorktreePruneResult](t, resp)
			}

			dry := postPrune(true)
			dryEntry := findPruneEntry(dry, sess.WorktreePath)
			if dryEntry == nil {
				t.Fatalf("dry-run missing %s: %+v", sess.WorktreePath, dry.Entries)
			}
			wantAction := "keep"
			if tc.wantRemove {
				wantAction = "remove"
			}
			if dryEntry.Action != wantAction || dryEntry.Removed {
				t.Fatalf("dry-run entry = %+v, want action %s removed false", dryEntry, wantAction)
			}

			live := postPrune(false)
			entry := findPruneEntry(live, sess.WorktreePath)
			if entry == nil {
				t.Fatalf("prune missing %s: %+v", sess.WorktreePath, live.Entries)
			}
			if tc.wantRemove {
				if entry.Action != "remove" || !entry.Removed {
					t.Fatalf("prune entry = %+v, want removed remove (warnings=%v)", entry, live.Warnings)
				}
				if len(live.Warnings) != 0 {
					t.Fatalf("expected no warnings on clean prune with kanban hook files, got %v", live.Warnings)
				}
				if _, err := os.Stat(sess.WorktreePath); !os.IsNotExist(err) {
					t.Fatalf("worktree still exists after prune: %v", err)
				}
				if branchExists(t, e.repoPath, sess.BranchName) {
					t.Fatalf("branch %s still exists after prune", sess.BranchName)
				}
			} else {
				if entry.Action != "keep" || entry.Removed || !strings.Contains(entry.Reason, "uncommitted changes or untracked files") {
					t.Fatalf("prune entry = %+v, want keep with uncommitted/untracked reason", entry)
				}
				if _, err := os.Stat(sess.WorktreePath); err != nil {
					t.Fatalf("worktree should be kept: %v", err)
				}
				if !branchExists(t, e.repoPath, sess.BranchName) {
					t.Fatalf("branch %s should be kept", sess.BranchName)
				}
			}
			fresh, err := e.store.GetSession(context.Background(), sess.ID)
			if err != nil {
				t.Fatal(err)
			}
			if (fresh.WorktreeCleanedAt != nil) != tc.wantRemove {
				t.Fatalf("WorktreeCleanedAt = %v, wantRemoved = %v", fresh.WorktreeCleanedAt, tc.wantRemove)
			}
		})
	}
}
