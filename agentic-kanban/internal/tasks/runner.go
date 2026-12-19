package tasks

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/jsonc"
	"github.com/jmelahman/kanban/internal/kanbantoml"
	"github.com/jmelahman/kanban/internal/sandbox"
)

// substituteVSCodeVars replaces a small set of VS Code task variables with
// their container-side equivalents.
func substituteVSCodeVars(s, workspaceFolder string) string {
	if s == "" {
		return s
	}
	r := strings.NewReplacer(
		"${workspaceFolder}", workspaceFolder,
		"${workspaceRoot}", workspaceFolder,
		"${workspaceFolderBasename}", filepath.Base(workspaceFolder),
	)
	return r.Replace(s)
}

// resolveContainerPath substitutes VS Code variables in a path and forces it
// to be absolute, defaulting to workspaceFolder, so a relative cwd can't
// resolve against the server's own directory.
func resolveContainerPath(p, workspaceFolder string) string {
	p = substituteVSCodeVars(strings.TrimSpace(p), workspaceFolder)
	if p == "" {
		return workspaceFolder
	}
	if !filepath.IsAbs(p) {
		return filepath.Join(workspaceFolder, p)
	}
	return p
}

// VSCodeTask is the parsed-down subset of a tasks.json entry.
type VSCodeTask struct {
	Label   string            `json:"label"`
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Cwd     string            `json:"cwd"`
	Env     map[string]string `json:"env"`
}

// vsTasksFile mirrors the on-disk shape of .vscode/tasks.json.
type vsTasksFile struct {
	Version string            `json:"version"`
	Tasks   []vsTaskRaw       `json:"tasks"`
	Inputs  []json.RawMessage `json:"inputs,omitempty"`
}

type vsTaskRaw struct {
	Label   string   `json:"label"`
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	// Task-provider fields; see resolveCommand.
	Script   string `json:"script"`   // npm
	Path     string `json:"path"`     // npm
	Task     string `json:"task"`     // gulp, grunt, jake, rake
	Tsconfig string `json:"tsconfig"` // typescript
	Option   string `json:"option"`   // typescript
	Options  struct {
		Cwd string            `json:"cwd"`
		Env map[string]string `json:"env"`
	} `json:"options"`
}

// vsLaunchFile mirrors .vscode/launch.json (only program/args used).
type vsLaunchFile struct {
	Version        string           `json:"version"`
	Configurations []vsLaunchConfig `json:"configurations"`
}

type vsLaunchConfig struct {
	Name    string            `json:"name"`
	Program string            `json:"program"`
	Args    []string          `json:"args"`
	Cwd     string            `json:"cwd"`
	Env     map[string]string `json:"env"`
}

// separatorLabel matches dummy entries some launch.json files use as visual
// section headers in the VS Code Run/Debug sidebar (e.g. "--- Tasks ---").
// They aren't real runnable configs and should be hidden from the catalog.
var separatorLabel = regexp.MustCompile(`^-{2,}.*-{2,}$`)

// Discover walks the worktree looking for VS Code tasks/launch entries.
// Returns parsed entries plus human-readable warnings for any parse failures
// so they can be surfaced to the user instead of silently dropped.
func Discover(worktreePath string) ([]VSCodeTask, []string, error) {
	var out []VSCodeTask
	var warnings []string

	tasksPath := filepath.Join(worktreePath, ".vscode", "tasks.json")
	if data, err := os.ReadFile(tasksPath); err == nil {
		var file vsTasksFile
		if err := json.Unmarshal(jsonc.Strip(data), &file); err != nil {
			msg := fmt.Sprintf(".vscode/tasks.json: %v", err)
			log.Print(msg)
			warnings = append(warnings, msg)
		} else {
			for i, t := range file.Tasks {
				if t.Label == "" {
					t.Label = defaultLabel(t)
				}
				if separatorLabel.MatchString(strings.TrimSpace(t.Label)) {
					continue
				}
				// Resolve before dropping unlabeled entries: a typed task with
				// no label only lacks one because it's malformed or of an
				// unsupported type, and that deserves a warning.
				command, args, cwd, ok, err := resolveCommand(t, worktreePath)
				if err != nil {
					name := fmt.Sprintf("%q", t.Label)
					if t.Label == "" {
						name = fmt.Sprintf("#%d", i+1)
					}
					msg := fmt.Sprintf(".vscode/tasks.json: task %s: %v", name, err)
					log.Print(msg)
					warnings = append(warnings, msg)
					continue
				}
				if !ok || t.Label == "" {
					continue
				}
				out = append(out, VSCodeTask{
					Label:   t.Label,
					Command: command,
					Args:    args,
					Cwd:     cwd,
					Env:     t.Options.Env,
				})
			}
		}
	}

	launchPath := filepath.Join(worktreePath, ".vscode", "launch.json")
	if data, err := os.ReadFile(launchPath); err == nil {
		var file vsLaunchFile
		if err := json.Unmarshal(jsonc.Strip(data), &file); err != nil {
			msg := fmt.Sprintf(".vscode/launch.json: %v", err)
			log.Print(msg)
			warnings = append(warnings, msg)
		} else {
			for _, c := range file.Configurations {
				if c.Program == "" {
					continue
				}
				if separatorLabel.MatchString(strings.TrimSpace(c.Name)) {
					continue
				}
				out = append(out, VSCodeTask{
					Label:   c.Name,
					Command: c.Program,
					Args:    c.Args,
					Cwd:     c.Cwd,
					Env:     c.Env,
				})
			}
		}
	}
	return out, warnings, nil
}

// PortFor returns the container port for a task label, sourced from the
// merged kanban config: the user file layered over the board's project dir,
// layered over <worktree>/.kanban.toml. projectPath may be empty or equal to
// worktreePath when the board isn't scoped to a monorepo subproject.
func PortFor(worktreePath, projectPath, label string) (int, bool) {
	return kanbantoml.LoadFrom(worktreePath, projectPath).PortFor(label)
}

// Sandboxes is what the runner needs from the session manager.
type Sandboxes interface {
	// Sandbox returns a running session's sandbox, or nil.
	Sandbox(sessionID int64) *sandbox.Sandbox
	// SandboxRunning reports whether a sandbox id is live.
	SandboxRunning(id string) bool
}

// Runner manages task executions in session sandboxes.
type Runner struct {
	store     *db.Store
	sandboxes Sandboxes
	hooks     *hooks.Runner

	mu       sync.Mutex
	channels map[int64]*broadcastChan
	// closedOrder tracks retired closed channels in insertion order so their
	// retained output history stays bounded. See retireChannel.
	closedOrder []int64

	// live holds the runs this process is watching: Start's output goroutine
	// records their exit. Any other run the DB calls running was started by
	// an earlier server process, and nothing will ever record its exit, so
	// Stop and Reconcile close it out instead.
	// liveMu is held across the row insert in Start so Reconcile never sees
	// a new run before it's marked live.
	liveMu sync.Mutex
	live   map[int64]bool

	// execState, stopExec and containerRunning back Reconcile and Stop.
	// execState is nil by default: a run no live goroutine watches belonged
	// to an earlier server, whose sandboxes ended with it. Tests swap in
	// stubs.
	execState        func(ctx context.Context, execID string) (running bool, exitCode *int, err error)
	stopExec         func(ctx context.Context, containerID string, runID int64) error
	containerRunning func(ctx context.Context, containerID string) (bool, error)
}

// execInspectTimeout bounds each exec inspect Reconcile makes, so a hung
// daemon can't stall the polled task-run list.
const execInspectTimeout = 2 * time.Second

// maxRetainedClosedChannels bounds completed runs whose output history stays
// available for later subscribers (the UI opens /output after a run ends).
// Each channel keeps up to 1000 lines.
const maxRetainedClosedChannels = 32

func NewRunner(store *db.Store, sb Sandboxes, h *hooks.Runner) *Runner {
	r := &Runner{store: store, sandboxes: sb, hooks: h, channels: map[int64]*broadcastChan{}, live: map[int64]bool{}}
	if sb != nil {
		r.containerRunning = func(_ context.Context, id string) (bool, error) { return sb.SandboxRunning(id), nil }
	}
	r.stopExec = func(ctx context.Context, _ string, runID int64) error {
		out, err := exec.CommandContext(ctx, "sh", "-c", stopScript(runID)).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	return r
}

func (r *Runner) isLive(id int64) bool {
	r.liveMu.Lock()
	defer r.liveMu.Unlock()
	return r.live[id]
}

// Start launches a task in the session's sandbox; output is streamed via
// Subscribe.
func (r *Runner) Start(ctx context.Context, sess *db.Session, task VSCodeTask) (*db.TaskRun, error) {
	var sb *sandbox.Sandbox
	if r.sandboxes != nil {
		sb = r.sandboxes.Sandbox(sess.ID)
	}
	if sb == nil || sess.ContainerID == nil || *sess.ContainerID != sb.ID {
		return nil, errors.New("session not running")
	}
	// The agent's working directory as the session was started: the
	// worktree, descended into the board's project_dir. ${workspaceFolder}
	// in a task must resolve to the same place the task is run from, or a
	// relative cwd lands in the wrong tree.
	workspaceFolder := sess.WorkspaceDir()
	cwd := resolveContainerPath(task.Cwd, workspaceFolder)

	full := strings.TrimSpace(task.Command + " " + strings.Join(task.Args, " "))
	tr := &db.TaskRun{SessionID: sess.ID, TaskLabel: task.Label, Command: full, Status: db.TaskRunStatusRunning}
	r.liveMu.Lock()
	if err := r.store.CreateTaskRun(ctx, tr); err != nil {
		r.liveMu.Unlock()
		return nil, err
	}
	bc := r.getOrCreateChannel(tr.ID)
	r.live[tr.ID] = true
	r.liveMu.Unlock()
	started := false
	defer func() {
		if !started {
			r.liveMu.Lock()
			delete(r.live, tr.ID)
			r.liveMu.Unlock()
			bc.close()
			r.retireChannel(tr.ID, bc)
		}
	}()

	env := make([]string, 0, len(task.Env)+1)
	for k, v := range task.Env {
		if k == taskRunEnv {
			continue // Stop relies on the marker below being the only one.
		}
		env = append(env, fmt.Sprintf("%s=%s", k, substituteVSCodeVars(v, workspaceFolder)))
	}
	// Stop finds the run's processes by this marker; see stopScript.
	env = append(env, taskRunMarker(tr.ID))

	// The run outlives the request that started it.
	cmd, err := sb.Command(context.Background(), []string{"sh", "-c", full}, cwd, env)
	if err != nil {
		r.abandon(ctx, tr.ID)
		return nil, err
	}
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw
	if err := cmd.Start(); err != nil {
		r.abandon(ctx, tr.ID)
		return nil, err
	}
	execID := "pid:" + strconv.Itoa(cmd.Process.Pid)
	if err := r.store.SetTaskRunExecID(ctx, tr.ID, execID); err != nil {
		log.Printf("task run %d: record pid: %v", tr.ID, err)
	}
	tr.ExecID = &execID

	started = true

	go func() {
		readDone := make(chan struct{})
		go func() {
			defer close(readDone)
			reader := bufio.NewReader(pr)
			for {
				line, err := reader.ReadBytes('\n')
				if len(line) > 0 {
					bc.publish(string(line))
				}
				if err != nil {
					if !errors.Is(err, io.EOF) {
						log.Printf("task %d read: %v", tr.ID, err)
					}
					break
				}
			}
		}()
		werr := cmd.Wait()
		pw.Close()
		<-readDone
		exitCode := exitCodeOf(werr)
		_, _ = r.store.FinishTaskRun(context.Background(), tr.ID, db.TaskRunStatusExited, &exitCode)
		r.liveMu.Lock()
		delete(r.live, tr.ID)
		r.liveMu.Unlock()
		bc.close()
		r.retireChannel(tr.ID, bc)

		boardID := boardIDForSession(context.Background(), r.store, sess.ID)
		r.hooks.Fire(boardID, hooks.EventTaskExited, map[string]string{
			"session_id": strconv.FormatInt(sess.ID, 10),
			"task_label": task.Label,
			"exit_code":  strconv.Itoa(exitCode),
		})
	}()

	boardID := boardIDForSession(ctx, r.store, sess.ID)
	r.hooks.Fire(boardID, hooks.EventTaskStarted, map[string]string{
		"session_id": strconv.FormatInt(sess.ID, 10),
		"task_label": task.Label,
	})
	return tr, nil
}

// abandon closes a run Start couldn't get going, as exited -1. It outlives
// ctx: Start usually fails because the request was cancelled, and the row
// must not be left running.
func (r *Runner) abandon(ctx context.Context, id int64) {
	code := -1
	if _, err := r.store.FinishTaskRun(context.WithoutCancel(ctx), id, db.TaskRunStatusExited, &code); err != nil {
		log.Printf("task run %d: record failed start: %v", id, err)
	}
}

// taskRunEnv is the environment variable Start tags every run's process with.
const taskRunEnv = "KANBAN_TASK_RUN"

func taskRunMarker(id int64) string { return fmt.Sprintf("%s=%d", taskRunEnv, id) }

// stopScript SIGTERMs every process whose environment carries the run's
// marker, plus all of their descendants. A task's children can leave its
// process group (a dev server daemonizing, a job-control shell), so
// signaling only the shell would orphan
// grandchildren like `wgo`, `npm`, or `node` — they'd keep running and hold the
// stdout pipe open, blocking the Start goroutine from ever marking the run
// exited. The marker is inherited by every descendant, reparented orphans
// included; the descendant walk catches children that dropped it (`sudo`,
// `env -i`) while they're still under a marked parent.
//
// See REGRESSIONS.md: "Task stop can't use the shell's PID".
func stopScript(id int64) string {
	return fmt.Sprintf(`m='%s'
all=' '
tbl=''
for s in /proc/[0-9]*/status; do
  p=${s%%/status}; p=${p##*/}
  [ "$p" = "$$" ] && continue
  pp=$(awk '/^PPid:/{print $2; exit}' "$s" 2>/dev/null)
  [ -n "$pp" ] || continue
  tbl="$tbl $p:$pp"
  if tr '\0' '\n' <"/proc/$p/environ" 2>/dev/null | grep -qxF "$m"; then
    all="$all$p "
  fi
done
[ "$all" = ' ' ] && exit 0
grew=1
while [ "$grew" = 1 ]; do
  grew=0
  for e in $tbl; do
    p=${e%%:*}; pp=${e#*:}
    case "$all" in *" $p "*) continue ;; esac
    case "$all" in *" $pp "*) all="$all$p "; grew=1 ;; esac
  done
  # next pass, until no new descendant turns up
done
kill -TERM $all 2>/dev/null
exit 0`, taskRunMarker(id))
}

// Stop sends SIGTERM to every process belonging to the run. A run this
// process is watching gets its exit recorded by Start's goroutine once its
// output ends; any other run (orphaned by a server restart, or whose
// container is gone) is marked stopped here, since nothing else will.
//
// See REGRESSIONS.md: "task_runs rows outlive the process watching them".
func (r *Runner) Stop(ctx context.Context, sess *db.Session, tr *db.TaskRun) error {
	if tr.Status != db.TaskRunStatusRunning {
		return nil
	}
	if sess.ContainerID != nil && *sess.ContainerID != "" {
		if err := r.stopExec(ctx, *sess.ContainerID, tr.ID); err != nil {
			// The row may point at a container that's gone (removed while
			// the server was down). Nothing can be running in it then, so
			// close the orphan instead of failing. A live run's goroutine
			// records its own end.
			if r.isLive(tr.ID) || !r.containerGone(ctx, *sess.ContainerID) {
				return fmt.Errorf("stop task run %d: %w", tr.ID, err)
			}
		} else if r.isLive(tr.ID) {
			return nil
		}
	}
	_, err := r.store.FinishTaskRun(ctx, tr.ID, db.TaskRunStatusStopped, nil)
	return err
}

// containerGone reports whether the daemon definitively says the container
// isn't running. An inspect error is not evidence.
func (r *Runner) containerGone(ctx context.Context, containerID string) bool {
	if r.containerRunning == nil {
		return false
	}
	running, err := r.containerRunning(ctx, containerID)
	return err == nil && !running
}

// Reconcile closes out a session's orphaned task runs. Runs this process is
// watching are left to Start's goroutine; any other running row was started
// by an earlier server process and nothing will record its exit. Without an
// execState probe (the default: an earlier server's sandboxes ended with
// it) such a row is marked stopped; with one, it is closed once the probe
// says the run ended, and an error means "unknown" and leaves the row be.
//
// See REGRESSIONS.md: "task_runs rows outlive the process watching them".
func (r *Runner) Reconcile(ctx context.Context, sess *db.Session) error {
	runs, err := r.store.ListTaskRuns(ctx, sess.ID)
	if err != nil {
		return err
	}
	hasContainer := sess.ContainerID != nil && *sess.ContainerID != ""
	for _, tr := range runs {
		if tr.Status != db.TaskRunStatusRunning || r.isLive(tr.ID) {
			continue
		}
		status, exitCode := db.TaskRunStatusStopped, (*int)(nil)
		if hasContainer && tr.ExecID != nil && *tr.ExecID != "" && r.execState != nil {
			ictx, cancel := context.WithTimeout(ctx, execInspectTimeout)
			running, code, err := r.execState(ictx, *tr.ExecID)
			cancel()
			if err != nil {
				log.Printf("task run %d: inspect exec %s: %v", tr.ID, *tr.ExecID, err)
				continue
			}
			if running {
				continue
			}
			if code != nil {
				status, exitCode = db.TaskRunStatusExited, code
			}
		}
		if _, err := r.store.FinishTaskRun(ctx, tr.ID, status, exitCode); err != nil {
			return err
		}
	}
	return nil
}

// Subscribe returns a channel of output lines and a cancel func. Unknown or
// already-evicted runs get an already-closed channel so callers don't leak a
// channel/history entry by subscribing to an arbitrary ID. A live run that
// hasn't registered its channel yet joins the channel Start is about to use.
func (r *Runner) Subscribe(taskRunID int64) (<-chan string, func()) {
	r.mu.Lock()
	bc := r.channels[taskRunID]
	r.mu.Unlock()
	if bc == nil && r.isLive(taskRunID) {
		bc = r.getOrCreateChannel(taskRunID)
	}
	if bc == nil {
		ch := make(chan string)
		close(ch)
		return ch, func() {}
	}
	return bc.subscribe()
}

func boardIDForSession(ctx context.Context, store *db.Store, sessionID int64) *int64 {
	sess, err := store.GetSession(ctx, sessionID)
	if err != nil {
		return nil
	}
	t, err := store.GetTicket(ctx, sess.TicketID)
	if err != nil {
		return nil
	}
	return &t.BoardID
}

func (r *Runner) getOrCreateChannel(id int64) *broadcastChan {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.channels[id]; ok {
		return c
	}
	c := newBroadcastChan()
	r.channels[id] = c
	return c
}

// retireChannel keeps a closed channel's history available for replay by
// later subscribers, but evicts the oldest closed channels once more than
// maxRetainedClosedChannels are retained.
func (r *Runner) retireChannel(id int64, c *broadcastChan) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.channels[id] != c {
		return
	}
	r.closedOrder = append(r.closedOrder, id)
	for len(r.closedOrder) > maxRetainedClosedChannels {
		old := r.closedOrder[0]
		r.closedOrder = r.closedOrder[1:]
		if old == id {
			continue
		}
		if oc, ok := r.channels[old]; ok && oc.isClosed() {
			delete(r.channels, old)
		}
	}
}

// broadcastChan: simple fan-out of strings to multiple subscribers.
type broadcastChan struct {
	mu      sync.Mutex
	subs    []chan string
	history []string
	closed  bool
}

func newBroadcastChan() *broadcastChan { return &broadcastChan{} }

func (b *broadcastChan) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

func (b *broadcastChan) publish(s string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.history = append(b.history, s)
	if len(b.history) > 1000 {
		b.history = b.history[len(b.history)-1000:]
	}
	for _, sub := range b.subs {
		select {
		case sub <- s:
		default:
		}
	}
}

func (b *broadcastChan) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for _, sub := range b.subs {
		close(sub)
	}
	b.subs = nil
}

func (b *broadcastChan) subscribe() (<-chan string, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ch := make(chan string, 64)
	for _, h := range b.history {
		select {
		case ch <- h:
		default:
		}
	}
	if b.closed {
		close(ch)
		return ch, func() {}
	}
	b.subs = append(b.subs, ch)
	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		for i, s := range b.subs {
			if s == ch {
				b.subs = append(b.subs[:i], b.subs[i+1:]...)
				break
			}
		}
	}
}

// exitCodeOf turns cmd.Wait's error into a shell-style exit code: 128+n for
// a process killed by signal n, -1 when it couldn't be waited on.
func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return -1
	}
	if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ee.ExitCode()
}
