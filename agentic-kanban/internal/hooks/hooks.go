package hooks

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/sandbox"
)

const (
	EventSessionStarted      = "session.started"
	EventSessionStopped      = "session.stopped"
	EventSessionIdle         = "session.idle"
	EventSessionFinished     = "session.finished"
	EventSessionWorking      = "session.working"
	EventSessionWaiting      = "session.waiting"
	EventSessionAwaitingPerm = "session.awaiting_perm"
	EventTaskStarted         = "task.started"
	EventTaskExited          = "task.exited"
	EventPortExposed         = "port.exposed"
	EventPortClosed          = "port.closed"
	EventTicketCreated       = "ticket.created"
	EventTicketArchived      = "ticket.archived"
)

type Runner struct {
	store *db.Store
	// firing counts the Fire goroutines still running; they use the store.
	firing sync.WaitGroup
}

func NewRunner(store *db.Store) *Runner { return &Runner{store: store} }

// Fire executes all enabled hooks for the event in fire-and-forget goroutines.
func (r *Runner) Fire(boardID *int64, event string, vars map[string]string) {
	r.firing.Go(func() { r.fire(boardID, event, vars) })
}

// Wait blocks until the hooks fired so far have run. Call it before closing
// the store.
func (r *Runner) Wait() { r.firing.Wait() }

func (r *Runner) fire(boardID *int64, event string, vars map[string]string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	hooks, err := r.store.ListHooks(ctx, boardID, event)
	if err != nil {
		log.Printf("hooks list %s: %v", event, err)
		return
	}
	if len(hooks) == 0 {
		return
	}

	env := hookEnv(event, vars)

	for _, h := range hooks {
		cmd := exec.CommandContext(ctx, "sh", "-c", h.Command)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			log.Printf("hook %d (%s) failed: %v: %s", h.ID, event, err, strings.TrimSpace(string(out)))
		}
	}
}

func hookEnv(event string, vars map[string]string) []string {
	env := sandbox.BaseEnv()
	env = append(env, "KANBAN_EVENT="+event)
	for k, v := range vars {
		env = append(env, fmt.Sprintf("KANBAN_%s=%s", strings.ToUpper(k), v))
	}
	return env
}
