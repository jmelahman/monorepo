// Package jobs runs long, queued commands for sessions: builds, renders,
// test suites. Each job names a resource ("unreal", "gpu"), and jobs on one
// resource run one at a time, in the order they were submitted unless a short
// job passes or one is moved to the front, so two agents never fight over the
// same editor. A job runs in a copy of the submitting
// session's sandbox, so it can do no more than the session could, and it
// outlives the session.
//
// Every job has a time limit and an optional stall limit: a job whose log
// hasn't grown for that long is flagged as stalled (not killed), so whoever
// watches it can look. Jobs live in <dir>/<id>.json and <id>.log, written as
// they change.
//
// When systemd's user manager is reachable, a job runs as a transient unit
// outside the server's cgroup, so restarting the server (or its service)
// doesn't kill it. Its exit status lands in <id>.exit. The unit's name is
// unique and saved before the unit is launched, so the next server finds the
// job by that name and the boot ID, never by a bare PID, and never launches it
// twice. A job holds its resource until its whole unit is gone. Without
// systemd, a job is a child of the server and the next server marks it failed.
package jobs

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jmelahman/kanban/internal/eventbus"
	"github.com/jmelahman/kanban/internal/sandbox"
)

// probeManager's attempts and the pause between them.
const (
	probeTries = 3
	probePause = 500 * time.Millisecond
)

// State is where a job is in its life.
type State string

const (
	Queued    State = "queued"
	Running   State = "running"
	Succeeded State = "succeeded"
	Failed    State = "failed"
	TimedOut  State = "timed_out"
	Canceled  State = "canceled"
)

// Done reports whether s is final.
func (s State) Done() bool { return s != Queued && s != Running }

// EventType is the event published on the board's bus whenever a job changes.
const EventType = "job_updated"

const (
	// DefaultTimeout applies when a job sets none.
	DefaultTimeout = time.Hour
	// MaxTimeout bounds what a job may ask for.
	MaxTimeout = 24 * time.Hour
	// killGrace is how long a job has between SIGTERM and SIGKILL.
	killGrace = 10 * time.Second
	// keep is how many finished jobs are kept on disk.
	keep = 500
	// runnerSystemd marks a job running as a transient user unit.
	runnerSystemd = "systemd"
	// pollEvery is how often a detached job's unit is checked.
	pollEvery = 250 * time.Millisecond
	// unitSlack is how far past its time limit and killGrace a unit may run
	// before systemd ends it, so the server normally gets there first.
	unitSlack = 5 * time.Second
	// defaultMemoryWaitPoll is how often memory-held jobs re-check MemAvailable.
	defaultMemoryWaitPoll = 5 * time.Second
	// defaultMemoryNoticeAfter is how long a job waits for memory before the
	// director is notified once.
	defaultMemoryNoticeAfter = 10 * time.Minute
	// overrunNoticeFactor is how many times its ExpectSec a job runs before it
	// is reported, if others wait for its resource.
	overrunNoticeFactor = 1.5
	// ShortJobLimit is the maximum expected duration that may start ahead of
	// longer or unstated jobs queued for the same resource.
	ShortJobLimit = 10 * time.Minute
	// PassExpectFactor is how many times a job's ExpectSec a queued job must
	// expect to take for the first to start ahead of it, whatever its length.
	PassExpectFactor = 3
	// MaxJobPasses is how many times a queued job may be passed.
	MaxJobPasses = 2
	// MaxJobWaitForPass is how long a queued job may wait before it can no
	// longer be passed.
	MaxJobWaitForPass = 60 * time.Minute
	// oomKilledMessage describes a job killed by the kernel out-of-memory killer.
	oomKilledMessage = "killed by the kernel (out of memory)"
	// meminfoPath is the Linux kernel memory info file.
	meminfoPath = "/proc/meminfo"
	// gibBytes is 1 GiB (matching /proc/meminfo's kB unit).
	gibBytes = int64(1) << 30
)

// Job is one queued command and what became of it.
type Job struct {
	ID        int64  `json:"id"`
	Name      string `json:"name,omitempty"`
	BoardID   int64  `json:"board_id"`
	TicketID  int64  `json:"ticket_id,omitempty"`
	SessionID int64  `json:"session_id"`
	// Resource is what the job holds while it runs; "" holds nothing.
	Resource string `json:"resource,omitempty"`
	// Command runs as `sh -c Command` in Dir.
	Command string   `json:"command"`
	Dir     string   `json:"dir"`
	Env     []string `json:"env,omitempty"`
	// TimeoutSec ends the job when it runs longer; StallSec flags it when its
	// log doesn't grow for that long (0: never). ExpectSec is the job's stated
	// expected runtime (0: unstated); a job may start ahead of ones on the same
	// resource that expect at least PassExpectFactor times as long, and one
	// expected to take at most 10 minutes also ahead of longer or unstated ones.
	TimeoutSec int `json:"timeout_sec"`
	StallSec   int `json:"stall_sec,omitempty"`
	ExpectSec  int `json:"expect_sec,omitempty"`
	// Artifacts are glob patterns, relative to Dir, matched when the job ends;
	// Outputs are the files they matched.
	Artifacts []string `json:"artifacts,omitempty"`
	Outputs   []string `json:"outputs,omitempty"`

	State     State  `json:"state"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	Error     string `json:"error,omitempty"`
	OOMKilled bool   `json:"oom_killed,omitempty"`
	// Stalled is set while the log hasn't grown for StallSec.
	Stalled bool `json:"stalled,omitempty"`
	// OverranEstimate is true once a job has run past twice its ExpectSec.
	// It is counted as long against later jobs only if it also ran longer
	// than ShortJobLimit.
	OverranEstimate bool `json:"overran_estimate,omitempty"`
	// PassedCount is how many times a later job has started ahead of this
	// queued job on its resource.
	PassedCount int `json:"passed_count,omitempty"`
	// MovedBy and MovedAt say who last moved the job to the front of its
	// resource's queue (MoveFirst), and when.
	MovedBy string     `json:"moved_by,omitempty"`
	MovedAt *time.Time `json:"moved_at,omitempty"`
	// Position is how many jobs are ahead of a queued one on its resource.
	Position int `json:"position,omitempty"`
	// WaitReason explains why a queued job at the head of its resource is held
	// back (for example "waiting for memory: 9 of 12 GB free").
	WaitReason string `json:"wait_reason,omitempty"`
	// MemoryWaitSince is when a queued job first started waiting for memory.
	MemoryWaitSince *time.Time `json:"memory_wait_since,omitempty"`
	// FrozenAt is set while a running job is frozen because its resource is
	// held, and FrozenMS adds up earlier frozen stretches. Frozen time counts
	// toward neither the time limit nor the expected time.
	FrozenAt *time.Time `json:"frozen_at,omitempty"`
	FrozenMS int64      `json:"frozen_ms,omitempty"`

	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	// LogPath is the job's combined stdout and stderr.
	LogPath string `json:"log_path"`
}

// runState is how a running job is held, persisted so a restarted server can
// find it again. It is not part of the API's Job.
type runState struct {
	// Runner is runnerSystemd for a detached job, "" for a child of the server.
	Runner string `json:"runner,omitempty"`
	Unit   string `json:"unit,omitempty"`
	// PID, PIDStart (/proc/<pid>/stat field 22) and BootID identify the unit's
	// main process, so a reused PID is never mistaken for the job. PID is 0
	// when the server died before learning it; the unit's name still finds it.
	PID      int    `json:"pid,omitempty"`
	PIDStart uint64 `json:"pid_start,omitempty"`
	BootID   string `json:"boot_id,omitempty"`
	// StopReason is set before a cancel or timeout signals the job, so the
	// state survives a restart.
	StopReason State `json:"stop_reason,omitempty"`
	// MemoryNoticed records that the director was already notified about this
	// job waiting for memory, so restarts don't send a duplicate notice.
	MemoryNoticed bool `json:"memory_noticed,omitempty"`
	// OverrunNoticed records that this running job was already reported as
	// holding its resource past its expected time, so it is reported once.
	OverrunNoticed bool `json:"overrun_noticed,omitempty"`
	// MoveSeq orders moved jobs: the highest is the latest move and starts
	// first. 0 means the job was never moved.
	MoveSeq int64 `json:"move_seq,omitempty"`
	// Cleanup identifies a temporary git worktree owned by the job that must
	// be removed before the job is marked done, including after a restart.
	Cleanup *WorktreeCleanup `json:"cleanup,omitempty"`
}

// WorktreeCleanup identifies a temporary git worktree owned by a job.
type WorktreeCleanup struct {
	RepoPath  string `json:"repo_path"`
	Worktree  string `json:"worktree"`
	ParentDir string `json:"parent_dir,omitempty"`
}

// record is a job's file on disk.
type record struct {
	Job
	Run runState `json:"run"`
}

// Spec is a job to submit.
type Spec struct {
	Name      string
	BoardID   int64
	TicketID  int64
	SessionID int64
	Resource  string
	Command   string
	Dir       string
	Env       []string
	Timeout   time.Duration
	Stall     time.Duration
	Expect    time.Duration
	Artifacts []string
	// Sandbox is the session's sandbox the job runs in a copy of.
	Sandbox *sandbox.Sandbox
	// Cleanup, when set, identifies a temporary git worktree removed once the
	// job finishes (including failure, cancel, timeout, or server restart).
	Cleanup *WorktreeCleanup
}

// MemoryPolicy supplies the minimum available memory for a board's job
// resource and the callback fired once when a job waits past the notice
// threshold.
type MemoryPolicy struct {
	// MinBytes returns the minimum MemAvailable (in bytes) required before
	// a job on resource starts. Return 0 for no check.
	MinBytes func(boardID int64, resource string) int64
	// OnWait is called once (in a goroutine, off the queue's lock) when a
	// queued job has waited for memory for the notice threshold.
	OnWait func(Job)
}

// SetMemoryPolicy configures memory gating for queued jobs. Call before
// Resume when jobs may already be queued on disk.
func (q *Queue) SetMemoryPolicy(p MemoryPolicy) {
	q.mu.Lock()
	q.minMemory = p.MinBytes
	q.onMemoryWait = p.OnWait
	q.mu.Unlock()
}

// Overrun describes a running job that is well past its expected time while
// others wait for its resource.
type Overrun struct {
	Job     Job
	Ran     time.Duration
	Waiting int
}

// SetOverrunNotice registers a callback run once per job (in a goroutine, off
// the queue's lock) when it has run 1.5 times its expected time while other
// jobs wait for its resource. Call before Resume.
func (q *Queue) SetOverrunNotice(fn func(Overrun)) {
	q.mu.Lock()
	q.onOverrun = fn
	q.mu.Unlock()
}

// SetCleanup registers a callback invoked once (off q.mu) before a job with
// WorktreeCleanup is marked done.
func (q *Queue) SetCleanup(fn func(WorktreeCleanup)) {
	q.mu.Lock()
	q.cleanupFn = fn
	q.mu.Unlock()
}

// Queue holds every job and runs them.
type Queue struct {
	dir string
	bus eventbus.Publisher
	now func() time.Time

	// systemd is set when jobs run as transient user units. systemdRun and
	// systemctl are their paths.
	systemd    bool
	systemdRun string
	systemctl  string
	// memAvailable reads available memory in bytes (default: /proc/meminfo).
	memAvailable func() (int64, error)
	// minMemory returns the minimum MemAvailable bytes required for a board's
	// job resource, or 0 for no check.
	minMemory func(boardID int64, resource string) int64
	// onMemoryWait is called once (off q.mu) when a job waits past
	// memoryNoticeAfter.
	onMemoryWait      func(Job)
	onOverrun         func(Overrun)
	memoryWaitPoll    time.Duration
	memoryNoticeAfter time.Duration
	// oomCheck reports whether a running unit's cgroup recorded an oom_kill.
	oomCheck func(runState) bool
	// cleanupFn removes temporary git worktrees owned by finishing jobs.
	cleanupFn func(WorktreeCleanup)
	// quit closes when the queue is closed, so detached watchers stop.
	quit     chan struct{}
	quitOnce sync.Once

	mu       sync.Mutex
	jobs     map[int64]*entry
	nextID   int64
	closed   bool
	memTimer *time.Timer
	// holds keep resources for the user; holdTimer checks on their processes.
	holds     []Hold
	holdPoll  time.Duration
	holdTimer *time.Timer
}

type entry struct {
	job  Job
	run  runState
	sb   *sandbox.Sandbox
	done chan struct{}
	// signal sends a signal to the job's processes; set once it runs.
	signal func(syscall.Signal)
	// pause freezes or thaws the job's processes; set once it runs. frozen
	// says this server has applied the freeze.
	pause  func(bool) error
	frozen bool
	// armed tells a time limit that fired late whether it still applies.
	armed int
	// timer ends the job at its time limit; watch stops the stall watch;
	// killTimer sends SIGKILL after killGrace. halt stops all three.
	timer     *time.Timer
	watch     func()
	killTimer *time.Timer
	// overrunTimer fires when the job reaches overrunNoticeFactor.
	overrunTimer *time.Timer
}

// halt stops the job's timers and stall watch without ending the job.
func (e *entry) halt() {
	e.disarm()
	if e.killTimer != nil {
		e.killTimer.Stop()
	}
}

// disarm stops the job's clocks: time limit, stall watch and overrun notice.
func (e *entry) disarm() {
	e.armed++
	if e.timer != nil {
		e.timer.Stop()
	}
	if e.watch != nil {
		e.watch()
	}
	if e.overrunTimer != nil {
		e.overrunTimer.Stop()
	}
}

// Open loads the jobs in dir and resumes them: Load, then Resume.
func Open(dir string, bus eventbus.Publisher) (*Queue, error) {
	q, err := Load(dir, bus, false)
	if err != nil {
		return nil, err
	}
	q.Resume()
	return q, nil
}

// Load reads the jobs in dir, creating it if needed. Call Resume before using
// the queue. An ephemeral queue's dir doesn't outlive the server, so its jobs
// don't either: they run as the server's children and Close cancels them.
func Load(dir string, bus eventbus.Publisher, ephemeral bool) (*Queue, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	q := &Queue{
		dir:               dir,
		bus:               bus,
		now:               time.Now,
		memAvailable:      readMemAvailable,
		memoryWaitPoll:    defaultMemoryWaitPoll,
		memoryNoticeAfter: defaultMemoryNoticeAfter,
		holdPoll:          defaultHoldPoll,
		oomCheck:          unitCgroupOOMKilled,
		jobs:              map[int64]*entry{},
		nextID:            1,
		quit:              make(chan struct{}),
	}
	if !ephemeral {
		q.systemdRun, q.systemctl = systemdTools()
		var err error
		if q.systemdRun == "" || q.systemctl == "" {
			err = errors.New("no user bus or systemd tools")
		} else {
			err = probeManager(q.systemctl)
		}
		q.systemd = err == nil
		if err != nil {
			// The paths stay set: an earlier server's units are still watched.
			log.Printf("jobs: systemd user units unavailable; running jobs end with the server: %v", err)
		}
	}
	names, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		var rec record
		if err := json.Unmarshal(data, &rec); err != nil || rec.ID == 0 {
			log.Printf("jobs: skipping %s: %v", name, err)
			continue
		}
		e := &entry{job: rec.Job, run: rec.Run, done: make(chan struct{})}
		q.jobs[e.job.ID] = e
		q.nextID = max(q.nextID, e.job.ID+1)
		if e.job.State.Done() {
			close(e.done)
		}
	}
	q.loadHolds()
	return q, nil
}

// Resume picks up the jobs an earlier server left. Queued jobs stay queued and
// run in order; detached jobs are reattached to and keep their resource; other
// running jobs, which died with that server, are marked failed. It publishes
// jobs that ended meanwhile, so call it once their observers are in place.
func (q *Queue) Resume() {
	q.mu.Lock()
	type pendingFinish struct {
		e       *entry
		msg     string
		cleanup *WorktreeCleanup
	}
	var toFinish []pendingFinish
	for _, id := range slices.Sorted(maps.Keys(q.jobs)) {
		e := q.jobs[id]
		switch {
		case e.job.State.Done():
		case e.job.State == Queued:
			spec, err := q.loadSpec(id)
			if err != nil {
				toFinish = append(toFinish, pendingFinish{
					e:       e,
					msg:     "the server restarted and the job's sandbox could not be read: " + err.Error(),
					cleanup: q.takeCleanupLocked(e),
				})
				continue
			}
			e.sb = &sandbox.Sandbox{ID: "job-" + strconv.FormatInt(id, 10), Spec: spec}
		case e.run.Runner == runnerSystemd:
			q.attach(e)
		default:
			toFinish = append(toFinish, pendingFinish{
				e:       e,
				msg:     "the server restarted while the job was " + string(e.job.State),
				cleanup: q.takeCleanupLocked(e),
			})
		}
	}
	cleanupFn := q.cleanupFn
	q.mu.Unlock()

	if cleanupFn != nil {
		for _, p := range toFinish {
			if p.cleanup != nil {
				cleanupFn(*p.cleanup)
			}
		}
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	for _, p := range toFinish {
		q.finish(p.e, Failed, nil, p.msg)
	}
	q.prune()
	q.applyHolds(true)
}

// Close stops watching the jobs and stops taking new ones. Detached jobs keep
// running for the next server; queued jobs stay queued. Jobs run as children
// of the server are canceled and waited for.
func (q *Queue) Close() {
	q.mu.Lock()
	q.closed = true
	if q.memTimer != nil {
		q.memTimer.Stop()
		q.memTimer = nil
	}
	if q.holdTimer != nil {
		q.holdTimer.Stop()
		q.holdTimer = nil
	}
	q.quitOnce.Do(func() { close(q.quit) })
	var children []*entry
	for _, e := range q.jobs {
		if e.job.State == Running && e.run.Runner != runnerSystemd {
			q.stopLocked(e, Canceled)
			children = append(children, e)
		}
		e.halt()
	}
	q.mu.Unlock()
	for _, e := range children {
		<-e.done
	}
}

// Submit queues a job and starts it if its resource is free.
func (q *Queue) Submit(s Spec) (Job, error) {
	if strings.TrimSpace(s.Command) == "" {
		return Job{}, errors.New("command is required")
	}
	if s.Sandbox == nil {
		return Job{}, errors.New("the session isn't running")
	}
	if s.Timeout <= 0 {
		s.Timeout = DefaultTimeout
	}
	if s.Timeout > MaxTimeout {
		return Job{}, fmt.Errorf("timeout %s is over the %s limit", s.Timeout, MaxTimeout)
	}
	if s.Stall < 0 {
		return Job{}, errors.New("stall must not be negative")
	}
	if s.Expect < 0 {
		return Job{}, errors.New("expect must not be negative")
	}
	for _, p := range s.Artifacts {
		if _, err := filepath.Match(p, ""); err != nil {
			return Job{}, fmt.Errorf("artifact pattern %q: %w", p, err)
		}
	}
	dir := s.Dir
	if dir == "" {
		dir = s.Sandbox.Spec.Dir
	}

	var cleanup *WorktreeCleanup
	if s.Cleanup != nil {
		cp := *s.Cleanup
		cleanup = &cp
	}
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return Job{}, errors.New("the server is stopping")
	}
	id := q.nextID
	q.nextID++
	e := &entry{
		job: Job{
			ID:         id,
			Name:       s.Name,
			BoardID:    s.BoardID,
			TicketID:   s.TicketID,
			SessionID:  s.SessionID,
			Resource:   s.Resource,
			Command:    s.Command,
			Dir:        dir,
			Env:        s.Env,
			TimeoutSec: int(s.Timeout.Round(time.Second) / time.Second),
			StallSec:   int(s.Stall.Round(time.Second) / time.Second),
			ExpectSec:  int(s.Expect.Round(time.Second) / time.Second),
			Artifacts:  s.Artifacts,
			State:      Queued,
			CreatedAt:  q.now(),
			LogPath:    q.file(id, ".log"),
		},
		run:  runState{Cleanup: cleanup},
		sb:   &sandbox.Sandbox{ID: "job-" + strconv.FormatInt(id, 10), Spec: s.Sandbox.Spec},
		done: make(chan struct{}),
	}
	q.jobs[id] = e
	if err := q.saveSpec(id, s.Sandbox.Spec); err != nil {
		delete(q.jobs, id)
		q.mu.Unlock()
		return Job{}, err
	}
	if err := q.save(e); err != nil {
		delete(q.jobs, id)
		_ = os.Remove(q.file(id, ".spec"))
		q.mu.Unlock()
		return Job{}, err
	}
	q.publish(e)
	q.schedule()
	var syncCleanup *WorktreeCleanup
	var cleanupFn func(WorktreeCleanup)
	if e.job.State.Done() {
		syncCleanup = q.takeCleanupLocked(e)
		cleanupFn = q.cleanupFn
	}
	view := q.view(e)
	q.mu.Unlock()
	if syncCleanup != nil && cleanupFn != nil {
		cleanupFn(*syncCleanup)
	}
	return view, nil
}

// Get returns a job.
func (q *Queue) Get(id int64) (Job, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	e, ok := q.jobs[id]
	if !ok {
		return Job{}, false
	}
	return q.view(e), true
}

// ErrNotFound and ErrNotQueued are why MoveFirst refuses a job.
var (
	ErrNotFound  = errors.New("not found")
	ErrNotQueued = errors.New("only a queued job can be moved")
)

// MoveFirst puts a queued job at the front of its resource's queue, ahead of
// jobs moved earlier, and records who moved it. A moved job is never passed.
// The running job is left alone.
func (q *Queue) MoveFirst(id int64, by string) (Job, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	e, ok := q.jobs[id]
	if !ok {
		return Job{}, fmt.Errorf("job %d %w", id, ErrNotFound)
	}
	switch e.job.State {
	case Queued:
	case Running:
		return Job{}, fmt.Errorf("job %d is already running: %w", id, ErrNotQueued)
	case Succeeded, Failed, TimedOut, Canceled:
		return Job{}, fmt.Errorf("job %d has already finished (%s): %w", id, e.job.State, ErrNotQueued)
	}
	if q.closed {
		return Job{}, errors.New("the server is stopping")
	}
	var last int64
	for _, o := range q.jobs {
		last = max(last, o.run.MoveSeq)
	}
	prevBy, prevAt, prevSeq := e.job.MovedBy, e.job.MovedAt, e.run.MoveSeq
	now := q.now()
	e.job.MovedBy, e.job.MovedAt, e.run.MoveSeq = by, &now, last+1
	// A move that isn't on disk would be lost by a restart, so it fails.
	if err := q.save(e); err != nil {
		e.job.MovedBy, e.job.MovedAt, e.run.MoveSeq = prevBy, prevAt, prevSeq
		return Job{}, err
	}
	q.schedule()
	return q.view(e), nil
}

// Filter picks jobs for List. Zero fields match everything.
type Filter struct {
	BoardID  int64
	TicketID int64
	Resource string
	// Active keeps only queued and running jobs.
	Active bool
	Limit  int
}

// List returns the jobs that match f: running first, queued next in their real
// start order, then finished newest first.
func (q *Queue) List(f Filter) []Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.now()
	positions := q.positionsLocked(now)
	var out []Job
	for _, e := range q.jobs {
		j := &e.job
		if (f.BoardID != 0 && j.BoardID != f.BoardID) ||
			(f.TicketID != 0 && j.TicketID != f.TicketID) ||
			(f.Resource != "" && j.Resource != f.Resource) ||
			(f.Active && j.State.Done()) {
			continue
		}
		out = append(out, q.viewAt(e, now, positions))
	}
	slices.SortFunc(out, func(a, b Job) int {
		ra, rb := stateRank(a.State), stateRank(b.State)
		if ra != rb {
			return cmp.Compare(ra, rb)
		}
		if a.State == Queued {
			return cmp.Or(
				cmp.Compare(a.Position, b.Position),
				cmp.Compare(a.Resource, b.Resource),
				cmp.Compare(a.ID, b.ID),
			)
		}
		return cmp.Compare(b.ID, a.ID)
	})
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out
}

func stateRank(s State) int {
	switch s {
	case Running:
		return 0
	case Queued:
		return 1
	case Succeeded, Failed, TimedOut, Canceled:
		return 2
	default:
		return 2
	}
}

// Wait blocks until the job ends or ctx is done, and returns it as it is
// then.
func (q *Queue) Wait(ctx context.Context, id int64) (Job, error) {
	q.mu.Lock()
	e, ok := q.jobs[id]
	q.mu.Unlock()
	if !ok {
		return Job{}, fmt.Errorf("job %d not found", id)
	}
	select {
	case <-e.done:
	case <-ctx.Done():
	}
	return q.snapshot(e), nil
}

// Cancel stops a queued or running job. Canceling a finished job does
// nothing.
func (q *Queue) Cancel(id int64) (Job, error) {
	q.mu.Lock()
	e, ok := q.jobs[id]
	if !ok {
		q.mu.Unlock()
		return Job{}, fmt.Errorf("job %d not found", id)
	}
	running := e.job.State == Running
	switch e.job.State {
	case Queued:
		q.finish(e, Canceled, nil, "")
		q.schedule()
	case Running:
		q.stopLocked(e, Canceled)
	case Succeeded, Failed, TimedOut, Canceled:
		// Already over.
	}
	q.mu.Unlock()
	if running {
		q.waitEnd(e)
	}
	return q.snapshot(e), nil
}

// waitEnd waits for a running job to end, or for the queue to close.
func (q *Queue) waitEnd(e *entry) {
	select {
	case <-e.done:
	case <-q.quit:
	}
}

// snapshot reads the entry held by Wait or Cancel even after pruning.
func (q *Queue) snapshot(e *entry) Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.view(e)
}

// view is a job as callers see it. Callers hold q.mu.
func (q *Queue) view(e *entry) Job {
	now := q.now()
	return q.viewAt(e, now, q.positionsForResourceLocked(e.job.Resource, now))
}

func (q *Queue) viewAt(e *entry, now time.Time, positions map[int64]int) Job {
	j := e.job
	j.Env = slices.Clone(j.Env)
	j.Artifacts = slices.Clone(j.Artifacts)
	j.Outputs = slices.Clone(j.Outputs)
	if j.overranAt(now) {
		j.OverranEstimate = true
	}
	if j.State == Queued && j.Resource != "" {
		j.Position = positions[j.ID]
	}
	return j
}

// runDurationAt returns how long j ran (or has run so far at now), leaving
// out the time it was frozen.
func (j *Job) runDurationAt(now time.Time) (time.Duration, bool) {
	if j.StartedAt == nil {
		return 0, false
	}
	end := now
	if j.FinishedAt != nil {
		end = *j.FinishedAt
	}
	d := end.Sub(*j.StartedAt) - time.Duration(j.FrozenMS)*time.Millisecond
	if j.FrozenAt != nil {
		d -= end.Sub(*j.FrozenAt)
	}
	return max(d, 0), true
}

// overranAt reports whether j has run past twice its stated expectation at now.
func (j *Job) overranAt(now time.Time) bool {
	if j.OverranEstimate {
		return true
	}
	if j.ExpectSec <= 0 {
		return false
	}
	d, ok := j.runDurationAt(now)
	return ok && d > 2*time.Duration(j.ExpectSec)*time.Second
}

// overranAndLongAt reports whether j overran twice its stated expectation and
// actually ran longer than ShortJobLimit.
func (j *Job) overranAndLongAt(now time.Time) bool {
	if !j.overranAt(now) {
		return false
	}
	d, ok := j.runDurationAt(now)
	return ok && d > ShortJobLimit
}

// trustsExpectLocked reports whether j's ExpectSec can be relied on. It can't
// when j states nothing, or it or a matching earlier job overran: such a job
// passes none and counts as longer than ShortJobLimit. Callers hold q.mu.
func (q *Queue) trustsExpectLocked(j *Job, now time.Time) bool {
	return j.ExpectSec > 0 && !j.overranAt(now) && !q.hasOverrunHistoryLocked(j, now)
}

func isMoreRecentJob(a, b *Job) bool {
	if b == nil {
		return true
	}
	// On one resource at most one job runs at a time, so a running job is
	// more recent than any finished job.
	aRun, bRun := a.State == Running, b.State == Running
	if aRun != bRun {
		return aRun
	}
	if a.FinishedAt != nil && b.FinishedAt != nil {
		if c := a.FinishedAt.Compare(*b.FinishedAt); c != 0 {
			return c > 0
		}
	}
	if a.StartedAt != nil && b.StartedAt != nil {
		if c := a.StartedAt.Compare(*b.StartedAt); c != 0 {
			return c > 0
		}
	}
	return a.ID > b.ID
}

func (q *Queue) hasOverrunHistoryLocked(j *Job, now time.Time) bool {
	if j.Resource == "" {
		return false
	}
	cmd := strings.TrimSpace(j.Command)
	var latestSess, latestCmd *Job
	for _, o := range q.jobs {
		if o.job.ID == j.ID || o.job.Resource != j.Resource ||
			o.job.State == Queued || o.job.ExpectSec <= 0 || o.job.StartedAt == nil {
			continue
		}
		if j.SessionID != 0 && o.job.SessionID == j.SessionID && isMoreRecentJob(&o.job, latestSess) {
			latestSess = &o.job
		}
		if o.job.BoardID == j.BoardID && strings.TrimSpace(o.job.Command) == cmd && isMoreRecentJob(&o.job, latestCmd) {
			latestCmd = &o.job
		}
	}
	return (latestSess != nil && latestSess.overranAndLongAt(now)) ||
		(latestCmd != nil && latestCmd.overranAndLongAt(now))
}

type schedItem struct {
	e *entry
	// expect is the stated runtime (0: unstated); trusted is false when it
	// can't be relied on (see trustsExpectLocked).
	expect  time.Duration
	trusted bool
	passed  int
	waited  time.Duration
}

func (it schedItem) short() bool {
	return it.trusted && it.expect <= ShortJobLimit
}

func (it schedItem) canBePassed() bool {
	return it.e.run.MoveSeq == 0 &&
		it.e.job.MemoryWaitSince == nil &&
		it.passed < MaxJobPasses &&
		it.waited < MaxJobWaitForPass
}

// mayPass reports whether it is enough shorter than other to start ahead of it.
// Short jobs can pass each other too, or a 2-minute check would wait behind
// every queued 10-minute job.
func (it schedItem) mayPass(other schedItem) bool {
	if !it.trusted {
		return false
	}
	if it.short() && !other.short() {
		return true
	}
	return other.expect/PassExpectFactor >= it.expect
}

// pickNextIndex returns the index in a slice in queue order for one resource that
// should start next: the last job that may pass every job ahead of it, so that
// one which may pass another candidate goes before it.
func pickNextIndex(fifo []schedItem) int {
	pick := 0
	for i := 1; i < len(fifo) && fifo[i-1].canBePassed(); i++ {
		ahead := fifo[:i]
		if !slices.ContainsFunc(ahead, func(o schedItem) bool { return !fifo[i].mayPass(o) }) {
			pick = i
		}
	}
	return pick
}

func (q *Queue) schedItemsLocked(queued []*entry, now time.Time) []schedItem {
	items := make([]schedItem, len(queued))
	for i, e := range queued {
		items[i] = schedItem{
			e:       e,
			expect:  time.Duration(e.job.ExpectSec) * time.Second,
			trusted: q.trustsExpectLocked(&e.job, now),
			passed:  e.job.PassedCount,
			waited:  now.Sub(e.job.CreatedAt),
		}
	}
	// Moved jobs first, the latest move ahead; the rest in submission order.
	slices.SortFunc(items, func(a, b schedItem) int {
		return cmp.Or(cmp.Compare(b.e.run.MoveSeq, a.e.run.MoveSeq), cmp.Compare(a.e.job.ID, b.e.job.ID))
	})
	return items
}

// orderEntriesLocked simulates the start order for queued jobs on one resource.
func (q *Queue) orderEntriesLocked(queued []*entry, now time.Time) []*entry {
	if len(queued) <= 1 {
		return slices.Clone(queued)
	}
	rem := q.schedItemsLocked(queued, now)
	out := make([]*entry, 0, len(rem))
	for len(rem) > 0 {
		pick := pickNextIndex(rem)
		for i := range pick {
			rem[i].passed++
		}
		out = append(out, rem[pick].e)
		rem = slices.Delete(rem, pick, pick+1)
	}
	return out
}

func (q *Queue) positionsLocked(now time.Time) map[int64]int {
	busy := map[string]bool{}
	byRes := map[string][]*entry{}
	for _, e := range q.jobs {
		if e.job.Resource == "" {
			continue
		}
		switch e.job.State {
		case Running:
			busy[e.job.Resource] = true
		case Queued:
			byRes[e.job.Resource] = append(byRes[e.job.Resource], e)
		case Succeeded, Failed, TimedOut, Canceled:
		}
	}
	pos := map[int64]int{}
	for r, list := range byRes {
		offset := 0
		if busy[r] {
			offset = 1
		}
		for i, e := range q.orderEntriesLocked(list, now) {
			pos[e.job.ID] = offset + i
		}
	}
	return pos
}

func (q *Queue) positionsForResourceLocked(resource string, now time.Time) map[int64]int {
	if resource == "" {
		return nil
	}
	offset := 0
	var list []*entry
	for _, e := range q.jobs {
		if e.job.Resource != resource {
			continue
		}
		switch e.job.State {
		case Running:
			offset = 1
		case Queued:
			list = append(list, e)
		case Succeeded, Failed, TimedOut, Canceled:
		}
	}
	pos := make(map[int64]int, len(list))
	for i, e := range q.orderEntriesLocked(list, now) {
		pos[e.job.ID] = offset + i
	}
	return pos
}

// schedule starts every queued job whose resource is free.
// Callers hold q.mu.
func (q *Queue) schedule() {
	q.scheduleJobs(true)
}

// scheduleJobs runs queued jobs whose resource is free and have enough
// available memory. Among queued jobs for the same resource, a job may start
// before ones it mayPass, within MaxJobPasses and MaxJobWaitForPass. When alwaysPublish is false (memory poll ticks), only
// jobs that moved or changed wait state are republished. Callers hold q.mu.
func (q *Queue) scheduleJobs(alwaysPublish bool) {
	if q.closed {
		return
	}
	now := q.now()
	busy := map[string]bool{}
	var queued []*entry
	byRes := map[string][]*entry{}
	var resOrder []string
	for _, e := range q.jobs {
		switch e.job.State {
		case Running:
			busy[e.job.Resource] = true
		case Queued:
			queued = append(queued, e)
			if r := e.job.Resource; r != "" {
				if _, ok := byRes[r]; !ok {
					resOrder = append(resOrder, r)
				}
				byRes[r] = append(byRes[r], e)
			}
		case Succeeded, Failed, TimedOut, Canceled:
			// Already over.
		}
	}
	slices.SortFunc(queued, func(a, b *entry) int { return cmp.Compare(a.job.ID, b.job.ID) })
	slices.Sort(resOrder)
	waitingMem := false
	moved := false
	changed := map[int64]bool{}
	var notices []Job

	clearOtherMemWait := func(e *entry) {
		if q.clearMemoryWait(e) {
			if err := q.save(e); err != nil {
				log.Printf("jobs: save job %d: %v", e.job.ID, err)
			}
			changed[e.job.ID] = true
		}
	}

	// Start jobs with no resource immediately.
	for _, e := range queued {
		if e.job.Resource != "" {
			continue
		}
		q.clearMemoryWait(e)
		moved = true
		q.start(e)
	}

	// Schedule each named resource independently.
	for _, r := range resOrder {
		list := byRes[r]
		if q.held(r) {
			for _, e := range list {
				if q.setHoldWait(e) {
					changed[e.job.ID] = true
				}
			}
			continue
		}
		if busy[r] {
			for _, e := range list {
				clearOtherMemWait(e)
			}
			continue
		}
		fifo := q.schedItemsLocked(list, now)
		pick := pickNextIndex(fifo)
		head := fifo[pick].e
		busy[r] = true
		for i, it := range fifo {
			if i != pick {
				clearOtherMemWait(it.e)
			}
		}
		held, notice, dirty := q.checkMemoryWait(head)
		if held {
			waitingMem = true
			if dirty {
				changed[head.job.ID] = true
			}
			if notice != nil {
				notices = append(notices, *notice)
			}
			continue
		}
		q.clearMemoryWait(head)
		for i := range pick {
			passed := fifo[i].e
			passed.job.PassedCount++
			if err := q.save(passed); err != nil {
				log.Printf("jobs: save job %d: %v", passed.job.ID, err)
			}
			changed[passed.job.ID] = true
		}
		moved = true
		q.start(head)
	}
	q.armMemoryPoll(waitingMem)
	q.armHoldPoll()
	// A job may join the wait after the running one is already overdue.
	for _, e := range q.jobs {
		q.checkOverrun(e)
	}
	// Queue positions or wait reasons moved: tell watchers of waiting jobs.
	for _, e := range queued {
		if e.job.State == Queued && (alwaysPublish || moved || changed[e.job.ID]) {
			q.publish(e)
		}
	}
	for _, j := range notices {
		if q.onMemoryWait != nil {
			go q.onMemoryWait(j)
		}
	}
}

// overrunAfter is how long j runs before it is overdue for a notice, or 0 when
// it never is: it states no expected time or holds no resource.
func overrunAfter(j *Job) time.Duration {
	if j.Resource == "" || j.ExpectSec <= 0 {
		return 0
	}
	return time.Duration(float64(j.ExpectSec) * overrunNoticeFactor * float64(time.Second))
}

// checkOverrun reports e once if it is overdue and others wait for its
// resource. It doesn't stop the job. Callers hold q.mu.
func (q *Queue) checkOverrun(e *entry) {
	after := overrunAfter(&e.job)
	if q.closed || q.onOverrun == nil || after == 0 || e.job.State != Running || e.job.FrozenAt != nil || e.run.StopReason != "" || e.run.OverrunNoticed {
		return
	}
	now := q.now()
	ran, ok := e.job.runDurationAt(now)
	if !ok || ran < after {
		return
	}
	// A detached job that ended while no server watched it no longer overruns.
	if _, ended := readExit(q.file(e.job.ID, ".exit")); ended {
		return
	}
	waiting := 0
	for _, o := range q.jobs {
		if o.job.State == Queued && o.job.Resource == e.job.Resource {
			waiting++
		}
	}
	if waiting == 0 {
		return
	}
	e.run.OverrunNoticed = true
	if err := q.save(e); err != nil {
		log.Printf("jobs: save job %d: %v", e.job.ID, err)
	}
	go q.onOverrun(Overrun{Job: q.view(e), Ran: ran, Waiting: waiting})
}

// checkMemoryWait holds e at the head of its resource queue when the board's
// minimum available memory exceeds MemAvailable. Callers hold q.mu.
func (q *Queue) checkMemoryWait(e *entry) (held bool, notice *Job, dirty bool) {
	if q.minMemory == nil || e.job.Resource == "" {
		return false, nil, false
	}
	minBytes := q.minMemory(e.job.BoardID, e.job.Resource)
	if minBytes <= 0 {
		return false, nil, false
	}
	avail, err := q.memAvailable()
	if err != nil {
		log.Printf("jobs: read MemAvailable for job %d (%s): %v", e.job.ID, e.job.Resource, err)
		return false, nil, false
	}
	if avail >= minBytes {
		return false, nil, false
	}
	reason := formatMemoryWait(avail, minBytes)
	if e.job.MemoryWaitSince == nil {
		now := q.now()
		e.job.MemoryWaitSince = &now
		dirty = true
	}
	if e.job.WaitReason != reason {
		e.job.WaitReason = reason
		dirty = true
	}
	if q.onMemoryWait != nil && q.memoryNoticeAfter > 0 && !e.run.MemoryNoticed &&
		q.now().Sub(*e.job.MemoryWaitSince) >= q.memoryNoticeAfter {
		e.run.MemoryNoticed = true
		dirty = true
		v := q.view(e)
		notice = &v
	}
	if dirty {
		if err := q.save(e); err != nil {
			log.Printf("jobs: save job %d: %v", e.job.ID, err)
		}
	}
	return true, notice, dirty
}

func (q *Queue) clearMemoryWait(e *entry) bool {
	if e.job.WaitReason == "" && e.job.MemoryWaitSince == nil && !e.run.MemoryNoticed {
		return false
	}
	e.job.WaitReason = ""
	e.job.MemoryWaitSince = nil
	e.run.MemoryNoticed = false
	return true
}

// setHoldWait says a queued job waits for a hold, which ends any wait for
// memory, and reports whether that is news. Callers hold q.mu.
func (q *Queue) setHoldWait(e *entry) bool {
	if e.job.WaitReason == HoldReason {
		return false
	}
	q.clearMemoryWait(e)
	e.job.WaitReason = HoldReason
	if err := q.save(e); err != nil {
		log.Printf("jobs: save job %d: %v", e.job.ID, err)
	}
	return true
}

func (q *Queue) armMemoryPoll(needed bool) {
	if !needed || q.closed || q.memoryWaitPoll <= 0 {
		if q.memTimer != nil {
			q.memTimer.Stop()
			q.memTimer = nil
		}
		return
	}
	if q.memTimer != nil {
		return
	}
	q.memTimer = time.AfterFunc(q.memoryWaitPoll, func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		q.memTimer = nil
		if q.closed {
			return
		}
		q.scheduleJobs(false)
	})
}

func formatMemoryWait(freeBytes, minBytes int64) string {
	return fmt.Sprintf("waiting for memory: %s of %s GB free", formatGB(freeBytes), formatGB(minBytes))
}

func formatGB(bytes int64) string {
	if bytes <= 0 {
		return "0"
	}
	gb := float64(bytes) / float64(gibBytes)
	if math.Abs(gb-math.Round(gb)) < 0.05 {
		return fmt.Sprintf("%.0f", gb)
	}
	return fmt.Sprintf("%.1f", gb)
}

// start launches a queued job. Callers hold q.mu.
func (q *Queue) start(e *entry) {
	j := &e.job
	logf, err := os.OpenFile(j.LogPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		q.finish(e, Failed, nil, "open log: "+err.Error())
		return
	}
	env := append([]string{"KANBAN_JOB_ID=" + strconv.FormatInt(j.ID, 10)}, j.Env...)
	cmd, err := e.sb.Command(context.Background(), []string{"sh", "-c", j.Command}, j.Dir, env)
	if err != nil {
		logf.Close()
		q.finish(e, Failed, nil, "sandbox: "+err.Error())
		return
	}
	if q.systemd {
		logf.Close()
		q.startUnit(e, cmd)
		return
	}
	// An *os.File, not a pipe: a daemonizing child keeping a pipe open would
	// hang Wait. See REGRESSIONS.md: "Piping a daemonizing helper's stdio hangs `cmd.Run()`".
	cmd.Stdout = logf
	cmd.Stderr = logf
	if err := cmd.Start(); err != nil {
		logf.Close()
		q.finish(e, Failed, nil, "start: "+err.Error())
		return
	}
	t := q.now()
	j.State = Running
	j.StartedAt = &t
	if err := q.save(e); err != nil {
		log.Printf("jobs: save job %d: %v", j.ID, err)
	}
	q.publish(e)

	pid := cmd.Process.Pid
	e.signal = func(sig syscall.Signal) { _ = sandbox.SignalGroup(pid, sig) }
	e.pause = func(pause bool) error { return sandbox.PauseGroup(pid, pause) }
	q.arm(e)

	go func() {
		werr := cmd.Wait()
		logf.Close()
		code := exitCode(werr)
		msg := ""
		if code < 0 && werr != nil {
			msg = werr.Error()
		}
		// Kill anything the job left behind in its group.
		_ = sandbox.SignalGroup(pid, syscall.SIGKILL)
		q.runCleanup(e)
		q.mu.Lock()
		defer q.mu.Unlock()
		q.complete(e, code, msg, false)
	}()
}

func (q *Queue) takeCleanupLocked(e *entry) *WorktreeCleanup {
	if e.run.Cleanup == nil {
		return nil
	}
	c := *e.run.Cleanup
	e.run.Cleanup = nil
	return &c
}

func (q *Queue) runCleanup(e *entry) {
	q.mu.Lock()
	c, fn := q.takeCleanupLocked(e), q.cleanupFn
	q.mu.Unlock()
	if c != nil && fn != nil {
		fn(*c)
	}
}

// startUnit launches a queued job as a transient user unit, outside the
// server's cgroup, so it outlives the server. The unit's files must be
// visible to systemd. See REGRESSIONS.md: "Detached jobs run as units, so
// their files must be visible to systemd". Callers hold q.mu.
func (q *Queue) startUnit(e *entry, cmd *exec.Cmd) {
	j := &e.job
	unit := "kanban-job-" + strconv.FormatInt(j.ID, 10) + "-" + strconv.FormatInt(q.now().UnixNano(), 36)
	if err := q.writeRunScript(e, cmd); err != nil {
		q.finish(e, Failed, nil, "write run script: "+err.Error())
		return
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		q.finish(e, Failed, nil, "start unit: "+err.Error())
		return
	}
	// Save the unit's name before launching it: if the server dies in between,
	// the next one looks for the unit instead of running the job again.
	// Set only the unit's fields: replacing e.run would drop Cleanup and leak
	// the job's temporary worktree.
	e.run.Runner, e.run.Unit, e.run.BootID = runnerSystemd, unit, bootID()
	t := q.now()
	j.State = Running
	j.StartedAt = &t
	if err := q.save(e); err != nil {
		e.run = runState{Cleanup: e.run.Cleanup}
		q.finish(e, Failed, nil, "save job: "+err.Error())
		return
	}
	// KillSignal ends whatever the job leaves behind once its command exits.
	// RuntimeMaxSec bounds the job while no server is there to time it out.
	// Omit --collect so a failed unit stays loaded until watchUnit reads its
	// Result (such as "oom-kill"); watchUnit then calls reset-failed.
	out, err := runCmd(q.systemdRun, "--user", "--unit="+unit, "--quiet", "--service-type=exec",
		"--property=KillSignal=SIGKILL",
		"--property=RuntimeMaxSec="+strconv.Itoa(int(unitLimit(j)/time.Second)),
		"--", sh, q.file(j.ID, ".run"))
	if err != nil {
		// A slow manager may have launched it all the same.
		if alive, _, _, aerr := q.unitState(unit); aerr == nil && !alive {
			q.finish(e, Failed, nil, fmt.Sprintf("start unit: %v: %s", err, strings.TrimSpace(out)))
			return
		}
	}
	// Only a queued job needs its sandbox on disk, and it can hold secrets.
	_ = os.Remove(q.file(j.ID, ".spec"))
	e.run.PID = q.mainPID(unit)
	e.run.PIDStart = ProcStartTime(e.run.PID)
	if err := q.save(e); err != nil {
		log.Printf("jobs: save job %d: %v", j.ID, err)
	}
	q.publish(e)
	e.signal = q.unitSignal(unit)
	e.pause = q.pauseUnit(unit)
	q.arm(e)
	q.watchUnit(e)
}

// attach resumes watching a detached job that was running when the earlier
// server stopped. Callers hold q.mu.
func (q *Queue) attach(e *entry) {
	e.signal = q.unitSignal(e.run.Unit)
	e.pause = q.pauseUnit(e.run.Unit)
	q.arm(e)
	if e.run.StopReason != "" {
		q.signalStop(e)
	}
	q.watchUnit(e)
}

// unitLimit is the RuntimeMaxSec of j's unit. Only a job holding a resource
// can be frozen.
func unitLimit(j *Job) time.Duration {
	d := time.Duration(j.TimeoutSec)*time.Second + killGrace + unitSlack
	if j.Resource != "" {
		d += freezeAllowance
	}
	return d
}

// arm starts what is left of a running job's time limit, its stall watch and
// its overrun notice. A frozen job is armed when it thaws. Callers hold q.mu.
func (q *Queue) arm(e *entry) {
	if e.job.FrozenAt != nil {
		return
	}
	ran, _ := e.job.runDurationAt(q.now())
	armed := e.armed
	e.timer = time.AfterFunc(time.Duration(e.job.TimeoutSec)*time.Second-ran, func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		// A closed queue leaves its detached jobs to the next server.
		if q.closed || e.armed != armed {
			return
		}
		// A command that already ended kept its limit, even if its unit is
		// still winding down or no server was up to see it end.
		if _, ended := readExit(q.file(e.job.ID, ".exit")); ended {
			return
		}
		q.stopLocked(e, TimedOut)
	})
	// Waiters that arrive later are caught by scheduleJobs.
	if after := overrunAfter(&e.job); after > 0 {
		e.overrunTimer = time.AfterFunc(after-ran, func() {
			q.mu.Lock()
			defer q.mu.Unlock()
			q.checkOverrun(e)
		})
	}
	stop := q.watchStall(e)
	var once sync.Once
	e.watch = func() { once.Do(stop) }
}

// stopLocked asks a running job to end as why. The reason is saved first, so
// a restarted server still ends the job that way. Callers hold q.mu.
func (q *Queue) stopLocked(e *entry, why State) {
	if e.job.State != Running || e.run.StopReason != "" {
		return
	}
	e.run.StopReason = why
	if err := q.save(e); err != nil {
		log.Printf("jobs: save job %d: %v", e.job.ID, err)
	}
	// Thawed first, so it can act on SIGTERM.
	if e.job.FrozenAt != nil {
		q.thaw(e)
	}
	q.signalStop(e)
}

// signalStop terminates the job's processes, then kills them after killGrace.
// Callers hold q.mu.
func (q *Queue) signalStop(e *entry) {
	if e.signal == nil {
		return
	}
	sig := e.signal
	go sig(syscall.SIGTERM)
	e.killTimer = time.AfterFunc(killGrace, func() { sig(syscall.SIGKILL) })
}

// unitSignal signals every process in a transient unit.
func (q *Queue) unitSignal(unit string) func(syscall.Signal) {
	return func(sig syscall.Signal) {
		name := "SIGTERM"
		if sig == syscall.SIGKILL {
			name = "SIGKILL"
		}
		if _, err := runCmd(q.systemctl, "--user", "kill", "--kill-who=all", "--signal="+name, unit); err != nil {
			log.Printf("jobs: signal unit %s: %v", unit, err)
		}
	}
}

// watchUnit ends a detached job once its unit is gone, checking every
// pollEvery. Callers hold q.mu.
func (q *Queue) watchUnit(e *entry) {
	// The watcher reads the unit's identity only: StopReason changes under
	// q.mu, and the watcher runs without it.
	id, run := e.job.ID, e.run
	// By then RuntimeMaxSec has ended the unit, even if the manager can't say.
	deadline := q.now().Add(unitSlack)
	if e.job.StartedAt != nil {
		deadline = e.job.StartedAt.Add(unitLimit(&e.job) + unitSlack)
	}
	go func() {
		tick := time.NewTicker(pollEvery)
		defer tick.Stop()
		var result string
		var failed, oomKilled bool
		for {
			if !oomKilled && q.oomCheck != nil && q.oomCheck(run) {
				oomKilled = true
			}
			var gone bool
			gone, result, failed = q.unitGone(run, deadline)
			if gone {
				break
			}
			select {
			case <-q.quit:
				return
			case <-tick.C:
			}
		}
		if result == "oom-kill" {
			oomKilled = true
		}
		code, ok := readExit(q.file(id, ".exit"))
		msg := ""
		if !ok {
			code, msg = -1, "the job's process ended without recording an exit status"
		}
		q.mu.Lock()
		if q.closed {
			q.mu.Unlock()
			return
		}
		c, fn := q.takeCleanupLocked(e), q.cleanupFn
		q.mu.Unlock()
		if c != nil && fn != nil {
			fn(*c)
		}
		q.mu.Lock()
		if q.closed {
			q.mu.Unlock()
			return
		}
		q.complete(e, code, msg, oomKilled)
		q.mu.Unlock()
		if failed {
			q.resetFailed(run.Unit)
		}
	}()
}

// unitGone reports whether every process of a detached job has ended, plus the
// unit's Result property and whether ActiveState is failed. An exit status
// alone doesn't say so, and neither does a dead main process: the job keeps
// its resource until the unit is gone, or until deadline when the user manager
// can't be asked.
func (q *Queue) unitGone(run runState, deadline time.Time) (gone bool, result string, failed bool) {
	if run.BootID != bootID() {
		return true, "", false
	}
	if unitAlive(run) {
		return false, "", false
	}
	active, result, failed, err := q.unitState(run.Unit)
	if err != nil {
		return q.now().After(deadline), "", false
	}
	return !active, result, failed
}

// unitState asks the user manager whether a unit still has processes, its
// Result property (for example "oom-kill"), and whether it is failed.
func (q *Queue) unitState(unit string) (active bool, result string, failed bool, err error) {
	out, err := runCmd(q.systemctl, "--user", "show", "--property=ActiveState", "--property=Result", unit+".service")
	if err != nil {
		return false, "", false, err
	}
	return parseUnitState(out)
}

func parseUnitState(out string) (active bool, result string, failed bool, err error) {
	var state string
	for line := range strings.SplitSeq(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "ActiveState":
			state = v
		case "Result":
			result = v
		}
	}
	if state == "" {
		return false, result, false, errors.New("missing ActiveState")
	}
	return state != "inactive" && state != "failed", result, state == "failed", nil
}

// resetFailed unloads a failed transient unit after its Result was recorded.
func (q *Queue) resetFailed(unit string) {
	if _, err := runCmd(q.systemctl, "--user", "reset-failed", unit+".service"); err != nil {
		log.Printf("jobs: reset-failed unit %s: %v", unit, err)
	}
}

// unitAlive is a cheap check that a unit is still running, without asking the
// manager: whether its main process is still the one recorded, with the
// same boot, same PID start time, and still in the job's unit.
func unitAlive(r runState) bool {
	if r.Runner != runnerSystemd || r.PID <= 0 || r.PIDStart == 0 || r.BootID != bootID() {
		return false
	}
	if ProcStartTime(r.PID) != r.PIDStart {
		return false
	}
	cgroup, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", r.PID))
	return err == nil && strings.Contains(string(cgroup), r.Unit+".service")
}

// mainPID returns a unit's main PID, or 0 when it has already ended or the
// manager doesn't say.
func (q *Queue) mainPID(unit string) int {
	out, err := runCmd(q.systemctl, "--user", "show", "--property=MainPID", "--value", unit+".service")
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(out))
	return pid
}

// writeRunScript writes the script a detached job's unit runs: the job's
// sandboxed command with the same environment and log, then its exit status.
// The script empties itself, because the environment can hold secrets; the
// braces make the shell read all of it first. It traps the stop signal, which
// goes to every process in the unit, to outlive the command and record how it
// ended. Its own steps are shell builtins: the unit may not have the server's
// tools at the same paths.
func (q *Queue) writeRunScript(e *entry, cmd *exec.Cmd) error {
	envBin, err := exec.LookPath("env")
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("#!/bin/sh\n{\ntrap : TERM\n")
	fmt.Fprintf(&b, ": >%s\n", shQuote(q.file(e.job.ID, ".run")))
	if cmd.Dir != "" {
		fmt.Fprintf(&b, "cd %s || exit 126\n", shQuote(cmd.Dir))
	}
	b.WriteString(shQuote(envBin) + " -i")
	for _, kv := range cmd.Env {
		b.WriteString(" " + shQuote(kv))
	}
	b.WriteString(" " + shQuote(cmd.Path))
	for _, a := range cmd.Args[1:] {
		b.WriteString(" " + shQuote(a))
	}
	fmt.Fprintf(&b, " </dev/null >>%s 2>&1\n", shQuote(e.job.LogPath))
	fmt.Fprintf(&b, "echo $? >%s\nexit\n}\n", shQuote(q.file(e.job.ID, ".exit")))
	return os.WriteFile(q.file(e.job.ID, ".run"), []byte(b.String()), 0o700)
}

// watchStall flags the job as stalled while its log doesn't grow for
// StallSec, and returns a func that stops watching.
func (q *Queue) watchStall(e *entry) func() {
	stall := time.Duration(e.job.StallSec) * time.Second
	if stall <= 0 {
		return func() {}
	}
	stop := make(chan struct{})
	go func() {
		tick := time.NewTicker(min(max(stall/4, 100*time.Millisecond), 30*time.Second))
		defer tick.Stop()
		var size int64 = -1
		changed := q.now()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			if info, err := os.Stat(e.job.LogPath); err == nil && info.Size() != size {
				size, changed = info.Size(), q.now()
			}
			stalled := q.now().Sub(changed) >= stall
			q.mu.Lock()
			select {
			case <-stop:
				// Frozen or ended while this waited for the lock.
				q.mu.Unlock()
				return
			default:
			}
			if e.job.State == Running && e.job.Stalled != stalled {
				e.job.Stalled = stalled
				if err := q.save(e); err != nil {
					log.Printf("jobs: save job %d: %v", e.job.ID, err)
				}
				q.publish(e)
			}
			q.mu.Unlock()
		}
	}()
	return func() { close(stop) }
}

// complete ends a running job from its exit code, or from code -1 with msg
// when it never reported one. A requested stop decides the state. Callers
// hold q.mu.
func (q *Queue) complete(e *entry, code int, msg string, oomKilled bool) {
	state := Succeeded
	ran, _ := e.job.runDurationAt(q.now())
	switch {
	case e.run.StopReason != "":
		state, msg, oomKilled = e.run.StopReason, "", false
		if state == TimedOut {
			msg = timedOutMessage(e)
		}
	case code < 0 && e.job.StartedAt != nil && ran >= time.Duration(e.job.TimeoutSec)*time.Second:
		// The unit hit its own limit while no server was running.
		state, msg, oomKilled = TimedOut, timedOutMessage(e), false
	case oomKilled:
		state, msg = Failed, oomKilledMessage
	case code != 0:
		state = Failed
	}
	var codeP *int
	if code >= 0 {
		codeP = &code
	}
	e.job.OOMKilled = oomKilled
	q.finish(e, state, codeP, msg)
	q.schedule()
}

func timedOutMessage(e *entry) string {
	return fmt.Sprintf("ran past its %s time limit", time.Duration(e.job.TimeoutSec)*time.Second)
}

// finish records a job's end. Callers hold q.mu.
func (q *Queue) finish(e *entry, state State, code *int, msg string) {
	e.halt()
	q.clearMemoryWait(e)
	j := &e.job
	t := q.now()
	j.endFreeze(t)
	e.frozen = false
	j.State, j.ExitCode, j.Error, j.FinishedAt, j.Stalled = state, code, msg, &t, false
	if j.overranAt(t) {
		j.OverranEstimate = true
	}
	j.Outputs = matchArtifacts(j.Dir, j.Artifacts)
	if err := q.save(e); err != nil {
		log.Printf("jobs: save job %d: %v", j.ID, err)
	}
	for _, ext := range []string{".spec", ".run", ".exit"} {
		_ = os.Remove(q.file(j.ID, ext))
	}
	q.publish(e)
	close(e.done)
	q.prune()
}

func matchArtifacts(dir string, patterns []string) []string {
	var out []string
	for _, p := range patterns {
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		matches, _ := filepath.Glob(p)
		out = append(out, matches...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (q *Queue) publish(e *entry) {
	if q.bus != nil {
		q.bus.Publish(e.job.BoardID, EventType, q.view(e))
	}
}

// file is the path of a job's file with the given extension.
func (q *Queue) file(id int64, ext string) string {
	return filepath.Join(q.dir, strconv.FormatInt(id, 10)+ext)
}

// save writes a job's record atomically.
func (q *Queue) save(e *entry) error {
	data, err := json.MarshalIndent(record{Job: e.job, Run: e.run}, "", "  ")
	if err != nil {
		return err
	}
	path := q.file(e.job.ID, ".json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// saveSpec writes the sandbox a queued job will run in, so it can start after
// a restart. It is kept out of the record the API serves.
func (q *Queue) saveSpec(id int64, spec sandbox.Spec) error {
	data, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	path := q.file(id, ".spec")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (q *Queue) loadSpec(id int64) (sandbox.Spec, error) {
	var spec sandbox.Spec
	data, err := os.ReadFile(q.file(id, ".spec"))
	if err != nil {
		return spec, err
	}
	err = json.Unmarshal(data, &spec)
	return spec, err
}

// HistorySince is when the kept job history is complete from: every finished
// job that was dropped ended at or before it. It is zero while none has been.
func (q *Queue) HistorySince() time.Time {
	q.mu.Lock()
	defer q.mu.Unlock()
	var oldest time.Time
	finished := 0
	for _, e := range q.jobs {
		if !e.job.State.Done() || e.job.FinishedAt == nil {
			continue
		}
		finished++
		if oldest.IsZero() || e.job.FinishedAt.Before(oldest) {
			oldest = *e.job.FinishedAt
		}
	}
	// prune keeps exactly keep of them once it has had to drop one.
	if finished < keep {
		return time.Time{}
	}
	return oldest
}

// prune deletes the files of all but the newest keep finished jobs.
func (q *Queue) prune() {
	var done []int64
	for id, e := range q.jobs {
		if e.job.State.Done() {
			done = append(done, id)
		}
	}
	if len(done) <= keep {
		return
	}
	finished := func(id int64) time.Time {
		if t := q.jobs[id].job.FinishedAt; t != nil {
			return *t
		}
		return time.Time{}
	}
	slices.SortFunc(done, func(a, b int64) int {
		return cmp.Or(finished(a).Compare(finished(b)), cmp.Compare(a, b))
	})
	for _, id := range done[:len(done)-keep] {
		for _, ext := range []string{".json", ".log", ".spec", ".run", ".exit"} {
			_ = os.Remove(q.file(id, ext))
		}
		delete(q.jobs, id)
	}
}

// systemdTools returns the paths of systemd-run and systemctl when there is a
// user bus and both are installed, and "" otherwise.
func systemdTools() (run, ctl string) {
	runtime := os.Getenv("XDG_RUNTIME_DIR")
	if runtime == "" {
		return "", ""
	}
	if _, err := os.Stat(filepath.Join(runtime, "bus")); err != nil {
		return "", ""
	}
	run, err := exec.LookPath("systemd-run")
	if err != nil {
		return "", ""
	}
	ctl, err = exec.LookPath("systemctl")
	if err != nil {
		return "", ""
	}
	return run, ctl
}

// probeManager asks the user manager to answer. A bus socket isn't enough: in a
// session sandbox it is absent or reaches only the keyring, and elsewhere the
// manager behind it may not answer. systemctl and systemd-run then both fail, and a job "launched" that way would
// count as running until its deadline. It retries, as giving up costs the
// server its detached jobs until it restarts.
func probeManager(systemctl string) error {
	var out string
	var err error
	for try := range probeTries {
		if try > 0 {
			time.Sleep(probePause)
		}
		if out, err = runCmd(systemctl, "--user", "show", "--property=Version"); err == nil {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", err, strings.TrimSpace(out))
}

// runCmd runs a short command and returns its combined output.
func runCmd(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s: %w", name, err)
	}
	return string(out), nil
}

// readExit reads a job's exit status file, if it has been written in full.
func readExit(path string) (int, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	line, whole := strings.CutSuffix(string(data), "\n")
	code, err := strconv.Atoi(line)
	return code, whole && err == nil
}

// bootID identifies the running kernel, so PIDs from before a reboot never match.
func bootID() string {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// ProcStartTime is a process's start time in clock ticks since boot, or 0
// when it isn't running.
func ProcStartTime(pid int) uint64 {
	if pid <= 0 {
		return 0
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0
	}
	s := string(data)
	_, after, ok := strings.CutLast(s, ")")
	if !ok {
		return 0
	}
	fields := strings.Fields(after)
	if len(fields) < 20 {
		return 0
	}
	start, _ := strconv.ParseUint(fields[19], 10, 64)
	return start
}

// readMemAvailable returns Linux MemAvailable in bytes from /proc/meminfo.
func readMemAvailable() (int64, error) {
	data, err := os.ReadFile(meminfoPath)
	if err != nil {
		return 0, err
	}
	return parseMemAvailable(data)
}

// parseMemAvailable extracts MemAvailable in bytes from /proc/meminfo content.
func parseMemAvailable(data []byte) (int64, error) {
	for line := range strings.SplitSeq(string(data), "\n") {
		rest, ok := strings.CutPrefix(line, "MemAvailable:")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 1 {
			return 0, errors.New("meminfo: MemAvailable has no value")
		}
		val, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil || val < 0 {
			return 0, fmt.Errorf("meminfo: invalid MemAvailable %q", fields[0])
		}
		unit := "kB"
		if len(fields) >= 2 {
			unit = fields[1]
		}
		switch strings.ToLower(unit) {
		case "kb":
			return val * 1024, nil
		case "mb":
			return val * 1024 * 1024, nil
		case "gb":
			return val * 1024 * 1024 * 1024, nil
		case "b":
			return val, nil
		default:
			return 0, fmt.Errorf("meminfo: unknown MemAvailable unit %q", unit)
		}
	}
	return 0, errors.New("meminfo: MemAvailable not found")
}

// unitCgroupOOMKilled reads the unit's cgroup v2 memory.events file, if
// readable, and reports whether oom_kill is greater than zero.
func unitCgroupOOMKilled(r runState) bool {
	if r.Runner != runnerSystemd || r.PID <= 0 || r.PIDStart == 0 || r.BootID != bootID() {
		return false
	}
	if ProcStartTime(r.PID) != r.PIDStart {
		return false
	}
	cgroup, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", r.PID))
	if err != nil || !strings.Contains(string(cgroup), r.Unit+".service") {
		return false
	}
	rel := cgroupV2Path(string(cgroup))
	if rel == "" {
		return false
	}
	events, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", rel, "memory.events"))
	if err != nil {
		return false
	}
	return parseOOMKillCount(events) > 0
}

// cgroupV2Path returns the cgroup v2 relative path from /proc/<pid>/cgroup
// content, or "" if absent or unsafe.
func cgroupV2Path(content string) string {
	for line := range strings.SplitSeq(content, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "0::/")
		if !ok || rest == "" {
			continue
		}
		clean := filepath.Clean(rest)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || filepath.IsAbs(clean) {
			return ""
		}
		return clean
	}
	return ""
}

// parseOOMKillCount returns the oom_kill count from cgroup v2 memory.events.
func parseOOMKillCount(data []byte) int64 {
	for line := range strings.SplitSeq(string(data), "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "oom_kill ")
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
		if err == nil && n >= 0 {
			return n
		}
	}
	return 0
}

// shQuote quotes s for a POSIX shell.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// exitCode is the process's exit code, 128+signal for a killed one, or -1
// when it never ran.
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee interface {
		ExitCode() int
		Sys() any
	}
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	}
	return -1
}
