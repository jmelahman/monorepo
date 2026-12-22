package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/testenv"
)

func TestServerCLI(t *testing.T) {
	t.Setenv("KANBAN_ACTOR", "director")
	t.Setenv("KANBAN_SESSION_ID", "")

	var gotActor string
	var gotDryRun bool
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotActor = r.Header.Get("X-Kanban-Actor")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/server/version":
			_ = json.NewEncoder(w).Encode(client.ServerVersion{
				Version:        "abc12345",
				Commit:         "abc1234500000000",
				Short:          "abc12345",
				PreviousCommit: "def6789000000000",
				BinPath:        "/tmp/kanban/bin/kanban-server",
				HasPrev:        true,
				Action:         "deploy",
				DeployedBy:     "director",
				DeployedAt:     "2026-12-16T00:00:00Z",
				AgentsBinDir:   "/tmp/kanban/agents/bin",
				Harnesses: []client.HarnessVersion{
					{ID: "claude", Binary: "/tmp/kanban/agents/bin/claude", Version: "2.1.345 (Claude Code)"},
					{ID: "opencode", Error: "harness binary \"opencode\" not available"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/server/deploy":
			var req client.ServerDeployArgs
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotDryRun = req.DryRun
			_ = json.NewEncoder(w).Encode(client.ServerDeployResult{
				OldShort:   "abc12345",
				NewShort:   "99998888",
				Ref:        "master",
				BinPath:    "/tmp/kanban/bin/kanban-server",
				PrevPath:   "/tmp/kanban/bin/kanban-server.prev",
				DryRun:     req.DryRun,
				Restarting: !req.DryRun,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/server/rollback":
			_ = json.NewEncoder(w).Encode(client.ServerRollbackResult{
				OldShort:   "99998888",
				NewShort:   "abc12345",
				BinPath:    "/tmp/kanban/bin/kanban-server",
				PrevPath:   "/tmp/kanban/bin/kanban-server.prev",
				Restarting: true,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	run := func(args ...string) string {
		t.Helper()
		root := Root()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(append([]string{"server", "--server", srv.URL}, args...))
		if err := root.Execute(); err != nil {
			t.Fatalf("kanban server %v: %v\n%s", args, err, out.String())
		}
		return out.String()
	}

	vOut := run("version")
	if !strings.Contains(vOut, "abc1234500000000") || !strings.Contains(vOut, "rollback available: true") {
		t.Fatalf("unexpected version output:\n%s", vOut)
	}
	if !strings.Contains(vOut, "agents:  /tmp/kanban/agents/bin") ||
		!strings.Contains(vOut, "2.1.345 (Claude Code)") ||
		!strings.Contains(vOut, "missing (harness binary") {
		t.Fatalf("expected agent versions in output:\n%s", vOut)
	}

	dryOut := run("deploy", "--dry-run")
	if !gotDryRun || gotActor != "director" || !strings.Contains(dryOut, "Dry run succeeded: abc12345 -> 99998888") {
		t.Fatalf("unexpected dry-run output (dryRun=%v actor=%q):\n%s", gotDryRun, gotActor, dryOut)
	}

	depOut := run("deploy")
	if gotDryRun || !strings.Contains(depOut, "Deployed abc12345 -> 99998888") || !strings.Contains(depOut, "Server is restarting.") {
		t.Fatalf("unexpected deploy output:\n%s", depOut)
	}

	rbOut := run("rollback")
	if !strings.Contains(rbOut, "Rolled back 99998888 -> abc12345") || !strings.Contains(rbOut, "Server is restarting.") {
		t.Fatalf("unexpected rollback output:\n%s", rbOut)
	}
}
