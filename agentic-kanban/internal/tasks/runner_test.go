package tasks

import (
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/sandbox"
)

func TestSubstituteVSCodeVars(t *testing.T) {
	const ws = "/workspace/services/api"
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "workspaceFolder", in: "${workspaceFolder}/bin", want: "/workspace/services/api/bin"},
		{name: "workspaceRoot alias", in: "${workspaceRoot}", want: "/workspace/services/api"},
		{name: "basename", in: "${workspaceFolderBasename}", want: "api"},
		{name: "unknown var left literal", in: "${notAVar}", want: "${notAVar}"},
		{name: "multiple", in: "${workspaceFolder}:${workspaceFolderBasename}", want: "/workspace/services/api:api"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := substituteVSCodeVars(tc.in, ws); got != tc.want {
				t.Errorf("substituteVSCodeVars(%q) = %q; want %q", tc.in, got, tc.want)
			}
		})
	}
}

type staticSandboxes struct{ sb *sandbox.Sandbox }

func (s staticSandboxes) Sandbox(int64) *sandbox.Sandbox { return s.sb }
func (s staticSandboxes) SandboxRunning(string) bool     { return true }

func TestSubscribeUnknownDoesNotRetainChannel(t *testing.T) {
	r := NewRunner(nil, nil, nil)
	ch, cancel := r.Subscribe(9999)
	defer cancel()
	if _, ok := <-ch; ok {
		t.Fatal("unknown run subscription returned an open channel")
	}
	r.mu.Lock()
	n := len(r.channels)
	r.mu.Unlock()
	if n != 0 {
		t.Fatalf("channels retained = %d, want 0", n)
	}
}

func TestFinishedTaskRunEvictsChannel(t *testing.T) {
	r, _, sess := newOrphanEnv(t, "c1")
	dir := t.TempDir()
	r.sandboxes = staticSandboxes{sb: &sandbox.Sandbox{ID: "c1", Spec: sandbox.Spec{Direct: true, Dir: dir}}}
	tr, err := r.Start(t.Context(), sess, VSCodeTask{Label: "echo", Command: "sleep 0.2; echo hello", Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	ch, cancel := r.Subscribe(tr.ID)
	defer cancel()
	select {
	case line, ok := <-ch:
		if !ok || !strings.Contains(line, "hello") {
			t.Fatalf("output = %q (open=%v), want hello", line, ok)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for task output")
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		r.mu.Lock()
		_, retained := r.channels[tr.ID]
		r.mu.Unlock()
		if !retained {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("closed task-run channel was not evicted")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestResolveContainerPath(t *testing.T) {
	// A task's cwd has to resolve against the same directory the task is run
	// from. For a monorepo board that is the subproject, not /workspace — a
	// root-level tasks.json entry with a relative cwd would otherwise land in
	// the wrong tree. Docker exec also rejects any non-absolute WorkingDir.
	const ws = "/workspace/services/api"
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty defaults to the workspace folder", in: "", want: ws},
		{name: "whitespace only", in: "   ", want: ws},
		{name: "relative joins onto the workspace folder", in: "web", want: "/workspace/services/api/web"},
		{name: "substituted then joined", in: "${workspaceFolder}/web", want: "/workspace/services/api/web"},
		{name: "absolute passes through", in: "/opt/tool", want: "/opt/tool"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveContainerPath(tc.in, ws); got != tc.want {
				t.Errorf("resolveContainerPath(%q) = %q; want %q", tc.in, got, tc.want)
			}
		})
	}
}
