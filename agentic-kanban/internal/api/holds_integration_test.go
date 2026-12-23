//go:build unix

package api_test

import (
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
)

func startHolder(t *testing.T, env ...string) int {
	t.Helper()
	cmd := exec.Command("sleep", "120")
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd.Process.Pid
}

func TestOnlyTheUserHolds(t *testing.T) {
	if cgroup, err := os.ReadFile("/proc/self/cgroup"); err != nil || strings.Contains(string(cgroup), "/kanban-job-") {
		t.Skip("inside a kanban job every child belongs to it")
	}
	e := newEnv(t)
	body := map[string]any{"resource": "unreal", "pid": startHolder(t)}

	for name, headers := range map[string]map[string]string{
		"session":  {api.SessionIDHeader: "1"},
		"director": {api.ActorHeader: "director"},
	} {
		assertStatus(t, e.sendAs(http.MethodPost, "/api/holds", body, headers), http.StatusForbidden)
		assertStatus(t, e.sendAs(http.MethodDelete, "/api/holds/unreal", nil, headers), http.StatusForbidden)
		t.Log(name, "refused")
	}
	// A job's own process, sent without any header.
	for _, env := range []string{"KANBAN_JOB_ID=1", "KANBAN_SESSION_ID=1"} {
		of := map[string]any{"resource": "unreal", "pid": startHolder(t, env)}
		assertStatus(t, e.post("/api/holds", of), http.StatusForbidden)
	}
	assertStatus(t, e.post("/api/holds", map[string]any{"resource": "unreal", "pid": 1 << 30}), http.StatusForbidden)

	assertStatus(t, e.post("/api/holds", body), http.StatusCreated)
	released := decodeJSON[map[string]int](t, e.sendAs(http.MethodDelete, "/api/holds/unreal", nil, nil))
	if released["released"] != 1 {
		t.Fatalf("released %v", released)
	}
}
