package api

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/activity"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/errreport"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/friction"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/jobs"
	"github.com/jmelahman/kanban/internal/push"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/systemone"
	"github.com/jmelahman/kanban/internal/tasks"
	"github.com/jmelahman/kanban/internal/usagerecord"
)

type handlers struct {
	// ctx is the server's lifetime; background counts the auto-review
	// goroutines running under it (see Deps.Background).
	ctx             context.Context
	background      *sync.WaitGroup
	insightsCache   insightsCache
	insightsNow     func() time.Time
	insightsGit     insightsGitCache
	columnSortCache columnSortCache
	// friction is the session trace analyzer.
	friction *frictionAnalyzer
	// metaReview turns flagged traces into stored model verdicts.
	metaReview       *friction.MetaReviewer
	metaReviewRunner friction.Runner
	// budget holds the director's budget checks and what they allow
	// together, so two requests at once can't both pass a limit.
	budget sync.Mutex
	// deployMu serializes server self-deploy and rollback operations.
	deployMu      sync.Mutex
	usageRecorder *usagerecord.Recorder // may be nil

	// openTurns are the Claude and agy turns still running, by session.
	// Guarded by activityMu.
	openTurns map[int64]*openTurn
	// turnStarts records when each session's current turn began and how many
	// worker notes the ticket already had, so closing notes written during
	// this turn can be distinguished from older notes despite second-level
	// note timestamps. Guarded by activityMu.
	turnStarts map[int64]turnMarker
	// activityMu serializes activity reports with deferred finish checks, so a
	// new working hook and a settle watcher can't interleave.
	activityMu sync.Mutex
	// deferredMu guards deferredFinishes, pending finishes for workers
	// whose screens still show activity.
	deferredMu          sync.Mutex
	deferredFinishes    map[int64]*deferredFinish
	deferredFinishPoll  time.Duration // optional override; zero uses deferredFinishPoll
	backgroundWaitLimit time.Duration // optional override; zero uses defaultBackgroundWaitLimit
	// waitingMu guards waitingChecks, pending verifications that a worker
	// reported waiting is actually sitting idle at its input prompt.
	waitingMu     sync.Mutex
	waitingChecks map[int64]*waitingCheck
	// usageMu guards the cached Claude, OpenCode, Codex and Antigravity screen-derived usage files.
	usageMu sync.Mutex
	quotas  usageCache
	// reviewMu guards autoReviews, per-session auto-review rounds and the
	// reviewer run in flight. Lock order: activityMu before reviewMu.
	reviewMu    sync.Mutex
	autoReviews map[int64]*autoReviewState
	// modelMismatchMu guards modelMismatchSeen so each distinct mismatch on a
	// session sends one director notice.
	modelMismatchMu   sync.Mutex
	modelMismatchSeen map[modelMismatchKey]bool

	store    *db.Store
	sessions *session.Manager
	hooks    *hooks.Runner
	config   *config.Config
	thumbs   *thumbCache
	tasks    *tasks.Runner
	bus      *EventBus
	build    BuildInfo
	reporter *errreport.Reporter
	push     *push.Service
	jobs     *jobs.Queue
	procRoot string
	// diskMu lets one clearing run at a time.
	diskMu        sync.Mutex
	director      *director.Director
	triage        systemone.Asker
	decisionModel string
	deployCfg     *DeployConfig
	feed          *activity.Feed
	kick          func(boardID int64)
	sync          func(ctx context.Context, boardID int64) error
	forgetBoard   func(ctx context.Context, boardID int64) error
	reboard       func(ctx context.Context, board *db.Board) error
	syncer        *filesync.Syncer
}

func (h *handlers) health(w http.ResponseWriter, r *http.Request) {
	if err := h.store.DB().PingContext(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"db": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
