// Package kanbantoml reads `.kanban.toml` from two layers — the user config
// at $XDG_CONFIG_HOME/kanban/config.toml (falling back to
// $HOME/.config/kanban/config.toml) and the per-repo file at
// <repoPath>/.kanban.toml or <repoPath>/.config/kanban/config.toml — and
// merges them with user-wins semantics.
//
// All scalar fields use *T so an absent key is distinguishable from a zero
// value: the user file only overrides keys it actually sets. Tasks merge by
// label — a user entry with the same label replaces the project entry;
// user-only labels are appended.
package kanbantoml

import "time"

type File struct {
	Board      *BoardSection      `toml:"board"`
	Server     *ServerSection     `toml:"server"`
	Harness    *HarnessSection    `toml:"harness"`
	Agents     *AgentsSection     `toml:"agents"`
	Sync       *SyncSection       `toml:"sync"`
	Merge      *MergeSection      `toml:"merge"`
	Worktrees  *WorktreesSection  `toml:"worktrees"`
	Git        *GitSection        `toml:"git"`
	Plans      *PlansSection      `toml:"plans"`
	Branches   *BranchesSection   `toml:"branches"`
	Sandbox    *SandboxSection    `toml:"sandbox"`
	Errors     *ErrorsSection     `toml:"errors"`
	Decision   *DecisionSection   `toml:"decision"`
	Disk       *DiskSection       `toml:"disk"`
	DevToolbar *DevToolbarSection `toml:"dev_toolbar"`
	Tasks      []TaskEntry        `toml:"task"`
}

// BoardSection configures which board a CLI command means when it isn't given
// one. Default is a board id, slug, or name, and takes priority over inferring
// the board from the current directory.
type BoardSection struct {
	Default *string `toml:"default"`
}

type HarnessSection struct {
	ID *string `toml:"id"`
	// OpencodeModel is the provider/model OpenCode workers run, such as
	// "opencode-go/deepseek-v4.1-flash" (harness.OpencodeDefaultModel when
	// unset).
	OpencodeModel *string `toml:"opencode_model"`
	// AgyWorkerModel is the model Antigravity workers run. When unset or
	// empty, kanban passes no --model flag and agy uses its own default.
	AgyWorkerModel *string `toml:"agy_worker_model"`
	// CodexWorkerModel is the model Codex workers run. When unset or empty,
	// kanban falls back to CodexModel, then to the user's own
	// ~/.codex/config.toml (no --model flag).
	CodexWorkerModel *string `toml:"codex_worker_model"`
	// CodexDirectorModel is the model the board's Codex director runs. When
	// unset or empty, kanban falls back to CodexModel, then to the user's own
	// ~/.codex/config.toml (no --model flag).
	CodexDirectorModel *string `toml:"codex_director_model"`
	// CodexModel is the legacy shared Codex model key, kept as the fallback
	// for CodexWorkerModel and CodexDirectorModel.
	CodexModel *string `toml:"codex_model"`
}

type WorktreesSection struct {
	Root *string `toml:"root"`
}

// ServerSection configures the HTTP surface. AllowedHosts are extra Host
// header names (optionally host:port) accepted besides loopback, for
// deployments behind a reverse proxy such as tailscale serve, nginx, or
// kanban web. Read from the user config only.
type ServerSection struct {
	AllowedHosts []string `toml:"allowed_hosts"`
}

// AgentsSection configures where the server looks for pinned agent CLI
// binaries (claude, agy, opencode, codex). Only the user-level config is honored by
// the server (overridden by $KANBAN_AGENTS_BIN); a repo's .kanban.toml cannot
// redirect host binaries.
type AgentsSection struct {
	BinDir *string `toml:"bin_dir"`
}

// GitSection configures how kanban makes its own commits. SignCommits, when
// true, lets the ambient git config's commit.gpgsign decide whether kanban's
// merge/squash commits are signed; when false (the default) kanban forces
// signing off, since the container usually has no signing key.
type GitSection struct {
	SignCommits *bool `toml:"sign_commits"`
}

// PlansSection configures the directory the in-app Plans tab reads. An
// absolute path (the default `~/.claude/plans` after `~`-expansion) is
// shared across every ticket. A relative path (e.g. `./plans`) is
// resolved against each session's worktree, so each ticket sees its own
// plans.
type PlansSection struct {
	Dir *string `toml:"dir"`
}

// BranchesSection sets defaults for the branch name new sessions get. Prefix
// is a literal string concatenated with "/" + ticket.Slug to form the full
// branch name. Per-board overrides in the boards table take precedence.
type BranchesSection struct {
	Prefix *string `toml:"prefix"`
}

// ErrorsSection toggles the in-process error-to-ticket reporter. Disabled by
// default — only developers maintaining the app typically want application
// errors mixed into their kanban boards.
type ErrorsSection struct {
	Enabled   *bool   `toml:"enabled"`
	BoardName *string `toml:"board_name"`
	// NotifyStaff names a staff agent to alert when an error ticket is filed
	// or a recurring one crosses its batch window. Empty disables alerts.
	NotifyStaff *string `toml:"notify_staff"`
	// NotifyBoard names the board that runs NotifyStaff (id, slug or name).
	// Empty delivers to the errors board itself.
	NotifyBoard *string `toml:"notify_board"`
}

// DecisionSection configures the shared external decision-model backend used
// by advisory call sites (SRE error pre-triage, finished-work triage, notice
// ranking and director check-ins). An
// empty Backend turns decision models off.
type DecisionSection struct {
	// Backend is "kev" (local kev-go HTTP service) or "clef" (Cloudflare
	// Workers AI); empty turns decision models off.
	Backend *string `toml:"backend"`
	// Endpoint is the kev-go /v1/systemone URL.
	Endpoint *string `toml:"endpoint"`
	// AccountID and Model select Cloudflare's clef model.
	AccountID *string `toml:"account_id"`
	Model     *string `toml:"model"`
	// SreThreshold is the SRE call site's wake probability below which a new
	// error is batched instead of alerting immediately (default 0.7).
	SreThreshold *float64 `toml:"sre_threshold"`
	// CheckinProgressingThreshold is the director check-in call site's
	// probability at or above which a long-running worker counts as
	// progressing; when every worker does, the check-in line is terser
	// (default 0.8). Read it through CheckinProgressing.
	CheckinProgressingThreshold *float64 `toml:"checkin_progressing_threshold"`
	PermissionThreshold         *float64 `toml:"permission_threshold"`
	CapacityAlertsEnabled       *bool    `toml:"capacity_alerts_enabled"`
	// IdleCapacityCooldown rate-limits extra finish notices per board.
	// ReadyStallAfter is the check-in threshold for Ready work not starting.
	// Both are duration strings; "0" disables the respective warning.
	IdleCapacityCooldown *string `toml:"idle_capacity_cooldown"`
	ReadyStallAfter      *string `toml:"ready_stall_after"`
	// Timeout is the default per-call time limit for all decision calls
	// (default "30s"). FinishedTimeout, ErrorTimeout and CheckinTimeout
	// optionally override the limit for their call sites; CheckinTotalTimeout
	// caps the whole check-in's decision scoring (default "2m").
	Timeout             *string `toml:"timeout"`
	FinishedTimeout     *string `toml:"finished_timeout"`
	ErrorTimeout        *string `toml:"error_timeout"`
	CheckinTimeout      *string `toml:"checkin_timeout"`
	CheckinTotalTimeout *string `toml:"checkin_total_timeout"`
}

// DefaultCheckinProgressingThreshold is the default
// [decision].checkin_progressing_threshold.
const DefaultCheckinProgressingThreshold = 0.8

// CheckinProgressing returns [decision].checkin_progressing_threshold, or
// DefaultCheckinProgressingThreshold when it is unset or outside [0, 1].
func (d *DecisionSection) CheckinProgressing() float64 {
	if d == nil || d.CheckinProgressingThreshold == nil {
		return DefaultCheckinProgressingThreshold
	}
	if t := *d.CheckinProgressingThreshold; t >= 0 && t <= 1 {
		return t
	}
	return DefaultCheckinProgressingThreshold
}

// DefaultPermissionThreshold is the minimum class probability shown on a permission notice.
const DefaultPermissionThreshold = 0.8

// PermissionMinProbability returns the probability floor for permission tags.
func (d *DecisionSection) PermissionMinProbability() float64 {
	if d != nil && d.PermissionThreshold != nil {
		if t := *d.PermissionThreshold; t >= 0 && t <= 1 {
			return t
		}
	}
	return DefaultPermissionThreshold
}

const (
	DefaultIdleCapacityCooldown = 30 * time.Minute
	DefaultReadyStallAfter      = 10 * time.Minute
	DefaultDecisionTimeout      = 30 * time.Second
	DefaultCheckinTotalTimeout  = 2 * time.Minute
)

// DecisionTimeout returns [decision].timeout, or DefaultDecisionTimeout (30s).
func (d *DecisionSection) DecisionTimeout() time.Duration {
	if d != nil {
		return positiveDuration(d.Timeout, DefaultDecisionTimeout)
	}
	return DefaultDecisionTimeout
}

// FinishedCallTimeout returns [decision].finished_timeout, falling back to
// [decision].timeout (default 30s).
func (d *DecisionSection) FinishedCallTimeout() time.Duration {
	fallback := d.DecisionTimeout()
	if d != nil {
		return positiveDuration(d.FinishedTimeout, fallback)
	}
	return fallback
}

// ErrorCallTimeout returns [decision].error_timeout, falling back to
// [decision].timeout (default 30s).
func (d *DecisionSection) ErrorCallTimeout() time.Duration {
	fallback := d.DecisionTimeout()
	if d != nil {
		return positiveDuration(d.ErrorTimeout, fallback)
	}
	return fallback
}

// CheckinCallTimeout returns [decision].checkin_timeout, falling back to
// [decision].timeout (default 30s).
func (d *DecisionSection) CheckinCallTimeout() time.Duration {
	fallback := d.DecisionTimeout()
	if d != nil {
		return positiveDuration(d.CheckinTimeout, fallback)
	}
	return fallback
}

// CheckinTotalLimit returns [decision].checkin_total_timeout (default 2m).
func (d *DecisionSection) CheckinTotalLimit() time.Duration {
	if d != nil {
		return positiveDuration(d.CheckinTotalTimeout, DefaultCheckinTotalTimeout)
	}
	return DefaultCheckinTotalTimeout
}

func positiveDuration(value *string, fallback time.Duration) time.Duration {
	if value != nil {
		if d, err := time.ParseDuration(*value); err == nil && d > 0 {
			return d
		}
	}
	return fallback
}

// CapacityAlerts reports whether to include capacity and Ready stall warnings.
func (d *DecisionSection) CapacityAlerts() bool {
	return d == nil || d.CapacityAlertsEnabled == nil || *d.CapacityAlertsEnabled
}

func (d *DecisionSection) IdleCooldown() time.Duration {
	if d != nil {
		return decisionDuration(d.IdleCapacityCooldown, DefaultIdleCapacityCooldown)
	}
	return DefaultIdleCapacityCooldown
}

func (d *DecisionSection) ReadyStall() time.Duration {
	if d != nil {
		return decisionDuration(d.ReadyStallAfter, DefaultReadyStallAfter)
	}
	return DefaultReadyStallAfter
}

func decisionDuration(value *string, fallback time.Duration) time.Duration {
	if value != nil {
		if d, err := time.ParseDuration(*value); err == nil && d >= 0 {
			return d
		}
	}
	return fallback
}

// DiskSection configures the free-space warning on the filesystem holding
// the kanban data directory. The threshold is the smaller of WarnFreeGB and
// WarnFreePercent of the filesystem's total size; either bound is disabled
// when set to 0. Read from the user config only.
type DiskSection struct {
	WarnFreeGB      *float64 `toml:"warn_free_gb"`
	WarnFreePercent *float64 `toml:"warn_free_percent"`
}

// DefaultDiskWarnFreeGB and DefaultDiskWarnFreePercent are the default
// free-space warning bounds: 20 GB or 5% of the filesystem, whichever is
// smaller.
const (
	DefaultDiskWarnFreeGB      = 20.0
	DefaultDiskWarnFreePercent = 5.0
)

// WarnFreeValues returns the configured free-space warning bounds, filling in
// the defaults for unset or invalid entries. Zero disables a bound.
func (d *DiskSection) WarnFreeValues() (warnGB, warnPercent float64) {
	warnGB, warnPercent = DefaultDiskWarnFreeGB, DefaultDiskWarnFreePercent
	if d == nil {
		return warnGB, warnPercent
	}
	if d.WarnFreeGB != nil && *d.WarnFreeGB >= 0 {
		warnGB = *d.WarnFreeGB
	}
	if d.WarnFreePercent != nil && *d.WarnFreePercent >= 0 {
		warnPercent = min(*d.WarnFreePercent, 100)
	}
	return warnGB, warnPercent
}

// DevToolbarSection toggles the in-app developer metrics widget — a small
// corner overlay showing FPS, JS heap, DOM/React-Query activity, and live
// connection state. Off by default: only developers debugging the frontend
// want it, so it stays hidden (no header button) for everyone else.
type DevToolbarSection struct {
	Enabled *bool `toml:"enabled"`
}

type SyncSection struct {
	AllowRebase *bool `toml:"allow_rebase"`
	AllowMerge  *bool `toml:"allow_merge"`
}

type MergeSection struct {
	AllowMergeCommit *bool `toml:"allow_merge_commit"`
	AllowSquash      *bool `toml:"allow_squash"`
	AllowRebase      *bool `toml:"allow_rebase"`
	// DefaultStrategy is the strategy used when a merge request omits one.
	// Unset means no default: the caller must name a strategy, unless the
	// board enables exactly one (then that one is implied).
	DefaultStrategy *string `toml:"default_strategy"`
	// AICommitMessage opts in to harness-generated commit messages for the
	// auto-commit kanban makes when a session has uncommitted changes at merge
	// time. Default false: kanban uses the ticket title.
	AICommitMessage *bool `toml:"ai_commit_message"`
}

// SandboxSection configures the bubblewrap sandbox a session's processes run
// in. binds, ro_binds and inherit_env append (project entries first), env
// merges key by key with user values winning, and enabled and nix_develop
// take the user's value over the project's. Paths may start with ~ and use
// $VARS.
type SandboxSection struct {
	// Enabled defaults to true; false runs sessions directly on the host.
	Enabled *bool `toml:"enabled"`
	// Profile selects the sandbox profile: "" or "default" mounts the shared
	// agent-state paths under $HOME; "restricted" gives each sandbox a
	// dedicated state home and ignores binds/ro_binds and the shared home
	// mounts, keeping only the role's working paths writable.
	Profile *string `toml:"profile"`
	// NixDevelop is a flake ref ("." for the worktree's flake.nix) whose
	// devShell every session command runs in.
	NixDevelop *string `toml:"nix_develop"`
	// Binds are extra host paths the session may write.
	Binds []string `toml:"binds"`
	// ROBinds are paths kept read-only inside a writable bind.
	ROBinds []string `toml:"ro_binds"`
	// InheritEnv names extra server environment variables to pass through to
	// sandboxed processes and hooks, on top of the built-in allowlist.
	InheritEnv []string          `toml:"inherit_env"`
	Env        map[string]string `toml:"env"`
}

type TaskEntry struct {
	Label         string `json:"label" toml:"label"`
	ContainerPort int    `json:"container_port" toml:"container_port"`
}

// PortFor returns the container_port for the named task, if any.
func (f File) PortFor(label string) (int, bool) {
	for _, t := range f.Tasks {
		if t.Label == label && t.ContainerPort > 0 {
			return t.ContainerPort, true
		}
	}
	return 0, false
}
