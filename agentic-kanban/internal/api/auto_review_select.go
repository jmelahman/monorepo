package api

import (
	"context"
	"fmt"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
)

type autoReviewChoice struct {
	reviewer       string
	model          string
	reviewerFamily string
	workerHarness  string
	workerModel    string
	workerFamily   string
	usedFallback   bool
	fallbackReason string
	sameModel      bool
	sameFamily     bool
	warning        string
}

func (h *handlers) autoReviewWorkerModel(ctx context.Context, b *db.Board, sess *db.Session, harnessID, defaultOpencodeModel string) string {
	if observed, err := h.store.LatestSessionObservedModel(ctx, sess.ID); err == nil && observed != "" {
		return observed
	}
	if m := strings.TrimSpace(sess.Model); m != "" {
		return m
	}
	if harnessID == "opencode" {
		if m := strings.TrimSpace(defaultOpencodeModel); m != "" {
			return m
		}
		return harness.OpencodeDefaultModel
	}
	return harness.ModelForFrom(b.RepoPath, boardProjectPath(b), harnessID)
}

// selectAutoReviewer picks the reviewer harness and model for a worker turn,
// preferring a different model family than the worker:
//  1. Use the configured primary (reviewer, model) when it differs from the worker.
//  2. Otherwise, if fallback_reviewer/fallback_model is configured, use it when
//     it differs from the worker.
//  3. Otherwise, when the primary reviewer is opencode, fall back to the
//     built-in alternate-family OpenCode model (gpt-6-luna#xhigh or
//     deepseek-v4.1-flash).
//  4. If every allowed candidate shares the worker's model or family, keep the
//     primary and return a clear warning.
func selectAutoReviewer(settings board.AutoReview, workerHarness, workerModel, defaultOpencodeModel string) autoReviewChoice {
	workerHarness = strings.TrimSpace(workerHarness)
	workerModel = strings.TrimSpace(workerModel)
	defaultOpencodeModel = strings.TrimSpace(defaultOpencodeModel)
	if defaultOpencodeModel == "" {
		defaultOpencodeModel = harness.OpencodeDefaultModel
	}
	if workerModel == "" && workerHarness == "opencode" {
		workerModel = defaultOpencodeModel
	}
	workerFamily := harness.ModelFamily(workerHarness, workerModel)

	resolveModel := func(reviewer, model string) string {
		reviewer = strings.TrimSpace(reviewer)
		model = strings.TrimSpace(model)
		if reviewer == "opencode" && model == "" {
			return defaultOpencodeModel
		}
		return model
	}

	differs := func(reviewer, model string) bool {
		if harness.SameModel(workerModel, model) {
			return false
		}
		rf := harness.ModelFamily(reviewer, model)
		if workerFamily != "" && rf != "" {
			return rf != workerFamily
		}
		if workerFamily == "" && rf == "" {
			if workerModel != "" && model != "" {
				return true
			}
			return reviewer != workerHarness
		}
		return true
	}

	primaryReviewer := strings.TrimSpace(settings.Reviewer)
	if primaryReviewer == "" {
		primaryReviewer = board.DefaultAutoReviewReviewer
	}
	primaryModel := resolveModel(primaryReviewer, settings.Model)
	primaryFamily := harness.ModelFamily(primaryReviewer, primaryModel)

	base := autoReviewChoice{
		reviewer:       primaryReviewer,
		model:          primaryModel,
		reviewerFamily: primaryFamily,
		workerHarness:  workerHarness,
		workerModel:    workerModel,
		workerFamily:   workerFamily,
	}
	if differs(primaryReviewer, primaryModel) {
		return base
	}

	conflict := formatAutoReviewConflict(workerHarness, workerModel, workerFamily, primaryReviewer, primaryModel)
	hasExplicitFallback := strings.TrimSpace(settings.FallbackReviewer) != "" || strings.TrimSpace(settings.FallbackModel) != ""
	if hasExplicitFallback {
		fbReviewer := strings.TrimSpace(settings.FallbackReviewer)
		if fbReviewer == "" {
			fbReviewer = primaryReviewer
		}
		fbModel := resolveModel(fbReviewer, settings.FallbackModel)
		if differs(fbReviewer, fbModel) {
			return autoReviewChoice{
				reviewer:       fbReviewer,
				model:          fbModel,
				reviewerFamily: harness.ModelFamily(fbReviewer, fbModel),
				workerHarness:  workerHarness,
				workerModel:    workerModel,
				workerFamily:   workerFamily,
				usedFallback:   true,
				fallbackReason: conflict,
			}
		}
		// An explicit fallback that also collides signals an intentional
		// choice; do not override it with an unrequested third model.
		base.sameModel = sameAutoReviewModel(workerHarness, workerModel, primaryReviewer, primaryModel)
		base.sameFamily = workerFamily != "" && primaryFamily == workerFamily
		base.warning = formatAutoReviewWarning(base.sameModel, workerHarness, workerModel, workerFamily, primaryReviewer, primaryModel)
		return base
	}

	if primaryReviewer == "opencode" {
		for _, alt := range []string{harness.OpencodeReviewerFallbackModel, harness.OpencodeDefaultModel} {
			if differs("opencode", alt) {
				return autoReviewChoice{
					reviewer:       "opencode",
					model:          alt,
					reviewerFamily: harness.ModelFamily("opencode", alt),
					workerHarness:  workerHarness,
					workerModel:    workerModel,
					workerFamily:   workerFamily,
					usedFallback:   true,
					fallbackReason: conflict,
				}
			}
		}
	}

	base.sameModel = sameAutoReviewModel(workerHarness, workerModel, primaryReviewer, primaryModel)
	base.sameFamily = workerFamily != "" && primaryFamily == workerFamily
	base.warning = formatAutoReviewWarning(base.sameModel, workerHarness, workerModel, workerFamily, primaryReviewer, primaryModel)
	return base
}

func sameAutoReviewModel(workerHarness, workerModel, reviewer, reviewerModel string) bool {
	if harness.SameModel(workerModel, reviewerModel) {
		return true
	}
	return workerModel == "" && reviewerModel == "" && workerHarness == reviewer
}

func formatReviewerLabel(harnessID, model string) string {
	if model == "" {
		return harnessID
	}
	return harnessID + "/" + model
}

func formatAutoReviewConflict(workerHarness, workerModel, workerFamily, reviewer, reviewerModel string) string {
	if sameAutoReviewModel(workerHarness, workerModel, reviewer, reviewerModel) {
		return fmt.Sprintf("primary reviewer %s matches worker model", formatReviewerLabel(reviewer, reviewerModel))
	}
	if workerFamily != "" {
		return fmt.Sprintf("primary reviewer %s shares worker family %s", formatReviewerLabel(reviewer, reviewerModel), workerFamily)
	}
	return fmt.Sprintf("primary reviewer %s matches worker %s", formatReviewerLabel(reviewer, reviewerModel), formatReviewerLabel(workerHarness, workerModel))
}

func formatAutoReviewWarning(sameModel bool, workerHarness, workerModel, workerFamily, reviewer, reviewerModel string) string {
	wl := formatReviewerLabel(workerHarness, workerModel)
	rl := formatReviewerLabel(reviewer, reviewerModel)
	if sameModel {
		return fmt.Sprintf("same model as worker (%s)", rl)
	}
	if workerFamily != "" {
		return fmt.Sprintf("same model family as worker (%s: worker %s, reviewer %s)", workerFamily, wl, rl)
	}
	return fmt.Sprintf("same harness as worker (worker %s, reviewer %s)", wl, rl)
}
