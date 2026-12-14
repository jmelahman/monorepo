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
