package jobs

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A hold keeps a resource for the user, for example while they play a game on
// the GPU that "unreal" jobs use: no job starts on it, and a running one is
// frozen until the hold ends. A hold belongs to a process and ends with it.
const (
	// holdsFile is not *.json, which Load reads as job records.
	holdsFile = "holds.state"
	// HoldReason is why a job waits while the user holds its resource.
	HoldReason = "waiting: you are playing"
	// defaultHoldPoll is how often holders are checked.
	defaultHoldPoll = 500 * time.Millisecond
	// freezeAllowance is added to a unit's RuntimeMaxSec. systemd counts
	// frozen time against it and can't change it later, so without this a
	// held job would be killed at its limit while frozen. The server's own
	// timer enforces the real limit, and leaves frozen time out.
	freezeAllowance = 12 * time.Hour
)

// Hold is one process's claim on a resource.
type Hold struct {
	Resource string `json:"resource"`
	PID      int    `json:"pid"`
	// PIDStart (/proc/<pid>/stat field 22) and BootID keep a reused PID from
	// extending the hold.
	PIDStart  uint64    `json:"pid_start"`
	BootID    string    `json:"boot_id"`
	CreatedAt time.Time `json:"created_at"`
}

// alive reports whether the holder still runs. A zombie does not.
func (h Hold) alive() bool {
	if h.BootID != bootID() || procStartTime(h.PID) != h.PIDStart {
		return false
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", h.PID))
	if err != nil {
		return false
	}
	_, after, ok := strings.CutLast(string(data), ")")
	fields := strings.Fields(after)
	return ok && len(fields) > 0 && fields[0] != "Z" && fields[0] != "X"
}

// Hold holds resource for as long as process pid runs. pidStart, when not 0,
// is the start time the caller saw for pid; a different one means the caller's
// PIDs are not the server's (a PID namespace). Who may hold is the API's
// concern.
func (q *Queue) Hold(resource string, pid int, pidStart uint64) (Hold, error) {
	if resource == "" {
		return Hold{}, errors.New("a hold needs a resource")
	}
	h := Hold{Resource: resource, PID: pid, PIDStart: procStartTime(pid), BootID: bootID()}
	if pid <= 1 || h.PIDStart == 0 || !h.alive() {
		return Hold{}, fmt.Errorf("no running process %d to hold %s for", pid, resource)
	}
	if pidStart != 0 && pidStart != h.PIDStart {
		return Hold{}, fmt.Errorf("process %d on the server is not the one you mean (are you in a PID namespace?)", pid)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return Hold{}, errors.New("the job queue is closed")
	}
	h.CreatedAt = q.now()
	holds := slices.DeleteFunc(slices.Clone(q.holds), func(o Hold) bool { return o.Resource == resource && o.PID == pid })
	if err := q.saveHolds(append(holds, h)); err != nil {
		return Hold{}, fmt.Errorf("save hold: %w", err)
	}
	q.applyHolds(true)
	return h, nil
}

// Release ends every hold on resource and returns how many there were.
func (q *Queue) Release(resource string) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return 0, errors.New("the job queue is closed")
	}
	holds := slices.DeleteFunc(slices.Clone(q.holds), func(h Hold) bool { return h.Resource == resource })
	n := len(q.holds) - len(holds)
	if n == 0 {
		return 0, nil
	}
	if err := q.saveHolds(holds); err != nil {
		return 0, fmt.Errorf("save holds: %w", err)
	}
	q.applyHolds(true)
	return n, nil
}

// saveHolds replaces the holds, on disk first. Callers hold q.mu.
func (q *Queue) saveHolds(holds []Hold) error {
	data, err := json.Marshal(holds)
	if err != nil {
		return err
	}
	path := filepath.Join(q.dir, holdsFile)
	if err := os.WriteFile(path+".tmp", data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return err
	}
	q.holds = holds
	return nil
}

func (q *Queue) loadHolds() {
	data, err := os.ReadFile(filepath.Join(q.dir, holdsFile))
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err == nil {
		err = json.Unmarshal(data, &q.holds)
	}
	if err != nil {
		log.Printf("jobs: read holds: %v", err)
	}
}

// held reports whether a live process holds resource. Callers hold q.mu.
func (q *Queue) held(resource string) bool {
	return resource != "" && slices.ContainsFunc(q.holds, func(h Hold) bool {
		return h.Resource == resource && h.alive()
	})
}

// applyHolds drops the holds of ended processes, freezes or thaws running jobs
// to match, and reschedules. Callers hold q.mu.
func (q *Queue) applyHolds(alwaysPublish bool) {
	if q.closed {
		return
	}
	live := slices.DeleteFunc(slices.Clone(q.holds), func(h Hold) bool { return !h.alive() })
	if len(live) != len(q.holds) {
		if err := q.saveHolds(live); err != nil {
			// The dead holders hold nothing either way.
			log.Printf("jobs: save holds: %v", err)
		}
	}
	for _, e := range q.jobs {
		if e.job.State != Running {
			continue
		}
		// A job being stopped must run to be able to end.
		switch want := e.run.StopReason == "" && q.held(e.job.Resource); {
		case want && !e.frozen:
			q.freeze(e)
		case !want && e.job.FrozenAt != nil:
			q.thaw(e)
		}
	}
	q.scheduleJobs(alwaysPublish)
}

// armHoldPoll keeps checking while there is a hold to end or a job to thaw.
// Callers hold q.mu.
func (q *Queue) armHoldPoll() {
	needed := len(q.holds) > 0
	for _, e := range q.jobs {
		needed = needed || (e.job.State == Running && e.job.FrozenAt != nil)
	}
	if !needed || q.closed {
		if q.holdTimer != nil {
			q.holdTimer.Stop()
			q.holdTimer = nil
		}
		return
	}
	if q.holdTimer != nil {
		return
	}
	q.holdTimer = time.AfterFunc(q.holdPoll, func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		q.holdTimer = nil
		q.applyHolds(false)
	})
}

// freeze stops a running job's processes and its clocks: time limit, stall
// watch and overrun notice. A frozen job keeps its memory and its resource.
// Callers hold q.mu.
func (q *Queue) freeze(e *entry) {
	if e.pause == nil {
		return
	}
	if _, ended := readExit(q.file(e.job.ID, ".exit")); ended {
		return
	}
	e.disarm()
	// Saved before freezing, so a server that dies here still thaws the job.
	if e.job.FrozenAt == nil {
		now := q.now()
		e.job.FrozenAt = &now
	}
	e.job.WaitReason, e.job.Stalled = HoldReason, false
	if err := q.save(e); err != nil {
		log.Printf("jobs: save job %d: %v", e.job.ID, err)
	}
	if err := e.pause(true); err != nil {
		log.Printf("jobs: freeze job %d: %v", e.job.ID, err)
		// The next poll tries again; meanwhile the job runs and is timed.
		q.thaw(e)
		return
	}
	e.frozen = true
	q.publish(e)
}

// thaw lets a frozen job run on and restarts its clocks. If it fails, the job
// stays marked frozen and the next poll tries again. Callers hold q.mu.
func (q *Queue) thaw(e *entry) {
	if e.pause != nil {
		if err := e.pause(false); err != nil {
			log.Printf("jobs: thaw job %d: %v", e.job.ID, err)
			return
		}
	}
	e.frozen = false
	e.job.endFreeze(q.now())
	e.job.WaitReason = ""
	if err := q.save(e); err != nil {
		log.Printf("jobs: save job %d: %v", e.job.ID, err)
	}
	q.arm(e)
	q.publish(e)
}

// endFreeze adds a finished frozen stretch to the job's total.
func (j *Job) endFreeze(now time.Time) {
	if j.FrozenAt == nil {
		return
	}
	j.FrozenMS += max(now.Sub(*j.FrozenAt), 0).Milliseconds()
	j.FrozenAt = nil
}

// pauseUnit freezes or thaws every process in a transient unit.
func (q *Queue) pauseUnit(unit string) func(bool) error {
	return func(pause bool) error {
		verb := "thaw"
		if pause {
			verb = "freeze"
		}
		out, err := runCmd(q.systemctl, "--user", verb, unit+".service")
		if err != nil {
			return fmt.Errorf("%w: %s", err, strings.TrimSpace(out))
		}
		return nil
	}
}
