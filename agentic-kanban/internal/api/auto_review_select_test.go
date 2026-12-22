package api

import (
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/harness"
)

func TestSelectAutoReviewer(t *testing.T) {
	tests := []struct {
		name         string
		settings     board.AutoReview
		worker       string
		workerModel  string
		defaultOC    string
		wantReviewer string
		wantModel    string
		wantFallback bool
		wantWarning  string
	}{
		{
			name:         "opencode default deepseek falls back to gpt-6-luna#xhigh",
			settings:     board.AutoReview{Enabled: true, Reviewer: "opencode"},
			worker:       "opencode",
			workerModel:  harness.OpencodeDefaultModel,
			wantReviewer: "opencode",
			wantModel:    harness.OpencodeReviewerFallbackModel,
			wantFallback: true,
		},
		{
			name:         "opencode worker on luna falls back to deepseek",
			settings:     board.AutoReview{Enabled: true, Reviewer: "opencode", Model: harness.OpencodeReviewerFallbackModel},
			worker:       "opencode",
			workerModel:  "opencode-go/gpt-6-luna#medium",
			wantReviewer: "opencode",
			wantModel:    harness.OpencodeDefaultModel,
			wantFallback: true,
		},
		{
			name:         "codex worker with luna reviewer falls back to deepseek",
			settings:     board.AutoReview{Enabled: true, Reviewer: "opencode", Model: harness.OpencodeReviewerFallbackModel},
			worker:       "codex",
			workerModel:  "gpt-5-codex",
			wantReviewer: "opencode",
			wantModel:    harness.OpencodeDefaultModel,
			wantFallback: true,
		},
		{
			name:         "explicit luna reviewer on deepseek worker uses primary",
			settings:     board.AutoReview{Enabled: true, Reviewer: "opencode", Model: harness.OpencodeReviewerFallbackModel},
			worker:       "opencode",
			workerModel:  harness.OpencodeDefaultModel,
			wantReviewer: "opencode",
			wantModel:    harness.OpencodeReviewerFallbackModel,
			wantFallback: false,
		},
		{
			name:         "configured fallback overrides built-in fallback",
			settings:     board.AutoReview{Enabled: true, Reviewer: "opencode", Model: harness.OpencodeReviewerFallbackModel, FallbackModel: "opencode-go/glm-5.3#high"},
			worker:       "opencode",
			workerModel:  harness.OpencodeReviewerFallbackModel,
			wantReviewer: "opencode",
			wantModel:    "opencode-go/glm-5.3#high",
			wantFallback: true,
		},
		{
			name:         "claude reviewer on claude worker without fallback warns",
			settings:     board.AutoReview{Enabled: true, Reviewer: "claude", Model: "sonnet"},
			worker:       "claude",
			workerModel:  "opus",
			wantReviewer: "claude",
			wantModel:    "sonnet",
			wantWarning:  "same model family as worker (anthropic",
		},
		{
			name:         "claude reviewer on claude worker with configured opencode fallback switches",
			settings:     board.AutoReview{Enabled: true, Reviewer: "claude", Model: "sonnet", FallbackReviewer: "opencode", FallbackModel: harness.OpencodeReviewerFallbackModel},
			worker:       "claude",
			workerModel:  "sonnet",
			wantReviewer: "opencode",
			wantModel:    harness.OpencodeReviewerFallbackModel,
			wantFallback: true,
		},
		{
			name:         "explicit colliding fallback warns instead of overriding",
			settings:     board.AutoReview{Enabled: true, Reviewer: "opencode", Model: harness.OpencodeDefaultModel, FallbackReviewer: "opencode", FallbackModel: harness.OpencodeDefaultModel},
			worker:       "opencode",
			workerModel:  harness.OpencodeDefaultModel,
			wantReviewer: "opencode",
			wantModel:    harness.OpencodeDefaultModel,
			wantWarning:  "same model as worker (opencode/opencode-go/deepseek-v4.1-flash)",
		},
		{
			name:         "agy gemini worker reviewed by luna uses primary",
			settings:     board.AutoReview{Enabled: true, Reviewer: "opencode", Model: harness.OpencodeReviewerFallbackModel},
			worker:       "agy",
			workerModel:  "",
			wantReviewer: "opencode",
			wantModel:    harness.OpencodeReviewerFallbackModel,
			wantFallback: false,
		},
		{
			name:         "agy claude model reviewed by claude warns",
			settings:     board.AutoReview{Enabled: true, Reviewer: "claude"},
			worker:       "agy",
			workerModel:  "claude-sonnet-4-5",
			wantReviewer: "claude",
			wantModel:    "",
			wantWarning:  "same model family as worker (anthropic",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := selectAutoReviewer(tc.settings, tc.worker, tc.workerModel, tc.defaultOC)
			if got.reviewer != tc.wantReviewer || got.model != tc.wantModel || got.usedFallback != tc.wantFallback {
				t.Fatalf("got = %+v; want reviewer=%q model=%q fallback=%v", got, tc.wantReviewer, tc.wantModel, tc.wantFallback)
			}
			if tc.wantWarning == "" && got.warning != "" {
				t.Fatalf("unexpected warning: %q", got.warning)
			}
			if tc.wantWarning != "" && !strings.Contains(got.warning, tc.wantWarning) {
				t.Fatalf("warning = %q, want substring %q", got.warning, tc.wantWarning)
			}
		})
	}
}
