package db

type Board struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Slug      string `json:"slug"`
	RepoPath  string `json:"repo_path"`
	MountPath string `json:"mount_path"`
	// ProjectDir scopes the board to a subdirectory of RepoPath: the whole
	// repo is still checked out and mounted, but the agent works from this
	// subdirectory. Repo-relative, slash-separated, "" for whole-repo boards.
	// Requires RepoPath and an empty MountPath.
	ProjectDir string `json:"project_dir"`
	// Kind is "" for an ordinary board, or one of the BoardKind* values for a
	// board the server maintains for its own purpose. Clients inferring a
	// board from a directory only consider ordinary boards.
	Kind           string `json:"kind"`
	WorktreeRoot   string `json:"worktree_root"`
	BaseBranch     string `json:"base_branch"`
	BranchPrefix   string `json:"branch_prefix"`
	GitAuthorName  string `json:"git_author_name"`
	GitAuthorEmail string `json:"git_author_email"`
	CreatedAt      int64  `json:"created_at"`
	Position       int    `json:"position"`
	// Staff lists the names of the board's configured director.staff agents,
	// populated at read time from .board/board.json and never persisted.
	Staff []string `json:"staff"`
}

// Board kinds. An owner (errreport) stamps its kind on the board it creates,
// and on an existing board it finds by slug. Build Cop is gone, but boards it
// made still carry its kind.
const (
	BoardKindErrors   = "errors"
	BoardKindBuildCop = "buildcop"
)

type Column struct {
	ID       int64  `json:"id"`
	BoardID  int64  `json:"board_id"`
	Name     string `json:"name"`
	Position int    `json:"position"`
}

type Ticket struct {
	ID         int64    `json:"id"`
	BoardID    int64    `json:"board_id"`
	ColumnID   int64    `json:"column_id"`
	Title      string   `json:"title"`
	Slug       string   `json:"slug"`
	Body       string   `json:"body"`
	Position   int      `json:"position"`
	CreatedAt  int64    `json:"created_at"`
	ArchivedAt *int64   `json:"archived_at,omitempty"`
	Labels     []string `json:"labels,omitempty"`
	// Reporter is the actor of the ticket's creation history entry (user,
	// director, staff name, worker or auto-review). Response field synced
	// from .board/ files where present.
	Reporter    string `json:"reporter,omitempty"`
	Fingerprint string `json:"-"`
	// ActiveSessionID is the id of the ticket's session whose agent is not
	// exited, populated at read time by the API layer and never persisted.
	ActiveSessionID *int64 `json:"active_session_id,omitempty"`
	// Progress is per-ticket work progress shown on board cards and in the
	// ticket header: time in Doing, the latest auto-review round, and the
	// active worker's live state. Populated at read time by the API layer and
	// never persisted.
	Progress *TicketProgress `json:"progress,omitempty"`
}

// TicketProgress is the view of a ticket's work in flight for cards and the
// ticket header. Timestamps are Unix epoch seconds; zero means unknown.
type TicketProgress struct {
	// DoingSince is when the ticket last entered Doing (or In Progress), set
	// only while it currently sits in that column.
	DoingSince int64 `json:"doing_since,omitempty"`
	// ReviewRound is the latest automatic peer-review round for the ticket,
	// or 0 when no review round has run.
	ReviewRound int `json:"review_round,omitempty"`
	// Worker is the ticket's active worker session, if one is still live.
	Worker *TicketWorkerProgress `json:"worker,omitempty"`
	// Wait is what the ticket is waiting on while it sits in Doing or Review,
	// computed from server state for the compact progress chip.
	Wait *TicketWait `json:"wait,omitempty"`
}

// TicketWait is the one-phrase waiting state for a ticket in Doing or Review.
// Kind is one of: worker-running, worker-idle, limited, auto-review,
// worker-fixing, waiting-input, waiting-permission, landing-blocked,
// waiting-director, stale.
type TicketWait struct {
	Kind string `json:"kind"`
	// Since is when the current wait began (Unix seconds), when known.
	Since int64 `json:"since,omitempty"`
	// Until is when a usage limit resets (Unix seconds) for Kind "limited".
	Until int64 `json:"until,omitempty"`
	// Round is the live auto-review round for Kind "auto-review".
	Round int `json:"round,omitempty"`
	// Reason is the short refusal detail for Kind "landing-blocked".
	Reason string `json:"reason,omitempty"`
}

// TicketWorkerProgress is the live state of a ticket's active worker session.
type TicketWorkerProgress struct {
	SessionID    int64  `json:"session_id"`
	Status       string `json:"status"`
	Activity     string `json:"activity,omitempty"`
	Harness      string `json:"harness,omitempty"`
	Model        string `json:"model,omitempty"`
	StartedAt    int64  `json:"started_at,omitempty"`
	LastOutputAt int64  `json:"last_output_at,omitempty"`
	IdleSeconds  int64  `json:"idle_seconds,omitempty"`
	// LimitedUntil is when a harness usage limit lifts, when the worker's
	// harness is currently capped.
	LimitedUntil int64 `json:"limited_until,omitempty"`
}

type Session struct {
	ID            int64   `json:"id"`
	TicketID      int64   `json:"ticket_id"`
	WorktreePath  string  `json:"worktree_path"`
	BranchName    string  `json:"branch_name"`
	ContainerID   *string `json:"container_id,omitempty"`
	ContainerName *string `json:"container_name,omitempty"`
	Status        string  `json:"status"`
	StartedAt     *int64  `json:"started_at,omitempty"`
	StoppedAt     *int64  `json:"stopped_at,omitempty"`
	PRState       string  `json:"pr_state,omitempty"`
	PRNumber      *int64  `json:"pr_number,omitempty"`
	PRURL         string  `json:"pr_url,omitempty"`
	PRTitle       string  `json:"pr_title,omitempty"`
	// ClaudeSessionID is the UUID of the most recent Claude Code session
	// captured via its SessionStart hook. When non-empty, `claude` is
	// relaunched with `--resume <uuid>` so the conversation survives
	// container/Kanban restarts.
	ClaudeSessionID string `json:"claude_session_id,omitempty"`
	// Harness is the agent harness ID picked for this session, or "" to use
	// the user/project default (harness.Resolve). Written only by
	// UpdateSessionHarness; UpsertSession leaves it alone.
	Harness string `json:"harness,omitempty"`
	// Model is the requested per-session model override, or ""
	// to use the configured worker model. Written only by UpdateSessionModel;
	// UpsertSession leaves it alone.
	Model string `json:"model,omitempty"`
	// TaskCategory is the ticket's category label snapshotted when its worker
	// is dispatched, or "" before the first dispatch. Written only by
	// UpdateSessionTaskCategory; UpsertSession leaves it alone.
	TaskCategory string `json:"task_category,omitempty"`
	// WorkspaceFolder is the container path the agent's working directory was
	// created at, snapshotted at spawn time. Empty on sessions started before
	// the column existed; read it through WorkspaceDir.
	WorkspaceFolder string `json:"workspace_folder,omitempty"`
	// WorktreeCleanedAt is set when the session's worktree and branch were
	// removed after landing. The row and its history stay; Start/Restart refuse
	// instead of reporting a missing worktree as a crash.
	WorktreeCleanedAt *int64 `json:"worktree_cleaned_at,omitempty"`
	// AgentExitCode is how the last agent ended when it exited on its own:
	// its exit code, -1 when a signal killed it. Nil while one runs, after the
	// server closed it, or when unknown. Written only by
	// UpdateSessionAgentExitCode; UpsertSession leaves it alone.
	AgentExitCode *int `json:"agent_exit_code,omitempty"`
	// Activity is the live agent PTY activity ("working", "waiting-for-input",
	// "prompt-blocked", "exited"), populated at read time by the API layer and
	// never persisted to SQLite.
	Activity string `json:"activity,omitempty"`
}

// WorkerTurn is one persisted Codex rollout turn attributed to a worker
// session and its ticket/board. Attribution fields are snapshotted so the
// evidence survives session deletion and worktree cleanup. It holds only
// metadata and token counts, never prompts, responses or tool arguments.
type WorkerTurn struct {
	ID                int64    `json:"id"`
	SessionID         int64    `json:"session_id"`
	BoardID           int64    `json:"board_id"`
	BoardUID          string   `json:"board_uid,omitempty"`
	TicketID          *int64   `json:"ticket_id,omitempty"`
	TicketUID         string   `json:"ticket_uid,omitempty"`
	TicketSlug        string   `json:"ticket_slug,omitempty"`
	RolloutSessionID  string   `json:"rollout_session_id,omitempty"`
	TurnID            string   `json:"turn_id"`
	RequestedModel    string   `json:"requested_model,omitempty"`
	ObservedModel     string   `json:"observed_model,omitempty"`
	ObservedModels    []string `json:"observed_models,omitempty"`
	TaskCategory      string   `json:"task_category,omitempty"`
	Status            string   `json:"status"`
	StartedAt         *int64   `json:"started_at,omitempty"`
	EndedAt           *int64   `json:"ended_at,omitempty"`
	InputTokens       *int64   `json:"input_tokens,omitempty"`
	CachedInputTokens *int64   `json:"cached_input_tokens,omitempty"`
	CacheWriteTokens  *int64   `json:"cache_write_input_tokens,omitempty"`
	OutputTokens      *int64   `json:"output_tokens,omitempty"`
	ReasoningTokens   *int64   `json:"reasoning_output_tokens,omitempty"`
	TotalTokens       *int64   `json:"total_tokens,omitempty"`
	FirstSeenAt       int64    `json:"first_seen_at"`
	UpdatedAt         int64    `json:"updated_at"`
}

// DefaultWorkspaceFolder is the container path sessions used before
// workspaceFolder and project_dir were honored, and the fallback for rows
// that predate the sessions.workspace_folder column.
const DefaultWorkspaceFolder = "/workspace"

// WorkspaceDir is the container path execs against this session should use as
// their working directory. It is a snapshot of how the session was started,
// so it stays correct for a running session even if the board's project_dir
// is edited underneath it.
//
// See REGRESSIONS.md: "Process sites recompute the session's workspace folder".
func (s *Session) WorkspaceDir() string {
	if s == nil || s.WorkspaceFolder == "" {
		return DefaultWorkspaceFolder
	}
	return s.WorkspaceFolder
}

type PortAllocation struct {
	ID            int64  `json:"id"`
	SessionID     int64  `json:"session_id"`
	Label         string `json:"label"`
	ContainerPort int    `json:"container_port"`
	HostPort      int    `json:"host_port"`
	ProxyActive   bool   `json:"proxy_active"`
}

type TaskRun struct {
	ID        int64   `json:"id"`
	SessionID int64   `json:"session_id"`
	TaskLabel string  `json:"task_label"`
	Command   string  `json:"command"`
	ExecID    *string `json:"exec_id,omitempty"`
	Status    string  `json:"status"`
	ExitCode  *int    `json:"exit_code,omitempty"`
	StartedAt int64   `json:"started_at"`
	StoppedAt *int64  `json:"stopped_at,omitempty"`
}

type HookConfig struct {
	ID      int64  `json:"id"`
	BoardID *int64 `json:"board_id,omitempty"`
	Event   string `json:"event"`
	Command string `json:"command"`
	Enabled bool   `json:"enabled"`
}

const (
	SessionStatusStopped      = "stopped"
	SessionStatusStarting     = "starting"
	SessionStatusIdle         = "idle"
	SessionStatusWorking      = "working"
	SessionStatusAwaitingPerm = "awaiting_perm"
	SessionStatusReviewing    = "reviewing" // exposed by the API while an auto-review runs; not stored
	SessionStatusError        = "error"

	TaskRunStatusRunning = "running"
	TaskRunStatusExited  = "exited"
	TaskRunStatusStopped = "stopped"
)

// PushSubscription is one browser's Web Push subscription. Events is the set
// of notification kinds the device opted into.
type PushSubscription struct {
	Endpoint  string   `json:"endpoint"`
	P256dh    string   `json:"-"`
	Auth      string   `json:"-"`
	Events    []string `json:"events"`
	UserAgent string   `json:"-"`
	CreatedAt int64    `json:"created_at"`
}
