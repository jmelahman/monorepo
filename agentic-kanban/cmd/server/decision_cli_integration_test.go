package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/testenv"
)

func TestEvalJudgeCLI(t *testing.T) {
	dir := t.TempDir()
	rubric, transcript := filepath.Join(dir, "rubric.json"), filepath.Join(dir, "calls.jsonl")
	if err := os.WriteFile(rubric, []byte(`[
		{"id":"brief","type":"noul","instructions":"Does the brief state the intended file?","minimum":0.7},
		{"id":"depth","type":"score","instructions":"How complete is it?","options":[{"label":"none"},{"label":"complete"}],"minimum":0.75},
		{"id":"verb","type":"choice","instructions":"Identify the action","options":[{"label":"run"},{"label":"land"}],"want":"run","minimum":0.8}
	]`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcript, []byte(`{"argv":["kanban","session","run","--token","secret-value"],"stdin":"Edit file foo. Use /host/repo.","cwd":"/host/repo","env":{"SENTINEL":"raw-environment"}}
`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		want string
		body string
	}{
		{"pass", `"brief":{"type":"noul","noul":0.7}`},
		{"fail", `"brief":{"type":"noul","noul":0.69}`},
		{"inconclusive", `"brief":{"type":"noul"}`},
	} {
		t.Run(tc.want, func(t *testing.T) {
			requests := make(chan struct{}, 4)
			srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests <- struct{}{}
				var req struct {
					State     string                     `json:"state"`
					Questions map[string]json.RawMessage `json:"questions"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				if len(req.Questions) != 3 || !strings.Contains(req.State, "Edit file foo") ||
					strings.Contains(req.State, "/host") || strings.Contains(req.State, "raw-environment") ||
					strings.Contains(req.State, "secret-value") {
					t.Errorf("unexpected judge request: %+v", req)
				}
				fmt.Fprintf(w, `{"answers":{%s,
					"depth":{"type":"score","score":0.75,"probabilities":{"0":0.25,"1":0.75}},
					"verb":{"type":"choice","choice":"run","confidence":0.4,"probabilities":{"run":0.8,"land":0.2}}
				}}`, tc.body)
			}))
			t.Cleanup(srv.Close)
			cmd := evalCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs([]string{"judge", rubric, transcript, "--endpoint", srv.URL + "/v1/systemone", "--model", "pinned-kev"})
			err := cmd.ExecuteContext(t.Context())
			if (err == nil) != (tc.want == "pass") {
				t.Errorf("error = %v for %s", err, tc.want)
			}
			var report struct {
				Status string `json:"status"`
				Model  string `json:"model"`
			}
			if err := json.Unmarshal(out.Bytes(), &report); err != nil || report.Status != tc.want || report.Model != "pinned-kev" {
				t.Errorf("stdout = %q, want report with status %s", out.String(), tc.want)
			}
			if len(requests) != 1 {
				t.Errorf("requests = %d, want one typed question set", len(requests))
			}
		})
	}
}

func TestProgressQARequiresEgressConsent(t *testing.T) {
	cmd := progressCmd()
	cmd.SetArgs([]string{"qa", "reference.png", "candidate.png", "--account-id", "fixture"})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), "--send-images is required") {
		t.Fatalf("expected consent failure before reading files or sending a request, got %v", err)
	}
}
