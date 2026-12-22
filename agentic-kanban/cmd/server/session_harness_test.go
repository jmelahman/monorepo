package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/testenv"
)

// session ensure takes a slug on a board or a bare ticket id, and --harness
// sets the session's harness.
func TestRunSessionEnsureHarness(t *testing.T) {
	srv, store, board := newKanbanCLITestServer(t)
	cols, _ := store.ListColumns(t.Context(), board.ID)
	tk := &db.Ticket{BoardID: board.ID, ColumnID: cols[0].ID, Title: "Ensure me", Slug: "ensure-me"}
	if err := store.CreateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := runSessionEnsure(t.Context(), srv.URL, &out, board.ID, tk.Slug, "claude", false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), fmt.Sprintf("ticket=%d", tk.ID)) || !strings.Contains(out.String(), "harness=claude") {
		t.Errorf("ensure by slug printed %q", out.String())
	}

	out.Reset()
	if err := runSessionEnsure(t.Context(), srv.URL, &out, 0, strconv.FormatInt(tk.ID, 10), "agy", false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "harness=agy") {
		t.Errorf("ensure by id printed %q", out.String())
	}

	t.Setenv("KANBAN_BOARD_ID", "")
	if err := runSessionEnsure(t.Context(), srv.URL, &out, 0, tk.Slug, "", false); err == nil {
		t.Error("ensure by slug with no board succeeded")
	}
}

// session run --harness sends the harness with the run, and session list
// shows each session's harness.
func TestSessionRunAndListHarness(t *testing.T) {
	var runBody map[string]string
	stub := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/boards/7/run":
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &runBody)
			fmt.Fprint(w, `{"session":{"id":3,"ticket_id":9,"harness":"claude"},"started":true}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/boards/7/sessions":
			fmt.Fprint(w, `[{"id":3,"ticket_id":9,"status":"working","harness":"claude","agent_running":true,"agent_harness":"claude"},
				{"id":4,"ticket_id":10,"status":"stopped","agent_running":false,"agent_harness":"agy","agent_model":"worker-model"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(stub.Close)

	run := func(args ...string) string {
		t.Helper()
		cmd := sessionCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(append(args, "--server", stub.URL))
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return out.String()
	}

	if got := run("run", "--board", "7", "--ticket", "fix-it", "--prompt", "go", "--harness", "claude", "--model", "model-a"); !strings.Contains(got, "started session 3") {
		t.Errorf("run printed %q", got)
	}
	if runBody["harness"] != "claude" || runBody["ticket"] != "fix-it" || runBody["model"] != "model-a" {
		t.Errorf("run sent %v, want ticket fix-it on claude with model-a", runBody)
	}

	got := run("list", "--board", "7")
	for _, want := range []string{"HARNESS", "MODEL", "claude", "agy", "worker-model"} {
		if !strings.Contains(got, want) {
			t.Errorf("list = %q, want it to contain %q", got, want)
		}
	}
	if got := run("list", "--board", "7", "--json"); !strings.Contains(got, `"agent_harness": "agy"`) && !strings.Contains(got, `"agent_harness":"agy"`) {
		t.Errorf("list --json = %q, want agent_harness", got)
	}
}

func TestSessionRunRejectsBlankPrompt(t *testing.T) {
	for _, input := range []string{"", " \t\n"} {
		cmd := sessionCmd()
		cmd.SetIn(strings.NewReader(input))
		cmd.SetErr(io.Discard)
		cmd.SetArgs([]string{"run", "--board", "7", "--ticket", "fix-it", "--prompt-stdin", "--server", "http://invalid.invalid"})
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "non-empty prompt") {
			t.Errorf("stdin %q: got %v, want prompt error", input, err)
		}
	}
}
