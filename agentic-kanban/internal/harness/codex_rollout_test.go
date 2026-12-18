package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeCodexFixture(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func requireInt64(t *testing.T, name string, got *int64, want int64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s is unavailable, want %d", name, want)
	}
	if *got != want {
		t.Errorf("%s = %d, want %d", name, *got, want)
	}
}

func TestCodexRolloutReaderModernTurnsAndModels(t *testing.T) {
	const (
		promptSentinel   = "SECRET_PROMPT_DO_NOT_RETAIN"
		responseSentinel = "SECRET_RESPONSE_DO_NOT_RETAIN"
		toolSentinel     = "SECRET_TOOL_ARGUMENT_DO_NOT_RETAIN"
	)
	path := writeCodexFixture(t,
		`{"timestamp":"2026-12-18T10:00:00Z","type":"session_meta","payload":{"id":"sess-modern","cwd":"/work","base_instructions":{"text":"system prompt","provenance":{"model":"session-model"}}}}`,
		`{"timestamp":"2026-12-18T10:00:00Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"`+promptSentinel+`"}]}}`,
		`{"timestamp":"2026-12-18T10:00:01Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-a","started_at":1797588001}}`,
		`{"timestamp":"2026-12-18T10:00:01Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-a","started_at":1797588001}}`,
		`{"timestamp":"2026-12-18T10:00:01Z","type":"turn_context","payload":{"turn_id":"turn-a","model":"model-a"}}`,
		`{"timestamp":"2026-12-18T10:00:02Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"`+responseSentinel+`"}]}}`,
		`{"timestamp":"2026-12-18T10:00:02Z","type":"response_item","payload":{"type":"custom_tool_call","name":"exec","input":"`+toolSentinel+`"}}`,
		`{"timestamp":"2026-12-18T10:00:03Z","type":"token_usage_record","payload":{"turn_id":"turn-a","response_id":"resp-1","model":"model-a","usage":{"input_tokens":100,"cached_input_tokens":40,"cache_write_input_tokens":5,"output_tokens":20,"reasoning_output_tokens":3,"total_tokens":120},"turn_token_usage":{"input_tokens":100,"cached_input_tokens":40,"cache_write_input_tokens":5,"output_tokens":20,"reasoning_output_tokens":3,"total_tokens":120},"thread_token_usage":{"input_tokens":100,"cached_input_tokens":40,"cache_write_input_tokens":5,"output_tokens":20,"reasoning_output_tokens":3,"total_tokens":120}}}`,
		// Mirrored event_msg token_count and a duplicate token_usage_record
		// must not add the same response again.
		`{"timestamp":"2026-12-18T10:00:03Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"cached_input_tokens":40,"cache_write_input_tokens":5,"output_tokens":20,"reasoning_output_tokens":3,"total_tokens":120},"total_token_usage":{"input_tokens":100,"cached_input_tokens":40,"cache_write_input_tokens":5,"output_tokens":20,"reasoning_output_tokens":3,"total_tokens":120}}}}`,
		`{"timestamp":"2026-12-18T10:00:03Z","type":"token_usage_record","payload":{"turn_id":"turn-a","response_id":"resp-1","model":"model-a","usage":{"input_tokens":100,"cached_input_tokens":40,"cache_write_input_tokens":5,"output_tokens":20,"reasoning_output_tokens":3,"total_tokens":120},"turn_token_usage":{"input_tokens":100,"cached_input_tokens":40,"cache_write_input_tokens":5,"output_tokens":20,"reasoning_output_tokens":3,"total_tokens":120}}}`,
		`{"timestamp":"2026-12-18T10:00:04Z","type":"token_usage_record","payload":{"turn_id":"turn-a","response_id":"resp-2","model":"model-a","usage":{"input_tokens":60,"cached_input_tokens":50,"cache_write_input_tokens":0,"output_tokens":10,"reasoning_output_tokens":2,"total_tokens":70},"turn_token_usage":{"input_tokens":160,"cached_input_tokens":90,"cache_write_input_tokens":5,"output_tokens":30,"reasoning_output_tokens":5,"total_tokens":190},"thread_token_usage":{"input_tokens":160,"cached_input_tokens":90,"cache_write_input_tokens":5,"output_tokens":30,"reasoning_output_tokens":5,"total_tokens":190}}}`,
		`{"timestamp":"2026-12-18T10:00:04Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":60,"cached_input_tokens":50,"cache_write_input_tokens":0,"output_tokens":10,"reasoning_output_tokens":2,"total_tokens":70},"total_token_usage":{"input_tokens":160,"cached_input_tokens":90,"cache_write_input_tokens":5,"output_tokens":30,"reasoning_output_tokens":5,"total_tokens":190}}}}`,
		`{"timestamp":"2026-12-18T10:01:00Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-a","started_at":1797588001,"completed_at":1797588060}}`,
		`{"timestamp":"2026-12-18T10:01:01Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-b","started_at":1797588061}}`,
		`{"timestamp":"2026-12-18T10:01:01Z","type":"turn_context","payload":{"turn_id":"turn-b","model":"model-b"}}`,
		`{"timestamp":"2026-12-18T10:01:02Z","type":"token_usage_record","payload":{"turn_id":"turn-b","response_id":"resp-3","model":"model-b","usage":{"input_tokens":10,"cached_input_tokens":0,"output_tokens":5,"reasoning_output_tokens":0,"total_tokens":15},"turn_token_usage":{"input_tokens":10,"cached_input_tokens":0,"output_tokens":5,"reasoning_output_tokens":0,"total_tokens":15}}}`,
		`{"timestamp":"2026-12-18T10:02:00Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-b","started_at":1797588061,"completed_at":1797588120}}`,
		`{"timestamp":"2026-12-18T10:03:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-c","started_at":1797588180}}`,
		`{not valid json`,
	)

	turns, err := ReadCodexRollout(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 3 {
		t.Fatalf("got %d turns, want 3: %+v", len(turns), turns)
	}

	a := turns[0]
	if a.SessionID != "sess-modern" || a.TurnID != "turn-a" || a.Status != CodexTurnCompleted {
		t.Errorf("turn a identity/status = %+v", a)
	}
	if a.Model != "model-a" || len(a.Models) != 1 || a.Models[0] != "model-a" {
		t.Errorf("turn a models = %q %v, want model-a", a.Model, a.Models)
	}
	if a.StartedAt == nil || !a.StartedAt.Equal(time.Date(2026, 12, 18, 10, 0, 1, 0, time.UTC)) {
		t.Errorf("turn a StartedAt = %v", a.StartedAt)
	}
	if a.EndedAt == nil || !a.EndedAt.Equal(time.Date(2026, 12, 18, 10, 1, 0, 0, time.UTC)) {
		t.Errorf("turn a EndedAt = %v", a.EndedAt)
	}
	requireInt64(t, "a.Input", a.Usage.Input, 160)
	requireInt64(t, "a.CachedInput", a.Usage.CachedInput, 90)
	requireInt64(t, "a.CacheWriteInput", a.Usage.CacheWriteInput, 5)
	requireInt64(t, "a.Output", a.Usage.Output, 30)
	requireInt64(t, "a.Reasoning", a.Usage.Reasoning, 5)
	requireInt64(t, "a.Total", a.Usage.Total, 190)

	b := turns[1]
	if b.TurnID != "turn-b" || b.Status != CodexTurnCompleted || b.Model != "model-b" {
		t.Errorf("turn b = %+v", b)
	}
	if len(b.Models) != 1 || b.Models[0] != "model-b" {
		t.Errorf("turn b Models = %v, want [model-b] (changed per turn)", b.Models)
	}
	requireInt64(t, "b.Input", b.Usage.Input, 10)
	requireInt64(t, "b.CachedInput", b.Usage.CachedInput, 0)
	requireInt64(t, "b.Output", b.Usage.Output, 5)
	requireInt64(t, "b.Reasoning", b.Usage.Reasoning, 0)
	requireInt64(t, "b.Total", b.Usage.Total, 15)
	if b.Usage.CachedInput == nil || b.Usage.Reasoning == nil {
		t.Fatal("reported zero counts must not become unavailable")
	}

	c := turns[2]
	if c.TurnID != "turn-c" || c.Status != CodexTurnRunning || c.EndedAt != nil {
		t.Errorf("turn c = %+v", c)
	}
	if c.Model != "model-b" {
		t.Errorf("turn c inherited model = %q, want model-b", c.Model)
	}
	if c.Usage.Known() {
		t.Errorf("turn c usage = %+v, want unavailable", c.Usage)
	}

	raw, err := json.Marshal(turns)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{promptSentinel, responseSentinel, toolSentinel} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("turn output retained %q", secret)
		}
	}
}

func TestCodexRolloutReaderLegacyTokenCountAndPartialRecords(t *testing.T) {
	initial := strings.Join([]string{
		`{"timestamp":"2026-12-18T11:00:00Z","type":"session_meta","payload":{"id":"sess-legacy"}}`,
		`{"timestamp":"2026-12-18T11:00:00Z","type":"event_msg","payload":{"type":"task_started"}}`,
		`{"timestamp":"2026-12-18T11:00:00Z","type":"turn_context","payload":{"model":"legacy-model"}}`,
		`{"timestamp":"2026-12-18T11:00:01Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"cached_input_tokens":10,"output_tokens":5,"reasoning_output_tokens":1,"total_tokens":105},"total_token_usage":{"input_tokens":100,"cached_input_tokens":10,"output_tokens":5,"reasoning_output_tokens":1,"total_tokens":105}}}}`,
		// Exact duplicate snapshot.
		`{"timestamp":"2026-12-18T11:00:01Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":100,"cached_input_tokens":10,"output_tokens":5,"reasoning_output_tokens":1,"total_tokens":105},"total_token_usage":{"input_tokens":100,"cached_input_tokens":10,"output_tokens":5,"reasoning_output_tokens":1,"total_tokens":105}}}}`,
		`{"timestamp":"2026-12-18T11:00:02Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":200,"cached_input_tokens":150,"output_tokens":10,"reasoning_output_tokens":2,"total_tokens":210},"total_token_usage":{"input_tokens":300,"cached_input_tokens":160,"output_tokens":15,"reasoning_output_tokens":3,"total_tokens":315}}}}`,
		`{"timestamp":"2026-12-18T11:00:03Z","type":"event_msg","payload":{"type":"task_complete"}}`,
		`{"timestamp":"2026-12-18T11:01:00Z","type":"event_msg","payload":{"type":"task_started"}}`,
		// Cumulative-only snapshot; its duplicate must add nothing.
		`{"timestamp":"2026-12-18T11:01:01Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":350,"cached_input_tokens":180,"output_tokens":25,"reasoning_output_tokens":4,"total_tokens":375}}}}`,
		`{"timestamp":"2026-12-18T11:01:01Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":350,"cached_input_tokens":180,"output_tokens":25,"reasoning_output_tokens":4,"total_tokens":375}}}}`,
		`{"timestamp":"2026-12-18T11:01:05Z","type":"event_msg","payload":{"type":"task_complete"}}`,
	}, "\n") + "\n"
	partial := `{"timestamp":"2026-12-18T11:02:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-3"`
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(initial+partial), 0o600); err != nil {
		t.Fatal(err)
	}

	r := NewCodexRolloutReader(path)
	turns, err := r.Read()
	if err != nil {
		t.Fatal(err)
	}
	if r.Offset() != int64(len(initial)) {
		t.Fatalf("offset = %d, want %d before partial record", r.Offset(), len(initial))
	}
	if len(turns) != 2 {
		t.Fatalf("got %d turns, want 2: %+v", len(turns), turns)
	}
	one := turns[0]
	if one.TurnID != "turn-1" || one.Status != CodexTurnCompleted || one.Model != "legacy-model" {
		t.Errorf("turn 1 = %+v", one)
	}
	requireInt64(t, "turn1.Input", one.Usage.Input, 300)
	requireInt64(t, "turn1.CachedInput", one.Usage.CachedInput, 160)
	requireInt64(t, "turn1.Output", one.Usage.Output, 15)
	requireInt64(t, "turn1.Reasoning", one.Usage.Reasoning, 3)
	requireInt64(t, "turn1.Total", one.Usage.Total, 315)

	two := turns[1]
	if two.TurnID != "turn-2" || two.Status != CodexTurnCompleted || two.Model != "legacy-model" {
		t.Errorf("turn 2 = %+v", two)
	}
	requireInt64(t, "turn2.Input", two.Usage.Input, 50)
	requireInt64(t, "turn2.CachedInput", two.Usage.CachedInput, 20)
	requireInt64(t, "turn2.Output", two.Usage.Output, 10)
	requireInt64(t, "turn2.Reasoning", two.Usage.Reasoning, 1)
	requireInt64(t, "turn2.Total", two.Usage.Total, 60)

	// Complete the partial line and append another turn; the earlier turns
	// must not be counted again on the next incremental Read.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`,"started_at":1797591720}}` + "\n" +
		`{"timestamp":"2026-12-18T11:02:00Z","type":"turn_context","payload":{"turn_id":"turn-3","model":"model-c"}}` + "\n" +
		`{"timestamp":"2026-12-18T11:02:05Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-3"}}` + "\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	turns, err = r.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 3 {
		t.Fatalf("got %d turns after append, want 3", len(turns))
	}
	requireInt64(t, "turn1.Input after append", turns[0].Usage.Input, 300)
	requireInt64(t, "turn2.Input after append", turns[1].Usage.Input, 50)
	three := turns[2]
	if three.TurnID != "turn-3" || three.Status != CodexTurnCompleted || three.Model != "model-c" {
		t.Errorf("turn 3 = %+v", three)
	}
	if !three.StartedAt.Equal(time.Date(2026, 12, 18, 11, 2, 0, 0, time.UTC)) ||
		!three.EndedAt.Equal(time.Date(2026, 12, 18, 11, 2, 5, 0, time.UTC)) {
		t.Errorf("turn 3 timestamps = %v .. %v", three.StartedAt, three.EndedAt)
	}
}

func TestCodexRolloutReaderResumedReplayNoDoubleCount(t *testing.T) {
	path := writeCodexFixture(t,
		`{"timestamp":"2026-12-18T12:00:00Z","type":"session_meta","payload":{"id":"sess-resumed"}}`,
		`{"timestamp":"2026-12-18T12:00:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-r1","started_at":1797595200}}`,
		`{"timestamp":"2026-12-18T12:00:00Z","type":"turn_context","payload":{"turn_id":"turn-r1","model":"model-a"}}`,
		`{"timestamp":"2026-12-18T12:00:01Z","type":"token_usage_record","payload":{"turn_id":"turn-r1","response_id":"resp-1","model":"model-a","usage":{"input_tokens":100,"output_tokens":10,"total_tokens":110},"turn_token_usage":{"input_tokens":100,"output_tokens":10,"total_tokens":110}}}`,
		`{"timestamp":"2026-12-18T12:00:02Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-r1","started_at":1797595200,"completed_at":1797595202}}`,
		// Resumed/forked history replayed in the same rollout.
		`{"timestamp":"2026-12-18T12:05:00Z","type":"session_meta","payload":{"id":"parent-session"}}`,
		`{"timestamp":"2026-12-18T12:05:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-r1","started_at":1797595200}}`,
		`{"timestamp":"2026-12-18T12:05:01Z","type":"token_usage_record","payload":{"turn_id":"turn-r1","response_id":"resp-1","model":"model-a","usage":{"input_tokens":100,"output_tokens":10,"total_tokens":110},"turn_token_usage":{"input_tokens":100,"output_tokens":10,"total_tokens":110}}}`,
		`{"timestamp":"2026-12-18T12:00:01Z","type":"token_usage_record","payload":{"turn_id":"turn-r1","response_id":"resp-2","model":"model-a","usage":{"input_tokens":50,"output_tokens":5,"total_tokens":55},"turn_token_usage":{"input_tokens":150,"output_tokens":15,"total_tokens":165}}}`,
		`{"timestamp":"2026-12-18T12:00:01Z","type":"token_usage_record","payload":{"turn_id":"turn-r1","response_id":"resp-2","model":"model-a","usage":{"input_tokens":50,"output_tokens":5,"total_tokens":55},"turn_token_usage":{"input_tokens":150,"output_tokens":15,"total_tokens":165}}}`,
		`{"timestamp":"2026-12-18T12:06:00Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-r1","started_at":1797595200,"completed_at":1797595202}}`,
		`{"timestamp":"2026-12-18T12:01:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-r2"}}`,
		`{"timestamp":"2026-12-18T12:01:01Z","type":"token_usage_record","payload":{"turn_id":"turn-r2","response_id":"resp-3","model":"model-a","usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12},"turn_token_usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}}`,
	)

	turns, err := ReadCodexRollout(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 2 {
		t.Fatalf("got %d turns, want 2: %+v", len(turns), turns)
	}
	if turns[0].SessionID != "sess-resumed" {
		t.Errorf("SessionID = %q, want first rollout session", turns[0].SessionID)
	}
	requireInt64(t, "r1.Input", turns[0].Usage.Input, 150)
	requireInt64(t, "r1.Output", turns[0].Usage.Output, 15)
	requireInt64(t, "r1.Total", turns[0].Usage.Total, 165)
	if turns[0].Status != CodexTurnCompleted {
		t.Errorf("r1 status = %q", turns[0].Status)
	}
	if turns[0].StartedAt == nil || !turns[0].StartedAt.Equal(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("r1 StartedAt = %v, want payload start rather than replay envelope", turns[0].StartedAt)
	}
	if turns[0].EndedAt == nil || !turns[0].EndedAt.Equal(time.Date(2026, 12, 18, 12, 0, 2, 0, time.UTC)) {
		t.Errorf("r1 EndedAt = %v, want payload completion rather than replay envelope", turns[0].EndedAt)
	}
	requireInt64(t, "r2.Input", turns[1].Usage.Input, 10)
	requireInt64(t, "r2.Total", turns[1].Usage.Total, 12)
	if turns[1].Status != CodexTurnRunning {
		t.Errorf("r2 status = %q, want running", turns[1].Status)
	}
}

func TestCodexRolloutReaderResponseSumModelSwitchAndUnavailable(t *testing.T) {
	path := writeCodexFixture(t,
		`{"type":"session_meta","payload":{"id":"sess-fallback"}}`,
		`{"timestamp":"2026-12-18T13:00:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-1"}}`,
		`{"timestamp":"2026-12-18T13:00:00Z","type":"turn_context","payload":{"turn_id":"turn-1","model":"model-a"}}`,
		// No turn_token_usage: per-response usage is summed by response_id,
		// deduping the repeated response.
		`{"timestamp":"2026-12-18T13:00:01Z","type":"token_usage_record","payload":{"turn_id":"turn-1","response_id":"r1","model":"model-a","usage":{"input_tokens":10,"output_tokens":1,"total_tokens":11}}}`,
		`{"timestamp":"2026-12-18T13:00:01Z","type":"token_usage_record","payload":{"turn_id":"turn-1","response_id":"r1","model":"model-a","usage":{"input_tokens":10,"output_tokens":1,"total_tokens":11}}}`,
		`{"timestamp":"2026-12-18T13:00:02Z","type":"token_usage_record","payload":{"turn_id":"turn-1","response_id":"r2","model":"model-b","usage":{"input_tokens":5,"output_tokens":2,"total_tokens":7}}}`,
		`{"timestamp":"2026-12-18T13:00:03Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-1"}}`,
		// Explicit zero counts are available, not missing.
		`{"timestamp":"2026-12-18T13:01:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-2"}}`,
		`{"timestamp":"2026-12-18T13:01:01Z","type":"token_usage_record","payload":{"turn_id":"turn-2","response_id":"r3","usage":{"input_tokens":0,"cached_input_tokens":0,"output_tokens":0,"reasoning_output_tokens":0,"total_tokens":0}}}`,
		`{"timestamp":"2026-12-18T13:01:02Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-2"}}`,
		// A turn with no usage and no timestamps leaves those fields unavailable.
		`{"type":"event_msg","payload":{"type":"task_started","turn_id":"turn-3"}}`,
		`{"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-3"}}`,
	)

	turns, err := ReadCodexRollout(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 3 {
		t.Fatalf("got %d turns, want 3", len(turns))
	}
	one := turns[0]
	requireInt64(t, "turn1.Input", one.Usage.Input, 15)
	requireInt64(t, "turn1.Output", one.Usage.Output, 3)
	requireInt64(t, "turn1.Total", one.Usage.Total, 18)
	if one.Model != "model-b" || len(one.Models) != 2 || one.Models[0] != "model-a" || one.Models[1] != "model-b" {
		t.Errorf("turn1 model switch = %q %v, want model-b [model-a model-b]", one.Model, one.Models)
	}
	if one.Usage.CachedInput != nil || one.Usage.Reasoning != nil {
		t.Errorf("unreported fields = %+v, want nil", one.Usage)
	}

	two := turns[1]
	if !two.Usage.Known() {
		t.Fatal("explicit zero usage must be known")
	}
	for name, got := range map[string]*int64{
		"Input": two.Usage.Input, "CachedInput": two.Usage.CachedInput,
		"Output": two.Usage.Output, "Reasoning": two.Usage.Reasoning, "Total": two.Usage.Total,
	} {
		if got == nil || *got != 0 {
			t.Errorf("turn2 %s = %v, want reported zero", name, got)
		}
	}

	three := turns[2]
	if three.Usage.Known() {
		t.Errorf("turn3 usage = %+v, want unavailable", three.Usage)
	}
	if three.StartedAt != nil || three.EndedAt != nil {
		t.Errorf("turn3 timestamps = %v .. %v, want unavailable", three.StartedAt, three.EndedAt)
	}
	if three.Status != CodexTurnCompleted {
		t.Errorf("turn3 status = %q", three.Status)
	}
}

func TestCodexRolloutReaderStaleSnapshotAcrossTurns(t *testing.T) {
	path := writeCodexFixture(t,
		`{"timestamp":"2026-12-18T14:00:00Z","type":"session_meta","payload":{"id":"sess-stale"}}`,
		`{"timestamp":"2026-12-18T14:00:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-a"}}`,
		`{"timestamp":"2026-12-18T14:00:01Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":100},"total_token_usage":{"total_tokens":100}}}}`,
		`{"timestamp":"2026-12-18T14:00:02Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-a"}}`,
		// Queued turn with no model call repeats the previous snapshot.
		`{"timestamp":"2026-12-18T14:00:03Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-b"}}`,
		`{"timestamp":"2026-12-18T14:00:03Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":100},"total_token_usage":{"total_tokens":100}}}}`,
		`{"timestamp":"2026-12-18T14:00:04Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-b"}}`,
		// Next real response advances the cumulative total.
		`{"timestamp":"2026-12-18T14:00:05Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-c"}}`,
		`{"timestamp":"2026-12-18T14:00:06Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":60},"total_token_usage":{"total_tokens":160}}}}`,
		`{"timestamp":"2026-12-18T14:00:07Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-c"}}`,
	)
	turns, err := ReadCodexRollout(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 3 {
		t.Fatalf("got %d turns, want 3", len(turns))
	}
	requireInt64(t, "turn-a Total", turns[0].Usage.Total, 100)
	if turns[1].Usage.Known() {
		t.Errorf("turn-b usage = %+v, want unavailable for stale snapshot", turns[1].Usage)
	}
	requireInt64(t, "turn-c Total", turns[2].Usage.Total, 60)
}

func TestCodexRolloutReaderCumulativeOnlyReplayAndReset(t *testing.T) {
	path := writeCodexFixture(t,
		`{"timestamp":"2026-12-18T15:00:00Z","type":"session_meta","payload":{"id":"sess-cumulative"}}`,
		`{"timestamp":"2026-12-18T15:00:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-a"}}`,
		`{"timestamp":"2026-12-18T15:00:01Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":100}}}}`,
		`{"timestamp":"2026-12-18T15:00:02Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":300}}}}`,
		// Delayed duplicate of an earlier snapshot must add nothing.
		`{"timestamp":"2026-12-18T15:00:02Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":100}}}}`,
		`{"timestamp":"2026-12-18T15:00:03Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-a"}}`,
		// Resumed replay of the same explicit turn and snapshots.
		`{"timestamp":"2026-12-18T15:05:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-a"}}`,
		`{"timestamp":"2026-12-18T15:05:01Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":100}}}}`,
		`{"timestamp":"2026-12-18T15:05:02Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":300}}}}`,
		`{"timestamp":"2026-12-18T15:05:03Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-a"}}`,
		// A genuine cumulative reset to an unseen lower value starts a new
		// epoch, then continues from that counter.
		`{"timestamp":"2026-12-18T15:06:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-b"}}`,
		`{"timestamp":"2026-12-18T15:06:01Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":50}}}}`,
		`{"timestamp":"2026-12-18T15:06:02Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":120}}}}`,
		`{"timestamp":"2026-12-18T15:06:03Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"turn-b"}}`,
	)
	turns, err := ReadCodexRollout(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 2 {
		t.Fatalf("got %d turns, want 2", len(turns))
	}
	requireInt64(t, "turn-a Total", turns[0].Usage.Total, 300)
	requireInt64(t, "turn-b Total", turns[1].Usage.Total, 120)
}

func TestReadCodexRolloutMissingFile(t *testing.T) {
	if _, err := ReadCodexRollout(filepath.Join(t.TempDir(), "missing.jsonl")); err == nil {
		t.Fatal("missing rollout returned nil error")
	}
}
