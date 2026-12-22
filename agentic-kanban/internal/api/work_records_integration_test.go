package api_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
)

func ticketVerdicts(t *testing.T, e *testEnv, ticketID int64) []db.Verdict {
	t.Helper()
	uid, err := e.store.GetTicketUID(t.Context(), ticketID)
	if err != nil {
		t.Fatal(err)
	}
	vs, err := e.store.TicketVerdicts(t.Context(), uid)
	if err != nil {
		t.Fatal(err)
	}
	return vs
}

func TestDirectorVerdictDecidesWhatLands(t *testing.T) {
	f := newLandFixture(t, "Verdict")
	fs, err := board.Init(f.repo(), board.Board{
		Name: "Verdict", Columns: []string{"Backlog", "In Progress", "Done"},
		Director: &board.Director{ReviewRequiredFor: []string{"opencode"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Create(board.Ticket{Title: f.tk.Title, Column: "In Progress"}, director.Actor); err != nil {
		t.Fatal(err)
	}
	if err := f.e.store.UpdateSessionHarness(t.Context(), f.sess.ID, "opencode"); err != nil {
		t.Fatal(err)
	}
	commitFile(t, f.wt(), "work.txt", "work\n", "feat(kanban): work")
	tip := gitOut(t, f.wt(), "rev-parse", "HEAD")
	path := fmt.Sprintf("/api/boards/%d/files/%s/verdict", f.board.ID, f.tk.Slug)
	asDirector := map[string]string{api.ActorHeader: director.Actor}
	land := func(want int) {
		t.Helper()
		mustGit(t, f.repo(), "add", ".board")
		mustGit(t, f.repo(), "commit", "-q", "--allow-empty", "-m", "chore: board")
		assertStatus(t, f.postLand(t, nil, asDirector), want)
	}
	give := func(want int, body, headers map[string]string) {
		t.Helper()
		assertStatus(t, f.e.sendAs(http.MethodPost, path, body, headers), want)
	}

	approve := map[string]string{"verdict": "approve", "text": "tests pass"}
	give(http.StatusForbidden, approve, map[string]string{api.SessionIDHeader: "1"})
	give(http.StatusForbidden, approve, map[string]string{api.ActorHeader: "worker"})
	give(http.StatusBadRequest, map[string]string{"verdict": "changes", "text": "no reason"}, asDirector)
	give(http.StatusBadRequest, map[string]string{"verdict": "changes", "reason": "bug"}, asDirector)
	give(http.StatusBadRequest, map[string]string{"verdict": "maybe"}, asDirector)
	if vs := ticketVerdicts(t, f.e, f.tk.ID); len(vs) != 0 {
		t.Fatalf("refused verdicts were stored: %+v", vs)
	}

	give(http.StatusOK, approve, asDirector)
	give(http.StatusOK, map[string]string{"verdict": "changes", "reason": "missed requirement", "text": "no docs"}, asDirector)
	land(http.StatusConflict) // the later verdict on this commit counts
	give(http.StatusOK, approve, asDirector)
	land(http.StatusOK)

	vs := ticketVerdicts(t, f.e, f.tk.ID)
	if len(vs) != 3 {
		t.Fatalf("verdicts = %+v, want 3", vs)
	}
	for i, want := range []struct{ verdict, reason string }{
		{db.VerdictApproved, ""}, {db.VerdictChanges, "missed-requirement"}, {db.VerdictApproved, ""},
	} {
		if v := vs[i]; v.Verdict != want.verdict || v.Reason != want.reason || v.Commit != tip || v.Source != db.VerdictFromDirector || v.Backfilled {
			t.Errorf("verdict %d = %+v, want %+v on %s", i, v, want, tip)
		}
	}
	ft, err := fs.Get(f.tk.Slug)
	if err != nil {
		t.Fatal(err)
	}
	var notes []string
	for _, n := range ft.Notes {
		if strings.HasPrefix(n.Text, "Review:") {
			notes = append(notes, n.Text)
		}
	}
	if len(notes) != 3 || !strings.HasPrefix(notes[1], "Review: changes needed (missed requirement): no docs") {
		t.Errorf("review notes = %q", notes)
	}
}

func TestDispatchFreezesTheEstimate(t *testing.T) {
	for _, estimated := range []bool{true, false} {
		t.Run(fmt.Sprintf("estimated=%v", estimated), func(t *testing.T) {
			writeReviewerScript(t, "printf 'ctrl+p commands\\n'; exec cat >/dev/null\n")
			f := newLandFixture(t, "Estimate")
			fs, err := board.Init(f.repo(), board.Board{Name: "Estimate", Columns: []string{"Backlog"}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fs.Create(board.Ticket{Title: f.tk.Title, Column: "Backlog"}, director.Actor); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = f.e.sessions.Stop(context.Background(), f.sess.ID) })
			file := fmt.Sprintf("/api/boards/%d/files/%s", f.board.ID, f.tk.Slug)
			set := func(size string, want int) {
				t.Helper()
				assertStatus(t, f.e.post(file+"/difficulty", map[string]string{"difficulty": size, "as": "director"}), want)
			}
			dispatch := func() string {
				t.Helper()
				resp := f.e.post(fmt.Sprintf("/api/boards/%d/run", f.board.ID), map[string]string{
					"ticket": f.tk.Slug, "prompt": "go", "harness": "opencode",
				})
				if resp.StatusCode/100 != 2 {
					t.Fatalf("run = %d: %s", resp.StatusCode, readBody(t, resp))
				}
				return decodeJSON[struct {
					Warning string `json:"warning"`
				}](t, resp).Warning
			}

			set("huge", http.StatusBadRequest)
			want := []db.Estimate{{Difficulty: "L", SetBy: "director", Reestimate: true}}
			if estimated {
				set("M", http.StatusOK)
				want = append([]db.Estimate{{Difficulty: "M", SetBy: "director"}}, want...)
			}
			if w := dispatch(); (w == "") != estimated || (w != "" && !strings.Contains(w, "kanban files difficulty "+f.tk.Slug)) {
				t.Errorf("warning = %q with estimated=%v", w, estimated)
			}
			time.Sleep(1100 * time.Millisecond) // times are kept to the second
			set("L", http.StatusOK)
			if w := dispatch(); w != "" {
				t.Errorf("warning once estimated = %q", w)
			}
			if got := decodeJSON[board.Ticket](t, f.e.get(file)); got.Difficulty != "L" {
				t.Errorf("served difficulty = %q, want L", got.Difficulty)
			}
			uid, err := f.e.store.GetTicketUID(t.Context(), f.tk.ID)
			if err != nil {
				t.Fatal(err)
			}
			es, err := f.e.store.TicketEstimates(t.Context(), uid)
			if err != nil || len(es) != len(want) {
				t.Fatalf("estimates = %+v, %v; want %+v", es, err, want)
			}
			for i, e := range es {
				e.SetAt = time.Time{}
				if e != want[i] {
					t.Errorf("estimate %d = %+v, want %+v", i, e, want[i])
				}
			}
			if as, err := f.e.store.TicketAttempts(t.Context(), uid); err != nil || len(as) != 1 || as[0].Harness != "opencode" {
				t.Errorf("attempts = %+v, %v; want one opencode run for both dispatches", as, err)
			}
		})
	}
}
