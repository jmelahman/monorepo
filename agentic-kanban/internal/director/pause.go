package director

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

// ErrPaused is returned when a start is attempted while everything is paused.
var ErrPaused = errors.New("everything is paused")

// Paused reports whether everything is paused.
func (d *Director) Paused() bool {
	d.pauseMu.RLock()
	defer d.pauseMu.RUnlock()
	return d.paused
}

// PauseState is the server-wide pause switch as the API shows it.
type PauseState struct {
	Paused bool `json:"paused"`
}

// SetPaused turns the global pause on or off. Turning it on stops every
// director while keeping them enabled, so turning it off starts them again.
func (d *Director) SetPaused(ctx context.Context, paused bool) (PauseState, error) {
	d.life.Lock()
	defer d.life.Unlock()
	if err := writePaused(d.cfg.StateDir, paused); err != nil {
		return d.PauseState(), err
	}
	d.pauseMu.Lock()
	d.paused = paused
	d.pauseMu.Unlock()
	ids := d.boardIDs()
	if paused {
		for _, id := range ids {
			if _, err := d.stopLocked(ctx, id, true); err != nil {
				log.Printf("director: board %d: pause: %v", id, err)
			}
		}
		return d.PauseState(), nil
	}
	for _, id := range ids {
		if !d.load(id).Enabled {
			continue
		}
		if _, err := d.startLocked(ctx, id); err != nil {
			log.Printf("director: board %d: resume: %v", id, err)
		}
	}
	return d.PauseState(), nil
}

// PauseState reports the server-wide pause switch.
func (d *Director) PauseState() PauseState {
	return PauseState{Paused: d.Paused()}
}

func pausedPath(stateDir string) string { return filepath.Join(stateDir, "pause.json") }

func readPaused(stateDir string) bool {
	if stateDir == "" {
		return false
	}
	data, err := os.ReadFile(pausedPath(stateDir))
	if err != nil {
		return false
	}
	var st PauseState
	return json.Unmarshal(data, &st) == nil && st.Paused
}

func writePaused(stateDir string, paused bool) error {
	if stateDir == "" {
		return nil
	}
	if !paused {
		err := os.Remove(pausedPath(stateDir))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(PauseState{Paused: true}, "", "  ")
	if err != nil {
		return err
	}
	path := pausedPath(stateDir)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// boardIDs lists the boards that have director state, plus any whose director
// is running right now.
func (d *Director) boardIDs() []int64 {
	seen := map[int64]bool{}
	entries, err := os.ReadDir(d.cfg.StateDir)
	if err == nil {
		for _, e := range entries {
			if id, err := strconv.ParseInt(trimExt(e.Name()), 10, 64); err == nil {
				seen[id] = true
			}
		}
	}
	d.mu.Lock()
	for id := range d.sbs {
		seen[id] = true
	}
	for key := range d.staff {
		seen[key.boardID] = true
	}
	d.mu.Unlock()
	ids := make([]int64, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
