package session

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/sandbox"
)

// ConfigureAgent applies board context settings to a single agent launch.
// Copy the sandbox when changing its env so its shell keeps the original config.
func ConfigureAgent(sb *sandbox.Sandbox, id string, cmd []string, dir string, limits board.Director) (*sandbox.Sandbox, []string, error) {
	return ConfigureAgentWithModel(sb, id, cmd, dir, limits, "")
}

// ConfigureAgentWithModel is ConfigureAgent with an optional per-session model
// override (used by OpenCode, whose model lives in OPENCODE_CONFIG_CONTENT and
// a per-session XDG_STATE_HOME/opencode/model.json rather than a CLI flag).
func ConfigureAgentWithModel(sb *sandbox.Sandbox, id string, cmd []string, dir string, limits board.Director, modelOverride string) (*sandbox.Sandbox, []string, error) {
	if sb == nil || len(cmd) == 0 {
		return sb, cmd, nil
	}
	switch id {
	case "codex":
		cmd = harness.CodexContextCommand(cmd, limits.AutocompactTokens, limits.LeanContextEnabled(), harness.CodexStateHome(sb.Spec.StateHome, sb.Spec.Env), dir, sandbox.CacheEnvFrom(sb.Spec.Env))
	case "opencode":
		home := strings.TrimSpace(sb.Spec.Env["HOME"])
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		config, err := harness.OpencodeSessionConfigWithModel(
			sb.Spec.Env[harness.OpencodeConfigEnv],
			opencodePluginDirFor(sb.Spec.StateHome, home),
			modelOverride,
			limits.AutocompactTokens,
			limits.LeanContextEnabled(),
		)
		if err != nil {
			return nil, nil, fmt.Errorf("OpenCode session config: %w", err)
		}
		overrides := map[string]string{harness.OpencodeConfigEnv: config}
		if home != "" {
			model := harness.OpencodeConfigModel(config)
			if model == "" {
				model = harness.OpencodeDefaultModel
			}
			// Give OpenCode its own XDG_STATE_HOME holding only the configured
			// model so workers never read or modify the user's model.json.
			target, writeDir := opencodeStateDirFor(sb.Spec.StateHome, home, sb.ID)
			if err := harness.WriteOpencodeModelState(writeDir, model); err != nil {
				log.Printf("write opencode model state for %s: %v", sb.ID, err)
			} else {
				overrides["XDG_STATE_HOME"] = target
			}
		}
		agent := *sb
		agent.Spec.Env = mergeEnv(sb.Spec.Env, overrides)
		sb = &agent
	}
	return sb, cmd, nil
}

func opencodeStateDirFor(stateHome, home, sandboxID string) (target, writeDir string) {
	key := opencodeStateKey(sandboxID)
	target = filepath.Join(home, ".cache", "kanban", "opencode-state", key)
	writeDir = target
	if stateHome != "" {
		writeDir = filepath.Join(stateHome, ".cache", "kanban", "opencode-state", key)
	}
	return target, writeDir
}

func opencodeStateKey(id string) string {
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "default"
	}
	return b.String()
}

func (m *Manager) workerAgentContext(ctx context.Context, sess *db.Session, id string, cmd []string, dir string) (*sandbox.Sandbox, []string, error) {
	sb := m.sandboxFor(sess)
	if sb == nil || len(cmd) == 0 || id == "agy" {
		return sb, cmd, nil
	}
	var fb *board.Board
	var repoPath string
	if b, err := m.boardForSession(ctx, sess); err == nil && b != nil {
		if paths := ResolvePaths(b, sess); paths.HasRepo {
			repoPath = paths.RepoPath
		}
		if b.Kind == "" && b.RepoPath != "" {
			root := filepath.Join(b.RepoPath, filepath.FromSlash(b.ProjectDir))
			if fs, err := board.Open(root); err == nil {
				if current, err := fs.Board(); err == nil {
					fb = &current
				}
			}
		}
	}
	limits := fb.Limits()
	if id == "claude" {
		cmd = append(append(slices.Clone(cmd[:1]), "--autocompact", strconv.Itoa(limits.AutocompactTokens)), cmd[1:]...)
		// Only worker launches pass through workerAgentContext; directors and
		// staff call ConfigureAgent directly and keep their existing flags.
		cmd = harness.ClaudeMCPCommand(cmd, dir, repoPath, sb.Spec.StateHome, sb.Spec.Env, sb.Spec.Direct)
	}
	return ConfigureAgentWithModel(sb, id, cmd, dir, limits, sess.Model)
}
