package director

import (
	"testing"
	"time"
)

func TestCodexWatcherExitsAfterTimeout(t *testing.T) {
	d := New(Config{StateDir: t.TempDir()})
	start := &codexStart{home: t.TempDir(), cwd: t.TempDir(), since: time.Now()}
	d.codex[7] = start
	timing := codexWatchTiming{min: 20 * time.Millisecond, max: 20 * time.Millisecond, timeout: 5 * time.Millisecond}
	done := make(chan struct{})
	go func() {
		d.watchCodexWithTiming(7, start, timing)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("codex director watcher did not exit after its timeout")
	}
	d.life.Lock()
	_, still := d.codex[7]
	d.life.Unlock()
	if still {
		t.Fatal("timed-out codex watcher left its pending start registered")
	}
}
