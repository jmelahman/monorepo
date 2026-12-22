package harness

import (
	"fmt"
	"strings"

	"github.com/jmelahman/kanban/internal/kanbantoml"
)

// ReadUserHarness returns the harness ID set in the user config, if any.
func ReadUserHarness() (string, bool) {
	id, ok := readHarnessAt(userOnly())
	return id, ok
}

// Resolve picks the effective harness for a request, honoring user config,
// then the per-repo project config, then the default. Unknown IDs fall
// through to the next layer so a stale entry doesn't strand the user.
func Resolve(repoPath string) Harness {
	return ResolveMerged(kanbantoml.Load(repoPath))
}

// ResolveMerged picks the effective harness from an already merged config,
// saving a hot caller that just loaded it (to resolve worker models, say)
// a second reread of the same files.
func ResolveMerged(merged kanbantoml.File) Harness {
	if merged.Harness != nil && merged.Harness.ID != nil {
		if id := *merged.Harness.ID; IsKnown(id) {
			return Get(id)
		}
	}
	return Default()
}

// ForSession picks the harness for a session: its own stored choice when
// that is a known ID, else the user/project default for repoPath.
func ForSession(sessionHarness, repoPath string) Harness {
	if IsKnown(sessionHarness) {
		return Get(sessionHarness)
	}
	return Resolve(repoPath)
}

// ModelFor returns the configured worker model for harnessID from the merged
// user and repo-root config. For Codex the precedence is codex_worker_model,
// then the legacy codex_model, then empty (no --model flag, so
// ~/.codex/config.toml decides). Antigravity uses agy_worker_model or,
// when it is unset or empty, the agy CLI default.
func ModelFor(repoPath, harnessID string) string {
	return ModelForFrom(repoPath, "", harnessID)
}

// ModelForFrom is ModelFor with a monorepo subproject directory layered
// between the repo root and the user config, matching how sessions read
// [sandbox] from the board's checkout.
func ModelForFrom(repoPath, projectPath, harnessID string) string {
	if !Get(harnessID).SupportsModel() {
		return ""
	}
	return WorkerModelFromConfig(kanbantoml.LoadFrom(repoPath, projectPath).Harness, harnessID)
}

// WorkerModelFromConfig resolves the worker model from an already merged
// harness section, so a caller handling many sessions can load config once.
func WorkerModelFromConfig(cfg *kanbantoml.HarnessSection, harnessID string) string {
	if cfg == nil {
		return ""
	}
	switch harnessID {
	case "agy":
		return modelValue(cfg.AgyWorkerModel)
	case "codex":
		if model := modelValue(cfg.CodexWorkerModel); model != "" {
			return model
		}
		return modelValue(cfg.CodexModel)
	case "opencode":
		return modelValue(cfg.OpencodeModel)
	default:
		return ""
	}
}

// DirectorModelFor returns the configured director model for harnessID from
// the merged user and repo-root config. For Codex the precedence is
// codex_director_model, then the legacy codex_model, then empty.
func DirectorModelFor(repoPath, harnessID string) string {
	return DirectorModelForFrom(repoPath, "", harnessID)
}

// DirectorModelForFrom is DirectorModelFor with a monorepo subproject layer.
func DirectorModelForFrom(repoPath, projectPath, harnessID string) string {
	if harnessID != "codex" {
		return ""
	}
	cfg := kanbantoml.LoadFrom(repoPath, projectPath).Harness
	if cfg == nil {
		return ""
	}
	if model := modelValue(cfg.CodexDirectorModel); model != "" {
		return model
	}
	return modelValue(cfg.CodexModel)
}

func modelValue(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

// WriteUserHarness sets (or clears, when id == "") the user-config harness
// key, preserving any other top-level keys already in the file.
func WriteUserHarness(id string) error {
	if id != "" && !IsKnown(id) {
		return fmt.Errorf("unknown harness %q", id)
	}
	return kanbantoml.WriteUserHarness(id)
}

// userOnly returns a File loaded from only the user config (no project
// layer), used by ReadUserHarness which exposes user-set state.
func userOnly() kanbantoml.File {
	// Load with empty repoPath skips the project file.
	return kanbantoml.Load("")
}

func readHarnessAt(f kanbantoml.File) (string, bool) {
	if f.Harness == nil || f.Harness.ID == nil || *f.Harness.ID == "" {
		return "", false
	}
	return *f.Harness.ID, true
}
