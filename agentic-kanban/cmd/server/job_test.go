package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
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
		{
			name: "queued passed once",
			job:  client.Job{State: "queued", Position: 2, PassedCount: 1},
			want: "queued (2 ahead, passed 1x)",
		},
		{
			name: "running over estimate",
			job:  client.Job{State: "running", OverranEstimate: true},
			want: "running (over estimate)",
		},
		{
			name: "succeeded over estimate",
			job:  client.Job{State: "succeeded", OverranEstimate: true},
			want: "succeeded (over estimate)",
		},
		{
			name: "failed over estimate with exit code",
			job:  client.Job{State: "failed", OverranEstimate: true, ExitCode: &exit137},
			want: "failed (over estimate, exit 137)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := describeJobState(tc.job); got != tc.want {
				t.Fatalf("describeJobState = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestJobSubmitExpectFlagAndListColumn(t *testing.T) {
	var gotBody map[string]any
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/jobs":
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintln(w, `{"id":10,"state":"queued","expect_sec":300,"position":1}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/jobs":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintln(w, `[
				{"id":10,"state":"queued","resource":"unreal","expect_sec":300,"position":1,"name":"short"},
				{"id":9,"state":"queued","resource":"unreal","expect_sec":2400,"position":2,"passed_count":1,"name":"long"}
			]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Negative --expect is rejected client-side.
	bad := jobCmd()
	bad.SetArgs([]string{"--server", srv.URL, "submit", "--session", "1", "--expect", "-5m", "--", "true"})
	if err := bad.Execute(); err == nil || !strings.Contains(err.Error(), "negative") {
		t.Fatalf("negative --expect err = %v, want negative error", err)
	}

	cmd := jobCmd()
	cmd.SetArgs([]string{"--server", srv.URL, "submit", "--session", "1", "--resource", "unreal", "--expect", "5m", "--json", "--", "echo ok"})
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if gotBody["expect_sec"] != float64(300) {
		t.Fatalf("POST /api/jobs expect_sec = %v, want 300", gotBody["expect_sec"])
	}

	ls := jobCmd()
	ls.SetArgs([]string{"--server", srv.URL, "list"})
	var lsOut bytes.Buffer
	ls.SetOut(&lsOut)
	if err := ls.Execute(); err != nil {
		t.Fatal(err)
	}
	text := lsOut.String()
	if !strings.Contains(text, "EXPECT") || !strings.Contains(text, "5m") || !strings.Contains(text, "40m") || !strings.Contains(text, "passed 1x") {
		t.Fatalf("job list output:\n%s", text)
	}
	if strings.Index(text, "short") > strings.Index(text, "long") {
		t.Fatalf("job list must preserve API start order (short before long):\n%s", text)
	}
}

func TestJobWaitKeepsPollingUntilDone(t *testing.T) {
	var polls atomic.Int32
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/jobs/9/wait" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if polls.Add(1) <= 2 {
			_, _ = fmt.Fprintln(w, `{"id":9,"state":"queued","position":1}`)
			return
		}
		_, _ = fmt.Fprintln(w, `{"id":9,"state":"succeeded"}`)
	}))
	defer srv.Close()

	cmd := jobCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--server", srv.URL, "wait", "9", "--timeout", "2s"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("job wait = %v\n%s", err, out.String())
	}
	if polls.Load() != 3 || !strings.Contains(out.String(), "job 9 succeeded") {
		t.Fatalf("polls=%d out=%q, want 3 polls and succeeded", polls.Load(), out.String())
	}
}

func TestJobWaitTimeoutReportsStateAndExitCode(t *testing.T) {
	for _, tc := range []struct {
		name     string
		showCode int
		showBody string
		wantText string
	}{
		{
			name:     "queued with position",
			showCode: http.StatusOK,
			showBody: `{"id":9,"state":"queued","position":2}`,
			wantText: "job 9 is still queued (2 ahead) after waiting 50ms (--timeout); the job was not canceled",
		},
		{
			name:     "running",
			showCode: http.StatusOK,
			showBody: `{"id":9,"state":"running"}`,
			wantText: "job 9 is still running after waiting 50ms (--timeout); the job was not canceled",
		},
		{
			name:     "show fails",
			showCode: http.StatusInternalServerError,
			showBody: `{"error":"boom"}`,
			wantText: "wait for job 9 ended after 50ms (--timeout); the job was not canceled",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/jobs/9/wait":
					<-r.Context().Done()
				case "/api/jobs/9":
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.showCode)
					_, _ = fmt.Fprintln(w, tc.showBody)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			cmd := jobCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs([]string{"--server", srv.URL, "wait", "9", "--timeout", "50ms"})
			err := cmd.Execute()
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("err = %v, want context.DeadlineExceeded", err)
			}
			var coded interface{ ExitCode() int }
			if !errors.As(err, &coded) || coded.ExitCode() != jobWaitTimeoutExitCode {
				t.Fatalf("err = %v, want exit code %d", err, jobWaitTimeoutExitCode)
			}
			if err.Error() != tc.wantText {
				t.Fatalf("err = %q, want %q", err.Error(), tc.wantText)
			}
			if strings.Contains(err.Error(), "timeout=240") || strings.Contains(err.Error(), "context deadline exceeded") {
				t.Fatalf("err = %q, must not expose inner request timeout text", err.Error())
			}
		})
	}
}

func TestJobWaitTimeoutReturnsFinishedJob(t *testing.T) {
	for _, tc := range []struct {
		name     string
		showBody string
		asJSON   bool
		wantCode int
		wantOut  string
	}{
		{
			name:     "succeeded",
			showBody: `{"id":9,"state":"succeeded","outputs":["out.png"]}`,
			wantOut:  "job 9 succeeded\nout.png\n",
		},
		{
			name:     "failed",
			showBody: `{"id":9,"state":"failed","exit_code":7}`,
			wantCode: 7,
		},
		{
			name:     "succeeded json",
			showBody: `{"id":9,"state":"succeeded"}`,
			asJSON:   true,
			wantOut:  `"state": "succeeded"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/jobs/9/wait":
					<-r.Context().Done()
				case "/api/jobs/9":
					w.Header().Set("Content-Type", "application/json")
					_, _ = fmt.Fprintln(w, tc.showBody)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			args := []string{"--server", srv.URL, "wait", "9", "--timeout", "50ms"}
			if tc.asJSON {
				args = append(args, "--json")
			}
			cmd := jobCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs(args)
			err := cmd.Execute()
			if tc.wantCode == 0 {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
			} else {
				var coded interface{ ExitCode() int }
				if !errors.As(err, &coded) || coded.ExitCode() != tc.wantCode {
					t.Fatalf("err = %v, want exit code %d", err, tc.wantCode)
				}
			}
			if tc.wantOut != "" && !strings.Contains(out.String(), tc.wantOut) {
				t.Fatalf("out = %q, want substring %q", out.String(), tc.wantOut)
			}
		})
	}
}

func TestJobWaitUnknownJobFailsFast(t *testing.T) {
	var calls atomic.Int32
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, `{"error":"job 99 not found"}`, http.StatusNotFound)
	}))
	defer srv.Close()

	cmd := jobCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--server", srv.URL, "wait", "99", "--timeout", "5s"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "404 Not Found") {
		t.Fatalf("err = %v, want 404 Not Found", err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, must not look like a wait timeout", err)
	}
	var coded interface{ ExitCode() int }
	if errors.As(err, &coded) {
		t.Fatalf("err = %v, want plain CLI error exit code rather than %d", err, coded.ExitCode())
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}
}

func TestJobWaitExitCodes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		body     string
		wantCode int
	}{
		{name: "succeeded", body: `{"id":9,"state":"succeeded"}`, wantCode: 0},
		{name: "failed with exit code", body: `{"id":9,"state":"failed","exit_code":7}`, wantCode: 7},
		{name: "failed without exit code", body: `{"id":9,"state":"failed"}`, wantCode: 1},
		{name: "timed out", body: `{"id":9,"state":"timed_out"}`, wantCode: 124},
		{name: "canceled", body: `{"id":9,"state":"canceled"}`, wantCode: 130},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintln(w, tc.body)
			}))
			defer srv.Close()

			cmd := jobCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs([]string{"--server", srv.URL, "wait", "9"})
			err := cmd.Execute()
			if tc.wantCode == 0 {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			var coded interface{ ExitCode() int }
			if !errors.As(err, &coded) || coded.ExitCode() != tc.wantCode {
				t.Fatalf("err = %v, want exit code %d", err, tc.wantCode)
			}
		})
	}
}
