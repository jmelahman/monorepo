package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/testenv"
)

func runFilesActor(t *testing.T, root, actor string, args ...string) (string, error) {
	t.Helper()
	cmd := filesCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append([]string{"--root", root, "--as", actor}, args...))
	err := cmd.Execute()
	return out.String(), err
}

func TestFilesDefaultColumnReporterAndFilters(t *testing.T) {
	root := t.TempDir()
	if _, err := runFilesActor(t, root, "user", "init", "--name", "Triage", "--columns", "Untriaged,Backlog,Ready,Doing,Done"); err != nil {
		t.Fatalf("init: %v", err)
	}
	// User ticket keeps Backlog; agent tickets go to Untriaged.
	must := func(actor string, args ...string) string {
		t.Helper()
		out, err := runFilesActor(t, root, actor, args...)
		if err != nil {
			t.Fatalf("files %v as %s: %v\n%s", args, actor, err, out)
		}
		return out
	}
	must("user", "new", "User idea", "--label", "feature")
	must("director", "new", "Agent bug", "--label", "bug,performance")
	must("worker", "new", "Worker fix", "--label", "bug")

	type listed struct {
		Tickets []ticketJSON `json:"tickets"`
	}
	show := func(args ...string) []ticketJSON {
		t.Helper()
		var got listed
		if err := json.Unmarshal([]byte(must("user", append([]string{"list", "--json"}, args...)...)), &got); err != nil {
			t.Fatalf("decode list %v: %v", args, err)
		}
		return got.Tickets
	}

	all := show()
	if len(all) != 3 {
		t.Fatalf("all = %+v, want 3", all)
	}
	bySlug := map[string]ticketJSON{}
	for _, tk := range all {
		bySlug[tk.Slug] = tk
	}
	if bySlug["user-idea"].Column != "Backlog" || bySlug["user-idea"].Reporter != "user" {
		t.Errorf("user ticket = %+v, want Backlog reported by user", bySlug["user-idea"])
	}
	if bySlug["agent-bug"].Column != "Untriaged" || bySlug["agent-bug"].Reporter != "director" {
		t.Errorf("director ticket = %+v, want Untriaged reported by director", bySlug["agent-bug"])
	}
	if bySlug["worker-fix"].Column != "Untriaged" || bySlug["worker-fix"].Reporter != "worker" {
		t.Errorf("worker ticket = %+v, want Untriaged reported by worker", bySlug["worker-fix"])
	}

	if got := show("--column", "Untriaged", "--label", "bug", "--reporter", "agent"); len(got) != 2 {
		t.Errorf("Untriaged bug agent tickets = %+v, want 2", got)
	}
	if got := show("--label", "bug", "--reporter", "worker"); len(got) != 1 || got[0].Slug != "worker-fix" {
		t.Errorf("worker bug tickets = %+v, want worker-fix", got)
	}
	if got := show("--reporter", "user"); len(got) != 1 || got[0].Slug != "user-idea" {
		t.Errorf("user tickets = %+v, want user-idea", got)
	}
	if got := show("--reporter", "director"); len(got) != 1 || got[0].Slug != "agent-bug" {
		t.Errorf("director tickets = %+v, want agent-bug", got)
	}
	if got := show("--column", "Untriaged", "--label", "bug", "--reporter", "user"); len(got) != 0 {
		t.Errorf("Untriaged bug user tickets = %+v, want none", got)
	}

	// Moving an agent ticket out of Untriaged is refused for the director.
	out, err := runFilesActor(t, root, "director", "move", "agent-bug", "Backlog")
	if err == nil {
		t.Fatalf("director moved ticket out of Untriaged: %s", out)
	}
	if tk, gerr := board.Open(root); gerr != nil {
		t.Fatal(gerr)
	} else if got, _ := tk.Get("agent-bug"); got.Column != "Untriaged" {
		t.Fatalf("agent-bug moved to %q", got.Column)
	}
}

// A missing mirror read from the server still classifies configured staff
// reporters for --reporter agent.
func TestFilesListServerFallbackKnowsStaffReporters(t *testing.T) {
	root := t.TempDir()
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/boards":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 7, "name": "Demo", "slug": "demo", "repo_path": root}})
		case "/api/boards/7/files":
			fmt.Fprint(w, `{"tickets":[
				{"slug":"scout-idea","title":"Scout idea","column":"Untriaged","rank":1,"reporter":"scout","labels":["bug"]},
				{"slug":"user-idea","title":"User idea","column":"Backlog","rank":1,"reporter":"user","labels":["feature"]}
			],"problems":[]}`)
		case "/api/boards/7":
			fmt.Fprint(w, `{"id":7,"name":"Demo","staff":["scout"]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("KANBAN_URL", srv.URL)
	t.Setenv("KANBAN_API_URL", "")
	t.Setenv("KANBAN_BOARD_ID", "7")
	out, err := runFilesActor(t, root, "worker", "list", "--reporter", "agent", "--json")
	if err != nil {
		t.Fatalf("list agent: %v\n%s", err, out)
	}
	var got struct {
		Tickets []ticketJSON `json:"tickets"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Tickets) != 1 || got.Tickets[0].Slug != "scout-idea" {
		t.Fatalf("agent tickets = %+v, want scout-idea", got.Tickets)
	}
}
