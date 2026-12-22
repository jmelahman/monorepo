package api_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/jobs"
)

// The director sets and lifts the job memory guard through PATCH
// /api/boards/{id}, and a held job follows without a restart.
func TestPatchBoardJobMinMemoryTakesEffect(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Guard")
	e.initBoardFiles("Guard", &board.Director{Mode: board.ModeOperator})
	labs := filepath.Join(e.repoPath, board.Dir, "labs")
	if err := os.MkdirAll(labs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(labs, "cook.json"),
		[]byte(`{"title": "Cook", "resource": "unreal", "command": "echo cooked"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/boards/%d", b.ID)
	asDirector := map[string]string{api.ActorHeader: director.Actor}
	guard := func(gb float64) map[string]any {
		return map[string]any{"resource_min_memory_gb": map[string]float64{"unreal": gb}}
	}

	assertStatus(t, e.sendAs("PATCH", path, guard(999999), asDirector), http.StatusOK)
	resp := e.post(path+"/labs/cook/run", map[string]any{})
	assertStatus(t, resp, http.StatusCreated)
	job := decodeJSON[jobs.Job](t, resp)
	if job.State != jobs.Queued || job.WaitReason == "" {
		t.Fatalf("job = %+v, want held for memory", job)
	}

	assertStatus(t, e.sendAs("PATCH", path, guard(0), map[string]string{api.SessionIDHeader: "7"}), http.StatusForbidden)
	assertStatus(t, e.sendAs("PATCH", path, guard(-1), asDirector), http.StatusBadRequest)
	if got := e.boardFile().ResourceMinMemoryGB["unreal"]; got != 999999 {
		t.Fatalf("guard after refused patches = %v", got)
	}

	assertStatus(t, e.sendAs("PATCH", path, guard(0), asDirector), http.StatusOK)
	waitFor(t, 10*time.Second, "held job to run", func() bool {
		return decodeJSON[jobs.Job](t, e.get(fmt.Sprintf("/api/jobs/%d", job.ID))).State == jobs.Succeeded
	})
}

// Changing the guard rewrites only its own key: the others keep their values,
// including ones marshaling Board would drop. A board.json the loader rejects,
// such as one with an unknown key, is refused and left byte for byte.
func TestPatchBoardJobMinMemoryKeepsBoardFile(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Keys")
	e.initBoardFiles("Keys", nil)
	path := filepath.Join(e.repoPath, board.Dir, "board.json")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	patch := map[string]any{"resource_min_memory_gb": map[string]float64{"unreal": 12}}
	url := fmt.Sprintf("/api/boards/%d", b.ID)

	write(`{"version": 1, "lanes": [], "name": "Keys", "columns": ["Doing"], "director": {"max_jobs_per_hour": 0}}`)
	assertStatus(t, e.patch(url, patch), http.StatusOK)
	want := `{
  "version": 1,
  "lanes": [],
  "name": "Keys",
  "columns": [
    "Doing"
  ],
  "director": {
    "max_jobs_per_hour": 0
  },
  "resource_min_memory_gb": {
    "unreal": 12
  }
}
`
	if got := read(); got != want {
		t.Fatalf("board.json =\n%s\nwant\n%s", got, want)
	}

	unknown := `{"version": 1, "name": "Keys", "columns": ["Doing"], "from_a_newer_server": true}`
	write(unknown)
	assertStatus(t, e.patch(url, patch), http.StatusBadRequest)
	if got := read(); got != unknown {
		t.Fatalf("refused patch changed board.json:\n%s", got)
	}
}
