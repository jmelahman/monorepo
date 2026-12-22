//go:build unix

package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jmelahman/kanban/internal/sandbox"
)

func openEphemeral(t *testing.T) (*Queue, *recBus, *sandbox.Sandbox) {
	t.Helper()
	bus := &recBus{}
	q, err := Load(t.TempDir(), bus, true)
	if err != nil {
		t.Fatal(err)
	}
	q.Resume()
	t.Cleanup(func() { closeAndEndJobs(q) })
	sb := &sandbox.Sandbox{ID: "sbx-mem", Spec: sandbox.Spec{Direct: true, Dir: t.TempDir()}}
	return q, bus, sb
}

func TestParseMemAvailable(t *testing.T) {
	sample := "MemTotal:       32668104 kB\nMemFree:         2345678 kB\nMemAvailable:    9437184 kB\nBuffers:          100 kB\n"
	got, err := parseMemAvailable([]byte(sample))
	if err != nil {
		t.Fatalf("parseMemAvailable: %v", err)
	}
	want := int64(9437184) * 1024
	if got != want {
		t.Fatalf("parseMemAvailable = %d, want %d", got, want)
	}
	if s := formatMemoryWait(got, 12*gibBytes); s != "waiting for memory: 9 of 12 GB free" {
		t.Fatalf("formatMemoryWait = %q, want %q", s, "waiting for memory: 9 of 12 GB free")
	}
	for name, bad := range map[string]string{
		"missing":      "MemTotal: 1000 kB\n",
		"empty value":  "MemAvailable:\n",
		"negative":     "MemAvailable: -5 kB\n",
		"unknown unit": "MemAvailable: 5 TB\n",
	} {
		if _, err := parseMemAvailable([]byte(bad)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestMemoryWaitHoldsHeadAndReleases(t *testing.T) {
	q, _, sb := openEphemeral(t)
	var avail atomic.Int64
	avail.Store(9 * gibBytes)
	q.memAvailable = func() (int64, error) { return avail.Load(), nil }
	q.memoryWaitPoll = 25 * time.Millisecond
	q.SetMemoryPolicy(MemoryPolicy{
		MinBytes: func(_ int64, resource string) int64 {
			if resource == "unreal" {
				return 12 * gibBytes
			}
			return 0
		},
	})

	first, err := q.Submit(Spec{BoardID: 1, Sandbox: sb, Resource: "unreal", Command: "echo first >> order"})
	if err != nil {
		t.Fatal(err)
	}
	if first.State != Queued || first.Position != 0 || first.WaitReason != "waiting for memory: 9 of 12 GB free" || first.MemoryWaitSince == nil {
		t.Fatalf("first job = %+v, want held at head waiting for 9 of 12 GB", first)
	}

	// Second job on the same resource waits behind the held head.
	second, err := q.Submit(Spec{BoardID: 1, Sandbox: sb, Resource: "unreal", Command: "echo second >> order"})
	if err != nil {
		t.Fatal(err)
	}
	if second.State != Queued || second.Position != 1 || second.WaitReason != "" {
		t.Fatalf("second job = %+v, want queued at position 1 behind head", second)
	}

	// A job on another resource (or none) runs immediately.
	other, err := q.Submit(Spec{BoardID: 1, Sandbox: sb, Resource: "cpu", Command: "echo cpu"})
	if err != nil {
		t.Fatal(err)
	}
	if got := wait(t, q, other.ID); got.State != Succeeded {
		t.Fatalf("other resource job = %+v, want succeeded", got)
	}

	// Still held, updating WaitReason when free memory moves to 10 GB.
	avail.Store(10 * gibBytes)
	eventually(t, "wait reason updated to 10 GB", func() bool {
		j, _ := q.Get(first.ID)
		return j.State == Queued && j.WaitReason == "waiting for memory: 10 of 12 GB free"
	})

	// Once room opens, both run in submission order and wait fields clear.
	avail.Store(12 * gibBytes)
	done1 := wait(t, q, first.ID)
	done2 := wait(t, q, second.ID)
	if done1.State != Succeeded || done1.WaitReason != "" || done1.MemoryWaitSince != nil {
		t.Fatalf("first done = %+v, want succeeded with wait cleared", done1)
	}
	if done2.State != Succeeded {
		t.Fatalf("second done = %+v, want succeeded", done2)
	}
	order, _ := os.ReadFile(filepath.Join(sb.Spec.Dir, "order"))
	if string(order) != "first\nsecond\n" {
		t.Fatalf("order = %q, want first then second", order)
	}
}

func TestMemoryWaitNoSettingRunsImmediately(t *testing.T) {
	q, _, sb := openEphemeral(t)
	var memCalls atomic.Int64
	q.memAvailable = func() (int64, error) {
		memCalls.Add(1)
		return 0, errors.New("should not be read")
	}
	q.SetMemoryPolicy(MemoryPolicy{
		MinBytes: func(int64, string) int64 { return 0 },
	})
	j, err := q.Submit(Spec{BoardID: 1, Sandbox: sb, Resource: "unreal", Command: "echo ok"})
	if err != nil {
		t.Fatal(err)
	}
	done := wait(t, q, j.ID)
	if done.State != Succeeded {
		t.Fatalf("job = %+v, want succeeded", done)
	}
	if memCalls.Load() != 0 {
		t.Fatalf("memAvailable called %d times with no setting, want 0", memCalls.Load())
	}
}

func TestMemoryWaitNoticeFiresOnceAfterTenMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		q, err := Load(dir, &recBus{}, true)
		if err != nil {
			t.Fatal(err)
		}
		q.Resume()

		var mu sync.Mutex
		var noticed []Job
		q.memAvailable = func() (int64, error) { return 9 * gibBytes, nil }
		q.SetMemoryPolicy(MemoryPolicy{
			MinBytes: func(_ int64, resource string) int64 {
				if resource == "unreal" {
					return 12 * gibBytes
				}
				return 0
			},
			OnWait: func(j Job) {
				mu.Lock()
				noticed = append(noticed, j)
				mu.Unlock()
			},
		})
		sb := &sandbox.Sandbox{ID: "sbx-1", Spec: sandbox.Spec{Direct: true, Dir: t.TempDir()}}
		j, err := q.Submit(Spec{BoardID: 1, Name: "cook", Sandbox: sb, Resource: "unreal", Command: "true"})
		if err != nil {
			t.Fatal(err)
		}
		if j.WaitReason != "waiting for memory: 9 of 12 GB free" {
			t.Fatalf("initial wait reason = %q", j.WaitReason)
		}

		// Just before 10 minutes: no notice yet.
		time.Sleep(9*time.Minute + 55*time.Second)
		synctest.Wait()
		mu.Lock()
		gotBefore := len(noticed)
		mu.Unlock()
		if gotBefore != 0 {
			t.Fatalf("noticed %d times before 10m, want 0", gotBefore)
		}

		// At 10 minutes: exactly one notice.
		time.Sleep(5 * time.Second)
		synctest.Wait()
		mu.Lock()
		gotAt := len(noticed)
		var firstNotice Job
		if gotAt > 0 {
			firstNotice = noticed[0]
		}
		mu.Unlock()
		if gotAt != 1 {
			t.Fatalf("noticed %d times at 10m, want 1", gotAt)
		}
		if firstNotice.ID != j.ID || firstNotice.WaitReason != "waiting for memory: 9 of 12 GB free" {
			t.Fatalf("notice job = %+v", firstNotice)
		}

		// Waiting longer sends no duplicate notice.
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		mu.Lock()
		gotLater := len(noticed)
		mu.Unlock()
		if gotLater != 1 {
			t.Fatalf("noticed %d times after 15m, want 1", gotLater)
		}

		// Restarting preserves MemoryNoticed, so no duplicate after reopen.
		q.Close()
		q2, err := Load(dir, nil, true)
		if err != nil {
			t.Fatal(err)
		}
		q2.memAvailable = func() (int64, error) { return 9 * gibBytes, nil }
		q2.SetMemoryPolicy(MemoryPolicy{
			MinBytes: func(_ int64, resource string) int64 {
				if resource == "unreal" {
					return 12 * gibBytes
				}
				return 0
			},
			OnWait: func(j Job) {
				mu.Lock()
				noticed = append(noticed, j)
				mu.Unlock()
			},
		})
		q2.Resume()
		time.Sleep(15 * time.Second)
		synctest.Wait()
		mu.Lock()
		gotAfterRestart := len(noticed)
		mu.Unlock()
		if gotAfterRestart != 1 {
			t.Fatalf("noticed %d times after restart, want 1", gotAfterRestart)
		}
		// Cancel clears wait metadata.
		canceled, err := q2.Cancel(j.ID)
		if err != nil {
			t.Fatal(err)
		}
		if canceled.State != Canceled || canceled.WaitReason != "" || canceled.MemoryWaitSince != nil {
			t.Fatalf("canceled = %+v", canceled)
		}
		q2.Close()
	})
}

func TestMemoryWaitPollerDoesNotSpamEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q, bus, sb := openEphemeral(t)
		q.memAvailable = func() (int64, error) { return 9 * gibBytes, nil }
		q.SetMemoryPolicy(MemoryPolicy{
			MinBytes: func(_ int64, resource string) int64 {
				if resource == "unreal" {
					return 12 * gibBytes
				}
				return 0
			},
		})
		if _, err := q.Submit(Spec{BoardID: 1, Sandbox: sb, Resource: "unreal", Command: "true"}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Second)
		synctest.Wait()
		bus.mu.Lock()
		n := len(bus.events)
		bus.mu.Unlock()
		// Submit publishes the queued event once (and schedule publishes it).
		// Unchanged poll ticks must not append more events.
		if n > 2 {
			t.Fatalf("published %d events during unchanged wait, want <= 2", n)
		}
	})
}

func TestParseUnitStateAndOOMHelpers(t *testing.T) {
	active, result, failed, err := parseUnitState("ActiveState=failed\nResult=oom-kill\n")
	if err != nil || active || !failed || result != "oom-kill" {
		t.Fatalf("got active=%v result=%q failed=%v err=%v", active, result, failed, err)
	}
	active, result, failed, err = parseUnitState("ActiveState=active\nResult=success\n")
	if err != nil || !active || failed || result != "success" {
		t.Fatalf("got active=%v result=%q failed=%v err=%v", active, result, failed, err)
	}
	if _, _, _, err := parseUnitState("Result=success\n"); err == nil {
		t.Fatal("expected error for missing ActiveState")
	}

	if got := cgroupV2Path("0::/user.slice/user-1000.slice/kanban-job-1.service\n"); got != "user.slice/user-1000.slice/kanban-job-1.service" {
		t.Fatalf("cgroupV2Path = %q", got)
	}
	if got := cgroupV2Path("0::/../../etc/passwd\n"); got != "" {
		t.Fatalf("unsafe cgroupV2Path = %q, want empty", got)
	}
	events := "low 0\nhigh 0\nmax 0\noom 2\noom_kill 1\n"
	if got := parseOOMKillCount([]byte(events)); got != 1 {
		t.Fatalf("parseOOMKillCount = %d, want 1", got)
	}
}

func TestWatchUnitReportsOOMKillAndResetsFailed(t *testing.T) {
	cases := []struct {
		name        string
		activeState string
		result      string
		exitFile    string
		stopReason  State
		cgroupOOM   bool
		wantState   State
		wantOOM     bool
		wantExit    *int
		wantReset   bool
	}{
		{
			name:        "systemd Result=oom-kill without exit file",
			activeState: "failed",
			result:      "oom-kill",
			wantState:   Failed,
			wantOOM:     true,
			wantReset:   true,
		},
		{
			name:        "systemd Result=oom-kill with exit 137",
			activeState: "failed",
			result:      "oom-kill",
			exitFile:    "137\n",
			wantState:   Failed,
			wantOOM:     true,
			wantExit:    new(137),
			wantReset:   true,
		},
		{
			name:        "cgroup oom_kill seen even if unit result is success",
			activeState: "inactive",
			result:      "success",
			exitFile:    "137\n",
			cgroupOOM:   true,
			wantState:   Failed,
			wantOOM:     true,
			wantExit:    new(137),
		},
		{
			name:        "plain exit 137 without oom signal is not labeled OOM",
			activeState: "failed",
			result:      "exit-code",
			exitFile:    "137\n",
			wantState:   Failed,
			wantOOM:     false,
			wantExit:    new(137),
			wantReset:   true,
		},
		{
			name:        "canceled job keeps canceled state even with oom-kill",
			activeState: "failed",
			result:      "oom-kill",
			stopReason:  Canceled,
			wantState:   Canceled,
			wantOOM:     false,
			wantReset:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q, _, _ := openEphemeral(t)
			binDir := t.TempDir()
			resetLog := filepath.Join(binDir, "reset.log")
			fakeSystemctl := filepath.Join(binDir, "systemctl")
			script := fmt.Sprintf(`#!/bin/sh
if [ "$2" = "show" ]; then
  printf 'ActiveState=%s\nResult=%s\n'
  exit 0
fi
if [ "$2" = "reset-failed" ]; then
  printf '%%s\n' "$3" >> %s
  exit 0
fi
exit 1
`, tc.activeState, tc.result, shQuote(resetLog))
			if err := os.WriteFile(fakeSystemctl, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			q.systemd = true
			q.systemctl = fakeSystemctl
			q.oomCheck = func(runState) bool { return tc.cgroupOOM }

			now := time.Now()
			unit := "kanban-job-1-fake"
			e := &entry{
				job: Job{
					ID: 1, BoardID: 1, Resource: "unreal", State: Running,
					Command: "true", TimeoutSec: 60, StartedAt: &now,
					LogPath: q.file(1, ".log"),
				},
				run:  runState{Runner: runnerSystemd, Unit: unit, BootID: bootID(), StopReason: tc.stopReason},
				done: make(chan struct{}),
			}
			if tc.exitFile != "" {
				if err := os.WriteFile(q.file(1, ".exit"), []byte(tc.exitFile), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			q.mu.Lock()
			q.jobs[1] = e
			q.watchUnit(e)
			q.mu.Unlock()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			got, err := q.Wait(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			if got.State != tc.wantState {
				t.Fatalf("state = %s, want %s (job=%+v)", got.State, tc.wantState, got)
			}
			if got.OOMKilled != tc.wantOOM {
				t.Fatalf("oom_killed = %v, want %v (job=%+v)", got.OOMKilled, tc.wantOOM, got)
			}
			if tc.wantOOM && !strings.Contains(got.Error, "out of memory") {
				t.Fatalf("error = %q, want out of memory message", got.Error)
			}
			if (got.ExitCode == nil) != (tc.wantExit == nil) || (tc.wantExit != nil && *got.ExitCode != *tc.wantExit) {
				t.Fatalf("exit_code = %v, want %v", got.ExitCode, tc.wantExit)
			}
			if tc.wantReset {
				eventually(t, "reset-failed called", func() bool {
					data, _ := os.ReadFile(resetLog)
					return strings.TrimSpace(string(data)) == unit+".service"
				})
			} else if _, err := os.Stat(resetLog); !os.IsNotExist(err) {
				t.Fatalf("reset-failed should not be called when active_state=%s", tc.activeState)
			}
		})
	}
}
