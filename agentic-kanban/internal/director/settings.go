package director

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/harness"
)

// Settings is a change to the director settings in board.json. Nil fields
// are left unchanged.
type Settings struct {
	MaxSessions *int `json:"max_sessions,omitempty"`
	// HarnessLimits replaces the per-harness worker session caps. An empty map
	// clears all per-harness caps; nil leaves them unchanged.
	HarnessLimits *map[string]int `json:"harness_limits,omitempty"`
	// HarnessLimitChanges merges the listed per-harness caps into the board's
	// existing harness_limits instead of replacing the map. Nil leaves them
	// unchanged. It is not decoded from the API's PATCH /director/limits body.
	HarnessLimitChanges *map[string]int `json:"-"`
	MaxJobsPerHour      *int            `json:"max_jobs_per_hour,omitempty"`
	AutocompactTokens   *int            `json:"autocompact_tokens,omitempty"`
	// Mode is board.ModeInteractive or board.ModeOperator.
	Mode *string `json:"mode,omitempty"`
	// WorkerHarness is a harness id, or "" to let the director pick.
	WorkerHarness *string `json:"worker_harness,omitempty"`
	// Forbid replaces the list of what the director may not do.
	Forbid *[]string `json:"forbid,omitempty"`
	// Check replaces the board's check command(s). Empty clears it.
	Check *board.CheckCommands `json:"check,omitempty"`
	// MetaReview replaces the board's opt-in meta-review settings.
	MetaReview *board.MetaReview `json:"meta_review,omitempty"`
}

func (c Settings) validate() error {
	if c.MaxSessions != nil && *c.MaxSessions < 1 {
		return errors.New("max_sessions must be at least 1")
	}
	for _, limits := range []*map[string]int{c.HarnessLimits, c.HarnessLimitChanges} {
		if limits == nil {
			continue
		}
		for id, limit := range *limits {
			if !harness.IsKnown(id) {
				return fmt.Errorf("unknown harness %q in harness_limits", id)
			}
			if limit < 0 {
				return fmt.Errorf("harness_limits[%q] must be at least 0", id)
			}
		}
	}
	if c.MaxJobsPerHour != nil && *c.MaxJobsPerHour < 1 {
		return errors.New("max_jobs_per_hour must be at least 1")
	}
	if c.AutocompactTokens != nil && *c.AutocompactTokens < board.MinAutocompactTokens {
		return fmt.Errorf("autocompact_tokens must be at least %d", board.MinAutocompactTokens)
	}
	if c.Mode != nil && *c.Mode != board.ModeInteractive && *c.Mode != board.ModeOperator {
		return fmt.Errorf("mode must be %q or %q, not %q", board.ModeInteractive, board.ModeOperator, *c.Mode)
	}
	if c.WorkerHarness != nil && *c.WorkerHarness != "" && !harness.IsKnown(*c.WorkerHarness) {
		return fmt.Errorf("unknown worker_harness %q", *c.WorkerHarness)
	}
	if c.Forbid != nil {
		for _, act := range *c.Forbid {
			if !slices.Contains(board.Acts, act) {
				return fmt.Errorf("forbid takes %v, not %q", board.Acts, act)
			}
		}
	}
	if c.Check != nil {
		for i, cmd := range *c.Check {
			if strings.TrimSpace(cmd) == "" {
				return fmt.Errorf("check[%d] must not be empty", i)
			}
		}
	}
	if c.MetaReview != nil {
		if c.MetaReview.MaxPerDay < 0 {
			return errors.New("meta_review.max_per_day must be at least 0")
		}
		if h := strings.TrimSpace(c.MetaReview.Harness); h != "" && h != "opencode" && h != "claude" {
			return fmt.Errorf("meta_review.harness %q is not supported (use opencode or claude)", c.MetaReview.Harness)
		}
	}
	return nil
}

// SetLimits updates the director settings in the board's .board/board.json.
// A new mode takes effect the next time the director starts.
func (d *Director) SetLimits(ctx context.Context, boardID int64, c Settings) (*Status, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	_, root, _, err := d.open(ctx, boardID)
	if err != nil {
		return nil, err
	}
	fs, err := board.Open(root)
	if err != nil {
		return nil, err
	}
	var before board.Director
	captured := false
	updated, err := fs.UpdateDirector(func(dir *board.Director) {
		if !captured {
			before = *dir
			before.HarnessLimits = maps.Clone(dir.HarnessLimits)
			captured = true
		}
		if c.MaxSessions != nil {
			dir.MaxSessions = *c.MaxSessions
		}
		if c.HarnessLimits != nil {
			if len(*c.HarnessLimits) == 0 {
				dir.HarnessLimits = nil
			} else {
				dir.HarnessLimits = maps.Clone(*c.HarnessLimits)
			}
		}
		if c.HarnessLimitChanges != nil {
			if dir.HarnessLimits == nil {
				dir.HarnessLimits = map[string]int{}
			}
			maps.Copy(dir.HarnessLimits, *c.HarnessLimitChanges)
		}
		if c.MaxJobsPerHour != nil {
			dir.MaxJobsPerHour = *c.MaxJobsPerHour
		}
		if c.AutocompactTokens != nil {
			dir.AutocompactTokens = *c.AutocompactTokens
		}
		if c.Mode != nil {
			dir.Mode = *c.Mode
		}
		if c.WorkerHarness != nil {
			dir.WorkerHarness = *c.WorkerHarness
		}
		if c.Forbid != nil {
			// Kept in board.Acts order, without repeats, so the file is stable.
			dir.Forbid = nil
			for _, act := range board.Acts {
				if slices.Contains(*c.Forbid, act) {
					dir.Forbid = append(dir.Forbid, act)
				}
			}
		}
		if c.Check != nil {
			if len(*c.Check) == 0 {
				dir.Check = nil
			} else {
				dir.Check = slices.Clone(*c.Check)
			}
		}
		if c.MetaReview != nil {
			m := *c.MetaReview
			dir.MetaReview = &m
		}
	})
	if err != nil {
		return nil, err
	}
	d.noteLimitChange(ctx, boardID, limitStateOf((&board.Board{Director: &before}).Limits()), limitStateOf(updated.Limits()))
	return d.published(ctx, boardID)
}

// ReadBrief returns the board's .board/director.md, and whether it exists.
func (d *Director) ReadBrief(ctx context.Context, boardID int64) (string, bool, error) {
	_, root, _, err := d.open(ctx, boardID)
	if err != nil {
		return "", false, err
	}
	data, err := os.ReadFile(filepath.Join(root, Brief))
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(data), true, nil
}

// WriteBrief replaces the board's .board/director.md. A running director
// reads it again when it next looks; it isn't restarted.
func (d *Director) WriteBrief(ctx context.Context, boardID int64, text string) (*Status, error) {
	_, root, _, err := d.open(ctx, boardID)
	if err != nil {
		return nil, err
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if err := writeFileAtomic(filepath.Join(root, Brief), []byte(text)); err != nil {
		return nil, err
	}
	return d.published(ctx, boardID)
}

// writeFileAtomic writes data to a temporary file beside path and renames it
// over path, so a reader never sees half a file.
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
