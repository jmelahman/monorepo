package api_test

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

func TestAutoReviewPicksDifferentFamilyByDefault(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	argsFile := filepath.Join(a.e.dir, "reviewer-args.txt")
	cfgFile := filepath.Join(a.e.dir, "reviewer-config.txt")
	writeReviewerScript(t, `
printf '%s\n' "$@" > `+shellQuote(argsFile)+`
printf '%s' "${OPENCODE_CONFIG_CONTENT:-}" > `+shellQuote(cfgFile)+`
cat > /dev/null
printf 'LGTM\ndifferent family review\n'
`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "finished")

	waitFor(t, 5*time.Second, "auto-review notice", func() bool {
		return len(workerNotices(rec)) == 1
	})
	rawArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read reviewer args: %v", err)
	}
	args := string(rawArgs)
	if !strings.Contains(args, "--model\nopencode-go/gpt-6-luna#xhigh") {
		t.Fatalf("default auto-review ran without different-family model:\n%s", args)
	}
	rawCfg, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatalf("read reviewer config: %v", err)
	}
	if got := harness.OpencodeConfigModel(string(rawCfg)); got != "opencode-go/gpt-6-luna#xhigh" {
		t.Fatalf("OPENCODE_CONFIG_CONTENT model = %q, want opencode-go/gpt-6-luna#xhigh (raw=%s)", got, rawCfg)
	}
	note := findAutoReviewNote(autoReviewNotes(t, a), "Auto-review (round 1): LGTM")
	if !strings.Contains(note, "opencode-go/gpt-6-luna#xhigh") {
		t.Fatalf("note should record fallback reviewer model: %q", note)
	}
}

func TestAutoReviewConfiguredModelSetsReviewerConfigAndState(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	if _, err := a.fs.UpdateDirector(func(d *board.Director) {
		d.AutoReview.Model = "opencode-go/gpt-6-luna#xhigh"
	}); err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(a.e.dir, "reviewer-args.txt")
	cfgFile := filepath.Join(a.e.dir, "reviewer-config.txt")
	stateFile := filepath.Join(a.e.dir, "reviewer-state.txt")
	writeReviewerScript(t, `
printf '%s\n' "$@" > `+shellQuote(argsFile)+`
printf '%s' "${OPENCODE_CONFIG_CONTENT:-}" > `+shellQuote(cfgFile)+`
if [ -n "${XDG_STATE_HOME:-}" ] && [ -f "$XDG_STATE_HOME/opencode/model.json" ]; then
  cat "$XDG_STATE_HOME/opencode/model.json" > `+shellQuote(stateFile)+`
fi
cat > /dev/null
printf 'LGTM\nconfigured model review\n'
`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "finished")

	waitFor(t, 5*time.Second, "auto-review notice", func() bool {
		return len(workerNotices(rec)) == 1
	})
	rawArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read reviewer args: %v", err)
	}
	if !strings.Contains(string(rawArgs), "--model\nopencode-go/gpt-6-luna#xhigh") {
		t.Fatalf("reviewer args = %q, want --model opencode-go/gpt-6-luna#xhigh", rawArgs)
	}
	rawCfg, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatalf("read reviewer config: %v", err)
	}
	if got := harness.OpencodeConfigModel(string(rawCfg)); got != "opencode-go/gpt-6-luna#xhigh" {
		t.Fatalf("OPENCODE_CONFIG_CONTENT model = %q, want opencode-go/gpt-6-luna#xhigh", got)
	}
	rawState, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatalf("reviewer XDG_STATE_HOME/opencode/model.json missing: %v", err)
	}
	if !strings.Contains(string(rawState), `"gpt-6-luna"`) || !strings.Contains(string(rawState), `"xhigh"`) {
		t.Fatalf("reviewer model.json = %s, want gpt-6-luna with variant xhigh", rawState)
	}
}

func TestAutoReviewCoversAgyWorkers(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	if _, err := a.fs.UpdateDirector(func(d *board.Director) {
		d.AutoReview.For = []string{"opencode", "agy"}
		d.AutoReview.Model = "opencode-go/gpt-6-luna#xhigh"
	}); err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(a.e.dir, "reviewer-args.txt")
	writeReviewerScript(t, `
printf '%s\n' "$@" > `+shellQuote(argsFile)+`
cat > /dev/null
printf 'LGTM\nagy reviewed\n'
`)

	a.put(t, "Doing")
	sess := a.session(t, db.SessionStatusWorking)
	if err := a.e.store.UpdateSessionHarness(t.Context(), sess.ID, "agy"); err != nil {
		t.Fatal(err)
	}
	sess.Harness = "agy"
	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "finished")

	waitFor(t, 5*time.Second, "auto-review notice for agy", func() bool {
		return len(workerNotices(rec)) == 1
	})
	rawArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read reviewer args: %v", err)
	}
	if !strings.Contains(string(rawArgs), "--model\nopencode-go/gpt-6-luna#xhigh") {
		t.Fatalf("reviewer args = %q, want --model opencode-go/gpt-6-luna#xhigh", rawArgs)
	}
	if note := findAutoReviewNote(autoReviewNotes(t, a), "Auto-review (round 1): LGTM"); !strings.Contains(note, "agy reviewed") {
		t.Fatalf("note = %q, want LGTM for agy", note)
	}
}

func TestAutoReviewUsesObservedWorkerModelForFallback(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	if _, err := a.fs.UpdateDirector(func(d *board.Director) {
		d.AutoReview.Model = "opencode-go/gpt-6-luna#xhigh"
	}); err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(a.e.dir, "reviewer-args.txt")
	writeReviewerScript(t, `
printf '%s\n' "$@" > `+shellQuote(argsFile)+`
cat > /dev/null
printf 'LGTM\nfallback deepseek\n'
`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	now := time.Now().Unix()
	tid := a.tk.ID
	if err := a.e.store.UpsertWorkerTurns(t.Context(), []db.WorkerTurn{{
		SessionID:      sess.ID,
		BoardID:        a.board.ID,
		TicketID:       &tid,
		TicketSlug:     a.tk.Slug,
		TurnID:         "opencode:s1:t1",
		RequestedModel: harness.OpencodeDefaultModel,
		ObservedModel:  "opencode-go/gpt-6-luna#xhigh",
		ObservedModels: []string{"opencode-go/gpt-6-luna#xhigh"},
		Status:         "completed",
		StartedAt:      &now,
	}}); err != nil {
		t.Fatal(err)
	}
	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "finished")

	waitFor(t, 5*time.Second, "auto-review notice", func() bool {
		return len(workerNotices(rec)) == 1
	})
	rawArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read reviewer args: %v", err)
	}
	if !strings.Contains(string(rawArgs), "--model\n"+harness.OpencodeDefaultModel) {
		t.Fatalf("reviewer args = %q, want fallback --model %s", rawArgs, harness.OpencodeDefaultModel)
	}
	note := findAutoReviewNote(autoReviewNotes(t, a), "Auto-review (round 1): LGTM")
	if !strings.Contains(note, "[fallback: opencode/"+harness.OpencodeDefaultModel+"]") {
		t.Fatalf("note missing fallback tag: %q", note)
	}
}

func TestAutoReviewWarnsWhenReviewerMatchesWorkerModel(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	a := newAutoReviewBoard(t, rec)
	if _, err := a.fs.UpdateDirector(func(d *board.Director) {
		d.AutoReview.Model = harness.OpencodeDefaultModel
		d.AutoReview.FallbackReviewer = "opencode"
		d.AutoReview.FallbackModel = harness.OpencodeDefaultModel
	}); err != nil {
		t.Fatal(err)
	}
	writeReviewerScript(t, `
cat > /dev/null
printf 'LGTM\nsame model check\n'
`)

	a.put(t, "Doing")
	sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
	a.commitOn(t, sess.BranchName)
	a.activity(t, sess, "finished")

	waitFor(t, 5*time.Second, "auto-review warning notice", func() bool {
		for _, n := range rec.Notices() {
			if strings.Contains(n, "auto-review warning:") && strings.Contains(n, "same model as worker") {
				return true
			}
		}
		return false
	})
	waitFor(t, 5*time.Second, "auto-review LGTM note", func() bool {
		note := findAutoReviewNote(autoReviewNotes(t, a), "Auto-review (round 1): LGTM")
		return strings.Contains(note, "[warning: same model as worker")
	})
}

// Tearing a server down ends a review still running and waits for it, so it
// can't go on to use the closed store.
func TestAutoReviewEndsBeforeTeardownCompletes(t *testing.T) {
	dir := t.TempDir()
	pidFile, doneFile := filepath.Join(dir, "reviewer.pid"), filepath.Join(dir, "reviewer.done")
	t.Run("server", func(t *testing.T) {
		a := newAutoReviewBoard(t, &kanbantest.NoticeRecorder{})
		writeReviewerScript(t, `
cat > /dev/null
echo $$ > '`+pidFile+`.tmp' && mv '`+pidFile+`.tmp' '`+pidFile+`'
sleep 30
: > '`+doneFile+`'
`)
		a.put(t, "Doing")
		sess := useHarness(t, a, a.session(t, db.SessionStatusWorking))
		a.commitOn(t, sess.BranchName)
		a.activity(t, sess, "finished")
		waitFor(t, 5*time.Second, "reviewer to start", func() bool {
			_, err := os.Stat(pidFile)
			return err == nil
		})
	})

	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("reviewer %d outlived its server: %v", pid, err)
	}
	if _, err := os.Stat(doneFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("teardown waited the reviewer out instead of ending it: %v", err)
	}
}
