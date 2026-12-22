package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/testenv"
)

func TestJobSubmitWaitHint(t *testing.T) {
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintln(w, `{"id":42,"state":"running"}`)
	}))
	defer srv.Close()

	for _, tc := range []struct {
		name, session, want string
		json                bool
	}{
		{name: "worker", session: "7", want: "job 42 running\nNext: kanban job wait 42  (don't end your turn while it runs)\n"},
		{name: "outside worker", want: "job 42 running\n"},
		{name: "worker JSON", session: "7", json: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KANBAN_SESSION_ID", tc.session)
			args := []string{"--server", srv.URL, "submit", "--session", "7"}
			if tc.json {
				args = append(args, "--json")
			}
			cmd := jobCmd()
			cmd.SetArgs(append(args, "--", "true"))
			var out bytes.Buffer
			cmd.SetOut(&out)
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			if tc.json {
				var j struct{ ID int64 }
				if err := json.Unmarshal(out.Bytes(), &j); err != nil || j.ID != 42 {
					t.Fatalf("JSON output = %q, err = %v", out.String(), err)
				}
			} else if out.String() != tc.want {
				t.Errorf("output = %q, want %q", out.String(), tc.want)
			}
		})
	}
}

func TestDescribeJobStateMemoryAndOOM(t *testing.T) {
	exit137 := 137
	for _, tc := range []struct {
		name string
		job  client.Job
		want string
	}{
		{
			name: "held at head for memory",
			job:  client.Job{State: "queued", WaitReason: "waiting for memory: 9 of 12 GB free"},
			want: "queued (waiting for memory: 9 of 12 GB free)",
		},
		{
			name: "queued behind another and waiting for memory",
			job:  client.Job{State: "queued", Position: 1, WaitReason: "waiting for memory: 9 of 12 GB free"},
			want: "queued (1 ahead, waiting for memory: 9 of 12 GB free)",
		},
		{
			name: "oom killed without exit code",
			job:  client.Job{State: "failed", OOMKilled: true},
			want: "failed (killed by kernel: out of memory)",
		},
		{
			name: "oom killed with exit 137",
			job:  client.Job{State: "failed", OOMKilled: true, ExitCode: &exit137},
			want: "failed (killed by kernel: out of memory, exit 137)",
		},
		{
			name: "plain exit 137",
			job:  client.Job{State: "failed", ExitCode: &exit137},
			want: "failed (exit 137)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := describeJobState(tc.job); got != tc.want {
				t.Fatalf("describeJobState = %q, want %q", got, tc.want)
			}
		})
	}
}
