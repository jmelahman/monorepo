package api_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

// autoBoard is a board kept in .board/ files as well as the database, with
// the default columns, and one ticket on it in both places.
type autoBoard struct {
	e     *testEnv
	board *db.Board
	fs    *board.Store
	tk    *db.Ticket
	cols  map[string]int64
}

func newAutoBoard(t *testing.T, autoColumns *bool) *autoBoard {
	t.Helper()
	e := newEnv(t)
	b := e.seedBoard("Auto")
	dbCols, err := e.store.ListColumns(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	a := &autoBoard{e: e, board: b, cols: map[string]int64{}}
	names := make([]string, 0, len(dbCols))
	for _, c := range dbCols {
		a.cols[c.Name] = c.ID
		names = append(names, c.Name)
	}
	if a.fs, err = board.Init(e.repoPath, board.Board{Name: "Auto", Columns: names, AutoColumns: autoColumns}); err != nil {
		t.Fatal(err)
	}
	a.tk = e.seedTicket(b, "Feature")
	if _, err := a.fs.Create(board.Ticket{Title: "Feature", Column: names[0]}, "test"); err != nil {
		t.Fatal(err)
	}
	return a
}

// put moves the ticket to column in both places, as the test.
func (a *autoBoard) put(t *testing.T, column string) {
	t.Helper()
	if err := a.e.store.MoveTicket(t.Context(), a.tk.ID, a.cols[column], 1); err != nil {
		t.Fatal(err)
	}
	if _, err := a.fs.Move(a.tk.Slug, column, "", "test"); err != nil {
		t.Fatal(err)
	}
}

// want checks the ticket is in column in the database and its file.
func (a *autoBoard) want(t *testing.T, column string) {
	t.Helper()
	got, err := a.e.store.GetTicket(t.Context(), a.tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ColumnID != a.cols[column] {
		t.Errorf("database column = %d, want %s (%d)", got.ColumnID, column, a.cols[column])
	}
	ft, err := a.fs.Get(a.tk.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if ft.Column != column {
		t.Errorf("file column = %q, want %q", ft.Column, column)
	}
}

// session gives the ticket a session row in status, on a branch made from
// main.
func (a *autoBoard) session(t *testing.T, status string) *db.Session {
	t.Helper()
	sess := a.e.seedSession(a.tk)
	mustGit(t, a.e.repoPath, "branch", sess.BranchName, "main")
	sess.Status = status
	if err := a.e.store.UpsertSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	return sess
}

func (a *autoBoard) activity(t *testing.T, sess *db.Session, state string) {
	t.Helper()
	assertStatus(t, a.e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{"state": state}), http.StatusNoContent)
}

// commitOn adds a commit to branch, ahead of main.
func (a *autoBoard) commitOn(t *testing.T, branch string) {
	t.Helper()
	wt := filepath.Join(a.e.dir, "commit-wt")
	mustGit(t, a.e.repoPath, "worktree", "add", "-q", wt, branch)
	if err := os.WriteFile(filepath.Join(wt, "work.txt"), []byte("done\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, wt, "add", "work.txt")
	mustGit(t, wt, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "-m", "work")
	mustGit(t, a.e.repoPath, "worktree", "remove", "--force", wt)
}

func TestAutoColumnsDoingWhenWorkerStarts(t *testing.T) {
	a := newAutoBoard(t, nil)
	a.put(t, "Ready")
	sess := a.session(t, db.SessionStatusIdle)

	a.activity(t, sess, "working")
	a.want(t, "Doing")
	ft, _ := a.fs.Get(a.tk.Slug)
	last := ft.History[len(ft.History)-1]
	if last.Kind != board.EventMoved || last.From != "Ready" || last.To != "Doing" || last.Actor != filesync.Actor {
		t.Errorf("last history event = %+v, want a move Ready → Doing by %s", last, filesync.Actor)
	}
}

func TestAutoColumnsDoingWhenSessionStarts(t *testing.T) {
	a := newAutoBoard(t, nil)
	a.put(t, "Ready")
	resp := a.e.post(fmt.Sprintf("/api/tickets/%d/session", a.tk.ID), nil)
	assertStatus(t, resp, http.StatusCreated)
	sess := decodeJSON[db.Session](t, resp)
	// Making a session (as opening a ticket does) is not starting work.
	a.want(t, "Ready")

	resp = a.e.post(fmt.Sprintf("/api/sessions/%d/start", sess.ID), nil)
	assertStatus(t, resp, http.StatusOK)
	t.Cleanup(func() { _ = a.e.sessions.Stop(context.Background(), sess.ID) })
	a.want(t, "Doing")
}

func TestAutoColumnsReviewStaysOnStart(t *testing.T) {
	a := newAutoBoard(t, nil)
	a.put(t, "Review")
	sess := a.session(t, db.SessionStatusIdle)
	a.activity(t, sess, "working")
	a.want(t, "Review")

	a.put(t, "Done")
	a.activity(t, sess, "finished")
	a.activity(t, sess, "working")
	a.want(t, "Done")
}

func TestAutoColumnsReviewWhenWorkerFinishesWithCommits(t *testing.T) {
	a := newAutoBoard(t, nil)
	a.put(t, "Doing")
	sess := a.session(t, db.SessionStatusWorking)

	// No commits ahead of main: the worker hasn't produced anything to review.
	a.activity(t, sess, "finished")
	a.want(t, "Doing")

	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "working")
	a.activity(t, sess, "finished")
	a.want(t, "Review")
	ft, _ := a.fs.Get(a.tk.Slug)
	if last := ft.History[len(ft.History)-1]; last.From != "Doing" || last.To != "Review" || last.Actor != filesync.Actor {
		t.Errorf("last history event = %+v, want a move Doing → Review by %s", last, filesync.Actor)
	}

	// A repeated finished report, without a turn in between, moves nothing.
	a.put(t, "Doing")
	a.activity(t, sess, "finished")
	a.want(t, "Doing")
}

// Done stays put even when it sits left of Doing in the column order.
func TestAutoColumnsDoneLeftOfDoingStaysDone(t *testing.T) {
	a := newAutoBoard(t, nil)
	names := []string{"Backlog", "Review", "Done", "Doing", "Ready"}
	if err := a.e.store.ReorderColumns(t.Context(), a.board.ID, names); err != nil {
		t.Fatal(err)
	}
	if _, err := a.fs.UpdateBoard(func(b *board.Board) error {
		b.Columns = names
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	a.put(t, "Done")
	sess := a.session(t, db.SessionStatusIdle)
	a.activity(t, sess, "working")
	a.want(t, "Done")

	// Review left of Doing still only moves to Doing on run.
	a.put(t, "Review")
	a.activity(t, sess, "working")
	a.want(t, "Review")
}

func TestAutoColumnsOptOut(t *testing.T) {
	off := false
	a := newAutoBoard(t, &off)
	a.put(t, "Ready")
	sess := a.session(t, db.SessionStatusIdle)
	a.activity(t, sess, "working")
	a.want(t, "Ready")

	a.put(t, "Doing")
	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "finished")
	a.want(t, "Doing")
}

func TestAutoColumnsBoardWithoutDoingIsANoOp(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Plain")
	for _, name := range []string{"Ready", "Doing", "Review"} {
		c, err := e.store.FindColumnByName(t.Context(), b.ID, name)
		if err != nil {
			t.Fatal(err)
		}
		backlog, err := e.store.FindColumnByName(t.Context(), b.ID, "Backlog")
		if err != nil {
			t.Fatal(err)
		}
		if err := e.store.DeleteColumn(t.Context(), c.ID, backlog.ID); err != nil {
			t.Fatal(err)
		}
	}
	tk := e.seedTicket(b, "Lonely")
	sess := e.seedSession(tk)
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{"state": "working"}), http.StatusNoContent)
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/activity", sess.ID), map[string]string{"state": "finished"}), http.StatusNoContent)
	got, err := e.store.GetTicket(t.Context(), tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ColumnID != tk.ColumnID {
		t.Errorf("ticket moved to column %d on a board without Doing", got.ColumnID)
	}
}

// A director sending a reviewed ticket back to work brings it to Doing;
// a Done ticket stays done.
func TestAutoColumnsRunSendsReviewBackToDoing(t *testing.T) {
	// The run endpoint launches the worker harness; use a recording agent
	// instead of whatever CLI is installed on the host.
	kanbantest.RecordAgentArgv(t, "claude")
	a := newAutoBoard(t, nil)
	run := fmt.Sprintf("/api/boards/%d/run", a.board.ID)
	stop := func() {
		if sess, err := a.e.store.GetSessionByTicket(context.Background(), a.tk.ID); err == nil {
			_ = a.e.sessions.Stop(context.Background(), sess.ID)
		}
	}
	t.Cleanup(stop)

	a.put(t, "Review")
	assertStatus(t, a.e.post(run, map[string]string{"ticket": a.tk.Slug, "prompt": "go"}), http.StatusOK)
	a.want(t, "Doing")

	stop()
	a.put(t, "Done")
	assertStatus(t, a.e.post(run, map[string]string{"ticket": a.tk.Slug, "prompt": "go"}), http.StatusOK)
	a.want(t, "Done")
}
