package api_test

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/jobs"
)

func TestLabsListRunAndOutput(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Labs")
	if _, err := board.Init(e.repoPath, board.Board{Name: "Labs", Columns: []string{"Doing"}}); err != nil {
		t.Fatal(err)
	}

	labsDir := filepath.Join(e.repoPath, board.Dir, "labs")
	if err := os.MkdirAll(labsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	spec := `{
		"title": "Fog test",
		"command": "printf '\\x89PNG\\r\\n\\x1a\\n' > fog.png && echo {density} {mode}",
		"shots": ["fog.png"],
		"params": [
			{"name": "density", "type": "number", "min": 0, "max": 1, "step": 0.1, "default": 0.5},
			{"name": "mode", "type": "enum", "options": ["exp", "linear"], "default": "exp"}
		]
	}`
	if err := os.WriteFile(filepath.Join(labsDir, "fog.json"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}

	labs := decodeJSON[[]map[string]any](t, e.get(fmt.Sprintf("/api/boards/%d/labs", b.ID)))
	if len(labs) != 1 || labs[0]["name"] != "fog" || labs[0]["title"] != "Fog test" {
		t.Fatalf("labs = %v", labs)
	}

	// Out-of-range value is rejected with 400.
	runPath := fmt.Sprintf("/api/boards/%d/labs/fog/run", b.ID)
	assertStatus(t, e.post(runPath, map[string]any{"values": map[string]any{"density": 2.0}}), http.StatusBadRequest)
	// Invalid enum value (injection attempt) is rejected with 400.
	assertStatus(t, e.post(runPath, map[string]any{"values": map[string]any{"mode": "exp; id"}}), http.StatusBadRequest)
	// Unknown lab -> 404.
	assertStatus(t, e.post(fmt.Sprintf("/api/boards/%d/labs/nope/run", b.ID), map[string]any{}), http.StatusNotFound)

	// Valid run submits a job.
	resp := e.post(runPath, map[string]any{"values": map[string]any{"density": 0.4, "mode": "linear"}})
	assertStatus(t, resp, http.StatusCreated)
	job := decodeJSON[jobs.Job](t, resp)
	if job.Name != "lab:fog" {
		t.Fatalf("job.Name = %q, want lab:fog", job.Name)
	}

	// Wait for the job to finish and check its output image endpoint.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cur := decodeJSON[jobs.Job](t, e.get(fmt.Sprintf("/api/jobs/%d", job.ID)))
		if cur.State.Done() {
			if cur.State != jobs.Succeeded {
				t.Fatalf("job state = %s, err = %s", cur.State, cur.Error)
			}
			if len(cur.Outputs) != 1 {
				t.Fatalf("job outputs = %v, want 1", cur.Outputs)
			}
			outResp := e.get(fmt.Sprintf("/api/jobs/%d/outputs/0", job.ID))
			assertStatus(t, outResp, http.StatusOK)
			_ = outResp.Body.Close()
			assertStatus(t, e.get(fmt.Sprintf("/api/jobs/%d/outputs/1", job.ID)), http.StatusNotFound)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for lab job %d", job.ID)
}

func TestLabRunRespectsHourlyJobLimit(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Limited")
	if _, err := board.Init(e.repoPath, board.Board{
		Name:     "Limited",
		Columns:  []string{"Doing"},
		Director: &board.Director{MaxJobsPerHour: 2},
	}); err != nil {
		t.Fatal(err)
	}

	labsDir := filepath.Join(e.repoPath, board.Dir, "labs")
	if err := os.MkdirAll(labsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	spec := `{"title": "Quick", "command": "true"}`
	if err := os.WriteFile(filepath.Join(labsDir, "quick.json"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}

	runPath := fmt.Sprintf("/api/boards/%d/labs/quick/run", b.ID)
	for i := range 2 {
		resp := e.post(runPath, map[string]any{})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("run %d = %s, want 201", i+1, resp.Status)
		}
		_ = resp.Body.Close()
	}

	resp := e.post(runPath, map[string]any{})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("run 3 = %s, want 429", resp.Status)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "max_jobs_per_hour") {
		t.Fatalf("429 body = %q, want mention of max_jobs_per_hour", string(body))
	}
}
