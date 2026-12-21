package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

func answerNoticeBoard(t *testing.T, rec *kanbantest.NoticeRecorder, dir *board.Director) (*testEnv, *db.Board, board.Ticket) {
	t.Helper()
	e := newEnvWith(t, kanbantest.Options{DirectorIO: rec})
	b := e.seedBoard("Answers")
	fs, err := board.Init(e.repoPath, board.Board{
		Name:     "Answers",
		Columns:  []string{"Backlog", "Doing"},
		Director: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := fs.Create(board.Ticket{Title: "Pick a colour", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Ask(tk.Slug, "Red or blue?", []string{"Red", "Blue"}, "director"); err != nil {
		t.Fatal(err)
	}
	return e, b, tk
}

func TestUserAnswerNotifiesDirectorOnce(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	e, b, tk := answerNoticeBoard(t, rec, &board.Director{Mode: board.ModeOperator})
	resp := e.post(fmt.Sprintf("/api/boards/%d/files/%s/answer", b.ID, tk.Slug), map[string]string{"text": "Red"})
	assertStatus(t, resp, http.StatusOK)

	waitFor(t, 5*time.Second, "director answer notice", func() bool { return len(rec.Notices()) == 1 })
	want := fmt.Sprintf(`[kanban] answer on %s: "Red" (question: Red or blue?)`, tk.Slug)
	if got := rec.Notices()[0]; got != want {
		t.Fatalf("answer notice = %q, want %q", got, want)
	}
	time.Sleep(150 * time.Millisecond)
	if got := len(rec.Notices()); got != 1 {
		t.Fatalf("answer produced %d notices, want 1", got)
	}
}

func TestDirectorAnswerDoesNotNotify(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	e, b, tk := answerNoticeBoard(t, rec, &board.Director{Mode: board.ModeOperator})
	base := fmt.Sprintf("/api/boards/%d/files/%s", b.ID, tk.Slug)

	// The director CLI identifies itself with the actor header.
	resp := e.sendAs("POST", base+"/answer", map[string]any{"text": "Red"},
		map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusOK)

	// An explicit body actor is honoured too.
	resp = e.post(base+"/ask", map[string]any{"text": "Blue or green?", "as": "director"})
	assertStatus(t, resp, http.StatusOK)
	resp = e.post(base+"/answer", map[string]any{"text": "Blue", "as": "director"})
	assertStatus(t, resp, http.StatusOK)

	time.Sleep(150 * time.Millisecond)
	if got := rec.Notices(); len(got) != 0 {
		t.Fatalf("director-recorded answers notified: %q", got)
	}
}

func TestAnswerDoesNotNotifyWhenDirectorNotifyOff(t *testing.T) {
	off := false
	rec := &kanbantest.NoticeRecorder{}
	e, b, tk := answerNoticeBoard(t, rec, &board.Director{Mode: board.ModeOperator, Notify: &off})
	resp := e.post(fmt.Sprintf("/api/boards/%d/files/%s/answer", b.ID, tk.Slug), map[string]string{"text": "Red"})
	assertStatus(t, resp, http.StatusOK)

	time.Sleep(150 * time.Millisecond)
	if got := rec.Notices(); len(got) != 0 {
		t.Fatalf("answer notified with director.notify off: %q", got)
	}
}

func TestProjectBoardAnswerRoutesToRootDirector(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	e := newEnvWith(t, kanbantest.Options{DirectorIO: rec})
	root := e.seedBoard("Root")
	if _, err := board.Init(e.repoPath, board.Board{
		Name:     "Root",
		Columns:  []string{"Backlog", "Doing"},
		Director: &board.Director{Mode: board.ModeOperator},
	}); err != nil {
		t.Fatal(err)
	}
	subRoot := filepath.Join(e.repoPath, "sub")
	if err := os.MkdirAll(subRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	subFS, err := board.Init(subRoot, board.Board{
		Name:    "Sub",
		Columns: []string{"Backlog", "Doing"},
	})
	if err != nil {
		t.Fatal(err)
	}
	sub := &db.Board{
		Name:         "Sub",
		Slug:         "sub",
		RepoPath:     e.repoPath,
		ProjectDir:   "sub",
		WorktreeRoot: filepath.Join(e.dir, "worktrees", "sub"),
		BaseBranch:   "main",
	}
	if err := e.store.CreateBoard(t.Context(), sub); err != nil {
		t.Fatal(err)
	}
	tk, err := subFS.Create(board.Ticket{Title: "Sub task", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := subFS.Ask(tk.Slug, "Proceed?", nil, "director"); err != nil {
		t.Fatal(err)
	}

	resp := e.post(fmt.Sprintf("/api/boards/%d/files/%s/answer", sub.ID, tk.Slug), map[string]string{"text": "yes"})
	assertStatus(t, resp, http.StatusOK)

	waitFor(t, 5*time.Second, "root director answer notice", func() bool {
		return len(rec.SentTo(-root.ID)) == 1
	})
	want := fmt.Sprintf(`[kanban] answer on %s: "yes" (question: Proceed?)`, tk.Slug)
	if got := rec.SentTo(-root.ID)[0]; got != want {
		t.Fatalf("root answer notice = %q, want %q", got, want)
	}
	if got := rec.SentTo(-sub.ID); len(got) != 0 {
		t.Fatalf("subproject director received answer notice: %q", got)
	}
}

// The answer response says whether a director will be told, so a client can
// report an answer that was saved but not delivered.
func TestAnswerResponseReportsDirectorDelivery(t *testing.T) {
	off := false
	for name, tc := range map[string]struct {
		notify *bool
		want   bool
	}{
		"delivered":  {want: true},
		"notify off": {notify: &off, want: false},
	} {
		t.Run(name, func(t *testing.T) {
			rec := &kanbantest.NoticeRecorder{}
			e, b, tk := answerNoticeBoard(t, rec, &board.Director{Mode: board.ModeOperator, Notify: tc.notify})
			resp := e.post(fmt.Sprintf("/api/boards/%d/files/%s/answer", b.ID, tk.Slug), map[string]string{"text": "Red"})
			assertStatus(t, resp, http.StatusOK)
			var out struct {
				DirectorNotified *bool `json:"director_notified"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
				t.Fatal(err)
			}
			if out.DirectorNotified == nil || *out.DirectorNotified != tc.want {
				t.Fatalf("director_notified = %v, want %v", out.DirectorNotified, tc.want)
			}
		})
	}
}
