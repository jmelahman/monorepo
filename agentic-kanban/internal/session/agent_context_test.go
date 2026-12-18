package session

import (
	"slices"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/sandbox"
)

func TestAgyContextSettingsAreUnchanged(t *testing.T) {
	cmd := harness.Get("agy").PTYCommand
	sb := &sandbox.Sandbox{Spec: sandbox.Spec{Env: map[string]string{"EXAMPLE": "value"}}}
	for _, limits := range []board.Director{{}, {AutocompactTokens: 150000}} {
		gotSB, gotCmd, err := ConfigureAgent(sb, "agy", cmd, "", limits)
		if err != nil || gotSB != sb || !slices.Equal(gotCmd, cmd) {
			t.Fatalf("agy launch changed with cap %d: %v, %v, %v", limits.AutocompactTokens, gotSB, gotCmd, err)
		}
	}
}
