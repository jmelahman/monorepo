package session

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/ptyhold"
	"github.com/jmelahman/kanban/internal/sandbox"
)

// SetPTYDir enables persistent out-of-process PTY holders stored under dir so
// worker sessions survive server restarts. Leave unset for --in-memory servers
// and unit tests that run PTYs in-process.
func (m *Manager) SetPTYDir(dir string) {
	m.brokers.mu.Lock()
	m.brokers.ptyDir = dir
	m.brokers.mu.Unlock()
}

// SetHolderCmd overrides the command invoked to launch PTY holder processes
// (default: [os.Executable(), "_pty-hold"]). Intended for tests.
func (m *Manager) SetHolderCmd(cmd []string) {
	m.brokers.mu.Lock()
	m.brokers.holderCmd = append([]string(nil), cmd...)
	m.brokers.mu.Unlock()
}

// Recover discovers live PTY holders from a previous server instance under the
// configured ptyDir, reattaches their brokers, and restores their sessions'
// sandboxes in memory so Reconcile treats them as running and clients can
// reattach seamlessly. Stale holder files are removed. Returns the number of
// recovered PTYs.
//
// Attempts the previous server left open are then kept or closed to match.
func (m *Manager) Recover(ctx context.Context) int {
	recovered, live, exits := m.recoverPTYs(ctx)
	m.settleAttempts(ctx, live, exits)
	return recovered
}

// recoverPTYs also returns the agents it reattached, and the exit codes, by
// marker, of those that ended while no server was running.
func (m *Manager) recoverPTYs(ctx context.Context) (recovered int, live []ptyhold.Meta, exits map[string]int) {
	exits = map[string]int{}
	m.brokers.mu.Lock()
	ptyDir := m.brokers.ptyDir
	m.brokers.mu.Unlock()
	if ptyDir == "" {
		return 0, nil, exits
	}
	metas := ptyhold.Discover(ptyDir)
	for _, meta := range metas {
		if meta.SessionID <= 0 {
			continue
		}
		sockPath := ptyhold.SocketPath(ptyDir, meta.SessionID, meta.Kind)
		metaPath := ptyhold.MetaPath(ptyDir, meta.SessionID, meta.Kind)
		client, replay, err := ptyhold.Dial(ctx, sockPath, metaPath, meta)
		if err != nil {
			if ex, ok := errors.AsType[*ptyhold.ExitedError](err); ok && ex.HasCode && meta.Kind == "agent" {
				exits[meta.Marker] = ex.Code
			}
			ptyhold.CleanupStale(ptyDir, meta)
			continue
		}
		sess, err := m.store.GetSession(ctx, meta.SessionID)
		if err != nil || sess.Status == db.SessionStatusStopped || sess.Status == db.SessionStatusError ||
			sess.ContainerID == nil || *sess.ContainerID != meta.SandboxID {
			// Holder belongs to a session that was stopped, deleted, or
			// replaced; end it so it doesn't linger orphaned.
			_ = client.End(ctx, 2*time.Second)
			continue
		}
		m.sbMu.Lock()
		sb := m.sandboxes[sess.ID]
		if sb == nil {
			board, _ := m.boardForSession(ctx, sess)
			paths := ResolvePaths(board, sess)
			// See REGRESSIONS.md: "Process sites recompute the session's workspace folder".
			projectRoot := sess.WorkspaceDir()
			spec, specErr := m.sandboxSpec(ctx, board, sess, paths, projectRoot)
			if specErr != nil {
				m.sbMu.Unlock()
				log.Printf("session %d: recover %s pty: %v", sess.ID, meta.Kind, specErr)
				_ = client.End(ctx, 2*time.Second)
				continue
			}
			sb = &sandbox.Sandbox{ID: meta.SandboxID, Spec: spec}
			m.sandboxes[sess.ID] = sb
		}
		m.sbMu.Unlock()

		cols, rows := client.Size()
		m.brokers.attachExisting(
			brokerKey{sessionID: meta.SessionID, kind: meta.Kind},
			client,
			meta.Harness,
			meta.Marker,
			meta.Model,
			replay,
			cols,
			rows,
			sb.Spec,
			sess.WorkspaceDir(),
		)
		log.Printf("session %d: recovered %s pty (pid %d)", meta.SessionID, meta.Kind, client.Pid())
		recovered++
		if meta.Kind == "agent" {
			live = append(live, meta)
		}
	}
	return recovered, live, exits
}
