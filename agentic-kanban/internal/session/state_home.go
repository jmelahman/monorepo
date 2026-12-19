package session

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantoml"
	"github.com/jmelahman/kanban/internal/sandbox"
)

func (m *Manager) stateRoot() string {
	if m.stateDir != "" {
		return m.stateDir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".local", "state", "kanban", "sandbox-state")
	}
	return ""
}

func (m *Manager) stateHomePath(key string) string {
	root := m.stateRoot()
	if root == "" {
		return ""
	}
	home, err := sandbox.RestrictedStateHomePath(root, key)
	if err != nil {
		return ""
	}
	return home
}

func (m *Manager) restrictedStateHome(key string) (string, error) {
	root := m.stateRoot()
	if root == "" {
		return "", errors.New("sandbox state root is not configured")
	}
	return sandbox.RestrictedStateHome(root, key)
}

// roleStateHome returns the dedicated state home for a restricted-profile
// role described by file, or "" for the default profile or host/direct mode.
func (m *Manager) roleStateHome(file kanbantoml.File, key string) string {
	cfg := file.Sandbox
	if m.direct || cfg == nil || (cfg.Enabled != nil && !*cfg.Enabled) || !sandbox.RestrictedProfile(cfg) {
		return ""
	}
	return m.stateHomePath(key)
}

// SandboxState is the host-side view of a role's sandbox state: the dedicated
// state home when the restricted profile is active, and the config/board env
// overrides that decide in-sandbox state paths such as XDG_DATA_HOME.
type SandboxState struct {
	Home string
	Env  map[string]string
}

func (m *Manager) roleState(ctx context.Context, file kanbantoml.File, boardID int64, key string) SandboxState {
	home := m.roleStateHome(file, key)
	if home == "" {
		return SandboxState{}
	}
	env := map[string]string{}
	if cfg := file.Sandbox; cfg != nil {
		maps.Copy(env, cfg.Env)
	}
	if m.store != nil && boardID > 0 {
		if vars, err := m.store.GetBoardEnvVars(ctx, boardID); err == nil {
			maps.Copy(env, vars)
		}
	}
	return SandboxState{Home: home, Env: env}
}

// SessionSandboxState returns the restricted-profile state home and env
// overrides for a worker session, or the zero value for the default profile.
func (m *Manager) SessionSandboxState(ctx context.Context, sess *db.Session) SandboxState {
	if m == nil || m.direct || sess == nil {
		return SandboxState{}
	}
	board, _ := m.boardForSession(ctx, sess)
	paths := ResolvePaths(board, sess)
	projectRoot := paths.ProjectRoot(sess.WorktreePath)
	file := boardConfig(paths, sess.WorktreePath, projectRoot)
	var boardID int64
	if board != nil {
		boardID = board.ID
	}
	return m.roleState(ctx, file, boardID, fmt.Sprintf("session-%d", sess.ID))
}

// SessionStateHome returns the dedicated state home a restricted-profile
// worker session reads/writes, or "" for the default profile.
func (m *Manager) SessionStateHome(ctx context.Context, sess *db.Session) string {
	return m.SessionSandboxState(ctx, sess).Home
}

// StandaloneSandboxState returns the restricted-profile state home and env
// overrides for a standalone role (director, staff, lab) on board b.
func (m *Manager) StandaloneSandboxState(ctx context.Context, b *db.Board, dir, key string) SandboxState {
	if m == nil || m.direct {
		return SandboxState{}
	}
	paths := ResolvePaths(b, &db.Session{})
	root := dir
	if paths.HasRepo {
		root = paths.RepoPath
	}
	var boardID int64
	if b != nil {
		boardID = b.ID
	}
	return m.roleState(ctx, kanbantoml.LoadFrom(root, dir), boardID, key)
}

// StandaloneStateHome returns the dedicated state home for a restricted
// standalone role (director, staff, lab) on board b, or "" for the default
// profile.
func (m *Manager) StandaloneStateHome(b *db.Board, dir, key string) string {
	return m.StandaloneSandboxState(context.Background(), b, dir, key).Home
}
