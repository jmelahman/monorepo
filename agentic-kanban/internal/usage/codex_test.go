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
	sr, wr := now.Add(time.Second), now.Add(72*time.Hour)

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

	// Even a hit on the read memo must omit a window at its reset.
	later := sr
	p = ReadCodexRollouts(sessions, later)
	if p == nil || p.SessionPercent != nil || p.SessionResetsAt != nil || *p.WeeklyPercent != 20 {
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

func TestParseCodexScreenUsageLimit(t *testing.T) {
	loc, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 20, 12, 35, 0, 0, loc)
	screen := "You've hit your usage limit. Upgrade to Plus to continue using Codex, or try again at 3:32 PM.\n"
	got := ParseCodexScreen(screen, now)
	if len(got) != 1 || got[0].Kind != "session" || got[0].Percent != 100 {
		t.Fatalf("limits = %+v", got)
	}
	want := time.Date(2026, 12, 20, 21, 32, 0, 0, time.UTC)
	if got[0].ResetText != "3:32 PM" || got[0].ResetsAt == nil || !got[0].ResetsAt.Equal(want) {
		t.Fatalf("reset = %v text %q, want %v", got[0].ResetsAt, got[0].ResetText, want)
	}

	// A banner left on an idle screen after its reset must not roll forward
	// to the next day and re-apply the limit.
	cached, changed := MergeCodexScreenTracked(nil, got, now)
	if !changed || cached.SessionResetsAt == nil || !cached.SessionResetsAt.Equal(want) {
		t.Fatalf("initial banner not applied: changed=%v plan=%+v", changed, cached)
	}
	after := want.Add(time.Hour)
	merged, changed := MergeCodexScreenTracked(cached, ParseCodexScreen(screen, after), after)
	if changed || merged.SessionResetsAt == nil || !merged.SessionResetsAt.Equal(want) {
		t.Fatalf("stale banner re-applied: changed=%v plan=%+v", changed, merged)
	}
	if plan := MergePlans(merged, nil, after); plan != nil && plan.SessionPercent != nil {
		t.Fatalf("expired limit still present: %+v", plan)
	}

	// A rejected rolled banner still records its unchanged screen, so the
	// same screen is not accepted once the next-day clock enters the 5-hour
	// window, even when the cache starts cold. The seen-only cache survives
	// a round trip through disk.
	cold, changed := MergeCodexScreenTracked(nil, ParseCodexScreen(screen, after), after)
	if !changed || cold == nil || cold.SessionPercent != nil || len(cold.CodexSeen) == 0 {
		t.Fatalf("rejected banner not remembered: changed=%v plan=%+v", changed, cold)
	}
	cachePath := filepath.Join(t.TempDir(), "usage-codex-screen.json")
	if err := WriteCodexScreenCache(cachePath, cold); err != nil {
		t.Fatal(err)
	}
	reloaded := ReadCodexScreenCache(cachePath)
	if reloaded == nil || len(reloaded.CodexSeen) == 0 {
		t.Fatalf("seen-only cache lost on disk: %+v", reloaded)
	}
	nextMorning := time.Date(2026, 12, 21, 10, 27, 0, 0, loc)
	still, changed := MergeCodexScreenTracked(reloaded, ParseCodexScreen(screen, nextMorning), nextMorning)
	if changed || still.SessionPercent != nil {
		t.Fatalf("same untouched screen re-applied next morning: changed=%v plan=%+v", changed, still)
	}
	sameNextDay, changed := MergeCodexScreenTracked(cached, ParseCodexScreen(screen, nextMorning), nextMorning)
	if changed || sameNextDay.SessionResetsAt == nil || !sameNextDay.SessionResetsAt.Equal(want) {
		t.Fatalf("same untouched screen rolled forward: changed=%v plan=%+v", changed, sameNextDay)
	}

	// An old idle screen showing banner A must not overwrite a fresh banner B
	// after the cache has moved on to B.
	freshNow := time.Date(2026, 12, 20, 16, 0, 0, 0, loc)
	screenB := "You've hit your usage limit. Upgrade to Plus to continue using Codex, or try again at 9:00 PM.\n"
	wantB := time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)
	limits := append(ParseCodexScreen(screen, freshNow), ParseCodexScreen(screenB, freshNow)...)
	withB, changed := MergeCodexScreenTracked(cached, limits, freshNow)
	if !changed || withB.SessionResetsAt == nil || !withB.SessionResetsAt.Equal(wantB) {
		t.Fatalf("fresh banner B not applied: changed=%v plan=%+v", changed, withB)
	}
	again, changed := MergeCodexScreenTracked(withB, limits, freshNow.Add(time.Minute))
	if changed || again.SessionResetsAt == nil || !again.SessionResetsAt.Equal(wantB) {
		t.Fatalf("old banner A overwrote B: changed=%v plan=%+v", changed, again)
	}
	if served := MergePlans(nil, again, freshNow); served == nil || served.CodexSeen != nil {
		t.Fatalf("cache-only seen map served: %+v", served)
	}

	// The same printed clock time on a later day is a new banner when the
	// observed screen changed, and must still be accepted.
	nextDay := time.Date(2026, 12, 21, 12, 35, 0, 0, loc)
	wantNext := time.Date(2026, 12, 21, 21, 32, 0, 0, time.UTC)
	newScreen := "worker restarted\n" + screen
	next, changed := MergeCodexScreenTracked(cached, ParseCodexScreen(newScreen, nextDay), nextDay)
	if !changed || next.SessionResetsAt == nil || !next.SessionResetsAt.Equal(wantNext) {
		t.Fatalf("changed-screen next-day banner skipped: changed=%v plan=%+v", changed, next)
	}
	nextAgain, changed := MergeCodexScreenTracked(next, ParseCodexScreen(newScreen, nextDay.Add(time.Minute)), nextDay.Add(time.Minute))
	if changed || nextAgain.SessionResetsAt == nil || !nextAgain.SessionResetsAt.Equal(wantNext) {
		t.Fatalf("unchanged new-day screen re-applied: changed=%v plan=%+v", changed, nextAgain)
	}

	// A clock time earlier in the day means the next occurrence.
	night := time.Date(2026, 12, 20, 23, 0, 0, 0, loc)
	late := ParseCodexScreen("You've hit your usage limit. Try again at 2 AM.", night)
	if len(late) != 1 || late[0].ResetsAt == nil || !late[0].ResetsAt.Equal(time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("next-day reset = %+v", late)
	}
}

func TestSupersedeCodexScreenLimit(t *testing.T) {
	screenAt := time.Date(2026, 12, 20, 18, 35, 0, 0, time.UTC)
	reset := screenAt.Add(3 * time.Hour)
	screenPlan, _ := MergeCodexScreenTracked(nil, []CodexLimit{{
		Kind:      "session",
		Percent:   100,
		ResetsAt:  &reset,
		ResetText: "3:32 PM",
	}}, screenAt)
	freshAt := screenAt.Add(time.Minute)
	freshReset := freshAt.Add(2 * time.Hour)
	rollout := &PlanUsage{
		Source:          "codex-rollout",
		SessionPercent:  new(20.0),
		SessionResetsAt: &freshReset,
		SessionAsOf:     &freshAt,
	}
	superseded, changed := SupersedeCodexScreenLimit(screenPlan, rollout)
	if !changed || superseded == nil || superseded.SessionPercent == nil || *superseded.SessionPercent != 20 ||
		superseded.SessionAsOf == nil || !superseded.SessionAsOf.Equal(freshAt) || len(superseded.CodexSeen) == 0 {
		t.Fatalf("screen limit not superseded: changed=%v plan=%+v", changed, superseded)
	}
	if blocked := superseded.LimitAt(freshAt); !blocked.Until.IsZero() {
		t.Fatalf("superseded plan still blocked: %+v", blocked)
	}
	// An older rollout reading cannot override a newer screen observation.
	oldAt := screenAt.Add(-time.Minute)
	older := &PlanUsage{Source: "codex-rollout", SessionPercent: new(10.0), SessionAsOf: &oldAt}
	if next, changed := SupersedeCodexScreenLimit(screenPlan, older); changed || next.SessionPercent == nil || *next.SessionPercent != 100 {
		t.Fatalf("older rollout superseded screen: changed=%v plan=%+v", changed, next)
	}
}
