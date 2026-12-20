package usage

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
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

func TestReadAgyDBsSumsTokensAndContextPercent(t *testing.T) {
	ClearCache()
	t.Cleanup(ClearCache)
	dir := filepath.Join(t.TempDir(), "conversations")
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	// Two generations in one recent conversation. Field 3 is the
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
	// Input counts the per-request instructions, the fresh prompt and the
	// fixed tool-call syntax; the cached context is CacheRead.
	if tok.Input != 2*(1533+24)+1000+800 {
		t.Errorf("input = %d", tok.Input)
	}
	if tok.CacheRead != 14000 {
		t.Errorf("cache_read = %d", tok.CacheRead)
	}
	if tok.Output != 320 || tok.Reasoning != 80 {
		t.Errorf("output = %d, reasoning = %d", tok.Output, tok.Reasoning)
	}
	if tok.Total != tok.Input+tok.CacheRead+tok.Output+tok.Reasoning {
		t.Errorf("total = %d", tok.Total)
	}
	// The session percentage is the latest context pair of the fullest
	// recent conversation: 10000/512000.
	if plan.SessionPercent == nil || *plan.SessionPercent < 1.95 || *plan.SessionPercent > 1.96 {
		t.Errorf("session percent = %v", plan.SessionPercent)
	}
	if plan.WeeklyPercent != nil {
		t.Errorf("weekly percent = %v, want nil", plan.WeeklyPercent)
	}
	if plan.LastSeenAt == nil || !plan.LastSeenAt.Equal(now) {
		t.Errorf("last seen = %v", plan.LastSeenAt)
	}
	if plan.SessionAsOf == nil || !plan.SessionAsOf.Equal(now.Add(-time.Hour)) {
		t.Errorf("session as of = %v", plan.SessionAsOf)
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
