package errreport

import (
	"time"

	"github.com/jmelahman/kanban/internal/kanbantoml"
)

// DefaultNotifyBatch is how often repeat occurrences of one error ticket are
// batched into a single staff alert.
const DefaultNotifyBatch = 5 * time.Minute

// ResolveConfig reads .kanban.toml from repoPath (and the user-level config)
// and returns a Config. Defaults: Enabled=false, BoardName="Errors". The
// reporter is fully opt-in — only `[errors] enabled = true` activates it.
func ResolveConfig(repoPath string) Config {
	cfg := Config{Enabled: false, BoardName: "Errors", NotifyBatch: DefaultNotifyBatch}
	f := kanbantoml.Load(repoPath)
	if f.Errors == nil {
		return cfg
	}
	if f.Errors.Enabled != nil {
		cfg.Enabled = *f.Errors.Enabled
	}
	if f.Errors.BoardName != nil {
		if name := *f.Errors.BoardName; name != "" {
			cfg.BoardName = name
		}
	}
	if f.Errors.NotifyStaff != nil {
		cfg.NotifyStaff = *f.Errors.NotifyStaff
	}
	if f.Errors.NotifyBoard != nil {
		cfg.NotifyBoard = *f.Errors.NotifyBoard
	}
	return cfg
}
