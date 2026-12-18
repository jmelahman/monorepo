package usage

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func codexRateLine(at time.Time, primary, secondary float64, sessionReset, weeklyReset time.Time) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":null,"rate_limits":{"limit_id":"codex","primary":{"used_percent":%g,"window_minutes":300,"resets_at":%d},"secondary":{"used_percent":%g,"window_minutes":10080,"resets_at":%d},"plan_type":"plus"}}}`+"\n",
		at.UTC().Format(time.RFC3339Nano), primary, sessionReset.Unix(), secondary, weeklyReset.Unix())
}

func writeCodexRollout(t *testing.T, sessions, day, name, body string, mod time.Time) {
	t.Helper()
	dir := filepath.Join(sessions, day)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestParseCodexRolloutNewestNonEmptySnapshot(t *testing.T) {
	at := time.Date(2026, 12, 18, 16, 0, 0, 0, time.UTC)
	sr, wr := at.Add(time.Hour), at.Add(48*time.Hour)
	data := codexRateLine(at, 10, 2, sr, wr) +
		codexRateLine(at.Add(time.Minute), 12, 3, sr, wr) +
		`{"timestamp":"2026-12-18T16:02:00Z","type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"premium","primary":null,"secondary":null}}}` + "\n" +
		`not json` + "\n" +
		`{"timestamp":"2026-12-18T16:03:00Z","type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":5,"resets_in_seconds":600}}}}` + "\n"
	p := ParseCodexRollout([]byte(data))
	if p == nil || p.Source != "codex-rollout" {
		t.Fatalf("plan = %+v", p)
	}
	// The resets_in_seconds snapshot is newest and only has a primary window.
	if *p.SessionPercent != 5 || p.WeeklyPercent != nil {
		t.Fatalf("percents = %v / %v", p.SessionPercent, p.WeeklyPercent)
	}
	want := time.Date(2026, 12, 18, 16, 13, 0, 0, time.UTC)
	if p.SessionResetsAt == nil || !p.SessionResetsAt.Equal(want) {
		t.Fatalf("session reset = %v, want %v", p.SessionResetsAt, want)
	}

	p = ParseCodexRollout([]byte(data[:len(data)-len(`{"timestamp":"2026-12-18T16:03:00Z","type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":5,"resets_in_seconds":600}}}}`+"\n")]))
	if p == nil || *p.SessionPercent != 12 || *p.WeeklyPercent != 3 || !p.WeeklyResetsAt.Equal(wr.Truncate(time.Second)) {
		t.Fatalf("plan = %+v", p)
	}
	if !p.LastSeenAt.Equal(at.Add(time.Minute)) {
		t.Fatalf("last seen = %v", p.LastSeenAt)
	}
}

func TestReadCodexRolloutsNewestFilesOnly(t *testing.T) {
	ClearCache()
	now := time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC)
	sessions := filepath.Join(t.TempDir(), "sessions")
	sr, wr := now.Add(time.Hour), now.Add(72*time.Hour)

	// The newest snapshot lives in yesterday's directory: a long session.
	writeCodexRollout(t, sessions, "2026/12/17", "rollout-a.jsonl",
		codexRateLine(now.Add(-time.Minute), 70, 20, sr, wr), now.Add(-time.Minute))
	writeCodexRollout(t, sessions, "2026/12/18", "rollout-b.jsonl",
		codexRateLine(now.Add(-time.Hour), 30, 10, sr, wr), now.Add(-time.Hour))
	writeCodexRollout(t, sessions, "2026/12/18", "notes.txt", "x", now)
	// Older day directories are never read, even with a newer timestamp.
	writeCodexRollout(t, sessions, "2026/11/30", "rollout-old.jsonl",
		codexRateLine(now, 99, 99, sr, wr), now)

	p := ReadCodexRollouts(sessions, now)
	if p == nil || *p.SessionPercent != 70 || *p.WeeklyPercent != 20 {
		t.Fatalf("plan = %+v", p)
	}

	// Once the session window's reset passes, it reads as a fresh 0% window.
	ClearCache()
	later := sr.Add(time.Minute)
	p = ReadCodexRollouts(sessions, later)
	if p == nil || *p.SessionPercent != 0 || p.SessionResetsAt != nil || *p.WeeklyPercent != 20 {
		t.Fatalf("expired plan = %+v", p)
	}
}

func TestReadCodexRolloutsMissingDir(t *testing.T) {
	ClearCache()
	if p := ReadCodexRollouts(filepath.Join(t.TempDir(), "nope"), time.Now()); p != nil {
		t.Fatalf("plan = %+v, want nil", p)
	}
	if p := ReadCodexRollouts("", time.Now()); p != nil {
		t.Fatalf("plan = %+v, want nil", p)
	}
}
