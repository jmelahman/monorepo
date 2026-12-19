// Package jobs runs long, queued commands for sessions: builds, renders,
// test suites. Each job names a resource ("unreal", "gpu"), and jobs on one
// resource run one at a time in the order they were submitted, so two agents
// never fight over the same editor. A job runs in a copy of the submitting
// session's sandbox, so it can do no more than the session could, and it
// outlives the session.
//
// Every job has a time limit and an optional stall limit: a job whose log
// hasn't grown for that long is flagged as stalled (not killed), so whoever
// watches it can look. Jobs live in <dir>/<id>.json and <id>.log, written as
// they change. Jobs don't survive a server restart, because their sandboxes
// end with the server; the next server marks them failed.
package jobs

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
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
	// log doesn't grow for that long (0: never).
	TimeoutSec int `json:"timeout_sec"`
	StallSec   int `json:"stall_sec,omitempty"`
	// Artifacts are glob patterns, relative to Dir, matched when the job ends;
	// Outputs are the files they matched.
	Artifacts []string `json:"artifacts,omitempty"`
	Outputs   []string `json:"outputs,omitempty"`

	State    State  `json:"state"`
	ExitCode *int   `json:"exit_code,omitempty"`
	Error    string `json:"error,omitempty"`
	// Stalled is set while the log hasn't grown for StallSec.
	Stalled bool `json:"stalled,omitempty"`
	// Position is how many jobs are ahead of a queued one on its resource.
	Position int `json:"position,omitempty"`

	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	// LogPath is the job's combined stdout and stderr.
	LogPath string `json:"log_path"`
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
	Artifacts []string
	// Sandbox is the session's sandbox the job runs in a copy of.
	Sandbox *sandbox.Sandbox
}

// Queue holds every job and runs them.
type Queue struct {
	dir string
	bus eventbus.Publisher
	now func() time.Time

	mu     sync.Mutex
	jobs   map[int64]*entry
	nextID int64
	closed bool
}

type entry struct {
	job  Job
	sb   *sandbox.Sandbox
	done chan struct{}
	// cancel asks a running job to stop; set once it starts.
	cancel func(State)
}

// Open loads the jobs in dir, creating it if needed. Jobs left queued or
// running by an earlier server are marked failed.
func Open(dir string, bus eventbus.Publisher) (*Queue, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	q := &Queue{dir: dir, bus: bus, now: time.Now, jobs: map[int64]*entry{}, nextID: 1}
	names, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		var j Job
		if err := json.Unmarshal(data, &j); err != nil || j.ID == 0 {
			log.Printf("jobs: skipping %s: %v", name, err)
			continue
		}
		e := &entry{job: j, done: make(chan struct{})}
		if !j.State.Done() {
			e.job.State = Failed
			e.job.Error = "the server restarted while the job was " + string(j.State)
			t := q.now()
			e.job.FinishedAt = &t
			if err := q.save(&e.job); err != nil {
				return nil, err
			}
		}
		close(e.done)
		q.jobs[j.ID] = e
		q.nextID = max(q.nextID, j.ID+1)
	}
	q.prune()
	return q, nil
}

// Close cancels every job and waits for running ones to end.
func (q *Queue) Close() {
	q.mu.Lock()
	q.closed = true
	var running []*entry
	for _, e := range q.jobs {
		switch e.job.State {
		case Queued:
			q.finish(e, Canceled, nil, "the server stopped")
		case Running:
			e.cancel(Canceled)
			running = append(running, e)
		case Succeeded, Failed, TimedOut, Canceled:
			// Already over.
		}
	}
	q.mu.Unlock()
	for _, e := range running {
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
	for _, p := range s.Artifacts {
		if _, err := filepath.Match(p, ""); err != nil {
			return Job{}, fmt.Errorf("artifact pattern %q: %w", p, err)
		}
	}
	dir := s.Dir
	if dir == "" {
		dir = s.Sandbox.Spec.Dir
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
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
			Artifacts:  s.Artifacts,
			State:      Queued,
			CreatedAt:  q.now(),
			LogPath:    filepath.Join(q.dir, strconv.FormatInt(id, 10)+".log"),
		},
		sb:   &sandbox.Sandbox{ID: "job-" + strconv.FormatInt(id, 10), Spec: s.Sandbox.Spec},
		done: make(chan struct{}),
	}
	q.jobs[id] = e
	if err := q.save(&e.job); err != nil {
		delete(q.jobs, id)
		return Job{}, err
	}
	q.publish(e)
	q.schedule()
	return q.view(e), nil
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

// Filter picks jobs for List. Zero fields match everything.
type Filter struct {
	BoardID  int64
	TicketID int64
	Resource string
	// Active keeps only queued and running jobs.
	Active bool
	Limit  int
}

// List returns the jobs that match f, newest first.
func (q *Queue) List(f Filter) []Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []Job
	for _, e := range q.jobs {
		j := &e.job
		if (f.BoardID != 0 && j.BoardID != f.BoardID) ||
			(f.TicketID != 0 && j.TicketID != f.TicketID) ||
			(f.Resource != "" && j.Resource != f.Resource) ||
			(f.Active && j.State.Done()) {
			continue
		}
		out = append(out, q.view(e))
	}
	slices.SortFunc(out, func(a, b Job) int { return cmp.Compare(b.ID, a.ID) })
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out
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
		e.cancel(Canceled)
	case Succeeded, Failed, TimedOut, Canceled:
		// Already over.
	}
	q.mu.Unlock()
	if running {
		<-e.done
	}
	return q.snapshot(e), nil
}

// snapshot reads the entry held by Wait or Cancel even after pruning.
// See REGRESSIONS.md: "Job retention follows completion order".
func (q *Queue) snapshot(e *entry) Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.view(e)
}

// view is a job as callers see it. Callers hold q.mu.
func (q *Queue) view(e *entry) Job {
	j := e.job
	j.Env = slices.Clone(j.Env)
	j.Artifacts = slices.Clone(j.Artifacts)
	j.Outputs = slices.Clone(j.Outputs)
	if j.State == Queued {
		for _, o := range q.jobs {
			if o.job.Resource == j.Resource && j.Resource != "" && o.job.ID < j.ID && !o.job.State.Done() {
				j.Position++
			}
		}
	}
	return j
}

// schedule starts every queued job whose resource is free, oldest first.
// Callers hold q.mu.
func (q *Queue) schedule() {
	if q.closed {
		return
	}
	busy := map[string]bool{}
	var queued []*entry
	for _, e := range q.jobs {
		switch e.job.State {
		case Running:
			busy[e.job.Resource] = true
		case Queued:
			queued = append(queued, e)
		case Succeeded, Failed, TimedOut, Canceled:
			// Already over.
		}
	}
	slices.SortFunc(queued, func(a, b *entry) int { return cmp.Compare(a.job.ID, b.job.ID) })
	for _, e := range queued {
		r := e.job.Resource
		if r != "" && busy[r] {
			continue
		}
		if r != "" {
			busy[r] = true
		}
		q.start(e)
	}
	// Queue positions moved: tell watchers of the jobs still waiting.
	for _, e := range queued {
		if e.job.State == Queued {
			q.publish(e)
		}
	}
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
	// The job's own timer ends it, not a context.
	cmd, err := e.sb.Command(context.Background(), []string{"sh", "-c", j.Command}, j.Dir, env)
	if err != nil {
		logf.Close()
		q.finish(e, Failed, nil, "sandbox: "+err.Error())
		return
	}
	// An *os.File, not a pipe: a daemonizing child keeping a pipe open would
	// hang Wait. See REGRESSIONS.md: "Piping a daemonizing helper's stdio
	// hangs cmd.Run()".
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
	if err := q.save(j); err != nil {
		log.Printf("jobs: save job %d: %v", j.ID, err)
	}
	q.publish(e)

	pid := cmd.Process.Pid
	var once sync.Once
	stopping := make(chan State, 1)
	e.cancel = func(why State) {
		once.Do(func() {
			stopping <- why
			_ = sandbox.SignalGroup(pid, syscall.SIGTERM)
			time.AfterFunc(killGrace, func() { _ = sandbox.SignalGroup(pid, syscall.SIGKILL) })
		})
	}
	timeout := time.AfterFunc(time.Duration(j.TimeoutSec)*time.Second, func() { e.cancel(TimedOut) })
	stopWatch := q.watchStall(e)

	go func() {
		werr := cmd.Wait()
		logf.Close()
		timeout.Stop()
		stopWatch()
		code := exitCode(werr)
		state, msg := Succeeded, ""
		select {
		case state = <-stopping:
			if state == TimedOut {
				msg = fmt.Sprintf("ran past its %s time limit", time.Duration(j.TimeoutSec)*time.Second)
			}
		default:
			if code != 0 {
				state = Failed
				if code < 0 {
					msg = werr.Error()
				}
			}
		}
		// Kill anything the job left behind in its group.
		_ = sandbox.SignalGroup(pid, syscall.SIGKILL)
		var codeP *int
		if code >= 0 {
			codeP = &code
		}
		q.mu.Lock()
		defer q.mu.Unlock()
		q.finish(e, state, codeP, msg)
		q.schedule()
	}()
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
			if e.job.State == Running && e.job.Stalled != stalled {
				e.job.Stalled = stalled
				if err := q.save(&e.job); err != nil {
					log.Printf("jobs: save job %d: %v", e.job.ID, err)
				}
				q.publish(e)
			}
			q.mu.Unlock()
		}
	}()
	return func() { close(stop) }
}

// finish records a job's end. Callers hold q.mu.
func (q *Queue) finish(e *entry, state State, code *int, msg string) {
	j := &e.job
	t := q.now()
	j.State, j.ExitCode, j.Error, j.FinishedAt, j.Stalled = state, code, msg, &t, false
	j.Outputs = matchArtifacts(j.Dir, j.Artifacts)
	if err := q.save(j); err != nil {
		log.Printf("jobs: save job %d: %v", j.ID, err)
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

// save writes a job's file atomically.
func (q *Queue) save(j *Job) error {
	data, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(q.dir, strconv.FormatInt(j.ID, 10)+".json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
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
		base := filepath.Join(q.dir, strconv.FormatInt(id, 10))
		_ = os.Remove(base + ".json")
		_ = os.Remove(base + ".log")
		delete(q.jobs, id)
	}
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
