package session

import (
	"testing"
	"time"
)

func TestCodexRolloutWatcherExitsAfterTimeout(t *testing.T) {
	home := t.TempDir()
	b := &sessionPTY{key: brokerKey{sessionID: -1, kind: "agent"}}
	timing := codexWatchTiming{min: 5 * time.Millisecond, max: 20 * time.Millisecond, timeout: 80 * time.Millisecond}
	started := time.Now()
	done := make(chan struct{})
	go func() {
		b.watchCodexRolloutWithTiming(func(int64, string, string) {}, nil, "", 0, home, nil, time.Now(), "", timing)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("codex rollout watcher did not exit after its timeout")
	}
	if elapsed := time.Since(started); elapsed < timing.timeout {
		t.Fatalf("watcher exited after %v, before timeout %v", elapsed, timing.timeout)
	}
}

func TestCodexWatchBackoff(t *testing.T) {
	if defaultCodexWatchTiming.min != 250*time.Millisecond ||
		defaultCodexWatchTiming.max != 2*time.Second ||
		defaultCodexWatchTiming.timeout != 10*time.Minute {
		t.Fatalf("default codex watch timing = %+v", defaultCodexWatchTiming)
	}
	delay := defaultCodexWatchTiming.min
	for want := 500 * time.Millisecond; want <= defaultCodexWatchTiming.max; want *= 2 {
		delay = nextCodexDelay(delay, defaultCodexWatchTiming.max)
		if delay != want {
			t.Fatalf("nextCodexDelay = %v, want %v", delay, want)
		}
	}
	if got := nextCodexDelay(delay, defaultCodexWatchTiming.max); got != defaultCodexWatchTiming.max {
		t.Fatalf("nextCodexDelay cap = %v, want %v", got, defaultCodexWatchTiming.max)
	}
}
