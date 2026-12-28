package api

import (
	"cmp"
	"context"
	"net/http"
	"strings"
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
	"github.com/jmelahman/kanban/internal/usage"
	"github.com/jmelahman/kanban/internal/usagerecord"
	"github.com/jmelahman/kanban/web"
)

// BuildInfo is the build metadata surfaced via /api/version.
type BuildInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
}

// Deps wires together the dependencies for the HTTP layer.
type Deps struct {
	// Context ends work that outlives a request, such as building an insights
	// report; nil never ends it.
	Context context.Context
	// Background, when set, counts the auto-review goroutines, which outlive
	// their requests and use the other dependencies. Once requests have
	// drained and Context is cancelled, Wait on it before closing any.
	Background *sync.WaitGroup
	UsageNow   func() time.Time
	// InsightsNow is when an insights report ends. Nil uses time.Now.
	InsightsNow func() time.Time
	// Now is the clock used to time requests for slow/abandoned route reporting.
	// Nil uses time.Now.
	Now      func() time.Time
	Store    *db.Store
	Sessions *session.Manager
	Hooks    *hooks.Runner
	Config   *config.Config
	Bus      *EventBus
	Build    BuildInfo
	Reporter *errreport.Reporter
	// Push sends Web Push notifications; nil builds one over Store.
	Push *push.Service
	// Jobs is the job queue; nil leaves the /api/jobs routes out.
	Jobs *jobs.Queue
	// Director runs the boards' directors; nil leaves their routes out.
	Director *director.Director
	// Usage counts the tokens of each ticket's work. It may be nil.
	Usage *usagerecord.Recorder
	// Triage is the optional decision-model seam that scores finished worker
	// notices; nil leaves notices unchanged.
	Triage systemone.Asker
	// DecisionModel is the configured decision-model name shown in Insights.
	// Empty falls back to Triage's Model() when available.
	DecisionModel string
	// MetaReviewRunner overrides the headless model runner for friction
	// meta-reviews. Nil uses the configured harness CLI.
	MetaReviewRunner friction.Runner
	// ProcRoot is where disk clearing looks for running processes; "" is
	// /proc.
	ProcRoot string
	// Deploy customizes /api/server/* self-deploy routes; nil uses defaults.
	Deploy *DeployConfig
	// Kick asks for a board's files to be synced soon, after a route edits
	// them; nil waits for the syncer's own pass.
	Kick func(boardID int64)
	// Sync carries a board's files to the database now, for a lookup that
	// can't wait for the syncer's next pass; nil skips it.
	Sync func(ctx context.Context, boardID int64) error
	// ForgetBoard stops watching a deleted board; nil skips it.
	ForgetBoard func(ctx context.Context, boardID int64) error
	// Reboard re-roots a board whose repo/project directory changed; nil
	// skips it.
	Reboard func(ctx context.Context, board *db.Board) error
	// Syncer, when set, receives the API's session-lifecycle teardown so
	// filesync stops sessions through the same cancellation path as HTTP
	// archive/delete (including pending deferred finishes and auto-reviews).
	Syncer *filesync.Syncer
}

// NewMux assembles the HTTP routes and embedded frontend.
func NewMux(d Deps) http.Handler {
	mux := http.NewServeMux()

	var sandboxes tasks.Sandboxes
	if d.Sessions != nil {
		sandboxes = d.Sessions
	}
	taskRunner := tasks.NewRunner(d.Store, sandboxes, d.Hooks)
	bus := d.Bus
	if bus == nil {
		bus = NewEventBus()
	}

	pushSvc := d.Push
	if pushSvc == nil {
		pushSvc = push.New(d.Store)
	}
	if d.Sessions != nil {
		d.Sessions.SetFailureNotifier(func(sessionID int64) {
			pushSvc.NotifySession(sessionID, push.EventError)
		})
	}

	if d.UsageNow == nil {
		d.UsageNow = time.Now
	}
	if d.InsightsNow == nil {
		d.InsightsNow = time.Now
	}
	var dataDir string
	if d.Config != nil {
		dataDir = d.Config.DataDir
	}
	if d.Context == nil {
		d.Context = context.Background()
	}
	if d.Background == nil {
		d.Background = &sync.WaitGroup{}
	}
	h := &handlers{
		ctx:              d.Context,
		background:       d.Background,
		insightsCache:    insightsCache{ctx: d.Context},
		insightsNow:      d.InsightsNow,
		quotas:           usageCache{ctx: d.Context, now: d.UsageNow},
		thumbs:           newThumbCache(dataDir),
		push:             pushSvc,
		store:            d.Store,
		sessions:         d.Sessions,
		hooks:            d.Hooks,
		config:           d.Config,
		tasks:            taskRunner,
		bus:              bus,
		build:            d.Build,
		reporter:         d.Reporter,
		jobs:             d.Jobs,
		procRoot:         cmp.Or(d.ProcRoot, "/proc"),
		director:         d.Director,
		triage:           systemone.Record(d.Triage, systemone.SiteFinishedTriage, d.Store),
		decisionModel:    resolveDecisionModel(d.DecisionModel, d.Triage),
		metaReviewRunner: d.MetaReviewRunner,
		deployCfg:        d.Deploy,
		feed:             activity.New(),
		kick:             d.Kick,
		sync:             d.Sync,
		forgetBoard:      d.ForgetBoard,
		reboard:          d.Reboard,
		syncer:           d.Syncer,
	}
	if h.director != nil {
		h.director.SetUsageReader(func(ctx context.Context) (map[string]usage.Limit, error) { return h.usageLimits(ctx, false) })
	}
	if d.Sessions != nil {
		d.Sessions.SetLimitReader(h.atUsageLimit)
	}
	h.feed.Slug = func(ticketID int64) string {
		if t, err := d.Store.GetTicket(context.Background(), ticketID); err == nil {
			return t.Slug
		}
		return ""
	}
	bus.OnEvent(h.feed.Observe)
	bus.OnEvent(func(_ int64, typ string, _ any) {
		if typ == "board_updated" || strings.HasPrefix(typ, "ticket_") {
			h.invalidateInsights()
		}
	})
	if d.Sessions != nil {
		d.Sessions.SetPermissionNotifier(h.reportPermissionPrompt)
		d.Sessions.SetExitNotifier(h.publishAgentExit)
		d.Sessions.SetFinalScreenNotifier(h.recordFinalScreen)
		d.Sessions.SetActivityNotifier(h.reportAgentActivity)
		d.Sessions.SetActivityReconciler(h.reconcileSessionActivity)
		d.Sessions.SetTurnPersistedNotifier(h.invalidateInsights)
	}
	if d.Usage != nil {
		h.usageRecorder = d.Usage
		d.Usage.SetChangedNotifier(h.reportTicketUsage)
		if d.Sessions != nil {
			d.Sessions.SetUsageNotifier(d.Usage.Session)
		}
	}
	h.friction = newFrictionAnalyzer(h)
	if d.Sessions != nil {
		d.Sessions.SetStopNotifier(h.friction.OnStop(frictionStopTimeout))
	}
	if d.Syncer != nil {
		d.Syncer.SetSessionLifecycle(sessionLifecycle{h: h})
		d.Syncer.SetFileChangeNotifier(h.invalidateInsights)
		d.Syncer.SetTicketEventDecorator(h.decorateTicket)
		if d.Director != nil {
			d.Syncer.SetBoardChangeNotifier(func(boardID int64) {
				ctx := d.Context
				if ctx == nil {
					ctx = context.Background()
				}
				d.Director.ObserveLimitsFile(ctx, boardID)
			})
		}
	}

	mux.HandleFunc("GET /health", h.health)
	mux.HandleFunc("GET /api/health", h.health)
	mux.HandleFunc("GET /api/version", h.version)
	mux.HandleFunc("GET /api/usage", h.usage)
	mux.HandleFunc("GET /api/harness-limits", h.harnessLimits)
	mux.HandleFunc("PUT /api/harness-limits/{harness}", h.setHarnessLimit)
	mux.HandleFunc("DELETE /api/harness-limits/{harness}", h.setHarnessLimit)
	mux.HandleFunc("GET /api/worker-limits", h.workerLimits)
	mux.HandleFunc("PATCH /api/worker-limits", h.setWorkerLimits)
	mux.HandleFunc("GET /api/insights", h.insights)
	mux.HandleFunc("GET /api/insights/targets", h.kpiTargets)
	mux.HandleFunc("PATCH /api/insights/targets", h.setKPITargets)
	mux.HandleFunc("GET /api/decisions", h.listDecisionCalls)
	mux.HandleFunc("GET /api/decisions/{id}", h.getDecisionCall)
	mux.HandleFunc("POST /api/decisions/{id}/review", h.reviewDecisionCall)
	mux.HandleFunc("GET /api/friction", h.listFriction)
	mux.HandleFunc("POST /api/friction", h.addFriction)
	mux.HandleFunc("POST /api/friction/link", h.linkFriction)
	mux.HandleFunc("GET /api/friction/sessions", h.listSessionFriction)
	mux.HandleFunc("POST /api/friction/analyze", h.analyzeFriction)
	mux.HandleFunc("POST /api/friction/meta-review", h.metaReviewFriction)
	mux.HandleFunc("GET /api/server/version", h.serverVersion)
	mux.HandleFunc("POST /api/server/deploy", h.serverDeploy)
	mux.HandleFunc("POST /api/server/rollback", h.serverRollback)

	if d.Jobs != nil {
		d.Jobs.SetCleanup(h.cleanupCheckWorktree)
		if d.Store != nil {
			d.Jobs.SetMemoryPolicy(jobs.MemoryPolicy{
				MinBytes: h.jobMinMemory,
				OnWait:   h.notifyJobMemoryWait,
			})
			d.Jobs.SetOverrunNotice(h.notifyJobOverrun)
		}
		if d.Sessions != nil {
			bus.OnEvent(h.observeJobCompletion)
		}
		mux.HandleFunc("POST /api/jobs", h.submitJob)
		mux.HandleFunc("GET /api/jobs", h.listJobs)
		mux.HandleFunc("GET /api/jobs/{id}", h.getJob)
		mux.HandleFunc("GET /api/jobs/{id}/log", h.jobLog)
		mux.HandleFunc("GET /api/jobs/{id}/wait", h.waitJob)
		mux.HandleFunc("POST /api/jobs/{id}/cancel", h.cancelJob)
		mux.HandleFunc("POST /api/jobs/{id}/first", h.moveJobFirst)
		mux.HandleFunc("GET /api/jobs/{id}/outputs/{n}", h.jobOutput)
		mux.HandleFunc("POST /api/holds", h.holdResource)
		mux.HandleFunc("DELETE /api/holds/{resource}", h.releaseHold)
	}

	mux.HandleFunc("GET /api/inbox", h.inbox)
	mux.HandleFunc("GET /api/boards/{id}/inbox", h.boardInbox)
	mux.HandleFunc("GET /api/boards/{id}/progress", h.boardProgress)
	mux.HandleFunc("GET /api/boards/{id}/research", h.listResearch)
	mux.HandleFunc("GET /api/boards/{id}/research/{slug}", h.getResearch)
	mux.HandleFunc("GET /api/boards/{id}/files", h.listFileTickets)
	mux.HandleFunc("GET /api/boards/{id}/files/{slug}", h.getFileTicket)
	mux.HandleFunc("GET /api/boards/{id}/files/{slug}/attachments/{n}", h.getFileAttachment)
	mux.HandleFunc("DELETE /api/boards/{id}/files/{slug}/attachments/{n}", h.deleteFileAttachment)
	mux.HandleFunc("POST /api/boards/{id}/files/{slug}/answer", h.answerQuestion)
	mux.HandleFunc("POST /api/boards/{id}/files/{slug}/note", h.addFileNote)
	mux.HandleFunc("POST /api/boards/{id}/files/{slug}/attach", h.attachFile)
	mux.HandleFunc("POST /api/boards/{id}/files/{slug}/attach/upload", h.attachFileUpload)
	mux.HandleFunc("POST /api/boards/{id}/files/{slug}/detach", h.detachFile)
	mux.HandleFunc("POST /api/boards/{id}/files/{slug}/ask", h.askFileQuestion)
	mux.HandleFunc("POST /api/boards/{id}/files/{slug}/dismiss", h.dismissQuestion)
	mux.HandleFunc("POST /api/boards/{id}/files/{slug}/withdraw", h.withdrawQuestion)
	mux.HandleFunc("POST /api/boards/{id}/files/{slug}/move", h.moveFileTicket)
	mux.HandleFunc("POST /api/boards/{id}/files/{slug}/edit", h.editFileTicket)
	mux.HandleFunc("POST /api/boards/{id}/files/{slug}/labels", h.setFileLabels)
	mux.HandleFunc("POST /api/boards/{id}/files/{slug}/difficulty", h.setFileDifficulty)
	mux.HandleFunc("POST /api/boards/{id}/files/{slug}/verdict", h.addFileVerdict)
	mux.HandleFunc("PUT /api/boards/{id}/files/{slug}/labels", h.setFileLabels)
	mux.HandleFunc("PATCH /api/boards/{id}/files/{slug}/labels", h.setFileLabels)
	mux.HandleFunc("POST /api/boards/{id}/files", h.createFileTicket)
	mux.HandleFunc("GET /api/boards/{id}/wait", h.waitActivity)
	mux.HandleFunc("GET /api/boards/{id}/activity", h.listActivity)
	mux.HandleFunc("GET /api/boards/{id}/queue", h.boardQueue)
	mux.HandleFunc("GET /api/boards/{id}/sessions", h.listBoardSessions)
	mux.HandleFunc("POST /api/sessions/{id}/send", h.sendSession)
	mux.HandleFunc("GET /api/sessions/{id}/log", h.sessionLog)
	mux.HandleFunc("GET /api/sessions/{id}/worker-models", h.workerModels)
	mux.HandleFunc("GET /api/sessions/{id}/screen", h.sessionScreen)
	if d.Sessions != nil {
		mux.HandleFunc("POST /api/boards/{id}/run", h.runTicket)
	}
	if d.Director != nil {
		mux.HandleFunc("GET /api/pause", h.pauseStatus)
		mux.HandleFunc("PUT /api/pause", h.setPause)
		mux.HandleFunc("PATCH /api/pause", h.setPause)
		mux.HandleFunc("POST /api/pause", h.postPause)
		mux.HandleFunc("DELETE /api/pause", h.deletePause)
		mux.HandleFunc("POST /api/resume", h.resumeEverything)
		mux.HandleFunc("GET /api/director/resumed", h.directorResumedSummary)
		mux.HandleFunc("GET /api/boards/{id}/director", h.directorStatus)
		mux.HandleFunc("POST /api/boards/{id}/director/start", h.directorStart)
		mux.HandleFunc("POST /api/boards/{id}/director/stop", h.directorStop)
		mux.HandleFunc("POST /api/boards/{id}/director/agent", h.directorAgent)
		mux.HandleFunc("PATCH /api/boards/{id}/director/limits", h.directorSetLimits)
		mux.HandleFunc("GET /api/boards/{id}/director/brief", h.directorGetBrief)
		mux.HandleFunc("PUT /api/boards/{id}/director/brief", h.directorPutBrief)
		mux.HandleFunc("POST /api/boards/{id}/director/send", h.directorSend)
		mux.HandleFunc("POST /api/boards/{id}/staff/{name}/send", h.staffSend)
		mux.HandleFunc("GET /api/boards/{id}/staff/{name}/screen", h.staffScreen)
		mux.HandleFunc("GET /api/boards/{id}/staff/{name}/log", h.staffLog)
		mux.HandleFunc("GET /ws/boards/{id}/staff/{name}", h.wsStaff)
		mux.HandleFunc("GET /api/boards/{id}/director/log", h.directorLog)
		mux.HandleFunc("GET /api/boards/{id}/director/screen", h.directorScreen)
		mux.HandleFunc("GET /ws/boards/{id}/director", h.wsDirector)
		mux.HandleFunc("GET /ws/boards/{id}/shell", h.wsBoardShell)
	}

	mux.HandleFunc("GET /api/boards", h.listBoards)
	mux.HandleFunc("POST /api/boards", h.createBoard)
	mux.HandleFunc("GET /api/boards/{id}", h.getBoard)
	mux.HandleFunc("PATCH /api/boards/{id}", h.updateBoard)
	mux.HandleFunc("PATCH /api/boards/{id}/move", h.moveBoard)
	mux.HandleFunc("DELETE /api/boards/{id}", h.deleteBoard)
	mux.HandleFunc("GET /api/boards/{id}/env", h.listBoardEnv)
	mux.HandleFunc("PATCH /api/boards/{id}/env", h.patchBoardEnv)
	mux.HandleFunc("GET /api/boards/{id}/state", h.boardState)
	mux.HandleFunc("GET /api/boards/{id}/events", h.boardEvents)
	mux.HandleFunc("GET /api/events", h.boardsEvents)

	mux.HandleFunc("POST /api/boards/{id}/tickets", h.createTicket)
	mux.HandleFunc("POST /api/boards/{id}/tickets/{slug}/land", h.landTicket)
	mux.HandleFunc("POST /api/boards/{id}/tickets/{slug}/check", h.checkTicket)
	mux.HandleFunc("POST /api/worktrees/prune", h.pruneWorktrees)
	mux.HandleFunc("GET /api/disk", h.diskReport)
	mux.HandleFunc("POST /api/disk/clear", h.diskClear)
	mux.HandleFunc("GET /api/worktrees/report", h.reportWorktrees)
	mux.HandleFunc("GET /api/boards/{id}/archived", h.listArchivedTickets)
	mux.HandleFunc("DELETE /api/boards/{id}/archived", h.deleteAllArchived)
	mux.HandleFunc("POST /api/columns/{id}/archive-all", h.archiveColumnTickets)
	mux.HandleFunc("GET /api/tickets/{id}", h.getTicket)
	mux.HandleFunc("GET /api/tickets/{id}/usage", h.ticketUsage)
	mux.HandleFunc("PATCH /api/tickets/{id}", h.updateTicket)
	mux.HandleFunc("PATCH /api/tickets/{id}/move", h.moveTicket)
	mux.HandleFunc("POST /api/tickets/{id}/archive", h.archiveTicket)
	mux.HandleFunc("POST /api/tickets/{id}/unarchive", h.unarchiveTicket)
	mux.HandleFunc("DELETE /api/tickets/{id}", h.deleteTicket)
	mux.HandleFunc("POST /api/tickets/{id}/sync", h.syncTicket)
	mux.HandleFunc("POST /api/tickets/{id}/merge", h.mergeTicket)
	mux.HandleFunc("POST /api/tickets/{id}/done", h.doneTicket)

	mux.HandleFunc("GET /api/sessions/summary", h.sessionSummary)

	mux.HandleFunc("POST /api/tickets/{id}/session", h.ensureSession)
	mux.HandleFunc("POST /api/boards/{id}/session", h.ensureBoardSession)
	mux.HandleFunc("GET /api/sessions/{id}/agent-start", h.agentStartCheck)
	mux.HandleFunc("POST /api/sessions/{id}/start", h.startSession)
	mux.HandleFunc("POST /api/sessions/{id}/stop", h.stopSession)
	mux.HandleFunc("POST /api/sessions/{id}/restart", h.restartSession)
	mux.HandleFunc("PATCH /api/sessions/{id}/status", h.updateSessionStatus)
	mux.HandleFunc("POST /api/sessions/{id}/activity", h.reportSessionActivity)
	mux.HandleFunc("POST /api/sessions/{id}/opencode-limits", h.reportOpencodeLimits)
	mux.HandleFunc("POST /api/sessions/{id}/opencode-model", h.reportOpencodeModel)
	mux.HandleFunc("PATCH /api/sessions/{id}/claude-session", h.updateClaudeSessionID)
	mux.HandleFunc("PATCH /api/sessions/{id}/branch", h.updateSessionBranch)
	mux.HandleFunc("PUT /api/sessions/{id}/harness", h.updateSessionHarness)

	mux.HandleFunc("GET /api/sessions/{id}/plans", h.listSessionPlans)
	mux.HandleFunc("GET /api/sessions/{id}/plans/{name}", h.getSessionPlan)

	mux.HandleFunc("GET /api/sessions/{id}/diff", h.getSessionDiff)
	mux.HandleFunc("GET /api/sessions/{id}/file", h.getSessionFile)
	mux.HandleFunc("GET /api/sessions/{id}/file-diff", h.getSessionFileDiff)

	mux.HandleFunc("GET /api/sessions/{id}/discover-tasks", h.discoverTasks)
	mux.HandleFunc("GET /api/sessions/{id}/task-runs", h.listTaskRuns)
	mux.HandleFunc("POST /api/sessions/{id}/task-runs", h.createTaskRun)
	mux.HandleFunc("DELETE /api/task-runs/{id}", h.stopTaskRun)
	mux.HandleFunc("GET /api/task-runs/{id}/output", h.taskRunOutput)

	mux.HandleFunc("GET /api/sessions/{id}/ports", h.listPorts)
	mux.HandleFunc("POST /api/sessions/{id}/ports", h.createPort)
	mux.HandleFunc("DELETE /api/ports/{id}", h.deletePort)

	mux.HandleFunc("GET /api/sessions/{id}/pr-detail", h.prDetail)

	mux.HandleFunc("/ws/sessions/{id}/pty", h.wsPTY)
	mux.HandleFunc("/ws/sessions/{id}/shell", h.wsShell)

	mux.HandleFunc("GET /api/push/vapid-key", h.pushVAPIDKey)
	mux.HandleFunc("PUT /api/push/subscription", h.putPushSubscription)
	mux.HandleFunc("DELETE /api/push/subscription", h.deletePushSubscription)
	mux.HandleFunc("POST /api/push/test", h.testPush)

	mux.HandleFunc("POST /api/errors", h.reportFrontendError)

	mux.HandleFunc("GET /api/settings", h.getSettings)
	mux.HandleFunc("PATCH /api/settings", h.updateSettings)
	mux.HandleFunc("GET /api/harnesses", h.listHarnesses)

	mux.HandleFunc("GET /api/config", h.getConfig)
	mux.HandleFunc("PATCH /api/config", h.patchConfig)

	mux.HandleFunc("GET /api/fs/check", h.fsCheck)

	mux.Handle("/", web.Handler())
	watch := newRequestWatcher(h.reporter, h.build, d.Now)
	return watch.wrap(withAPIVersion(withSecurity(mux)))
}
