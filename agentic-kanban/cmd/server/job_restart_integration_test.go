//go:build linux

package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/testenv"
)

// jobServer is a real `kanban serve` process with one started session to
// submit jobs from, on its own address and data dir.
type jobServer struct {
	bin, addr, dataDir string
	env                []string
	cmd                *exec.Cmd
	session            int64
}

func (s *jobServer) url() string { return "http://" + s.addr }

func (s *jobServer) start(t *testing.T) {
	t.Helper()
	s.cmd = startKanbanServer(t, s.bin, s.addr, s.dataDir, s.env)
}

func (s *jobServer) submit(t *testing.T, args client.SubmitJobArgs) client.Job {
	t.Helper()
	args.SessionID = s.session
	j, err := client.New(s.url(), nil).SubmitJob(t.Context(), args)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func (s *jobServer) get(t *testing.T, id int64) client.Job {
	t.Helper()
	j, err := client.New(s.url(), nil).GetJob(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func (s *jobServer) await(t *testing.T, id int64, state string) client.Job {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		j := s.get(t, id)
		if j.State == state {
			return j
		}
		if j.Done() || time.Now().After(deadline) {
			t.Fatalf("job = %+v, want %s", j, state)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// gate returns a shell command that blocks until open is called, so that a job
// ends when the test says and not after a sleep that a loaded machine can
// outlast.
func (s *jobServer) gate(t *testing.T) (wait string, open func()) {
	t.Helper()
	path := filepath.Join(s.dataDir, "gate")
	return "while [ ! -e '" + path + "' ]; do sleep 0.1; done", func() {
		t.Helper()
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// newJobServer starts a server whose jobs run as systemd user units. Its
// directories are under the user's cache dir, because a unit can't see a
// private /tmp. See REGRESSIONS.md: "Detached jobs run as units, so their
// files must be visible to systemd".
func newJobServer(t *testing.T) *jobServer {
	t.Helper()
	if err := exec.Command("systemctl", "--user", "show", "--property=Version").Run(); err != nil {
		t.Skip("needs systemd's user manager")
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(cache, "kanban-job-restart-") //nolint:usetesting // units cannot see t.TempDir() under a private /tmp
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	// Registered before the server starts, so it runs after the server is
	// gone and before root is.
	s := &jobServer{}
	t.Cleanup(func() {
		if s.dataDir != "" {
			testenv.RemoveJobUnits(t, filepath.Join(s.dataDir, "jobs"))
		}
	})
	proj, bin := filepath.Join(root, "proj"), filepath.Join(root, "bin")
	for _, dir := range []string{proj, bin} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(proj, ".kanban.toml"), []byte("[sandbox]\nenabled = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexec sleep 600\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	kanban := filepath.Join(bin, "kanban")
	if out, err := exec.Command("go", "build", "-o", kanban, "../..").CombinedOutput(); err != nil {
		t.Fatalf("build kanban: %v\n%s", err, out)
	}
	s.bin = kanban
	s.env = cleanServerEnv(
		"TMPDIR=/tmp", // short enough for the PTY holder's socket path
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"KANBAN_CONFIG="+filepath.Join(root, "config.toml"),
		"KANBAN_BOARD_COMMIT=0",
		"KANBAN_NO_SYSTEMD_SCOPE=1",
	)
	s.cmd, s.addr, s.dataDir = startKanbanServerOnFreeAddr(t, s.bin, func() string { return filepath.Join(root, "data") }, s.env)

	var board, ticket, sess struct {
		ID int64 `json:"id"`
	}
	apiJSON(t, s.url()+"/api/boards", map[string]any{"name": "Jobs", "mount_path": proj}, &board)
	apiJSON(t, fmt.Sprintf("%s/api/boards/%d/tickets", s.url(), board.ID), map[string]any{"title": "Run jobs"}, &ticket)
	apiJSON(t, fmt.Sprintf("%s/api/tickets/%d/session", s.url(), ticket.ID), nil, &sess)
	apiJSON(t, fmt.Sprintf("%s/api/sessions/%d/start", s.url(), sess.ID), nil, nil)
	s.session = sess.ID
	return s
}

// stopLeftovers ends the active jobs and the agent, which outlive the server
// by design. Defer it: the server is still up then, unlike in a t.Cleanup.
func (s *jobServer) stopLeftovers(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 30*time.Second)
	defer cancel()
	c := client.New(s.url(), nil)
	jobs, err := c.ListJobs(ctx, client.ListJobsArgs{Active: true})
	if err != nil {
		t.Errorf("list leftover jobs: %v", err)
	}
	for _, j := range jobs {
		if _, err := c.CancelJob(ctx, j.ID); err != nil {
			t.Errorf("cancel leftover job %d: %v", j.ID, err)
		}
	}
	resp, err := http.Post(fmt.Sprintf("%s/api/sessions/%d/stop", s.url(), s.session), "application/json", nil)
	if err != nil {
		t.Errorf("stop session: %v", err)
		return
	}
	_ = resp.Body.Close()
}

// The whole journey: one job runs through the restart, two more wait for its
// resource, and a `kanban job wait` started before the restart sees it out.
func testJobsSurviveRestart(t *testing.T, sig syscall.Signal) {
	t.Helper()
	s := newJobServer(t)
	defer s.stopLeftovers(t)
	hold, release := s.gate(t)
	first := s.submit(t, client.SubmitJobArgs{Resource: "unreal", Command: "echo begin; " + hold + "; echo end; exit 7"})
	second := s.submit(t, client.SubmitJobArgs{Resource: "unreal", Command: "echo second"})
	third := s.submit(t, client.SubmitJobArgs{Resource: "unreal", Command: "echo third"})
	s.await(t, first.ID, "running")

	var out bytes.Buffer
	wait := exec.Command(s.bin, "job", "wait", "--log", "--timeout", "60s", "--server", s.url(), strconv.FormatInt(first.ID, 10))
	wait.Env, wait.Stdout, wait.Stderr = s.env, &out, &out
	if err := wait.Start(); err != nil {
		t.Fatal(err)
	}

	stopKanbanServer(t, s.cmd, sig)
	s.start(t)
	if j := s.get(t, first.ID); j.State != "running" {
		t.Errorf("running job after restart = %+v, want running", j)
	}
	if j := s.get(t, second.ID); j.State != "queued" {
		t.Errorf("queued job after restart = %+v, want queued", j)
	}

	release()
	_ = wait.Wait()
	if code := wait.ProcessState.ExitCode(); code != 7 {
		t.Errorf("job wait exited %d, want the job's 7; output:\n%s", code, out.String())
	}
	if got := out.String(); strings.Count(got, "begin\n") != 1 || strings.Count(got, "end\n") != 1 {
		t.Errorf("job wait --log printed %q, want each line once", got)
	}
	a, b := s.get(t, first.ID), s.await(t, second.ID, "succeeded")
	c := s.await(t, third.ID, "succeeded")
	if b.StartedAt.Before(*a.FinishedAt) || c.StartedAt.Before(*b.FinishedAt) {
		t.Errorf("jobs sharing a resource overlapped: %+v\n%+v\n%+v", a, b, c)
	}
}

func TestJobsSurviveServerSIGTERM(t *testing.T) { testJobsSurviveRestart(t, syscall.SIGTERM) }

func TestJobsSurviveServerSIGKILL(t *testing.T) { testJobsSurviveRestart(t, syscall.SIGKILL) }

func TestJobEndingWhileServerIsDownKeepsItsExitCode(t *testing.T) {
	s := newJobServer(t)
	defer s.stopLeftovers(t)
	hold, release := s.gate(t)
	j := s.submit(t, client.SubmitJobArgs{Command: hold + "; exit 5"})
	s.await(t, j.ID, "running")
	stopKanbanServer(t, s.cmd, syscall.SIGTERM)
	// A server that sees the job end records it and removes the exit file.
	release()
	waitFile(t, filepath.Join(s.dataDir, "jobs", strconv.FormatInt(j.ID, 10)+".exit"), 20*time.Second)

	s.start(t)
	if got := s.await(t, j.ID, "failed"); got.ExitCode == nil || *got.ExitCode != 5 {
		t.Fatalf("job = %+v, want exit code 5", got)
	}
}

func TestReattachedJobsCanBeCanceledAndTimeOut(t *testing.T) {
	s := newJobServer(t)
	defer s.stopLeftovers(t)
	cancel := s.submit(t, client.SubmitJobArgs{Command: "sleep 300"})
	expire := s.submit(t, client.SubmitJobArgs{Command: "sleep 300", TimeoutSec: 4})
	s.await(t, cancel.ID, "running")
	s.await(t, expire.ID, "running")
	stopKanbanServer(t, s.cmd, syscall.SIGTERM)
	s.start(t)

	got, err := client.New(s.url(), nil).CancelJob(t.Context(), cancel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "canceled" {
		t.Errorf("job = %+v, want canceled", got)
	}
	s.await(t, expire.ID, "timed_out")

	raw, err := exec.Command("systemctl", "--user", "list-units", "--all", "--output=json", "kanban-job-*").Output()
	if err != nil {
		t.Fatal(err)
	}
	var units []struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(raw, &units); err != nil {
		t.Fatal(err)
	}
	for _, u := range units {
		if strings.Contains(u.Description, s.dataDir) {
			t.Errorf("unit left running: %s", u.Description)
		}
	}
}
