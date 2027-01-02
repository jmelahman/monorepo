package api_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

// assertFolderOnlyRemoved checks the worktree is gone while the branch is
// still at head.
func assertFolderOnlyRemoved(t *testing.T, p *pruneFixture, head string) {
	t.Helper()
	if _, err := os.Stat(p.wt); !os.IsNotExist(err) {
		t.Fatalf("worktree %s still exists (err=%v)", p.wt, err)
	}
	if !branchExists(t, p.e.repoPath, p.branch) {
		t.Fatalf("branch %s was deleted", p.branch)
	}
	if got := gitOut(t, p.e.repoPath, "rev-parse", p.branch); strings.TrimSpace(got) != head {
		t.Fatalf("branch head = %s, want %s", got, head)
	}
}

func writeNested(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, name, content)
}

func worktreeHead(t *testing.T, p *pruneFixture) string {
	t.Helper()
	return strings.TrimSpace(gitOut(t, p.wt, "rev-parse", "HEAD"))
}

func assertKept(t *testing.T, p *pruneFixture, reason string) {
	t.Helper()
	res := p.postPrune(t, false)
	entry := findPruneEntry(res, p.wt)
	if entry == nil || entry.Action != "keep" || entry.Removed || !strings.Contains(entry.Reason, reason) {
		t.Fatalf("entry = %+v, want kept because %q", entry, reason)
	}
	if res.FreedBytes != 0 {
		t.Fatalf("freed_bytes = %d, want 0", res.FreedBytes)
	}
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("worktree was removed: %v", err)
	}
}

func TestPruneRemovesFolderAndKeepsUnlandedBranch(t *testing.T) {
	p := newPruneFixture(t, "Unlanded", true, false)
	head := worktreeHead(t, p)
	writeNested(t, p.e.repoPath, ".git/info/exclude", "node_modules\n*.log\n__pycache__/\ncache/\n")
	// Rebuildable output and empty ignored folders don't keep a worktree.
	writeNested(t, p.wt, "node_modules/pkg/index.js", "x")
	writeNested(t, p.wt, "cache/__pycache__/a.pyc", "x")
	if err := os.MkdirAll(filepath.Join(p.wt, "cache", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	files, err := board.Init(p.e.repoPath, board.Board{Name: "Notes", Columns: []string{"Backlog", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	ft, err := files.Create(board.Ticket{Title: p.ticket.Title, Column: "Done"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	if ft.Slug != p.ticket.Slug {
		t.Fatalf("file ticket slug = %q, want %q", ft.Slug, p.ticket.Slug)
	}

	dry := p.postPrune(t, true)
	entry := findPruneEntry(dry, p.wt)
	if entry == nil || entry.Action != "remove" || !entry.KeepBranch || entry.Removed || !strings.Contains(entry.Reason, "remove folder, keep branch") {
		t.Fatalf("dry-run entry = %+v", entry)
	}
	if entry.Size <= 0 || dry.FreedBytes != entry.Size {
		t.Fatalf("size = %d, freed_bytes = %d", entry.Size, dry.FreedBytes)
	}
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("dry run removed the worktree: %v", err)
	}

	res := p.postPrune(t, false)
	entry = findPruneEntry(res, p.wt)
	if entry == nil || !entry.Removed || !entry.KeepBranch {
		t.Fatalf("entry = %+v (warnings %v)", entry, res.Warnings)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("warnings = %v", res.Warnings)
	}
	assertFolderOnlyRemoved(t, p, head)

	noted, err := files.Get(ft.Slug)
	if err != nil {
		t.Fatal(err)
	}
	dump := fmt.Sprintf("%+v", noted)
	for _, want := range []string{p.branch, head, "Removed the worktree folder"} {
		if !strings.Contains(dump, want) {
			t.Fatalf("ticket note lacks %q: %s", want, dump)
		}
	}
	// Nothing is left to give back, so a second run says nothing about it.
	if again := findPruneEntry(p.postPrune(t, false), p.wt); again != nil {
		t.Fatalf("second prune entry = %+v, want none", again)
	}
}

func TestPruneKeepsDirtyAndUntrackedWorktrees(t *testing.T) {
	for name, file := range map[string]string{"modified": "work.txt", "untracked": "new.txt"} {
		t.Run(name, func(t *testing.T) {
			p := newPruneFixture(t, "Dirty "+name, true, false)
			writeFile(t, p.wt, file, "not committed\n")
			assertKept(t, p, "uncommitted changes or untracked files")
		})
	}
}

func TestPruneKeepsUnknownIgnoredFiles(t *testing.T) {
	for _, merged := range []bool{false, true} {
		t.Run(fmt.Sprintf("merged=%t", merged), func(t *testing.T) {
			p := newPruneFixture(t, "Ignored", true, merged)
			writeNested(t, p.e.repoPath, ".git/info/exclude", "captures/\nlocal.env\n")
			writeNested(t, p.wt, "captures/run1/frame.raw", "x")
			writeNested(t, p.wt, "local.env", "x")
			assertKept(t, p, "ignored files would be lost: captures/, local.env")
		})
	}
}

func TestPruneKeepsUnlandedWorktreeOutsideDone(t *testing.T) {
	p := newPruneFixture(t, "Not Done", false, false)
	res := p.postPrune(t, false)
	if entry := findPruneEntry(res, p.wt); entry != nil && entry.Action != "keep" {
		t.Fatalf("entry = %+v", entry)
	}
	if _, err := os.Stat(p.wt); err != nil {
		t.Fatalf("worktree was removed: %v", err)
	}
}

func TestPruneKeepsWorktreeOfActiveSession(t *testing.T) {
	p := newPruneFixture(t, "Active", true, false)
	resp := p.e.post(fmt.Sprintf("/api/sessions/%d/start", p.sess.ID), nil)
	assertStatus(t, resp, http.StatusOK)
	assertKept(t, p, "session is ")
}

func TestReopenRecreatesWorktreeFromKeptBranch(t *testing.T) {
	for name, path := range map[string]func(p *pruneFixture) (string, int){
		"start": func(p *pruneFixture) (string, int) {
			return fmt.Sprintf("/api/sessions/%d/start", p.sess.ID), http.StatusOK
		},
		"open": func(p *pruneFixture) (string, int) {
			return fmt.Sprintf("/api/tickets/%d/session", p.ticket.ID), http.StatusCreated
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPruneFixture(t, "Reopen "+name, true, false)
			head := worktreeHead(t, p)
			if res := p.postPrune(t, false); findPruneEntry(res, p.wt) == nil {
				t.Fatalf("not pruned: %+v", res)
			}
			assertFolderOnlyRemoved(t, p, head)

			url, status := path(p)
			resp := p.e.post(url, nil)
			assertStatus(t, resp, status)
			sess := decodeJSON[db.Session](t, resp)
			if sess.WorktreePath != p.wt || sess.BranchName != p.branch {
				t.Fatalf("session = %+v", sess)
			}
			if got := worktreeHead(t, p); got != head {
				t.Fatalf("recreated head = %s, want %s", got, head)
			}
			if _, err := os.Stat(filepath.Join(p.wt, "work.txt")); err != nil {
				t.Fatalf("committed work missing: %v", err)
			}
		})
	}
}

func TestArchiveRemovesFolderAndKeepsUnlandedBranch(t *testing.T) {
	p := newPruneFixture(t, "Archive Unlanded", true, false)
	head := worktreeHead(t, p)
	resp := p.e.post(fmt.Sprintf("/api/tickets/%d/archive", p.ticket.ID), nil)
	if resp.StatusCode >= 300 {
		t.Fatalf("archive: %d %s", resp.StatusCode, readBody(t, resp))
	}
	assertFolderOnlyRemoved(t, p, head)
}
