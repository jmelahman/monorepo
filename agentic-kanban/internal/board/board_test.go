package board

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAutoReviewSettingsDefaults(t *testing.T) {
	var none Director
	got := none.AutoReviewSettings()
	if got.Enabled || got.Reviewer != DefaultAutoReviewReviewer || got.MaxRounds != DefaultAutoReviewMaxRounds || got.Timeout != DefaultAutoReviewTimeout {
		t.Fatalf("zero settings = %+v", got)
	}

	d := Director{AutoReview: &AutoReview{Enabled: true, For: []string{"opencode"}}}
	got = d.AutoReviewSettings()
	if !got.Enabled || got.Reviewer != DefaultAutoReviewReviewer || got.MaxRounds != DefaultAutoReviewMaxRounds || got.Timeout != DefaultAutoReviewTimeout {
		t.Fatalf("defaults = %+v", got)
	}
	negative := Director{AutoReview: &AutoReview{Timeout: -time.Minute}}
	if got := negative.AutoReviewSettings(); got.Timeout != DefaultAutoReviewTimeout {
		t.Fatalf("negative timeout should default, got %s", got.Timeout)
	}
	if !got.ShouldAutoReview("opencode") || got.ShouldAutoReview("claude") {
		t.Fatalf("ShouldAutoReview mismatch for %+v", got)
	}

	custom := Director{AutoReview: &AutoReview{Enabled: true, For: []string{"claude"}, Reviewer: "claude", MaxRounds: 3, Timeout: 2 * time.Minute}}
	got = custom.AutoReviewSettings()
	if got.Reviewer != "claude" || got.MaxRounds != 3 || got.Timeout != 2*time.Minute || !got.ShouldAutoReview("claude") {
		t.Fatalf("custom settings = %+v", got)
	}

	disabled := AutoReview{For: []string{"opencode"}}.ShouldAutoReview("opencode")
	if disabled {
		t.Fatal("disabled auto_review should not match")
	}
}

func TestLeanContextDefaultAndOverride(t *testing.T) {
	if got := (*Board)(nil).Limits().LeanContextEnabled(); !got {
		t.Fatal("nil board should default lean_context to true")
	}
	if got := (&Board{}).Limits().LeanContextEnabled(); !got {
		t.Fatal("unset lean_context should default to true")
	}
	off := false
	b := &Board{Director: &Director{LeanContext: &off}}
	if got := b.Limits().LeanContextEnabled(); got {
		t.Fatal("explicit lean_context false should be disabled")
	}
	on := true
	b = &Board{Director: &Director{LeanContext: &on}}
	if got := b.Limits().LeanContextEnabled(); !got {
		t.Fatal("explicit lean_context true should be enabled")
	}
}

func TestDirectorStaffValidation(t *testing.T) {
	rootWithBrief := func(t *testing.T, files map[string]string) string {
		t.Helper()
		root := t.TempDir()
		for rel, body := range files {
			path := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return root
	}

	validRoot := rootWithBrief(t, map[string]string{".board/scout.md": "# Scout\n"})
	outsideRoot := t.TempDir()
	outsideBrief := filepath.Join(outsideRoot, "secret.md")
	if err := os.WriteFile(outsideBrief, []byte("SECRET OUTSIDE BRIEF\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	symlinkRoot := rootWithBrief(t, map[string]string{".board/ok.md": "# OK\n"})
	if err := os.Symlink(outsideBrief, filepath.Join(symlinkRoot, ".board", "x.md")); err != nil {
		t.Fatal(err)
	}
	s, err := Init(validRoot, Board{
		Name:    "Valid",
		Columns: []string{"Backlog"},
		Director: &Director{Staff: []StaffAgent{{
			Name: "scout-1", Harness: "opencode", BriefFile: ".board/scout.md",
		}}},
	})
	if err != nil {
		t.Fatalf("Init valid staff: %v", err)
	}
	got, err := s.Board()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Director.Staff) != 1 || got.Director.Staff[0].Name != "scout-1" ||
		got.Director.Staff[0].Harness != "opencode" || got.Director.Staff[0].BriefFile != ".board/scout.md" {
		t.Fatalf("staff = %+v", got.Director.Staff)
	}

	type staffCase struct {
		name  string
		staff []StaffAgent
		root  string
	}
	cases := make([]staffCase, 0, 13)
	cases = append(cases,
		staffCase{"duplicate names", []StaffAgent{
			{Name: "scout", Harness: "claude", BriefFile: ".board/scout.md"},
			{Name: "scout", Harness: "opencode", BriefFile: ".board/scout.md"},
		}, validRoot},
		staffCase{"missing brief file", []StaffAgent{{Name: "scout", Harness: "claude", BriefFile: ".board/nope.md"}}, validRoot},
		staffCase{"brief file is a directory", []StaffAgent{{Name: "scout", Harness: "claude", BriefFile: ".board"}}, validRoot},
		staffCase{"unknown harness", []StaffAgent{{Name: "scout", Harness: "not-a-harness", BriefFile: ".board/scout.md"}}, validRoot},
		staffCase{"worker-only harness", []StaffAgent{{Name: "scout", Harness: "codex", BriefFile: ".board/scout.md"}}, validRoot},
		staffCase{"empty brief file", []StaffAgent{{Name: "scout", Harness: "claude", BriefFile: ""}}, validRoot},
		staffCase{"absolute brief file", []StaffAgent{{Name: "scout", Harness: "claude", BriefFile: filepath.Join(validRoot, ".board/scout.md")}}, validRoot},
		staffCase{"escaping brief file", []StaffAgent{{Name: "scout", Harness: "claude", BriefFile: "../outside.md"}}, validRoot},
		staffCase{"symlinked brief file", []StaffAgent{{Name: "scout", Harness: "claude", BriefFile: ".board/x.md"}}, symlinkRoot},
	)
	for _, badName := range []string{"Scout", "-scout", "scout_1", "scout 1", "", "scout/1"} {
		cases = append(cases, staffCase{"bad name " + badName, []StaffAgent{{Name: badName, Harness: "claude", BriefFile: ".board/scout.md"}}, validRoot})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Init(tc.root, Board{
				Name:     "Bad",
				Columns:  []string{"Backlog"},
				Director: &Director{Staff: tc.staff},
			}); err == nil {
				t.Fatal("Init accepted invalid staff config")
			}
		})
	}

	// A hand-edited board.json with missing staff brief is rejected on Open.
	badRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(badRoot, Dir), 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `{"version":1,"name":"Bad","columns":["Backlog"],"director":{"staff":[{"name":"scout","harness":"claude","brief_file":".board/missing.md"}]}}`
	if err := os.WriteFile(filepath.Join(badRoot, Dir, "board.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(badRoot); err == nil {
		t.Fatal("Open accepted a missing staff brief_file")
	}
}

func TestAutoReviewValidation(t *testing.T) {
	if _, err := Init(t.TempDir(), Board{
		Name:     "Bad",
		Columns:  []string{"Backlog"},
		Director: &Director{AutoReview: &AutoReview{Enabled: true, MaxRounds: -1}},
	}); err == nil {
		t.Fatal("negative max_rounds should fail validation")
	}
	if _, err := Init(t.TempDir(), Board{
		Name:     "Bad",
		Columns:  []string{"Backlog"},
		Director: &Director{AutoReview: &AutoReview{Enabled: true, For: []string{""}}},
	}); err == nil {
		t.Fatal("empty auto_review.for entry should fail validation")
	}
	if _, err := Init(t.TempDir(), Board{
		Name:     "Bad",
		Columns:  []string{"Backlog"},
		Director: &Director{AutoReview: &AutoReview{Enabled: true, Timeout: -time.Minute}},
	}); err == nil {
		t.Fatal("negative auto_review.timeout should fail validation")
	}
	if _, err := Init(t.TempDir(), Board{
		Name:     "Bad",
		Columns:  []string{"Backlog"},
		Director: &Director{AutoReview: &AutoReview{Enabled: true, Timeout: MaxAutoReviewTimeout + time.Second}},
	}); err == nil {
		t.Fatal("auto_review.timeout over cap should fail validation")
	}
	if _, err := Init(t.TempDir(), Board{
		Name:     "OK",
		Columns:  []string{"Backlog"},
		Director: &Director{AutoReview: &AutoReview{Enabled: true, Timeout: MaxAutoReviewTimeout}},
	}); err != nil {
		t.Fatalf("auto_review.timeout at cap should validate: %v", err)
	}
}

func TestAutoReviewTimeoutJSON(t *testing.T) {
	var a AutoReview
	if err := json.Unmarshal([]byte(`{"enabled":true,"timeout":"2m30s"}`), &a); err != nil {
		t.Fatalf("unmarshal timeout string: %v", err)
	}
	if a.Timeout != 2*time.Minute+30*time.Second {
		t.Fatalf("timeout = %s, want 2m30s", a.Timeout)
	}
	out, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"enabled":true,"timeout":"2m30s"}` {
		t.Fatalf("marshal = %s", out)
	}
	if err := json.Unmarshal([]byte(`{"timeout":"nope"}`), &a); err == nil {
		t.Fatal("invalid duration string should fail")
	}
}

func TestHasReviewRequiresDirectorAndCommit(t *testing.T) {
	tip := strings.Repeat("a", 40)
	ticket := Ticket{Notes: []Note{{Author: "director", Text: "Review: legacy"}, {Author: "worker", Text: "Review: mine", ReviewedSHA: tip}, {Author: "director", Text: "mentions Review:", ReviewedSHA: tip}}}
	if ticket.HasReview("") || ticket.HasReview(tip) {
		t.Fatal("accepted unsigned review")
	}
	ticket.Notes = append(ticket.Notes, Note{Author: "director", Text: "  REVIEW: approved", ReviewedSHA: tip})
	if !ticket.HasReview(tip) || ticket.HasReview(tip[:8]) {
		t.Fatal("expected only exact commit to match")
	}
}

func TestCheckinSettings(t *testing.T) {
	def := (*Board)(nil).Limits()
	if def.CheckinInterval() != 60*time.Minute || def.CheckinAfter() != 30*time.Minute || def.CheckinProgressing() != 0.8 {
		t.Errorf("defaults = %s, %s, %g", def.CheckinInterval(), def.CheckinAfter(), def.CheckinProgressing())
	}
	if def.CheckinAfterMinutes != DefaultCheckinAfterMinutes {
		t.Errorf("Limits should fill checkin_after_minutes, got %d", def.CheckinAfterMinutes)
	}
	off, every := 0, 15
	if got := (Director{CheckinMinutes: &off}).CheckinInterval(); got != 0 {
		t.Errorf("checkin_minutes 0 should turn check-ins off, got %s", got)
	}
	d := Director{CheckinMinutes: &every, CheckinAfterMinutes: 45, CheckinProgressingThreshold: 0.6}
	if d.CheckinInterval() != 15*time.Minute || d.CheckinAfter() != 45*time.Minute || d.CheckinProgressing() != 0.6 {
		t.Errorf("set = %s, %s, %g", d.CheckinInterval(), d.CheckinAfter(), d.CheckinProgressing())
	}

	var b Board
	if err := json.Unmarshal([]byte(`{"director":{"checkin_minutes":0,"checkin_after_minutes":20,"checkin_progressing_threshold":0.9}}`), &b); err != nil {
		t.Fatal(err)
	}
	if b.Director.CheckinMinutes == nil || *b.Director.CheckinMinutes != 0 || b.Director.CheckinAfterMinutes != 20 || b.Director.CheckinProgressingThreshold != 0.9 {
		t.Errorf("decoded = %+v", b.Director)
	}

	neg := -1
	for name, dir := range map[string]*Director{
		"negative checkin_minutes":       {CheckinMinutes: &neg},
		"negative checkin_after_minutes": {CheckinAfterMinutes: -1},
		"threshold over 1":               {CheckinProgressingThreshold: 1.5},
		"negative threshold":             {CheckinProgressingThreshold: -0.1},
	} {
		if _, err := Init(t.TempDir(), Board{Name: "Bad", Columns: []string{"Backlog"}, Director: dir}); err == nil {
			t.Errorf("%s should fail validation", name)
		}
	}
	if _, err := Init(t.TempDir(), Board{Name: "OK", Columns: []string{"Backlog"}, Director: &Director{CheckinMinutes: &off, CheckinProgressingThreshold: 1}}); err != nil {
		t.Errorf("valid check-in settings rejected: %v", err)
	}
}
