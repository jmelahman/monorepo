package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/testenv"
)

func runCLICommand(t *testing.T, cmd interface {
	SetOut(io.Writer)
	SetErr(io.Writer)
	SetArgs([]string)
	Execute() error
}, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestReadCommandsJSONShapes(t *testing.T) {
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/boards":
			fmt.Fprint(w, `[{"id":1,"name":"Main","slug":"main","repo_path":"/repo","project_dir":""}]`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/boards/7/queue":
			fmt.Fprint(w, `{"board_id":7,"state":"running","running_workers":1,"slots":2,"ready_count":3,"workers":[]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/director/resumed":
			fmt.Fprint(w, `{"version":{"short":"abc12345","has_prev":true,"previous_short":"def67890"},"harness_limits":[],"boards":[{"board_id":7,"name":"Main","slug":"main","slots":2,"used_slots":0,"workers":[],"queued":1,"top_queued":{"id":3,"slug":"next","title":"Next"}}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/server/version":
			fmt.Fprint(w, `{"version":"1.2.3","commit":"abc123"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/insights":
			if r.URL.Query().Get("hours") != "24" || r.URL.Query().Get("board_id") != "7" {
				http.Error(w, "bad query: "+r.URL.RawQuery, http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"generated_at":"2026-12-17T12:00:00Z","window":{"hours":24,"since":"2026-12-16T12:00:00Z","until":"2026-12-17T12:00:00Z","board_id":7,"scope":"boards"},"throughput":{"done_tickets":2,"done_per_hour":0.083,"landed_commits":3,"landed_commits_per_day":{"2026-12-17":3}},"time":{"min_group_tickets":5,"all":{"tickets":9,"median_seconds":3600,"working_tickets":6,"median_working_seconds":900,"total_seconds":1000,"parts":{"working_seconds":250,"queued_seconds":300,"job_seconds":100,"waiting_seconds":50,"review_seconds":200,"unknown_seconds":100},"mix":[{"model":"model-a","tickets":8},{"model":"unknown","tickets":1}],"sizes":[{"size":"M","tickets":8},{"size":"unsized","tickets":1}]},"previous":{"tickets":0,"working_tickets":0,"total_seconds":0,"parts":{},"mix":[],"sizes":[]},"groups":[{"board_id":7,"board":"main","model":"model-a","size":"M","tickets":8,"median_seconds":2700,"working_tickets":6,"median_working_seconds":720,"total_seconds":100,"parts":{"queued_seconds":30},"previous":{"tickets":6,"median_seconds":1200,"working_tickets":0,"total_seconds":100,"parts":{"queued_seconds":5}}}],"hidden_tickets":0,"unsized_tickets":1,"unknown_model_tickets":1,"mixed_model_tickets":0},"cost":{"min_group_tickets":5,"prices_checked":"2026-12-22","all":{"tickets":9,"priced_tickets":6,"unpriced_tickets":1,"partial_tickets":1,"unknown_tickets":1,"median_usd":1.25,"total_usd":8.5,"reviews_usd":0.4,"median_new_tokens":410000},"previous":{"tickets":8,"priced_tickets":6,"unpriced_tickets":0,"partial_tickets":2,"unknown_tickets":0,"median_usd":1.6,"total_usd":12,"reviews_usd":0,"median_new_tokens":380000},"groups":[{"model":"model-a","size":"M","tickets":7,"priced_tickets":6,"unpriced_tickets":0,"partial_tickets":1,"unknown_tickets":0,"median_usd":1.25,"total_usd":8.5,"reviews_usd":0.4,"median_new_tokens":410000,"previous":{"tickets":8,"priced_tickets":6,"unpriced_tickets":0,"partial_tickets":2,"unknown_tickets":0,"median_usd":1.6,"total_usd":12,"reviews_usd":0,"median_new_tokens":380000}},{"model":"model-b","size":"L","tickets":1,"priced_tickets":0,"unpriced_tickets":1,"partial_tickets":0,"unknown_tickets":0,"median_usd":null,"total_usd":0,"reviews_usd":0,"median_new_tokens":1240000,"previous":null}],"weeks":[{"since":"2026-12-10T12:00:00Z","tickets":9,"priced_tickets":6,"unpriced_tickets":1,"partial_tickets":1,"unknown_tickets":1,"median_usd":1.25,"total_usd":8.5,"reviews_usd":0.4,"median_new_tokens":410000,"sizes":[{"size":"S","priced_tickets":0,"median_usd":null},{"size":"M","priced_tickets":6,"median_usd":1.25},{"size":"L","priced_tickets":0,"median_usd":null}]}],"agents":{"cost_usd":18.2,"unpriced_tokens":300,"previous":null,"recorded_since":"2026-12-08T09:00:00Z"}},"spend":{"scope":"machine-wide","window_days":1,"harnesses":[{"id":"claude","label":"Claude Code","percent_only":true,"weekly_percent":80,"monthly_percent":65}]},"efficiency":{"landed_tickets":10,"timeout_tickets":1,"timeout_rate":0.1,"exceptions":[{"metric":"timeout_rate","current":0.1,"baseline":0,"delta":0.1,"current_n":10,"baseline_n":10,"ticket_slugs":["cur-timeout"]}]},"workforce":{"worker_seconds":3600,"worker_hours":1,"sessions_started":1,"sessions_stopped":0,"harnesses":[{"id":"claude","used":1,"limit":0},{"id":"opencode","used":2,"limit":2},{"id":"agy","used":1}]},"reliability":{"scope":"server-wide","error_tickets_filed":2,"error_tickets_closed_as_noise":1},"decision":{"scope":"server-wide","calls":9,"errors":1,"applied":8,"hit_rate":0.8888888888888888,"latency_p95_ms":2000,"sites":[{"call_site":"finished_triage","calls":4,"errors":1,"applied":3,"hit_rate":0.75,"latency_p95_ms":2000}],"queue_depth":{"samples":2,"mean":2.5,"max":4},"outcomes":{"skim_calls":2,"skim_changes_needed":1,"skim_changes_needed_rate":0.5,"wake_calls":2,"wake_noise":1,"wake_noise_rate":0.5}},"quality":{"director_reviews_since":"2026-12-12T07:00:00Z","landed_tickets":10,"reviewed_tickets":4,"not_reviewed_tickets":6,"first_pass_tickets":3,"first_pass_rate":0.75,"send_backs":2,"follow_up_tickets":4,"follow_up_fixed_tickets":1,"follow_up_rate":0.25,"follow_up_open_tickets":5,"follow_up_open_fixed_tickets":2,"follow_up_unknown_tickets":1,"reviewers":[],"models":[{"model":"model-a","attribution":"observed","harnesses":["opencode"],"landed_tickets":6,"reviewed_tickets":4,"not_reviewed_tickets":2,"first_pass_tickets":3,"first_pass_rate":0.75,"send_backs":2,"follow_up_tickets":4,"follow_up_fixed_tickets":1,"follow_up_rate":0.25,"follow_up_open_tickets":2,"follow_up_open_fixed_tickets":1,"reviewers":[{"reviewer":"model-r","reviews":5,"send_backs":2},{"reviewer":"","reviews":1,"send_backs":0}]},{"model":"model-b","attribution":"requested","harnesses":["agy"],"landed_tickets":2,"reviewed_tickets":0,"not_reviewed_tickets":2,"first_pass_tickets":0,"send_backs":0,"follow_up_tickets":0,"follow_up_open_tickets":2,"follow_up_open_fixed_tickets":1,"reviewers":[]},{"model":"","attribution":"mixed","harnesses":["claude","codex"],"landed_tickets":1,"reviewed_tickets":0,"follow_up_unknown_tickets":1,"reviewers":[]},{"model":"","attribution":"unknown","harnesses":["agy"],"landed_tickets":1,"reviewed_tickets":0,"follow_up_open_tickets":1,"reviewers":[]}]},"trends":{"bucket":"day","buckets":[{"start":"2026-12-16","days":1,"landed_tickets":6,"reviewed_tickets":4,"first_pass_tickets":3,"done_tickets":7,"landed_commits":8,"worker_seconds":5400},{"start":"2026-12-17","days":1,"landed_tickets":0,"reviewed_tickets":0,"first_pass_tickets":0,"done_tickets":0,"landed_commits":0,"worker_seconds":0}]}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/jobs":
			fmt.Fprint(w, `[{"id":42,"board_id":7,"command":"go test ./...","state":"running","log_path":"/tmp/j.log"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	t.Run("board list --json", func(t *testing.T) {
		out, err := runCLICommand(t, boardCmd(), "list", "--json", "--server", srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		var boards []map[string]any
		if err := json.Unmarshal([]byte(out), &boards); err != nil {
			t.Fatalf("board list --json = %q: %v", out, err)
		}
		if len(boards) != 1 || boards[0]["slug"] != "main" {
			t.Fatalf("boards = %v", boards)
		}
	})

	t.Run("queue --json", func(t *testing.T) {
		out, err := runCLICommand(t, queueCmd(), "--board", "7", "--json", "--server", srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		var q map[string]any
		if err := json.Unmarshal([]byte(out), &q); err != nil {
			t.Fatalf("queue --json = %q: %v", out, err)
		}
		if q["state"] != "running" || q["board_id"] != float64(7) {
			t.Fatalf("queue = %v", q)
		}
	})

	t.Run("director status --all-boards", func(t *testing.T) {
		out, err := runCLICommand(t, directorCmd(), "status", "--all-boards", "--server", srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"resumed server: commit abc12345 (prev def67890)",
			"board 7 main",
			"top queued: next — Next (1 queued)",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("director status --all-boards missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("director status --all-boards --json", func(t *testing.T) {
		out, err := runCLICommand(t, directorCmd(), "status", "--all-boards", "--json", "--server", srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		var summary map[string]any
		if err := json.Unmarshal([]byte(out), &summary); err != nil {
			t.Fatalf("director status --all-boards --json = %q: %v", out, err)
		}
		boards, _ := summary["boards"].([]any)
		if len(boards) != 1 {
			t.Fatalf("summary boards = %v", summary["boards"])
		}
	})

	t.Run("insights --json", func(t *testing.T) {
		out, err := runCLICommand(t, insightsCmd(), "--hours", "24", "--board", "7", "--json", "--server", srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		var r map[string]any
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatalf("insights --json = %q: %v", out, err)
		}
		throughput, _ := r["throughput"].(map[string]any)
		if throughput["done_tickets"] != float64(2) {
			t.Fatalf("insights = %v", r)
		}
		window, _ := r["window"].(map[string]any)
		if window["board_id"] != float64(7) || window["hours"] != float64(24) {
			t.Fatalf("window = %v", window)
		}
	})

	t.Run("insights human report", func(t *testing.T) {
		out, err := runCLICommand(t, insightsCmd(), "--hours", "24", "--board", "7", "--server", srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Tickets done", "2 (0.08/hour)", "Landed commits", "Time from Doing to Done", "15m0s (n=6)", "Queued for a job", "30%", "model-a 8, unknown 1", "M 8, unsized 1", "8 (6)", "45m0s (20m0s)", "12m0s (-)", "30% (5%)", "1 unsized", "Spend scope", "global (machine-wide)", "Review timeout", "10.0% (1/10)", "Exception timeout_rate", "cur-timeout", "Worker-hours", "Reliability", "global (server-wide)", "percent-only", "monthly 65.0%", "Harness claude", "1 used (0 capacity)", "Harness opencode", "2/2 used/cap", "Harness agy", "1 used (uncapped)", "Decision calls", "9, 8 applied (hit rate 88.9%), 1 errors, p95 2s (global (server-wide))", "Decision finished_triage", "4, 3 applied (hit rate 75.0%), 1 errors, p95 2s", "mean 2.5, max 4 (n=2)", "Skim → changes needed", "50.0% (1/2)", "Wake → noise"} {
			if !strings.Contains(out, want) {
				t.Errorf("human report missing %q:\n%s", want, out)
			}
		}
		_, costs, _ := strings.Cut(out, "\nEstimated cost of Done tickets")
		costs, _, _ = strings.Cut(costs, "\nQuality by model")
		if want := `, at public API list prices checked 2026-12-22 (not what you pay on a subscription)
                                          This window                                        Window before
Median ticket                             $1.25                                              $1.60
Total                                     $8.50                                              $12.00
Automatic reviews in that                 $0.40                                              $0.00
Tickets with full figures                 6 of 9 (67%)                                       6 of 8 (75%)
Left out                                  1 partly known, 1 unknown, 1 without a list price  2 partly known, 0 unknown, 0 without a list price
Directors and staff agents, on no ticket  at least $18.20                                    recorded since 2026-12-08

By model and size (window before in brackets; "few" is under 5 tickets with full figures)
Model    Size  Tickets  Full figures  Median            Total
model-a  M     7 (8)    6 (6)         $1.25 ($1.60)     $8.50 ($12.00)
model-b  L     1        0             1.24M new tokens  -  (few)

By week (median per size, with how many tickets)
Week from   Tickets  Full figures  Median  S  M          L  Total
2026-12-10  9        6             $1.25   -  $1.25 (6)  -  $8.50
`; costs != want {
			t.Errorf("costs =\n%s\nwant\n%s", costs, want)
		}
		_, tables, _ := strings.Cut(out, "\nQuality by model")
		want := `, over landed tickets
Model                Landed  First pass    Sent back  Follow-up fix          Reviewed by
model-a              6       75% (3/4)     2×         25% (1/4), 1/2 so far  model-r 5, unknown model 1
model-b (requested)  2       not reviewed  -          1/2 so far             -
Several models       1       not reviewed  -          unknown                -
Unknown (agy)        1       not reviewed  -          0/1 so far             -
All                  10      75% (3/4)     2×         25% (1/4), 2/5 so far  -
Director reviews count from 2026-12-12.

Daily trend
Day (UTC)   Done  Landed  Commits  First pass  Worker-hours
2026-12-16  7     6       8        75% (3/4)   1.5
2026-12-17  0     0       0        -           0.0
`
		if tables != want {
			t.Errorf("tables =\n%s\nwant\n%s", tables, want)
		}
	})

	t.Run("server version --json", func(t *testing.T) {
		out, err := runCLICommand(t, serverCmd(), "version", "--json", "--server", srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(out), &v); err != nil {
			t.Fatalf("server version --json = %q: %v", out, err)
		}
		if v["version"] != "1.2.3" {
			t.Fatalf("version = %v", v)
		}
	})

	t.Run("job list --json", func(t *testing.T) {
		out, err := runCLICommand(t, jobCmd(), "list", "--json", "--server", srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		var jobs []map[string]any
		if err := json.Unmarshal([]byte(out), &jobs); err != nil {
			t.Fatalf("job list --json = %q: %v", out, err)
		}
		if len(jobs) != 1 || jobs[0]["id"] != float64(42) {
			t.Fatalf("jobs = %v", jobs)
		}
	})
}

func TestSessionListFiltersAndSendStdin(t *testing.T) {
	var sentText string
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/boards/7/sessions":
			fmt.Fprint(w, `[
				{"id":1,"ticket_id":9,"status":"working","activity":"working","agent_running":true,"agent_harness":"claude"},
				{"id":2,"ticket_id":9,"status":"stopped","activity":"exited","agent_running":false,"agent_harness":"claude"},
				{"id":3,"ticket_id":10,"status":"idle","activity":"waiting-for-input","agent_running":true,"agent_harness":"agy"}
			]`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/boards/7/state":
			fmt.Fprint(w, `{"tickets":[{"id":9,"slug":"scan-me"},{"id":10,"slug":"other"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/sessions/7/send":
			var body struct {
				Text string `json:"text"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			sentText = body.Text
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/sessions/7/screen":
			if r.URL.Query().Get("lines") != "40" {
				http.Error(w, "bad lines: "+r.URL.RawQuery, http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, "screen bottom\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	decode := func(t *testing.T, out string) []map[string]any {
		t.Helper()
		var rows []map[string]any
		if err := json.Unmarshal([]byte(out), &rows); err != nil {
			t.Fatalf("output = %q: %v", out, err)
		}
		return rows
	}

	t.Run("active", func(t *testing.T) {
		out, err := runCLICommand(t, sessionCmd(), "list", "--board", "7", "--active", "--json", "--server", srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		rows := decode(t, out)
		if len(rows) != 2 || rows[0]["id"] != float64(1) || rows[1]["id"] != float64(3) {
			t.Fatalf("active sessions = %v", rows)
		}
	})

	t.Run("ticket slug", func(t *testing.T) {
		out, err := runCLICommand(t, sessionCmd(), "list", "--board", "7", "--active", "--ticket", "other", "--json", "--server", srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		rows := decode(t, out)
		if len(rows) != 1 || rows[0]["id"] != float64(3) {
			t.Fatalf("other ticket active sessions = %v", rows)
		}
	})

	t.Run("send --stdin", func(t *testing.T) {
		sentText = ""
		cmd := sessionCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetIn(strings.NewReader("line one\nline two\nline three\n"))
		cmd.SetArgs([]string{"send", "7", "--stdin", "--server", srv.URL})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%v: %s", err, out.String())
		}
		if sentText != "line one\nline two\nline three\n" {
			t.Fatalf("sent text = %q", sentText)
		}
	})

	t.Run("send refuses text and stdin", func(t *testing.T) {
		cmd := sessionCmd()
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		cmd.SetIn(strings.NewReader("x"))
		cmd.SetArgs([]string{"send", "7", "hello", "--stdin", "--server", srv.URL})
		if err := cmd.Execute(); err == nil {
			t.Fatal("expected an error combining text with --stdin")
		}
	})

	t.Run("send accepts --board", func(t *testing.T) {
		sentText = ""
		if _, err := runCLICommand(t, sessionCmd(), "send", "7", "--board", "3", "hello", "there", "--server", srv.URL); err != nil {
			t.Fatal(err)
		}
		if sentText != "hello there" {
			t.Fatalf("sent text = %q", sentText)
		}
	})

	t.Run("screen accepts --board", func(t *testing.T) {
		out, err := runCLICommand(t, sessionCmd(), "screen", "7", "--board", "3", "--server", srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		if out != "screen bottom\n" {
			t.Fatalf("screen output = %q", out)
		}
	})
}

func TestStaffSendPromptAndJSON(t *testing.T) {
	var sentText string
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/boards/7/staff/scout/send" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		sentText = body.Text
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)

	out, err := runCLICommand(t, staffCmd(), "send", "scout", "--board", "7", "--prompt", "scope fix-bug", "--json", "--server", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		BoardID int64  `json:"board_id"`
		Name    string `json:"name"`
		Sent    bool   `json:"sent"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("staff send --json = %q: %v", out, err)
	}
	if res.BoardID != 7 || res.Name != "scout" || !res.Sent {
		t.Fatalf("staff send --json = %+v", res)
	}
	if sentText != "scope fix-bug" {
		t.Fatalf("sent text = %q", sentText)
	}

	sentText = ""
	cmd := staffCmd()
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetIn(strings.NewReader("scope one\nscope two\n"))
	cmd.SetArgs([]string{"send", "scout", "--board", "7", "--prompt-stdin", "--server", srv.URL})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v: %s", err, buf.String())
	}
	if sentText != "scope one\nscope two\n" {
		t.Fatalf("stdin prompt = %q", sentText)
	}
	if !strings.Contains(buf.String(), "sent to staff scout on board 7") {
		t.Fatalf("output = %q", buf.String())
	}
}

func TestFilesJSONCarriesIDActiveSessionAndNotes(t *testing.T) {
	root := t.TempDir()
	if out, err := runFiles(t, root, "init", "--name", "Demo"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if out, err := runFiles(t, root, "new", "Guardrail lab"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if out, err := runFiles(t, root, "note", "guardrail-lab", "checked the posts"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/boards/7/state" {
			fmt.Fprint(w, `{
				"board":{"id":7,"name":"Demo","slug":"demo"},
				"tickets":[{"id":848,"slug":"guardrail-lab","active_session_id":55}],
				"sessions":[{"id":55,"ticket_id":848,"status":"working","activity":"working"}]
			}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	t.Setenv("KANBAN_API_URL", srv.URL)
	t.Setenv("KANBAN_URL", "")
	t.Setenv("KANBAN_BOARD_ID", "7")
	t.Setenv("KANBAN_SESSION_ID", "")
	t.Chdir(root)

	// Executing through filesCmd with cwd inference exercises the same path
	// a director uses.
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		cmd := filesCmd()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append(args, "--as", "worker"))
		if err := cmd.Execute(); err != nil {
			t.Fatalf("files %v: %v\n%s", args, err, out.String())
		}
		return out.String()
	}

	var showed ticketJSON
	if err := json.Unmarshal([]byte(run("show", "guardrail-lab", "--json")), &showed); err != nil {
		t.Fatalf("files show --json: %v", err)
	}
	if showed.ID != 848 || showed.ActiveSessionID == nil || *showed.ActiveSessionID != 55 {
		t.Fatalf("show = %+v, want id 848 and active session 55", showed)
	}
	if len(showed.Notes) != 1 || showed.Notes[0].Author != "tester" || showed.Notes[0].Text != "checked the posts" || showed.Notes[0].At.IsZero() {
		t.Fatalf("notes = %+v", showed.Notes)
	}

	var listed struct {
		Tickets []ticketJSON `json:"tickets"`
	}
	if err := json.Unmarshal([]byte(run("list", "--json")), &listed); err != nil {
		t.Fatalf("files list --json: %v", err)
	}
	if len(listed.Tickets) != 1 || listed.Tickets[0].ID != 848 || listed.Tickets[0].ActiveSessionID == nil || *listed.Tickets[0].ActiveSessionID != 55 {
		t.Fatalf("list = %+v", listed.Tickets)
	}
}

func TestInsightsDecisionAccuracyAndOtherModels(t *testing.T) {
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/insights" {
			fmt.Fprint(w, `{
				"generated_at":"2026-12-28T12:00:00Z",
				"window":{"hours":24,"since":"2026-12-27T12:00:00Z","until":"2026-12-28T12:00:00Z","scope":"server"},
				"decision":{
					"scope":"server-wide",
					"configured_model":"kev-4b",
					"min_reviewed":10,
					"calls":52,
					"answered":50,
					"timeouts":2,
					"errors":2,
					"applied":48,
					"hit_rate":0.923077,
					"answered_rate":0.961538,
					"latency_p95_ms":1850,
					"sites":[
						{"call_site":"finished_triage","model":"kev-4b","calls":36,"answered":34,"timeouts":2,"errors":2,"applied":34,"hit_rate":0.944444,"answered_rate":0.944444,"latency_p95_ms":1850,"reviewed":34,"correct":28,"wrong":6,"accuracy":0.823529},
						{"call_site":"error_pretriage","model":"kev-4b","calls":6,"answered":6,"applied":6,"hit_rate":1.0,"answered_rate":1.0,"latency_p95_ms":420,"reviewed":4,"correct":3,"wrong":1,"accuracy":0.75}
					],
					"other_models":[
						{"call_site":"finished_triage","model":"kev-0.8b","calls":10,"answered":10,"applied":10,"hit_rate":1.0,"answered_rate":1.0,"latency_p95_ms":1900,"reviewed":10,"correct":5,"wrong":5,"accuracy":0.5},
						{"call_site":"finished_triage","model":"","calls":1,"answered":0,"timeouts":1,"errors":1,"applied":0,"hit_rate":0,"answered_rate":0,"latency_p95_ms":30000}
					]
				}
			}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	out, err := runCLICommand(t, insightsCmd(), "--hours", "24", "--server", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"[kev-4b]",
		"Decision finished_triage (kev-4b)",
		"in time 94.4% (2 timeouts), accuracy 82% of 34 reviewed",
		"Decision error_pretriage (kev-4b)",
		"accuracy too few reviewed (4)",
		"Decision other finished_triage (kev-0.8b)",
		"accuracy 50% of 10 reviewed",
		"Decision other finished_triage (unknown model)",
		"(1 timeouts)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("insights output missing %q:\n%s", want, out)
		}
	}
}
