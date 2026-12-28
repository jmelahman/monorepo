package usage

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// pbVarint encodes v as a protobuf varint.
func pbVarint(v uint64) []byte {
	var out []byte
	for v >= 0x80 {
		out = append(out, byte(v)|0x80)
		v >>= 7
	}
	return append(out, byte(v))
}

// pbInts appends varint fields from (num, value) pairs.
func pbInts(pairs ...uint64) []byte {
	var out []byte
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, pbInt(pairs[i], pairs[i+1])...)
	}
	return out
}

// pbInt appends a varint field.
func pbInt(num, v uint64) []byte {
	return append(pbVarint(num<<3), pbVarint(v)...)
}

// pbMsg appends a length-delimited field.
func pbMsg(num uint64, body []byte) []byte {
	out := append(pbVarint(num<<3|2), pbVarint(uint64(len(body)))...)
	return append(out, body...)
}

// agyGenBlob builds one gen_metadata blob shaped like Antigravity's: the
// generation message (field 1) carrying the usage stats (field 4) and the
// context pair (field 9 → 10). usage is the stats submessage's fields.
func agyGenBlob(usage, ctxPair []byte) []byte {
	gen := pbMsg(4, usage)
	if ctxPair != nil {
		gen = append(gen, pbMsg(9, pbMsg(10, ctxPair))...)
	}
	return pbMsg(1, gen)
}

// writeAgyConversation creates one conversation database with a gen_metadata
// row per blob.
func writeAgyConversation(t *testing.T, dir, name string, modTime time.Time, blobs ...[]byte) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE gen_metadata (idx integer, data blob, size integer NOT NULL DEFAULT 0, PRIMARY KEY (idx))`); err != nil {
		t.Fatal(err)
	}
	for i, blob := range blobs {
		if _, err := db.Exec(`INSERT INTO gen_metadata (idx, data) VALUES (?, ?)`, i, blob); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
}

func TestReadAgyDBsSumsTokensWithoutContextPercent(t *testing.T) {
	ClearCache()
	t.Cleanup(ClearCache)
	dir := filepath.Join(t.TempDir(), "conversations")
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	// Three generations in one recent conversation. Field 3 is the
	// generation's total (thoughts + candidates); kanban recomputes it from
	// fields 9 and 10 instead of trusting the copy.
	recent := [][]byte{
		agyGenBlob(
			pbInts(1, 1533, 2, 1000, 3, 250, 5, 5000, 6, 24, 9, 50, 10, 200),
			pbInts(1, 8000, 4, 512000),
		),
		agyGenBlob(
			pbInts(1, 1533, 2, 800, 3, 150, 5, 9000, 6, 24, 9, 30, 10, 120),
			pbInts(1, 10000, 4, 512000),
		),
		// Some records keep their usage behind a long replay payload.
		append(pbMsg(5, make([]byte, 9000)), agyGenBlob(pbInts(1, 1533, 2, 7, 5, 11, 9, 1, 10, 3), nil)...),
	}
	writeAgyConversation(t, dir, "recent.db", now.Add(-time.Hour), recent...)

	// A newer conversation contributes to last_seen_at, not the fullest window's time.
	writeAgyConversation(t, dir, "newer.db", now, agyGenBlob(nil, pbInts(1, 100, 4, 512000)))

	// An old conversation outside the window contributes nothing.
	oldBlob := agyGenBlob(pbInts(1, 1533, 2, 999, 10, 999), pbInts(1, 400000, 4, 512000))
	writeAgyConversation(t, dir, "old.db", now.Add(-8*24*time.Hour), oldBlob)

	plan, err := ReadAgyDBs(dir, now, 7)
	if err != nil {
		t.Fatal(err)
	}
	if plan == nil || plan.Source != "agy-db" || plan.WindowDays != 7 {
		t.Fatalf("plan = %+v", plan)
	}
	tok := plan.Tokens
	if tok == nil {
		t.Fatal("plan has no tokens")
	}
	// Fields 1 and 6 number the model and the provider: they aren't tokens.
	if tok.Input != 1000+800+7 {
		t.Errorf("input = %d", tok.Input)
	}
	if tok.CacheRead != 14000+11 {
		t.Errorf("cache_read = %d", tok.CacheRead)
	}
	if tok.Output != 323 || tok.Reasoning != 81 {
		t.Errorf("output = %d, reasoning = %d", tok.Output, tok.Reasoning)
	}
	if tok.Total != tok.Input+tok.CacheRead+tok.Output+tok.Reasoning {
		t.Errorf("total = %d", tok.Total)
	}
	// The context pair is a compaction gauge, not plan quota: it must not
	// be exposed as a session percentage.
	if plan.SessionPercent != nil || plan.WeeklyPercent != nil || plan.MonthlyPercent != nil {
		t.Errorf("unexpected quota percentages: session=%v weekly=%v monthly=%v",
			plan.SessionPercent, plan.WeeklyPercent, plan.MonthlyPercent)
	}
	if plan.LastSeenAt == nil || !plan.LastSeenAt.Equal(now) {
		t.Errorf("last seen = %v", plan.LastSeenAt)
	}
	if plan.CostUSD != nil {
		t.Errorf("cost = %v, want nil", plan.CostUSD)
	}
}

func TestReadAgyDBsNoRecentConversations(t *testing.T) {
	ClearCache()
	t.Cleanup(ClearCache)
	dir := filepath.Join(t.TempDir(), "conversations")
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	oldBlob := agyGenBlob(pbInts(1, 1533, 10, 999), nil)
	writeAgyConversation(t, dir, "old.db", now.Add(-30*24*time.Hour), oldBlob)

	plan, err := ReadAgyDBs(dir, now, 7)
	if !errors.Is(err, errNoAgyConversations) {
		t.Fatalf("err = %v, want errNoAgyConversations", err)
	}
	if plan != nil {
		t.Fatalf("plan = %+v, want nil", plan)
	}
}

func TestReadAgyDBsMissingDir(t *testing.T) {
	ClearCache()
	t.Cleanup(ClearCache)
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	if _, err := ReadAgyDBs(filepath.Join(t.TempDir(), "missing"), now, 7); err == nil {
		t.Fatal("missing dir should error")
	}
	if _, err := ReadAgyDBs("", now, 7); err == nil {
		t.Fatal("empty dir should error")
	}
}

func TestParseAgyUsageQuota(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	weeklyReset := time.Date(2026, 12, 21, 22, 7, 53, 0, time.UTC)
	raw := []byte(`{
	  "status": "SUCCESS",
	  "command": {"name": "usage", "data": {"groups": [
	    {"name": "Gemini Models", "buckets": [
	      {"id": "gemini-weekly", "window": "weekly", "remaining_fraction": 0.25, "reset_time": "2026-12-21T22:07:53Z"},
	      {"id": "gemini-5h", "window": "5h", "remaining_fraction": 1, "disabled": true}
	    ]},
	    {"name": "Claude and GPT models", "buckets": [
	      {"id": "3p-weekly", "window": "weekly", "remaining_fraction": 0.5},
	      {"id": "3p-5h", "window": "5h", "remaining_fraction": 0.9}
	    ]}
	  ]}}
	}`)
	plan := ParseAgyUsage(raw, now)
	if plan == nil || plan.Source != "agy-usage" || plan.LastSeenAt == nil || !plan.LastSeenAt.Equal(now) {
		t.Fatalf("plan = %+v", plan)
	}
	// The binding quota is the fullest window across groups: Gemini weekly
	// 75% used beats the other group's 50%; the disabled Gemini 5h bucket is
	// skipped and the 3p 5h bucket gives session 10%.
	if plan.WeeklyPercent == nil || *plan.WeeklyPercent != 75 {
		t.Fatalf("weekly percent = %v, want 75", plan.WeeklyPercent)
	}
	if plan.WeeklyResetsAt == nil || !plan.WeeklyResetsAt.Equal(weeklyReset) ||
		plan.WeeklyAsOf == nil || !plan.WeeklyAsOf.Equal(now) || plan.WeeklySource != "agy-usage" {
		t.Fatalf("weekly metadata = reset %v asof %v source %q", plan.WeeklyResetsAt, plan.WeeklyAsOf, plan.WeeklySource)
	}
	if plan.SessionPercent == nil || *plan.SessionPercent != 10 {
		t.Fatalf("session percent = %v, want 10", plan.SessionPercent)
	}
	if plan.WeeklyStale || plan.SessionStale || plan.Stale {
		t.Fatalf("fresh plan marked stale: %+v", plan)
	}

	// Zero remaining is a full 100% quota with its reset, not 0%.
	raw = []byte(`{"status":"SUCCESS","command":{"data":{"groups":[{"buckets":[
	  {"window":"weekly","remaining_fraction":0,"reset_time":"2026-12-21T22:07:53Z"}
	]}]}}}`)
	plan = ParseAgyUsage(raw, now)
	if plan == nil || plan.WeeklyPercent == nil || *plan.WeeklyPercent != 100 ||
		plan.WeeklyResetsAt == nil || !plan.WeeklyResetsAt.Equal(weeklyReset) {
		t.Fatalf("blocked plan = %+v", plan)
	}

	if got := ParseAgyUsage([]byte("not json"), now); got != nil {
		t.Fatalf("invalid JSON plan = %+v", got)
	}
	if got := ParseAgyUsage([]byte(`{"status":"ERROR","command":{"data":{"groups":[{"buckets":[{"window":"weekly","remaining_fraction":0.5}]}]}}}`), now); got != nil {
		t.Fatalf("error status plan = %+v", got)
	}
	if got := ParseAgyUsage([]byte(`{"status":"SUCCESS"}`), now); got != nil {
		t.Fatalf("missing groups plan = %+v", got)
	}
	if got := ParseAgyUsage([]byte(`{"status":"SUCCESS","command":{"data":{"groups":[{"buckets":[
	  {"window":"5h","remaining_fraction":1,"disabled":true}
	]}]}}}`), now); got != nil {
		t.Fatalf("all-disabled plan = %+v", got)
	}
}

func TestRunAgyUsageRunsCLIAndCaches(t *testing.T) {
	ClearCache()
	t.Cleanup(ClearCache)
	dir := t.TempDir()
	script := "#!/bin/sh\ncat <<'EOF'\n{\"status\":\"SUCCESS\",\"command\":{\"name\":\"usage\",\"data\":{\"groups\":[{\"buckets\":[{\"window\":\"weekly\",\"remaining_fraction\":0.21,\"reset_time\":\"2026-12-21T22:07:53Z\"}]}]}}}\nEOF\n"
	bin := filepath.Join(dir, "agy")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	plan := RunAgyUsage(t.Context(), bin, now)
	if plan == nil || plan.WeeklyPercent == nil || *plan.WeeklyPercent < 78.9 || *plan.WeeklyPercent > 79.1 {
		t.Fatalf("plan = %+v", plan)
	}
	// Within the cache TTL the CLI is not spawned again.
	different := "#!/bin/sh\necho '{\"status\":\"SUCCESS\",\"command\":{\"data\":{\"groups\":[{\"buckets\":[{\"window\":\"weekly\",\"remaining_fraction\":0}]}]}}}'\n"
	if err := os.WriteFile(bin, []byte(different), 0o755); err != nil {
		t.Fatal(err)
	}
	if again := RunAgyUsage(t.Context(), bin, now); again == nil || again.WeeklyPercent == nil || *again.WeeklyPercent < 78.9 || *again.WeeklyPercent > 79.1 {
		t.Fatalf("cached plan = %+v", again)
	}
	// Past the TTL the new binary is read.
	later := now.Add(agyUsageCacheTTL + time.Second)
	if fresh := RunAgyUsage(t.Context(), bin, later); fresh == nil || fresh.WeeklyPercent == nil || *fresh.WeeklyPercent != 100 {
		t.Fatalf("plan after TTL = %+v", fresh)
	}
	if got := RunAgyUsage(t.Context(), "", now); got != nil {
		t.Fatalf("empty bin plan = %+v", got)
	}
}

func TestRunAgyUsageKeepsLastPlanOnFailure(t *testing.T) {
	ClearCache()
	t.Cleanup(ClearCache)
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy")
	script := "#!/bin/sh\necho '{\"status\":\"SUCCESS\",\"command\":{\"data\":{\"groups\":[{\"buckets\":[{\"window\":\"weekly\",\"remaining_fraction\":0,\"reset_time\":\"2026-12-21T22:07:53Z\"}]}]}}}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	if plan := RunAgyUsage(t.Context(), bin, now); plan == nil || plan.WeeklyPercent == nil || *plan.WeeklyPercent != 100 {
		t.Fatalf("initial plan = %+v", plan)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	later := now.Add(agyUsageCacheTTL + time.Second)
	plan := RunAgyUsage(t.Context(), bin, later)
	if plan == nil || plan.WeeklyPercent == nil || *plan.WeeklyPercent != 100 ||
		plan.WeeklyResetsAt == nil || !plan.WeeklyResetsAt.Equal(time.Date(2026, 12, 21, 22, 7, 53, 0, time.UTC)) {
		t.Fatalf("plan after failure = %+v", plan)
	}
}

func TestRunAgyUsageKeepsLastPlanOnFailedEnvelopes(t *testing.T) {
	ClearCache()
	t.Cleanup(ClearCache)
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy")
	write := func(body string) {
		t.Helper()
		script := "#!/bin/sh\ncat <<'EOF'\n" + body + "\nEOF\n"
		if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	write(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"buckets":[{"window":"weekly","remaining_fraction":0,"reset_time":"2026-12-21T22:07:53Z"}]}]}}}`)
	if plan := RunAgyUsage(t.Context(), bin, now); plan == nil || plan.WeeklyPercent == nil || *plan.WeeklyPercent != 100 {
		t.Fatalf("initial plan = %+v", plan)
	}
	keep := func(label, body string, at time.Time) {
		t.Helper()
		write(body)
		plan := RunAgyUsage(t.Context(), bin, at)
		if plan == nil || plan.WeeklyPercent == nil || *plan.WeeklyPercent != 100 ||
			plan.WeeklyResetsAt == nil || !plan.WeeklyResetsAt.Equal(time.Date(2026, 12, 21, 22, 7, 53, 0, time.UTC)) {
			t.Fatalf("%s: plan after failed envelope = %+v", label, plan)
		}
	}
	at := now.Add(agyUsageCacheTTL + time.Second)
	keep("error status", `{"status":"ERROR","command":{"name":"usage","error":"network down"}}`, at)
	at = at.Add(agyUsageCacheTTL + time.Second)
	keep("malformed json", `not json`, at)
	at = at.Add(agyUsageCacheTTL + time.Second)
	keep("unexpected shape", `{"status":"SUCCESS","command":{"name":"usage","data":{}}}`, at)
	at = at.Add(agyUsageCacheTTL + time.Second)
	keep("missing status", `{"command":{"data":{"groups":[{"buckets":[{"window":"weekly","remaining_fraction":0.5}]}]}}}`, at)

	// A valid successful response with no enabled buckets clears the reading.
	write(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"buckets":[{"window":"5h","remaining_fraction":1,"disabled":true}]}]}}}`)
	at = at.Add(agyUsageCacheTTL + time.Second)
	if plan := RunAgyUsage(t.Context(), bin, at); plan != nil {
		t.Fatalf("valid empty response did not clear previous plan: %+v", plan)
	}
	// The cleared result is cached too, so the old plan doesn't flicker back.
	write(`{"status":"ERROR"}`)
	if plan := RunAgyUsage(t.Context(), bin, at.Add(agyUsageCacheTTL/2)); plan != nil {
		t.Fatalf("cleared plan came back inside cache TTL: %+v", plan)
	}
}

func TestParseAgyScreenLimit(t *testing.T) {
	text := "\x1b[31mIndividual quota reached. Please upgrade your subscription to increase your limits. Resets in 6h 4m.\x1b[0m\n"
	limits := ParseAgyScreen(text)
	if len(limits) != 1 || limits[0].Kind != "quota" || limits[0].Percent != 100 ||
		limits[0].ResetIn != 6*time.Hour+4*time.Minute || limits[0].ResetText != "6h 4m" {
		t.Fatalf("limits = %+v", limits)
	}
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	plan, changed := MergeAgyScreenTracked(nil, limits, now)
	reset := now.Add(6*time.Hour + 4*time.Minute)
	if !changed || plan == nil || plan.QuotaPercent == nil || *plan.QuotaPercent != 100 ||
		plan.QuotaResetsAt == nil || !plan.QuotaResetsAt.Equal(reset) ||
		plan.WeeklyPercent != nil || plan.SessionPercent != nil {
		t.Fatalf("merged = changed %v plan %+v", changed, plan)
	}
	// The same unchanged banner on an idle screen before its reset must not
	// re-apply or roll the reset forward.
	before := reset.Add(-time.Hour)
	merged, changed := MergeAgyScreenTracked(plan, ParseAgyScreen(text), before)
	if changed || merged.QuotaResetsAt == nil || !merged.QuotaResetsAt.Equal(reset) {
		t.Fatalf("unchanged banner re-applied before reset: changed=%v plan=%+v", changed, merged)
	}
	// The same unchanged screen still present after its recorded reset is
	// still ignored rather than re-armed with a fresh countdown.
	after := reset.Add(time.Hour)
	stale, changed := MergeAgyScreenTracked(plan, ParseAgyScreen(text), after)
	if changed || stale.QuotaResetsAt == nil || !stale.QuotaResetsAt.Equal(reset) {
		t.Fatalf("same stale screen re-applied after reset: changed=%v plan=%+v", changed, stale)
	}
	if live := MergePlans(stale, nil, after); live != nil && live.QuotaPercent != nil {
		t.Fatalf("expired stale screen survived merge: %+v", live)
	}
	// A new screen occurrence showing the same banner re-arms the limit with
	// a reset computed from this observation.
	afterReset := text + "new prompt after reset\n"
	renewed, changed := MergeAgyScreenTracked(plan, ParseAgyScreen(afterReset), after)
	wantRenewed := after.Add(6*time.Hour + 4*time.Minute)
	if !changed || renewed == nil || renewed.QuotaPercent == nil || *renewed.QuotaPercent != 100 ||
		renewed.QuotaResetsAt == nil || !renewed.QuotaResetsAt.Equal(wantRenewed) ||
		renewed.QuotaAsOf == nil || !renewed.QuotaAsOf.Equal(after) {
		t.Fatalf("new banner occurrence after reset not accepted: changed=%v plan=%+v want reset %v", changed, renewed, wantRenewed)
	}
}

func TestParseAgyScreenLimitKindsAndStatus(t *testing.T) {
	now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		text       string
		wantKind   string
		wantReset  string
		wantStatus string
		forbid     []string
	}{
		{
			name:       "unlabeled 14-minute banner",
			text:       agyBanner("14m23s", agyIDA),
			wantKind:   "quota",
			wantReset:  "14m23s",
			wantStatus: "limited until 2026-12-22 15:14:23Z (resets in 14m23s)",
			forbid:     []string{"weekly", "5-hour", "session"},
		},
		{
			name:       "explicit weekly banner",
			text:       "Weekly limit reached. Resets in 2d 3h.",
			wantKind:   "weekly",
			wantReset:  "2d 3h",
			wantStatus: "limited until 2026-12-24 18:00:00Z (weekly)",
		},
		{
			name:       "explicit 5-hour banner",
			text:       "Individual quota reached (5-hour limit). Resets in 2h 3m.",
			wantKind:   "session",
			wantReset:  "2h 3m",
			wantStatus: "limited until 2026-12-22 17:03:00Z (session)",
		},
		{
			name:       "explicit monthly banner",
			text:       "Usage limit reached (monthly). Resets in 10d.",
			wantKind:   "monthly",
			wantReset:  "10d",
			wantStatus: "limited until 2027-01-01 15:00:00Z (monthly)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			limits := ParseAgyScreen(tc.text)
			if len(limits) != 1 || limits[0].Kind != tc.wantKind || limits[0].ResetText != tc.wantReset {
				t.Fatalf("limits = %+v, want kind %q reset %q", limits, tc.wantKind, tc.wantReset)
			}
			plan, _ := MergeAgyScreenTracked(nil, limits, now)
			got := plan.LimitAt(now).Status()
			if got != tc.wantStatus {
				t.Fatalf("Status() = %q, want %q", got, tc.wantStatus)
			}
			for _, bad := range tc.forbid {
				if strings.Contains(strings.ToLower(got), bad) {
					t.Errorf("Status() = %q unexpectedly contains %q", got, bad)
				}
			}
		})
	}
}

// An unchanged screen still showing the old banner across its recorded reset
// must expire instead of arming a fresh limit; only new screen output re-arms.
func TestMergeAgyScreenTrackedUnchangedScreenAcrossReset(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	screen := "Antigravity worker\nIndividual quota reached. Please upgrade your subscription to increase your limits. Resets in 6h 4m.\n> "
	plan, changed := MergeAgyScreenTracked(nil, ParseAgyScreen(screen), now)
	reset := now.Add(6*time.Hour + 4*time.Minute)
	if !changed || plan == nil || plan.QuotaResetsAt == nil || !plan.QuotaResetsAt.Equal(reset) {
		t.Fatalf("initial = changed %v plan %+v", changed, plan)
	}
	for _, at := range []time.Time{
		now.Add(30 * time.Minute),
		now.Add(5*time.Hour + 54*time.Minute), // one minute before reset
		reset,
		reset.Add(time.Minute),
		reset.Add(time.Hour),
	} {
		merged, changed := MergeAgyScreenTracked(plan, ParseAgyScreen(screen), at)
		if changed {
			t.Fatalf("unchanged screen at %v re-applied: %+v", at, merged)
		}
		if merged == nil || merged.QuotaResetsAt == nil || !merged.QuotaResetsAt.Equal(reset) {
			t.Fatalf("unchanged screen at %v changed reset: %+v", at, merged)
		}
		plan = merged
	}
	// Past the reset the stale banner no longer blocks quota.
	after := reset.Add(time.Hour)
	if live := MergePlans(plan, nil, after); live != nil && live.QuotaPercent != nil {
		t.Fatalf("stale screen still blocks after reset: %+v", live)
	}
	// Fresh output on the worker screen is a new banner occurrence.
	fresh := screen + "\nnew output\n"
	renewed, changed := MergeAgyScreenTracked(plan, ParseAgyScreen(fresh), after)
	wantReset := after.Add(6*time.Hour + 4*time.Minute)
	if !changed || renewed == nil || renewed.QuotaPercent == nil || *renewed.QuotaPercent != 100 ||
		renewed.QuotaResetsAt == nil || !renewed.QuotaResetsAt.Equal(wantReset) {
		t.Fatalf("fresh screen occurrence = changed %v plan %+v want reset %v", changed, renewed, wantReset)
	}
}

// Alternating stale screen texts must not recompute or push the limit's
// reset forward on each poll.
func TestMergeAgyScreenTrackedAlternatingTextsKeepReset(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	textA := "Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 6h 4m."
	textB := "Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 6h 3m."
	wantReset := now.Add(6*time.Hour + 4*time.Minute)
	plan, changed := MergeAgyScreenTracked(nil, ParseAgyScreen(textA), now)
	if !changed || plan.QuotaResetsAt == nil || !plan.QuotaResetsAt.Equal(wantReset) {
		t.Fatalf("initial = changed %v plan %+v", changed, plan)
	}
	steps := []struct {
		at   time.Time
		text string
	}{
		{now.Add(time.Minute), textB},
		{now.Add(2 * time.Minute), textA},
		{now.Add(3 * time.Minute), textB},
		{now.Add(4 * time.Minute), textA},
	}
	for _, step := range steps {
		plan, changed = MergeAgyScreenTracked(plan, ParseAgyScreen(step.text), step.at)
		if plan == nil || plan.QuotaPercent == nil || *plan.QuotaPercent != 100 ||
			plan.QuotaResetsAt == nil || !plan.QuotaResetsAt.Equal(wantReset) {
			t.Fatalf("at %v changed=%v plan=%+v, want stable reset %v", step.at, changed, plan, wantReset)
		}
	}
	// An unseen stale text with a longer countdown must also keep the
	// earliest computed reset rather than pushing it forward.
	stale := "Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 7h."
	plan, _ = MergeAgyScreenTracked(plan, ParseAgyScreen(stale), now.Add(5*time.Minute))
	if plan.QuotaResetsAt == nil || !plan.QuotaResetsAt.Equal(wantReset) {
		t.Fatalf("stale longer countdown pushed reset forward: %+v want %v", plan, wantReset)
	}
}

func TestMergeAgyPlansKeepsReachedLimitUntilReset(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	reset := now.Add(6 * time.Hour)
	limits := []AgyLimit{{Kind: "weekly", Percent: 100, ResetIn: 6 * time.Hour, ResetText: "6h"}}
	screen, changed := MergeAgyScreenTracked(nil, limits, now)
	if !changed || screen == nil {
		t.Fatalf("screen = %+v changed=%v", screen, changed)
	}
	ok := ParseAgyUsage([]byte(`{"status":"SUCCESS","command":{"data":{"groups":[{"buckets":[
	  {"window":"weekly","remaining_fraction":0.5}
	]}]}}}`), now.Add(time.Minute).UTC())
	if ok == nil || ok.WeeklyPercent == nil || *ok.WeeklyPercent != 50 {
		t.Fatalf("ok plan = %+v", ok)
	}
	// A newer CLI reading showing quota available must not clear the limit
	// reached with a known reset.
	merged := MergeAgyPlans(ok, screen, now.Add(time.Minute))
	if merged == nil || merged.WeeklyPercent == nil || *merged.WeeklyPercent != 100 ||
		merged.WeeklyResetsAt == nil || !merged.WeeklyResetsAt.Equal(reset) {
		t.Fatalf("merged before reset = %+v", merged)
	}
	// After the reset the blocked window expires and the fresh reading shows.
	after := reset.Add(time.Minute)
	merged = MergeAgyPlans(ok, screen, after)
	if merged == nil || merged.WeeklyPercent == nil || *merged.WeeklyPercent != 50 {
		t.Fatalf("merged after reset = %+v", merged)
	}
}

func TestRunOpencodeStatsRunsCLIAndCaches(t *testing.T) {
	ClearCache()
	t.Cleanup(ClearCache)
	dir := t.TempDir()
	script := "#!/bin/sh\ncat <<'EOF'\n{\"range\":{\"from\":1796882400000,\"to\":1797467336875},\"sessions\":6,\"tokens\":{\"input\":100,\"output\":20,\"reasoning\":5,\"cache\":{\"read\":7,\"write\":0}},\"cost\":0.42}\nEOF\n"
	bin := filepath.Join(dir, "opencode")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	plan := RunOpencodeStats(t.Context(), bin, now, 7)
	if plan == nil || plan.Source != "opencode-stats" {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.CostUSD == nil || *plan.CostUSD != 0.42 {
		t.Fatalf("cost = %v", plan.CostUSD)
	}
	if plan.Tokens == nil || plan.Tokens.Input != 100 || plan.Tokens.Output != 20 {
		t.Fatalf("tokens = %+v", plan.Tokens)
	}
	// Within the cache TTL the CLI is not spawned again: replacing the
	// binary with one reporting different numbers changes nothing.
	different := "#!/bin/sh\necho '{\"range\":{\"to\":1},\"cost\":9.99}'\n"
	if err := os.WriteFile(bin, []byte(different), 0o755); err != nil {
		t.Fatal(err)
	}
	if again := RunOpencodeStats(t.Context(), bin, now, 7); again.CostUSD == nil || *again.CostUSD != 0.42 {
		t.Fatalf("cached plan = %+v", again)
	}
	// Past the TTL the new binary is read.
	later := now.Add(2 * opencodeStatsCacheTTL)
	if fresh := RunOpencodeStats(t.Context(), bin, later, 7); fresh == nil || fresh.CostUSD == nil || *fresh.CostUSD != 9.99 {
		t.Fatalf("plan after TTL = %+v", fresh)
	}
}

func TestRunOpencodeStatsMissingBinary(t *testing.T) {
	ClearCache()
	t.Cleanup(ClearCache)
	now := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	if plan := RunOpencodeStats(t.Context(), filepath.Join(t.TempDir(), "missing-opencode"), now, 7); plan != nil {
		t.Fatalf("plan = %+v, want nil", plan)
	}
}

func agyBanner(countdown, errorID string) string {
	return "⚠ Individual quota reached. Please upgrade your subscription to increase your limits. Resets in " +
		countdown + ".\r\n\r\nError ID: " + errorID + "\r\n\r\n──────\r\n"
}

const (
	agyIDA = "e3c0fcdd-fa43-4cfe-97a4-e9176b125fc4-164"
	agyIDB = "e3c0fcdd-fa43-4cfe-97a4-e9176b125fc4-201"
)

func agyBlockedUntil(t *testing.T, plan *PlanUsage, now time.Time) time.Time {
	t.Helper()
	live := MergePlans(plan, nil, now)
	if live == nil || live.QuotaPercent == nil || *live.QuotaPercent < 100 {
		return time.Time{}
	}
	if live.QuotaResetsAt == nil {
		t.Fatalf("blocked with no reset: %+v", live)
	}
	return *live.QuotaResetsAt
}

func TestParseAgyScreenErrorID(t *testing.T) {
	banner := "Individual quota reached. Resets in 2h41m27s."
	for name, tc := range map[string]struct{ text, want string }{
		"one line":        {agyBanner("2h41m27s", agyIDA), agyIDA},
		"wrapped uuid":    {banner + "\n\n  Error ID: e3c0fcdd-fa43-4c\n  fe-97a4-e9176b125fc4-164\n", agyIDA},
		"wrapped label":   {banner + "\nError\nID:\ne3c0fcdd-fa43-4cfe-97a4-e9176b125fc4-164\n", agyIDA},
		"wrapped counter": {banner + "\nError ID: e3c0fcdd-fa43-4cfe-97a4-e9176b125fc4-16\r\n4\r\n", agyIDA},
		"digits below":    {banner + "\nError ID: " + agyIDA + "\n3 files changed\n", agyIDA},
		"none":            {banner, ""},
		"not under it":    {banner + "\nsome later output\nError ID: " + agyIDA, ""},
	} {
		limits := ParseAgyScreen(tc.text)
		if len(limits) != 1 || limits[0].ErrorID != tc.want {
			t.Errorf("%s: limits = %+v, want Error ID %q", name, limits, tc.want)
		}
	}
}

func TestMergeAgyScreenTrackedByErrorID(t *testing.T) {
	now := time.Date(2026, 12, 22, 5, 0, 0, 0, time.UTC)
	screen := agyBanner("2h41m27s", agyIDA)
	reset := now.Add(2*time.Hour + 41*time.Minute + 27*time.Second)
	plan, _ := MergeAgyScreenTracked(nil, ParseAgyScreen(screen), now)
	if got := agyBlockedUntil(t, plan, now); !got.Equal(reset) {
		t.Fatalf("first sighting blocked until %v, want %v", got, reset)
	}
	before := reset.Add(-time.Hour)
	plan, _ = MergeAgyScreenTracked(plan, ParseAgyScreen(screen+"> carry on\n⣾ Working\n"), before)
	if got := agyBlockedUntil(t, plan, before); !got.Equal(reset) {
		t.Fatalf("new text before the reset moved it to %v, want %v", got, reset)
	}
	after := reset.Add(time.Minute)
	for i, text := range []string{screen, screen + "> carry on\n", screen + "> carry on\n⣾ Working\n"} {
		at := after.Add(time.Duration(i) * time.Minute)
		plan, _ = MergeAgyScreenTracked(plan, ParseAgyScreen(text), at)
		if got := agyBlockedUntil(t, plan, at); !got.IsZero() {
			t.Fatalf("old banner blocks again until %v after %q", got, text)
		}
	}
	later := after.Add(time.Hour)
	plan, changed := MergeAgyScreenTracked(plan, ParseAgyScreen(screen+agyBanner("2h41m27s", agyIDB)), later)
	want := later.Add(2*time.Hour + 41*time.Minute + 27*time.Second)
	if got := agyBlockedUntil(t, plan, later); !changed || !got.Equal(want) {
		t.Fatalf("new Error ID blocked until %v (changed %v), want %v", got, changed, want)
	}
}

// A banner first seen long after it was printed reads too long. A newer one
// corrects it, and it must not block again once the real reset has passed.
func TestMergeAgyScreenTrackedLateSightingDoesNotOutliveReset(t *testing.T) {
	now := time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC)
	screen := agyBanner("2h41m27s", agyIDA) + agyBanner("1h", agyIDB)
	plan, _ := MergeAgyScreenTracked(nil, ParseAgyScreen(screen), now)
	if got := agyBlockedUntil(t, plan, now); !got.Equal(now.Add(time.Hour)) {
		t.Fatalf("blocked until %v, want the newer banner's reset", got)
	}
	after := now.Add(time.Hour + time.Minute)
	plan, _ = MergeAgyScreenTracked(plan, ParseAgyScreen(screen), after)
	if got := agyBlockedUntil(t, plan, after); !got.IsZero() {
		t.Fatalf("older banner blocks again until %v", got)
	}
}

// A cache written before banners were known by Error ID loads, and the banner
// it recorded keeps that record's reset instead of counting down afresh.
func TestMergeAgyScreenTrackedLegacyCache(t *testing.T) {
	reset := time.Date(2026, 12, 22, 7, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "usage-agy-screen.json")
	legacy := `{"source":"agy-screen","reached_seen":{"weekly\u00002h41m27s":` +
		`"{\"reset_at\":\"2026-12-22T07:00:00Z\",\"screens\":[\"abc\"]}"}}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	screen := agyBanner("2h41m27s", agyIDA)
	after := reset.Add(time.Hour)
	plan, changed := MergeAgyScreenTracked(ReadAgyScreenCache(path), ParseAgyScreen(screen+"new text\n"), after)
	if got := agyBlockedUntil(t, plan, after); !changed || !got.IsZero() {
		t.Fatalf("banner from the old cache blocks until %v (changed %v)", got, changed)
	}
	plan, _ = MergeAgyScreenTracked(plan, ParseAgyScreen(agyBanner("2h41m27s", agyIDB)), after)
	if got := agyBlockedUntil(t, plan, after); got.IsZero() {
		t.Fatal("new Error ID with the old countdown armed no limit")
	}
}

// agyReading parses a full `agy usage --json` response taken at at.
// exhausted names a bucket with nothing left, omit one left out.
func agyReading(exhausted, omit string, at time.Time) *PlanUsage {
	return ParseAgyUsage([]byte(agyUsageBody(exhausted, omit)), at)
}

func agyUsageBody(exhausted, omit string) string {
	group := func(prefix string) string {
		var buckets []string
		for id, window := range map[string]string{prefix + "-weekly": "weekly", prefix + "-5h": "5h"} {
			if id == omit {
				continue
			}
			left := 1
			if id == exhausted {
				left = 0
			}
			buckets = append(buckets, fmt.Sprintf(`{"id":%q,"window":%q,"remaining_fraction":%d}`, id, window, left))
		}
		return `{"buckets":[` + strings.Join(buckets, ",") + `]}`
	}
	groups := []string{group("gemini")}
	if omit != "3p" {
		groups = append(groups, group("3p"))
	}
	return `{"status":"SUCCESS","command":{"data":{"groups":[` + strings.Join(groups, ",") + `]}}}`
}

func TestClearAgyScreenLimits(t *testing.T) {
	seen := time.Date(2026, 12, 22, 20, 33, 0, 0, time.UTC)
	later := seen.Add(48 * time.Hour)
	banner := agyBanner("145h34m1s", agyIDA)
	blocked, _ := MergeAgyScreenTracked(nil, ParseAgyScreen(banner), seen)

	for name, reading := range map[string]*PlanUsage{
		"none":           nil,
		"exhausted":      agyReading("3p-weekly", "", later),
		"missing window": agyReading("", "gemini-5h", later),
		"missing group":  agyReading("", "3p", later),
		"older":          agyReading("", "", seen.Add(-time.Minute)),
		"same time":      agyReading("", "", seen),
	} {
		plan := clonePlan(blocked)
		if ClearAgyScreenLimits(plan, reading, later) || agyBlockedUntil(t, plan, later).IsZero() {
			t.Errorf("%s reading cleared the limit: %+v", name, plan)
		}
	}

	plan := clonePlan(blocked)
	if !ClearAgyScreenLimits(plan, agyReading("", "", later), later) || !agyBlockedUntil(t, plan, later).IsZero() {
		t.Fatalf("full reading did not clear: %+v", plan)
	}
	// The cleared state survives a restart, and the old banner stays old.
	path := filepath.Join(t.TempDir(), "usage-agy-screen.json")
	if err := WriteAgyScreenCache(path, plan); err != nil {
		t.Fatal(err)
	}
	plan = ReadAgyScreenCache(path)
	for _, text := range []string{banner, banner + "> carry on\n"} {
		plan, _ = MergeAgyScreenTracked(plan, ParseAgyScreen(text), later.Add(time.Minute))
		if until := agyBlockedUntil(t, plan, later.Add(time.Minute)); !until.IsZero() {
			t.Fatalf("old banner blocks again until %v", until)
		}
	}
	plan, _ = MergeAgyScreenTracked(plan, ParseAgyScreen(banner+agyBanner("3h", agyIDB)), later.Add(time.Hour))
	if got, want := agyBlockedUntil(t, plan, later.Add(time.Hour)), later.Add(4*time.Hour); !got.Equal(want) {
		t.Fatalf("new banner blocked until %v, want %v", got, want)
	}
}

// Banners without an Error ID are known by countdown and screen text.
func TestClearAgyScreenLimitsWithoutErrorID(t *testing.T) {
	seen := time.Date(2026, 12, 22, 20, 0, 0, 0, time.UTC)
	banner := "Individual quota reached. Resets in 100h."
	plan, _ := MergeAgyScreenTracked(nil, ParseAgyScreen(banner), seen)
	at := seen.Add(time.Hour)
	if !ClearAgyScreenLimits(plan, agyReading("", "", at), at) {
		t.Fatalf("not cleared: %+v", plan)
	}
	for _, when := range []time.Time{at.Add(time.Minute), seen.Add(101 * time.Hour)} {
		for _, text := range []string{banner, banner + "\n> carry on"} {
			plan, _ = MergeAgyScreenTracked(plan, ParseAgyScreen(text), at.Add(time.Minute))
			if until := agyBlockedUntil(t, plan, at.Add(time.Minute)); !until.IsZero() {
				t.Fatalf("old banner blocks again until %v", until)
			}
		}
		plan, _ = MergeAgyScreenTracked(plan, ParseAgyScreen(banner), when)
		if until := agyBlockedUntil(t, plan, when); !until.IsZero() {
			t.Fatalf("unchanged screen blocks at %v until %v", when, until)
		}
	}
	// The same banner first read with its ID inherits the cleared record.
	plan, _ = MergeAgyScreenTracked(plan, ParseAgyScreen(agyBanner("100h", agyIDA)), at.Add(time.Minute))
	if until := agyBlockedUntil(t, plan, at.Add(time.Minute)); !until.IsZero() {
		t.Fatalf("banner with its ID blocks again until %v", until)
	}
}

// A failed run returns the previous reading, which keeps its own time.
func TestClearAgyScreenLimitsAfterFailedRun(t *testing.T) {
	ClearCache()
	t.Cleanup(ClearCache)
	bin := filepath.Join(t.TempDir(), "agy")
	write := func(script string) {
		if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ran := time.Date(2026, 12, 22, 20, 0, 0, 0, time.UTC)
	write("echo '" + agyUsageBody("", "") + "'\n")
	RunAgyUsage(t.Context(), bin, ran)
	seen := ran.Add(time.Hour)
	plan, _ := MergeAgyScreenTracked(nil, ParseAgyScreen(agyBanner("100h", agyIDA)), seen)
	write("exit 1\n")
	later := seen.Add(time.Hour)
	if ClearAgyScreenLimits(plan, RunAgyUsage(t.Context(), bin, later), later) {
		t.Fatalf("failed run cleared the limit: %+v", plan)
	}
}

func TestAgyScopedHoldsAndLegacyMigration(t *testing.T) {
	now := time.Date(2026, 12, 28, 20, 0, 0, 0, time.UTC)
	reset := time.Date(2027, 1, 3, 20, 38, 16, 0, time.UTC)
	reading := func(at time.Time, gemini, thirdParty string) *PlanUsage {
		return ParseAgyUsage([]byte(`{"status":"SUCCESS","command":{"data":{"groups":[`+
			strings.Trim(strings.Join([]string{gemini, thirdParty}, ","), ",")+`]}}}`), at)
	}
	freeGemini := `{"name":"Gemini Models","buckets":[{"window":"weekly","remaining_fraction":0.99},{"window":"5h","remaining_fraction":0.99}]}`
	spentThirdParty := `{"buckets":[{"id":"3p-weekly","window":"weekly","remaining_fraction":0,"reset_time":"2027-01-03T20:38:16Z"},{"id":"3p-5h","window":"5h","disabled":true}]}`
	flickerThirdParty := `{"name":"Claude and GPT models","buckets":[{"window":"weekly","remaining_fraction":0.01},{"window":"5h","remaining_fraction":0.99}]}`
	old := reading(now.Add(-time.Hour), spentThirdParty, "")
	legacy, _ := HoldAgyLimits(nil, old, now)
	path := filepath.Join(t.TempDir(), "agy-screen.json")
	if err := WriteAgyScreenCache(path, legacy); err != nil {
		t.Fatal(err)
	}
	legacy = ReadAgyScreenCache(path)
	if legacy == nil {
		t.Fatal("legacy cache was not read")
	}

	check := func(cache, r *PlanUsage, at time.Time, group AgyGroup, want time.Time) {
		t.Helper()
		l := MergeAgyPlans(r, cache, at).LimitAt(at).ForAgyGroup(group)
		if !l.Until.Equal(want) {
			t.Fatalf("pool %s at %v: limit=%+v want %v", group, at, l, want)
		}
	}
	partial := reading(now, freeGemini, "")
	cache, _ := UpdateAgyScreenCache(legacy, partial, nil, now)
	check(cache, partial, now, AgyGemini, reset) // a partial read cannot migrate the old hold
	full := reading(now.Add(time.Minute), freeGemini, spentThirdParty)
	cache, _ = UpdateAgyScreenCache(cache, full, nil, now.Add(time.Minute))
	check(cache, full, now, AgyGemini, time.Time{})
	check(cache, full, now, AgyClaudeGPT, reset)
	check(cache, full, now, "", reset) // unrecognized model is conservative

	// The migrated hold persists by group across a restart and a later partial
	// or flickering CLI read. Neither can clear a held limit.
	if err := WriteAgyScreenCache(path, cache); err != nil {
		t.Fatal(err)
	}
	cache = ReadAgyScreenCache(path)
	later := now.Add(2 * time.Minute)
	for _, r := range []*PlanUsage{nil, reading(later, freeGemini, ""), reading(later, freeGemini, flickerThirdParty)} {
		cache, _ = UpdateAgyScreenCache(cache, r, nil, later)
		check(cache, r, later, AgyGemini, time.Time{})
		check(cache, r, later, AgyClaudeGPT, reset)
	}

	banner := ParseAgyScreen("Individual quota reached. Resets in 1h.")
	screenOnly, _ := UpdateAgyScreenCache(nil, nil, map[AgyGroup][]AgyLimit{AgyGemini: banner}, later)
	check(screenOnly, nil, later, AgyGemini, later.Add(time.Hour))
	check(screenOnly, nil, later, AgyClaudeGPT, time.Time{})
	cache, _ = UpdateAgyScreenCache(cache, nil, map[AgyGroup][]AgyLimit{AgyGemini: banner}, later)
	check(cache, nil, later, AgyGemini, later.Add(time.Hour))
	check(cache, nil, later, AgyClaudeGPT, reset)
	check(cache, nil, later.Add(time.Hour), AgyGemini, time.Time{})
	cache, _ = UpdateAgyScreenCache(cache, nil, map[AgyGroup][]AgyLimit{AgyGemini: banner}, later.Add(time.Hour+time.Minute))
	check(cache, nil, later.Add(time.Hour+time.Minute), AgyGemini, time.Time{})
}

func TestAgyModelGroup(t *testing.T) {
	for model, want := range map[string]AgyGroup{
		"gemini-helium-high": AgyGemini, "orchestrator": AgyGemini, "orchestrator-fast": AgyGemini,
		"claude-opus-4-5": AgyClaudeGPT, "gpt-oss-120b": AgyClaudeGPT, "other": "", "": "",
	} {
		if got := AgyModelGroup(model); got != want {
			t.Errorf("model %q: group %q, want %q", model, got, want)
		}
	}
}
