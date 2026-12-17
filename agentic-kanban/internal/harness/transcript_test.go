package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeTailReadsBackFromTheEnd(t *testing.T) {
	var b strings.Builder
	for i := range 200 {
		fmt.Fprintf(&b, `{"type":"assistant","message":{"role":"assistant","content":"turn %d"}}`+"\n", i)
		b.WriteString(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"x"}]}}` + "\n")
	}
	path := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	old := tailWindow
	tailWindow = 300 // a few lines, so it has to widen to find 50 turns
	defer func() { tailWindow = old }()
	for _, n := range []int{3, 50, 0} {
		turns, err := ClaudeTail(path, n)
		if err != nil {
			t.Fatal(err)
		}
		want := n
		if n == 0 {
			want = 200
		}
		if len(turns) != want || turns[len(turns)-1].Text != "turn 199" || turns[0].Text != fmt.Sprintf("turn %d", 200-want) {
			t.Errorf("ClaudeTail(%d) = %d turns, first %+v; want the last %d", n, len(turns), turns[0], want)
		}
	}
}

func TestClaudeContextTokensReadsLastAssistantUsage(t *testing.T) {
	raw := strings.Join([]string{
		`{"type":"user","message":{"role":"user","content":"hi"}}`,
		`{"type":"assistant","message":{"role":"assistant","content":"x","usage":{"input_tokens":10,"cache_read_input_tokens":20,"cache_creation_input_tokens":30}}}`,
		`{"type":"user","message":{"role":"user","content":"more"}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"done"}],"usage":{"input_tokens":1200,"cache_read_input_tokens":45000,"cache_creation_input_tokens":8000}}}`,
		`{"type":"system","message":{"role":"system","content":"note"}}`,
	}, "\n") + "\n"
	path := filepath.Join(t.TempDir(), "sample.jsonl")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ClaudeContextTokens(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := 1200 + 45000 + 8000; got != want {
		t.Fatalf("ClaudeContextTokens = %d, want %d", got, want)
	}

	old := tailWindow
	tailWindow = 1 // force widening across the tail windows
	defer func() { tailWindow = old }()
	got, err = ClaudeContextTokens(path)
	if err != nil || got != 1200+45000+8000 {
		t.Fatalf("ClaudeContextTokens with small tailWindow = (%d, %v), want %d", got, err, 1200+45000+8000)
	}
}

func TestClaudeContextTokensWithoutUsage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"assistant","message":{"role":"assistant","content":"x"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ClaudeContextTokens(path)
	if err != nil || got != 0 {
		t.Fatalf("ClaudeContextTokens = (%d, %v), want (0, nil)", got, err)
	}
}
