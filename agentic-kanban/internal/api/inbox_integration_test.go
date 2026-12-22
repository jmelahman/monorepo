package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

// askedBoard makes a board on dir with one open question on a ticket titled
// "Same title", so every board's ticket has the same slug.
func askedBoard(t *testing.T, b *db.Board, dir, question string) board.Ticket {
	t.Helper()
	fs, err := board.Init(dir, board.Board{Name: b.Name, Columns: []string{"Backlog", "Doing"}})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := fs.Create(board.Ticket{Title: "Same title", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Ask(tk.Slug, question, []string{"yes", "no"}, "director"); err != nil {
		t.Fatal(err)
	}
	return tk
}

func (e *testEnv) inbox() []api.InboxItem {
	e.t.Helper()
	resp := e.get("/api/inbox")
	assertStatus(e.t, resp, http.StatusOK)
	var out []api.InboxItem
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestInboxListsEveryBoardAndAnswersReachTheRightOne(t *testing.T) {
	e := newEnv(t)

	// A repo root board, a project board inside it, a second repo's board and
	// a board whose repo is gone.
	root := e.seedBoard("Root")
	subDir := filepath.Join(e.repoPath, "sub")
	otherDir := t.TempDir()
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	newBoard := func(name, repo, project string) *db.Board {
		b := &db.Board{
			Name: name, Slug: name, RepoPath: repo, ProjectDir: project,
			WorktreeRoot: filepath.Join(e.dir, "worktrees", name), BaseBranch: "main",
		}
		if err := e.store.CreateBoard(t.Context(), b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	sub := newBoard("sub", e.repoPath, "sub")
	other := newBoard("other", otherDir, "")
	newBoard("gone", filepath.Join(e.dir, "no-such-repo"), "")

	slug := askedBoard(t, root, e.repoPath, "Root?").Slug
	askedBoard(t, sub, subDir, "Sub?")
	askedBoard(t, other, otherDir, "Other?")

	questions := func() map[int64]string {
		out := map[int64]string{}
		for _, q := range e.inbox() {
			if q.Slug != slug {
				t.Fatalf("slug = %q, want %q", q.Slug, slug)
			}
			out[q.BoardID] = q.Question
		}
		return out
	}
	want := map[int64]string{root.ID: "Root?", sub.ID: "Sub?", other.ID: "Other?"}
	if got := questions(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("inbox = %v, want %v", got, want)
	}

	for _, b := range []*db.Board{other, root} {
		resp := e.post(fmt.Sprintf("/api/boards/%d/files/%s/answer", b.ID, slug), map[string]string{"text": "yes"})
		assertStatus(t, resp, http.StatusOK)
		delete(want, b.ID)
		if got := questions(); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("inbox after answering %s = %v, want %v", b.Name, got, want)
		}
	}
}

func TestInboxLabelsDistinguishSameNamedProjects(t *testing.T) {
	e := newEnv(t)
	base := t.TempDir()
	workAPI := filepath.Join(base, "work", "api")
	homeAPI := filepath.Join(base, "home", "api")
	unique := filepath.Join(base, "tools", "unique")
	for _, dir := range []string{workAPI, homeAPI, unique} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	newBoard := func(name, slug, repo string) *db.Board {
		b := &db.Board{
			Name: name, Slug: slug, RepoPath: repo,
			WorktreeRoot: filepath.Join(e.dir, "worktrees", slug), BaseBranch: "main",
		}
		if err := e.store.CreateBoard(t.Context(), b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	work := newBoard("api", "api-work", workAPI)
	home := newBoard("api", "api-home", homeAPI)
	other := newBoard("unique", "unique", unique)
	askedBoard(t, work, workAPI, "Work?")
	askedBoard(t, home, homeAPI, "Home?")
	askedBoard(t, other, unique, "Unique?")

	want := map[int64]string{work.ID: "work/api", home.ID: "home/api", other.ID: "unique"}
	got := map[int64]string{}
	for _, q := range e.inbox() {
		got[q.BoardID] = q.ProjectLabel
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("inbox labels = %v, want %v", got, want)
	}

	resp := e.get(fmt.Sprintf("/api/boards/%d/inbox", work.ID))
	assertStatus(t, resp, http.StatusOK)
	var one []api.InboxItem
	if err := json.NewDecoder(resp.Body).Decode(&one); err != nil {
		t.Fatal(err)
	}
	if len(one) != 1 || one[0].ProjectLabel != "work/api" {
		t.Fatalf("board inbox = %+v, want label %q", one, "work/api")
	}
}
