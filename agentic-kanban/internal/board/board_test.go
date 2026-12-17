package board

import "testing"

func TestAutoReviewSettingsDefaults(t *testing.T) {
	var none Director
	got := none.AutoReviewSettings()
	if got.Enabled || got.Reviewer != DefaultAutoReviewReviewer || got.MaxRounds != DefaultAutoReviewMaxRounds {
		t.Fatalf("zero settings = %+v", got)
	}

	d := Director{AutoReview: &AutoReview{Enabled: true, For: []string{"opencode"}}}
	got = d.AutoReviewSettings()
	if !got.Enabled || got.Reviewer != DefaultAutoReviewReviewer || got.MaxRounds != DefaultAutoReviewMaxRounds {
		t.Fatalf("defaults = %+v", got)
	}
	if !got.ShouldAutoReview("opencode") || got.ShouldAutoReview("claude") {
		t.Fatalf("ShouldAutoReview mismatch for %+v", got)
	}

	custom := Director{AutoReview: &AutoReview{Enabled: true, For: []string{"claude"}, Reviewer: "claude", MaxRounds: 3}}
	got = custom.AutoReviewSettings()
	if got.Reviewer != "claude" || got.MaxRounds != 3 || !got.ShouldAutoReview("claude") {
		t.Fatalf("custom settings = %+v", got)
	}

	disabled := AutoReview{For: []string{"opencode"}}.ShouldAutoReview("opencode")
	if disabled {
		t.Fatal("disabled auto_review should not match")
	}
}

func TestResumeCompactTokensDefaultAndDisable(t *testing.T) {
	if got := (*Board)(nil).Limits().ResumeCompactThreshold(); got != DefaultResumeCompactTokens {
		t.Fatalf("nil board ResumeCompactThreshold = %d, want %d", got, DefaultResumeCompactTokens)
	}
	if got := (&Board{}).Limits().ResumeCompactThreshold(); got != DefaultResumeCompactTokens {
		t.Fatalf("unset ResumeCompactThreshold = %d, want %d", got, DefaultResumeCompactTokens)
	}
	zero := 0
	b := &Board{Director: &Director{ResumeCompactTokens: &zero}}
	if got := b.Limits().ResumeCompactThreshold(); got != 0 {
		t.Fatalf("explicit zero ResumeCompactThreshold = %d, want 0", got)
	}
	custom := 250000
	b = &Board{Director: &Director{ResumeCompactTokens: &custom}}
	if got := b.Limits().ResumeCompactThreshold(); got != custom {
		t.Fatalf("custom ResumeCompactThreshold = %d, want %d", got, custom)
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
}
