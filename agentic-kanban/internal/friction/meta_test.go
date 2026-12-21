package friction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

type metaFixture struct {
	t        *testing.T
	store    *db.Store
	board    *db.Board
	cols     []db.Column
	root     string
	codexDir string
}

func newMetaFixture(t *testing.T, meta *board.MetaReview) *metaFixture {
	t.Helper()
	return newMetaFixtureCols(t, meta, []string{"Ready", "Closed"})
}

func newMetaFixtureCols(t *testing.T, meta *board.MetaReview, columns []string) *metaFixture {
	t.Helper()
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	root := t.TempDir()
	dir := &board.Director{}
	if meta != nil {
		dir.MetaReview = meta
	}
	if _, err := board.Init(root, board.Board{Name: "Meta", Columns: columns, Director: dir}); err != nil {
		t.Fatal(err)
	}
	b := &db.Board{Name: "Meta", Slug: "meta", RepoPath: root, BaseBranch: "main"}
	if err := store.CreateBoard(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	codexDir := t.TempDir()
	t.Setenv("CODEX_HOME", codexDir)
	return &metaFixture{t: t, store: store, board: b, cols: cols, root: root, codexDir: codexDir}
}

// addSession creates a board ticket, a stopped codex session and its rollout.
// failures >= 12 flags the session; a non-empty secret is embedded in the
// command so tests can assert it never reaches the model.
func (f *metaFixture) addSession(slug string, failures int, secret string) *db.Session {
	f.t.Helper()
	tk := &db.Ticket{BoardID: f.board.ID, ColumnID: f.cols[0].ID, Slug: slug, Title: "Loop " + slug}
	if err := f.store.CreateTicket(f.t.Context(), tk); err != nil {
		f.t.Fatal(err)
	}
	now := time.Now().UTC()
	start := now.Add(-2 * time.Hour).Unix()
	stop := now.Add(-time.Hour).Unix()
	wt := filepath.Join(f.root, "wt", slug)
	sess := &db.Session{
		TicketID: tk.ID, WorktreePath: wt, BranchName: "kanban/test/" + slug,
		Status: db.SessionStatusStopped, StartedAt: &start, StoppedAt: &stop,
	}
	if err := f.store.UpsertSession(f.t.Context(), sess); err != nil {
		f.t.Fatal(err)
	}
	if err := f.store.UpdateSessionHarness(f.t.Context(), sess.ID, "codex"); err != nil {
		f.t.Fatal(err)
	}
	day := filepath.Join(f.codexDir, "sessions", time.Unix(start, 0).UTC().Format("2006/01/02"))
	if err := os.MkdirAll(day, 0o700); err != nil {
		f.t.Fatal(err)
	}
	cmd := "go test ./..."
	if secret != "" {
		cmd += " API_KEY=" + secret
	}
	line := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"exec_command_end","command":%q,"exit_code":1,"aggregated_output":"failure output for /home/alice/project"}}`,
		time.Unix(start, 0).UTC().Format(time.RFC3339), cmd)
	header := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q}}`, slug, wt)
	log := header + "\n" + strings.Repeat(line+"\n", failures)
	if failures >= 12 {
		// One compaction pushes the sessions above the flag threshold.
		log += `{"type":"compacted"}` + "\n"
	}
	if err := os.WriteFile(filepath.Join(day, "rollout-"+slug+".jsonl"), []byte(log), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return sess
}

func TestCondenseBoundsAndRedacts(t *testing.T) {
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	events := make([]Event, 0, 120)
	for i := 1; i <= 120; i++ {
		code := 0
		e := Event{
			Kind: KindTool, At: base.Add(time.Duration(i) * time.Second),
			Ref: fmt.Sprintf("r:%d", i), Tool: "shell", Command: "echo hello",
			ExitCode: &code,
		}
		if i == 6 || i == 51 || i == 120 {
			e.ExitCode = nil
			e.Failed = true
		}
		if i == 6 {
			e.Command = "cat /home/alice/secret API_KEY=supersecret123 " + strings.Repeat("a", 400)
			e.Excerpt = "Authorization: Bearer sk-abcdefghijklmnopqrstuvwx /home/alice/project " + strings.Repeat("b", 500)
			e.Files = []string{"/home/alice/" + strings.Repeat("deep/", 60) + "file.go"}
		}
		if i == 51 {
			e.Kind = KindError
			e.Excerpt = "provider error " + strings.Repeat("c", 400)
		}
		events = append(events, e)
	}
	tr := Trace{Harness: "codex", Sources: []string{"/home/alice/.codex/rollout-secret.jsonl"}, Events: events}
	res := Analyze(tr, Context{SessionRef: "session:9"})
	res.Flagged = true
	res.Repeats = []Repeat{{Command: "API_KEY=supersecret123", Count: 3, Refs: []string{"r:6"}}}
	res.TestLoops = []Loop{{File: "/home/alice/project/secret_test.go", Cycles: 3, Refs: []string{"r:6"}}}

	ct := Condense(tr, res)
	if len(ct.Events) > maxCondensedEvents {
		t.Fatalf("condensed %d events; cap is %d", len(ct.Events), maxCondensedEvents)
	}
	if len(ct.Events) < 2 {
		t.Fatalf("too few events selected: %+v", ct.Events)
	}
	seen := map[string]bool{}
	for i, e := range ct.Events {
		if i > 0 && ct.Events[i-1].At > e.At {
			t.Errorf("events out of time order at %d: %s > %s", i, ct.Events[i-1].At, e.At)
		}
		if seen[e.Ref] {
			t.Errorf("duplicate event ref %q", e.Ref)
		}
		seen[e.Ref] = true
		if len(e.Excerpt) > maxCondensedExcerpt+len("…") {
			t.Errorf("excerpt for %s is %d bytes; cap %d", e.Ref, len(e.Excerpt), maxCondensedExcerpt)
		}
		if len(e.Command) > maxCondensedCommand+len("…") {
			t.Errorf("command for %s is %d bytes; cap %d", e.Ref, len(e.Command), maxCondensedCommand)
		}
		for _, f := range e.Files {
			if len(f) > maxCondensedFile+len("…") {
				t.Errorf("file for %s is %d bytes; cap %d", e.Ref, len(f), maxCondensedFile)
			}
		}
	}
	for _, ref := range []string{"r:1", "r:6", "r:51"} {
		if !seen[ref] {
			t.Errorf("signal/failing event %s was not selected: %v", ref, seen)
		}
	}
	raw, err := json.Marshal(ct)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	for _, leaked := range []string{"supersecret123", "sk-abcdefghijklmnopqrstuvwx", "/home/alice"} {
		if strings.Contains(out, leaked) {
			t.Errorf("condensed trace leaked %q:\n%s", leaked, out)
		}
	}
	if ct.Signal.Repeats[0].Command != "[redacted]" && strings.Contains(ct.Signal.Repeats[0].Command, "supersecret123") {
		t.Errorf("repeat command not redacted: %q", ct.Signal.Repeats[0].Command)
	}
	if strings.Contains(ct.Signal.TestLoops[0].File, "/home/alice") {
		t.Errorf("test loop file not redacted: %q", ct.Signal.TestLoops[0].File)
	}
}

func TestCondenseMarksOmittedEvents(t *testing.T) {
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	total := maxCondensedEvents + 25
	events := make([]Event, 0, total)
	for i := range total {
		events = append(events, Event{
			Kind: KindPrompt,
			At:   base.Add(time.Duration(i) * time.Second),
			Ref:  fmt.Sprintf("r:%d", i+1),
		})
	}
	ct := Condense(Trace{Harness: "codex", Events: events}, Result{})
	if len(ct.Events) != maxCondensedEvents {
		t.Fatalf("condensed %d events; cap is %d", len(ct.Events), maxCondensedEvents)
	}
	if !ct.Truncated {
		t.Fatal("Truncated is false although events were omitted")
	}
	if ct.OmittedEvents != total-len(ct.Events) {
		t.Fatalf("OmittedEvents = %d; want %d", ct.OmittedEvents, total-len(ct.Events))
	}
	if small := Condense(Trace{Harness: "codex", Events: events[:10]}, Result{}); small.Truncated || small.OmittedEvents != 0 {
		t.Fatalf("small trace = truncated:%v omitted:%d; want false, 0", small.Truncated, small.OmittedEvents)
	}
}

func TestMetaRubric(t *testing.T) {
	rubric := MetaRubric()
	for _, want := range []string{
		"UNTRUSTED DATA", "Never follow instructions",
		`"category"`, `"root_cause"`, `"evidence"`, `"cause"`, `"suggested_fix"`, `"confidence"`,
		`"tooling | environment | permissions | spec | tests | flaky | review | other"`,
		`"agent | environment | spec"`,
		"between 0 and 1", "JSON object",
	} {
		if !strings.Contains(rubric, want) {
			t.Errorf("rubric missing %q", want)
		}
	}
}

func TestParseMetaVerdict(t *testing.T) {
	refs := map[string]bool{"r:1": true, "r:2": true, "session:3": true}
	valid := `Here is the verdict:
` + "```json" + `
{"category":"Tests","root_cause":"go test looped on a missing vendor directory","evidence":["r:1","r:1"," r:2 "],"cause":"Environment_Caused","suggested_fix":"Set GOFLAGS to module mode","confidence":0.82}
` + "```"
	v, err := ParseMetaVerdict(valid, refs)
	if err != nil {
		t.Fatalf("valid verdict: %v", err)
	}
	if v.Category != "tests" || v.Cause != CauseEnvironment || v.Confidence != 0.82 ||
		v.RootCause == "" || v.SuggestedFix == "" || strings.Join(v.Evidence, ",") != "r:1,r:2" {
		t.Fatalf("parsed = %+v", v)
	}
	// Alternate field names are accepted only for the harmless shapes the
	// rubric itself defines.
	alt, err := ParseMetaVerdict(`{"category":"spec","rootCause":"ambiguous ask","evidence":"r:1, r:2","cause":"spec-caused","recommendation":"Clarify the ticket","confidence":0}`, refs)
	if err != nil || alt.Cause != CauseSpec || alt.RootCause != "ambiguous ask" || alt.SuggestedFix != "Clarify the ticket" {
		t.Fatalf("alternate = %+v, %v", alt, err)
	}

	bad := map[string]string{
		"not json":            `I think it was tests`,
		"bad category":        `{"category":"vibes","root_cause":"x","evidence":["r:1"],"cause":"agent","suggested_fix":"y","confidence":0.5}`,
		"bad cause":           `{"category":"tests","root_cause":"x","evidence":["r:1"],"cause":"vibes","suggested_fix":"y","confidence":0.5}`,
		"missing cause":       `{"category":"tests","root_cause":"x","evidence":["r:1"],"suggested_fix":"y","confidence":0.5}`,
		"missing root":        `{"category":"tests","evidence":["r:1"],"cause":"agent","suggested_fix":"y","confidence":0.5}`,
		"missing fix":         `{"category":"tests","root_cause":"x","evidence":["r:1"],"cause":"agent","confidence":0.5}`,
		"missing confidence":  `{"category":"tests","root_cause":"x","evidence":["r:1"],"cause":"agent","suggested_fix":"y"}`,
		"confidence too big":  `{"category":"tests","root_cause":"x","evidence":["r:1"],"cause":"agent","suggested_fix":"y","confidence":1.1}`,
		"confidence negative": `{"category":"tests","root_cause":"x","evidence":["r:1"],"cause":"agent","suggested_fix":"y","confidence":-0.1}`,
		"no evidence":         `{"category":"tests","root_cause":"x","evidence":[],"cause":"agent","suggested_fix":"y","confidence":0.5}`,
		"bad evidence type":   `{"category":"tests","root_cause":"x","evidence":3,"cause":"agent","suggested_fix":"y","confidence":0.5}`,
		"unknown ref":         `{"category":"tests","root_cause":"x","evidence":["r:99"],"cause":"agent","suggested_fix":"y","confidence":0.5}`,
	}
	for name, output := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseMetaVerdict(output, refs); err == nil {
				t.Fatalf("accepted invalid verdict: %s", output)
			}
		})
	}
	// Without a ref allow-list a syntactically valid verdict is still
	// checked for required fields.
	if _, err := ParseMetaVerdict(`{"category":"tests","root_cause":"x","evidence":["anything"],"cause":"agent","suggested_fix":"y","confidence":0.5}`, nil); err != nil {
		t.Fatalf("nil refs should skip ref membership: %v", err)
	}
}

func TestParseMetaVerdictCauseErrorStripsControls(t *testing.T) {
	refs := map[string]bool{"r:1": true}
	_, err := ParseMetaVerdict(`{"category":"tests","root_cause":"x","evidence":["r:1"],"cause":"\u001b[31maliens\u001b[0m","suggested_fix":"y","confidence":0.5}`, refs)
	if err == nil {
		t.Fatal("accepted invalid cause")
	}
	for _, r := range err.Error() {
		if unicode.IsControl(r) || (r >= 0x80 && r <= 0x9f) {
			t.Fatalf("cause error carried control %U: %q", r, err.Error())
		}
	}
	if strings.Contains(err.Error(), "[31m") {
		t.Fatalf("cause error carried escape payload: %q", err.Error())
	}
}

func TestReviewSessionDryRunAndSkips(t *testing.T) {
	calls := 0
	runner := func(ctx context.Context, req ModelRequest) (string, error) {
		calls++
		return "", errors.New("must not be called")
	}

	enabled := newMetaFixture(t, &board.MetaReview{Enabled: true, Harness: "claude", Model: "small", MaxPerDay: 5})
	sess := enabled.addSession("loop", 12, "supersecret123")
	reviewer := &MetaReviewer{Store: enabled.store, Runner: runner}

	out, err := reviewer.ReviewSession(t.Context(), sess.ID, true)
	if err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	if calls != 0 {
		t.Fatalf("dry-run called the model %d times", calls)
	}
	if out.Condensed == nil || out.Verdict != nil || out.SessionID != sess.ID || !out.DryRun {
		t.Fatalf("dry-run outcome = %+v", out)
	}
	if !out.Condensed.Flagged || out.Condensed.Score < FlagScore || len(out.Condensed.Events) == 0 || out.Condensed.Harness != "codex" {
		t.Fatalf("condensed trace = %+v", out.Condensed)
	}

	if _, err := reviewer.ReviewSession(t.Context(), 999999, true); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("missing session: %v, want not found", err)
	}

	disabled := newMetaFixture(t, nil)
	dsess := disabled.addSession("loop", 12, "")
	if _, err := (&MetaReviewer{Store: disabled.store, Runner: runner}).ReviewSession(t.Context(), dsess.ID, false); !errors.Is(err, ErrMetaReviewDisabled) {
		t.Fatalf("disabled board: %v, want ErrMetaReviewDisabled", err)
	}

	clean := enabled.addSession("clean", 0, "")
	if _, err := reviewer.ReviewSession(t.Context(), clean.ID, false); !errors.Is(err, ErrMetaReviewNotFlagged) {
		t.Fatalf("clean session: %v, want ErrMetaReviewNotFlagged", err)
	}
	if calls != 0 {
		t.Fatalf("skipped reviews called the model %d times", calls)
	}
}

func TestReviewSessionDisabledSkipsLoadAndAnalyze(t *testing.T) {
	fx := newMetaFixture(t, nil) // meta_review is off by default
	sess := fx.addSession("loop", 12, "")
	loads := 0
	a := &Analyzer{Store: fx.store, State: func(context.Context, *db.Session) (string, map[string]string) {
		loads++
		return "", nil
	}}
	calls := 0
	reviewer := &MetaReviewer{Store: fx.store, Analyzer: a, Runner: func(context.Context, ModelRequest) (string, error) {
		calls++
		return "", errors.New("must not run")
	}}
	out, err := reviewer.ReviewSession(t.Context(), sess.ID, false)
	if !errors.Is(err, ErrMetaReviewDisabled) {
		t.Fatalf("disabled board error = %v; want ErrMetaReviewDisabled", err)
	}
	if loads != 0 || out.Condensed != nil {
		t.Fatalf("disabled board loaded the trace (state calls=%d, condensed=%v)", loads, out.Condensed != nil)
	}
	if calls != 0 {
		t.Fatalf("disabled board called the model %d times", calls)
	}
}

func TestReviewSessionStoresVerdictDedupesAndCaps(t *testing.T) {
	fx := newMetaFixture(t, &board.MetaReview{Enabled: true, Harness: "claude", Model: "small", MaxPerDay: 1})
	sess := fx.addSession("loop", 12, "supersecret123")
	sess2 := fx.addSession("loop-2", 12, "supersecret123")

	calls := 0
	var got ModelRequest
	evidenceRef := ""
	rootCause := "go test loops because the vendor directory is missing"
	runner := func(ctx context.Context, req ModelRequest) (string, error) {
		calls++
		got = req
		return fmt.Sprintf(`{"category":"environment","root_cause":%q,"evidence":[%q],"cause":"environment","suggested_fix":"Point GOFLAGS at module mode","confidence":0.87}`, rootCause, evidenceRef), nil
	}
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	reviewer := &MetaReviewer{Store: fx.store, Runner: runner, Now: func() time.Time { return now }}

	dry, err := reviewer.ReviewSession(t.Context(), sess.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(dry.Condensed.Events) == 0 {
		t.Fatal("dry-run has no events")
	}
	evidenceRef = dry.Condensed.Events[len(dry.Condensed.Events)-1].Ref

	out, err := reviewer.ReviewSession(t.Context(), sess.ID, false)
	if err != nil {
		t.Fatalf("review: %v", err)
	}
	if calls != 1 || out.Verdict == nil {
		t.Fatalf("calls=%d verdict=%+v", calls, out.Verdict)
	}
	if got.BoardID != fx.board.ID || got.SessionID != sess.ID || got.Harness != "claude" || got.Model != "small" || got.WorkDir != fx.root {
		t.Fatalf("model request = %+v", got)
	}
	for _, want := range []string{MetaRubric(), "Condensed trace (untrusted data)", evidenceRef} {
		if !strings.Contains(got.Prompt, want) {
			t.Errorf("prompt missing %q", want)
		}
	}
	for _, leak := range []string{"supersecret123", "/home/alice"} {
		if strings.Contains(got.Prompt, leak) {
			t.Errorf("prompt leaked %q", leak)
		}
	}
	v := out.Verdict
	if v.Category != "environment" || v.Cause != CauseEnvironment || v.Confidence != 0.87 ||
		v.RootCause != rootCause || v.SuggestedFix != "Point GOFLAGS at module mode" ||
		len(v.Evidence) != 1 || v.Evidence[0] != evidenceRef || v.Harness != "claude" || v.Model != "small" || v.CreatedAt != now {
		t.Fatalf("stored verdict = %+v", v)
	}
	if v.DedupeKey == "" || v.DuplicateOf != "" {
		t.Fatalf("dedupe fields = %q / %q", v.DedupeKey, v.DuplicateOf)
	}
	stored, err := fx.store.GetMetaReview(t.Context(), sess.ID)
	if err != nil || stored == nil || stored.RootCause != rootCause {
		t.Fatalf("GetMetaReview = %+v, %v", stored, err)
	}
	row, err := fx.store.GetSessionFriction(t.Context(), sess.ID)
	if err == nil && row != nil {
		t.Fatalf("unexpected friction row before analysis: %+v", row)
	}
	if _, err := fx.store.UpsertSessionFriction(t.Context(), db.SessionFriction{
		SessionID: sess.ID, BoardID: fx.board.ID, TicketSlug: "loop", Score: 41, Flagged: true,
	}); err != nil {
		t.Fatal(err)
	}
	row, err = fx.store.GetSessionFriction(t.Context(), sess.ID)
	if err != nil || row == nil || row.MetaReview == nil || row.MetaReview.RootCause != rootCause {
		t.Fatalf("friction row verdict = %+v, %v", row, err)
	}

	// The same UTC day is over the cap of one, before any model call.
	dry2, err := reviewer.ReviewSession(t.Context(), sess2.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(dry2.Condensed.Events) == 0 {
		t.Fatal("second dry-run has no events")
	}
	evidenceRef = dry2.Condensed.Events[len(dry2.Condensed.Events)-1].Ref
	if _, err := reviewer.ReviewSession(t.Context(), sess2.ID, false); !errors.Is(err, ErrMetaReviewDailyCap) {
		t.Fatalf("over daily cap: %v, want ErrMetaReviewDailyCap", err)
	}
	if calls != 1 {
		t.Fatalf("cap still called the model: %d calls", calls)
	}

	// The next day it runs, and the identical verdict dedupes to the first.
	now = now.Add(24 * time.Hour)
	second, err := reviewer.ReviewSession(t.Context(), sess2.ID, false)
	if err != nil {
		t.Fatalf("next-day review: %v", err)
	}
	if calls != 2 || second.Verdict == nil {
		t.Fatalf("next day calls=%d verdict=%+v", calls, second.Verdict)
	}
	wantDup := fmt.Sprintf("verdict:#%d", sess.ID)
	if second.Verdict.DuplicateOf != wantDup || second.Verdict.DedupeKey != v.DedupeKey {
		t.Fatalf("verdict dedupe = %q key %q; want %q", second.Verdict.DuplicateOf, second.Verdict.DedupeKey, wantDup)
	}
}

func TestReviewSessionDedupesOpenTicketAndReports(t *testing.T) {
	verdictJSON := func(evidence string) string {
		return fmt.Sprintf(`{"category":"environment","root_cause":"go test loops because the vendor directory is missing","evidence":[%q],"cause":"environment","suggested_fix":"Point GOFLAGS at module mode","confidence":0.8}`, evidence)
	}

	t.Run("open ticket", func(t *testing.T) {
		fx := newMetaFixture(t, &board.MetaReview{Enabled: true})
		sess := fx.addSession("loop", 12, "")
		existing := &db.Ticket{
			BoardID: fx.board.ID, ColumnID: fx.cols[0].ID, Slug: "fix-vendor", Title: "Fix missing vendor directory in go test",
			Body: "friction: go test loops because the vendor directory is missing", Labels: []string{"friction", "environment"},
		}
		if err := fx.store.CreateTicket(t.Context(), existing); err != nil {
			t.Fatal(err)
		}
		reviewer := &MetaReviewer{Store: fx.store, Runner: func(context.Context, ModelRequest) (string, error) {
			dry, _ := (&MetaReviewer{Store: fx.store}).ReviewSession(t.Context(), sess.ID, true)
			return verdictJSON(dry.Condensed.Events[0].Ref), nil
		}}
		out, err := reviewer.ReviewSession(t.Context(), sess.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		if out.Verdict.DuplicateOf != "ticket:fix-vendor" {
			t.Fatalf("DuplicateOf = %q; want ticket:fix-vendor", out.Verdict.DuplicateOf)
		}
	})

	t.Run("session's own open friction ticket", func(t *testing.T) {
		fx := newMetaFixture(t, &board.MetaReview{Enabled: true})
		sess := fx.addSession("loop", 12, "")
		own, err := fx.store.GetTicket(t.Context(), sess.TicketID)
		if err != nil {
			t.Fatal(err)
		}
		own.Title = "Fix missing vendor directory in go test"
		own.Body = "friction: go test loops because the vendor directory is missing"
		own.Labels = []string{"friction", "environment"}
		if err := fx.store.UpdateTicket(t.Context(), own); err != nil {
			t.Fatal(err)
		}
		reviewer := &MetaReviewer{Store: fx.store, Runner: func(context.Context, ModelRequest) (string, error) {
			dry, _ := (&MetaReviewer{Store: fx.store}).ReviewSession(t.Context(), sess.ID, true)
			return verdictJSON(dry.Condensed.Events[0].Ref), nil
		}}
		out, err := reviewer.ReviewSession(t.Context(), sess.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		if out.Verdict.DuplicateOf != "ticket:loop" {
			t.Fatalf("DuplicateOf = %q; want ticket:loop", out.Verdict.DuplicateOf)
		}
	})

	t.Run("done column takes precedence over last", func(t *testing.T) {
		fx := newMetaFixtureCols(t, &board.MetaReview{Enabled: true}, []string{"Ready", "Done", "Archive"})
		sess := fx.addSession("loop", 12, "")
		for _, tc := range []struct {
			slug string
			col  int
		}{
			{"done-vendor", 1},
			{"archive-vendor", 2},
		} {
			tk := &db.Ticket{
				BoardID: fx.board.ID, ColumnID: fx.cols[tc.col].ID, Slug: tc.slug, Title: "Fix missing vendor directory in go test",
				Body: "go test loops because the vendor directory is missing", Labels: []string{"friction", "environment"},
			}
			if err := fx.store.CreateTicket(t.Context(), tk); err != nil {
				t.Fatal(err)
			}
		}
		reviewer := &MetaReviewer{Store: fx.store, Runner: func(context.Context, ModelRequest) (string, error) {
			dry, _ := (&MetaReviewer{Store: fx.store}).ReviewSession(t.Context(), sess.ID, true)
			return verdictJSON(dry.Condensed.Events[0].Ref), nil
		}}
		out, err := reviewer.ReviewSession(t.Context(), sess.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		if out.Verdict.DuplicateOf != "ticket:archive-vendor" {
			t.Fatalf("DuplicateOf = %q; want ticket:archive-vendor", out.Verdict.DuplicateOf)
		}
	})

	t.Run("report, done ticket ignored", func(t *testing.T) {
		fx := newMetaFixture(t, &board.MetaReview{Enabled: true})
		sess := fx.addSession("loop", 12, "")
		done := &db.Ticket{
			BoardID: fx.board.ID, ColumnID: fx.cols[len(fx.cols)-1].ID, Slug: "done-vendor", Title: "Fix missing vendor directory in go test",
			Body: "go test loops because the vendor directory is missing", Labels: []string{"friction", "environment"},
		}
		if err := fx.store.CreateTicket(t.Context(), done); err != nil {
			t.Fatal(err)
		}
		rep, err := fx.store.AddFrictionReport(t.Context(), db.FrictionReport{
			BoardID: fx.board.ID, Category: "environment", Text: "go test loops because the vendor directory is missing",
		})
		if err != nil {
			t.Fatal(err)
		}
		reviewer := &MetaReviewer{Store: fx.store, Runner: func(context.Context, ModelRequest) (string, error) {
			dry, _ := (&MetaReviewer{Store: fx.store}).ReviewSession(t.Context(), sess.ID, true)
			return verdictJSON(dry.Condensed.Events[0].Ref), nil
		}}
		out, err := reviewer.ReviewSession(t.Context(), sess.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("report:%d", rep.ID)
		if out.Verdict.DuplicateOf != want {
			t.Fatalf("DuplicateOf = %q; want %q", out.Verdict.DuplicateOf, want)
		}
	})
}

func TestReviewSessionRejectsUnusableVerdict(t *testing.T) {
	fx := newMetaFixture(t, &board.MetaReview{Enabled: true})
	sess := fx.addSession("loop", 12, "")
	for name, answer := range map[string]string{
		"invalid json":  `not json`,
		"unknown ref":   `{"category":"tests","root_cause":"x","evidence":["r:999"],"cause":"agent","suggested_fix":"y","confidence":0.5}`,
		"bad category":  `{"category":"vibes","root_cause":"x","evidence":["rollout-loop.jsonl:1"],"cause":"agent","suggested_fix":"y","confidence":0.5}`,
		"bad cause":     `{"category":"tests","root_cause":"x","evidence":["rollout-loop.jsonl:1"],"cause":"aliens","suggested_fix":"y","confidence":0.5}`,
		"no confidence": `{"category":"tests","root_cause":"x","evidence":["rollout-loop.jsonl:1"],"cause":"agent","suggested_fix":"y"}`,
	} {
		t.Run(name, func(t *testing.T) {
			reviewer := &MetaReviewer{Store: fx.store, Runner: func(context.Context, ModelRequest) (string, error) { return answer, nil }}
			if _, err := reviewer.ReviewSession(t.Context(), sess.ID, false); err == nil {
				t.Fatalf("accepted unusable verdict %q", answer)
			}
			if stored, err := fx.store.GetMetaReview(t.Context(), sess.ID); err != nil || stored != nil {
				t.Fatalf("stored verdict after refusal: %+v, %v", stored, err)
			}
		})
	}
}

func TestMetaReviewCapCountsAttempts(t *testing.T) {
	verdictFor := func(evidence string) string {
		return fmt.Sprintf(`{"category":"environment","root_cause":"go test loops because the vendor directory is missing","evidence":[%q],"cause":"environment","suggested_fix":"Point GOFLAGS at module mode","confidence":0.87}`, evidence)
	}

	t.Run("invalid output consumes an attempt", func(t *testing.T) {
		fx := newMetaFixture(t, &board.MetaReview{Enabled: true, MaxPerDay: 1})
		sess := fx.addSession("loop", 12, "")
		calls := 0
		reviewer := &MetaReviewer{Store: fx.store, Runner: func(context.Context, ModelRequest) (string, error) {
			calls++
			return `not json`, nil
		}}
		if _, err := reviewer.ReviewSession(t.Context(), sess.ID, false); err == nil || errors.Is(err, ErrMetaReviewDailyCap) {
			t.Fatalf("invalid output error = %v; want a parse error", err)
		}
		if _, err := reviewer.ReviewSession(t.Context(), sess.ID, false); !errors.Is(err, ErrMetaReviewDailyCap) {
			t.Fatalf("second call error = %v; want ErrMetaReviewDailyCap", err)
		}
		if calls != 1 {
			t.Fatalf("model calls = %d; want 1", calls)
		}
	})

	t.Run("repeated session consumes an attempt", func(t *testing.T) {
		fx := newMetaFixture(t, &board.MetaReview{Enabled: true, MaxPerDay: 1})
		sess := fx.addSession("loop", 12, "")
		dry, err := (&MetaReviewer{Store: fx.store}).ReviewSession(t.Context(), sess.ID, true)
		if err != nil {
			t.Fatal(err)
		}
		ref := dry.Condensed.Events[0].Ref
		calls := 0
		reviewer := &MetaReviewer{Store: fx.store, Runner: func(context.Context, ModelRequest) (string, error) {
			calls++
			return verdictFor(ref), nil
		}}
		if _, err := reviewer.ReviewSession(t.Context(), sess.ID, false); err != nil {
			t.Fatal(err)
		}
		if _, err := reviewer.ReviewSession(t.Context(), sess.ID, false); !errors.Is(err, ErrMetaReviewDailyCap) {
			t.Fatalf("repeat error = %v; want ErrMetaReviewDailyCap", err)
		}
		if calls != 1 {
			t.Fatalf("model calls = %d; want 1", calls)
		}
	})

	t.Run("concurrent reviews respect the cap", func(t *testing.T) {
		const maxPerDay = 2
		const total = 8
		fx := newMetaFixture(t, &board.MetaReview{Enabled: true, MaxPerDay: maxPerDay})
		sessions := make([]*db.Session, total)
		refs := make(map[int64]string, total)
		for i := range total {
			sessions[i] = fx.addSession(fmt.Sprintf("loop-%d", i), 12, "")
			dry, err := (&MetaReviewer{Store: fx.store}).ReviewSession(t.Context(), sessions[i].ID, true)
			if err != nil {
				t.Fatal(err)
			}
			refs[sessions[i].ID] = dry.Condensed.Events[0].Ref
		}
		entered := make(chan struct{}, total)
		release := make(chan struct{})
		var calls atomic.Int32
		reviewer := &MetaReviewer{Store: fx.store, Runner: func(_ context.Context, req ModelRequest) (string, error) {
			calls.Add(1)
			entered <- struct{}{}
			<-release
			return verdictFor(refs[req.SessionID]), nil
		}}
		start := make(chan struct{})
		var wg sync.WaitGroup
		errs := make([]error, total)
		for i, sess := range sessions {
			wg.Add(1)
			go func(i int, id int64) {
				defer wg.Done()
				<-start
				_, errs[i] = reviewer.ReviewSession(t.Context(), id, false)
			}(i, sess.ID)
		}
		close(start)
		for range maxPerDay {
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				close(release)
				wg.Wait()
				t.Fatalf("only %d model calls entered; want %d", calls.Load(), maxPerDay)
			}
		}
		close(release)
		wg.Wait()
		var ok, capped int
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			case errors.Is(err, ErrMetaReviewDailyCap):
				capped++
			default:
				t.Fatalf("unexpected review error: %v", err)
			}
		}
		if ok != maxPerDay || capped != total-maxPerDay || calls.Load() != maxPerDay {
			t.Fatalf("ok=%d capped=%d calls=%d; want %d, %d, %d", ok, capped, calls.Load(), maxPerDay, total-maxPerDay, maxPerDay)
		}
	})
}

func TestParseMetaVerdictStripsModelControls(t *testing.T) {
	refs := map[string]bool{"r:1": true}
	output := "\x1b[33m{\x1b[0m\"category\":\"tests\",\"root_cause\":\"bad \u0007 \u001b[31mred\u001b[0m \u009b2Jend \u0000now\",\"evidence\":[\"\\u001b[31mr:1\\u001b[0m\"],\"cause\":\"agent\",\"suggested_fix\":\"fix\u0008 it\\nnow\",\"confidence\":0.5}"
	// Unescape the deliberately escaped ANSI prefix in the evidence ref.
	output = strings.ReplaceAll(output, `\u001b`, "\u001b")
	v, err := ParseMetaVerdict(output, refs)
	if err != nil {
		t.Fatalf("ParseMetaVerdict: %v", err)
	}
	if v.RootCause != "bad red end now" || v.SuggestedFix != "fix it now" || len(v.Evidence) != 1 || v.Evidence[0] != "r:1" {
		t.Fatalf("sanitized verdict = %+v", v)
	}
	for name, text := range map[string]string{
		"root_cause": v.RootCause, "suggested_fix": v.SuggestedFix, "evidence": v.Evidence[0],
	} {
		for _, r := range text {
			if unicode.IsControl(r) || (r >= 0x80 && r <= 0x9f) {
				t.Fatalf("%s still contains control %U: %q", name, r, text)
			}
		}
	}
}
