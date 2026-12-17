package tasks

import (
	"fmt"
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

func TestSubscribeJoinsLiveRunBeforeChannelRegistered(t *testing.T) {
	r := NewRunner(nil, nil, nil)
	r.liveMu.Lock()
	r.live[42] = true
	r.liveMu.Unlock()

	ch, cancel := r.Subscribe(42)
	defer cancel()
	r.mu.Lock()
	bc := r.channels[42]
	r.mu.Unlock()
	if bc == nil {
		t.Fatal("Subscribe did not create a channel for a live run")
	}
	bc.publish("early\n")
	select {
	case line, ok := <-ch:
		if !ok || line != "early\n" {
			t.Fatalf("output = %q (open=%v), want early line", line, ok)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for live output")
	}
	select {
	case _, ok := <-ch:
		if !ok {
			t.Fatal("live run subscription closed prematurely")
		}
	default:
	}
	bc.close()
	r.retireChannel(42, bc)
}

func TestFinishedTaskRunRetainsOutputForLaterSubscribe(t *testing.T) {
	r, _, sess := newOrphanEnv(t, "c1")
	dir := t.TempDir()
	r.sandboxes = staticSandboxes{sb: &sandbox.Sandbox{ID: "c1", Spec: sandbox.Spec{Direct: true, Dir: dir}}}
	tr, err := r.Start(t.Context(), sess, VSCodeTask{Label: "echo", Command: "echo hello", Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for r.isLive(tr.ID) {
		if time.Now().After(deadline) {
			t.Fatal("task run did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Opening /output after the run has already exited must still replay the
	// final output, not immediately emit an empty end event.
	ch, cancel := r.Subscribe(tr.ID)
	defer cancel()
	var lines []string
	for {
		select {
		case line, ok := <-ch:
			if !ok {
				if !strings.Contains(strings.Join(lines, ""), "hello") {
					t.Fatalf("replayed output = %q, want hello", strings.Join(lines, ""))
				}
				return
			}
			lines = append(lines, line)
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for completed task output")
		}
	}
}

func TestClosedTaskRunChannelsAreBounded(t *testing.T) {
	r := NewRunner(nil, nil, nil)
	total := int64(maxRetainedClosedChannels + 3)
	for id := int64(1); id <= total; id++ {
		bc := r.getOrCreateChannel(id)
		bc.publish(fmt.Sprintf("line %d\n", id))
		bc.close()
		r.retireChannel(id, bc)
	}
	r.mu.Lock()
	n := len(r.channels)
	r.mu.Unlock()
	if n != maxRetainedClosedChannels {
		t.Fatalf("retained channels = %d, want %d", n, maxRetainedClosedChannels)
	}

	newCh, cancel := r.Subscribe(total)
	defer cancel()
	if line, ok := <-newCh; !ok || line != fmt.Sprintf("line %d\n", total) {
		t.Fatalf("newest retained output = %q (open=%v)", line, ok)
	}
	oldCh, oldCancel := r.Subscribe(1)
	defer oldCancel()
	if _, ok := <-oldCh; ok {
		t.Fatal("oldest evicted channel returned an open stream")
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
