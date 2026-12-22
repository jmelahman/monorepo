package testenv

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// RemoveJobUnits stops and resets the systemd user units recorded in the job
// files of queueDir, so a test leaves none behind, failed or running. It names
// each unit exactly and reads only queueDir, which must be the test's own:
// other kanban jobs on the machine share the units' prefix. Call it from a
// cleanup that runs before queueDir is removed.
func RemoveJobUnits(t testing.TB, queueDir string) {
	t.Helper()
	entries, err := os.ReadDir(queueDir)
	if err != nil {
		if !os.IsNotExist(err) {
			t.Errorf("read jobs dir: %v", err)
		}
		return
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(queueDir, e.Name()))
		if err != nil {
			t.Errorf("read job file: %v", err)
			continue
		}
		var rec struct {
			Run struct {
				Unit string `json:"unit"`
			} `json:"run"`
		}
		if err := json.Unmarshal(data, &rec); err != nil || rec.Run.Unit == "" {
			continue
		}
		removeUnit(t, rec.Run.Unit+".service")
	}
}

func removeUnit(t testing.TB, unit string) {
	t.Helper()
	// Both fail for a unit that has already ended and been unloaded, so the
	// state afterwards is what's checked. stop returns once the unit is down.
	_ = exec.Command("systemctl", "--user", "stop", unit).Run()
	_ = exec.Command("systemctl", "--user", "reset-failed", unit).Run()
	out, err := exec.Command("systemctl", "--user", "show", "--property=ActiveState", "--value", unit).Output()
	if state := strings.TrimSpace(string(out)); err != nil || state != "inactive" {
		t.Errorf("unit %s left behind: state %q, %v", unit, state, err)
	}
}
