package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/sandbox"
)

// ConfigureAgent applies board context settings to a single agent launch.
// Copy the sandbox when changing its env so its shell keeps the original config.
func ConfigureAgent(sb *sandbox.Sandbox, id string, cmd []string, dir string, limits board.Director) (*sandbox.Sandbox, []string, error) {
	if sb == nil || len(cmd) == 0 {
		return sb, cmd, nil
	}
	switch id {
	case "codex":
		cmd = harness.CodexContextCommand(cmd, limits.AutocompactTokens, limits.LeanContextEnabled(), harness.CodexStateHome(sb.Spec.StateHome, sb.Spec.Env), dir)
	case "opencode":
		home, _ := os.UserHomeDir()
		config, err := harness.OpencodeSessionConfig(sb.Spec.Env[harness.OpencodeConfigEnv], opencodePluginDirFor(sb.Spec.StateHome, home), limits.AutocompactTokens, limits.LeanContextEnabled())
		if err != nil {
			return nil, nil, fmt.Errorf("OpenCode session config: %w", err)
		}
		agent := *sb
		agent.Spec.Env = mergeEnv(sb.Spec.Env, map[string]string{harness.OpencodeConfigEnv: config})
		sb = &agent
	}
	return sb, cmd, nil
}

func (m *Manager) workerAgentContext(ctx context.Context, sess *db.Session, id string, cmd []string, dir string) (*sandbox.Sandbox, []string, error) {
	sb := m.sandboxFor(sess)
	if sb == nil || len(cmd) == 0 || id == "agy" {
		return sb, cmd, nil
	}
	var fb *board.Board
	if b, err := m.boardForSession(ctx, sess); err == nil && b.Kind == "" && b.RepoPath != "" {
		root := filepath.Join(b.RepoPath, filepath.FromSlash(b.ProjectDir))
		if fs, err := board.Open(root); err == nil {
			if current, err := fs.Board(); err == nil {
				fb = &current
			}
		}
	}
	limits := fb.Limits()
	if id == "claude" {
		cmd = append(append(slices.Clone(cmd[:1]), "--autocompact", strconv.Itoa(limits.AutocompactTokens)), cmd[1:]...)
	}
	return ConfigureAgent(sb, id, cmd, dir, limits)
}
