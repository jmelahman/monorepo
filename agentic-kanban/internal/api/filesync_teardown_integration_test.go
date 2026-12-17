package api

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/session"
)

func TestFilesyncTeardownCancelsDeferredFinishAndAutoReview(t *testing.T) {
	for _, remove := range []bool{false, true} {
		name := "archive"
		if remove {
			name = "delete"
		}
		t.Run(name, func(t *testing.T) {
			store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			hookRunner := hooks.NewRunner(store)
			mgr := session.NewManager(store, hookRunner)
			root := t.TempDir()
			b := &db.Board{Name: "Ops", Slug: "ops", RepoPath: root, BaseBranch: "main"}
			if err := store.CreateBoard(t.Context(), b); err != nil {
				t.Fatal(err)
			}
			cols, err := store.ListColumns(t.Context(), b.ID)
			if err != nil {
				t.Fatal(err)
			}
			tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "One", Slug: "one"}
			if err := store.CreateTicket(t.Context(), tk); err != nil {
				t.Fatal(err)
			}
			container := "sbx-test"
			sess := &db.Session{
				TicketID: tk.ID, WorktreePath: t.TempDir(), BranchName: "kanban/ops/one",
				Status: db.SessionStatusWorking, ContainerID: &container,
			}
			if err := store.UpsertSession(t.Context(), sess); err != nil {
				t.Fatal(err)
			}
			h := &handlers{
				store:            store,
				sessions:         mgr,
				deferredFinishes: map[int64]*deferredFinish{},
				autoReviews:      map[int64]*autoReviewState{},
			}
			deferredCancelled := make(chan struct{})
			reviewCancelled := make(chan struct{})
			h.deferredFinishes[sess.ID] = &deferredFinish{cancel: func() { close(deferredCancelled) }}
			h.autoReviews[sess.ID] = &autoReviewState{active: &autoReviewRun{cancel: func() { close(reviewCancelled) }}}

			syncer := filesync.New(store, NewEventBus(), filesync.Options{
				Settle:   20 * time.Millisecond,
				Sessions: sessionLifecycle{h: h},
			})
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() {
				defer close(done)
				if err := syncer.Run(ctx); err != nil {
					t.Error(err)
				}
			}()
			t.Cleanup(func() { cancel(); <-done })

			eventually := func(what string, ok func() bool) {
				t.Helper()
				deadline := time.Now().Add(5 * time.Second)
				for !ok() {
					if time.Now().After(deadline) {
						t.Fatal("timed out waiting for " + what)
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			var fs *board.Store
			eventually("the board files", func() bool {
				var err error
				fs, err = board.Open(root)
				return err == nil
			})
			eventually("the ticket file", func() bool {
				_, err := fs.Get("one")
				return err == nil
			})

			if remove {
				if err := fs.Remove("one"); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := fs.Update("one", "agent", func(t *board.Ticket) error {
					t.Archived = true
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			eventually("the filesync teardown", func() bool {
				got, err := store.GetSessionByTicket(context.Background(), tk.ID)
				if remove {
					return errors.Is(err, db.ErrNotFound)
				}
				return err == nil && got.Status == db.SessionStatusStopped
			})
			if remove {
				if _, err := store.GetSessionByTicket(t.Context(), tk.ID); !errors.Is(err, db.ErrNotFound) {
					t.Fatalf("deleted ticket's session error = %v, want ErrNotFound", err)
				}
			} else {
				got, err := store.GetSessionByTicket(t.Context(), tk.ID)
				if err != nil {
					t.Fatal(err)
				}
				if got.Status != db.SessionStatusStopped {
					t.Fatalf("archived ticket's session status = %q, want stopped", got.Status)
				}
			}
			for _, ch := range []struct {
				name string
				ch   chan struct{}
			}{{"deferred finish", deferredCancelled}, {"auto-review", reviewCancelled}} {
				select {
				case <-ch.ch:
				case <-time.After(2 * time.Second):
					t.Fatalf("%s was not cancelled by filesync teardown (%s)", ch.name, name)
				}
			}
		})
	}
}
