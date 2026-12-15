package director

import (
	"slices"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/harness"
)

func flagValue(argv []string, flag string) (string, bool) {
	for i := range len(argv) - 1 {
		if argv[i] == flag {
			return argv[i+1], true
		}
	}
	return "", false
}

func TestCommandAutocompactClaudeDefault(t *testing.T) {
	d := New(Config{})
	st := State{}
	fb := &board.Board{Version: board.Version, Name: "Test", Columns: []string{"Backlog"}}
	argv, err := d.command(harness.Get("claude"), &st, fb, nil)
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	got, ok := flagValue(argv, "--autocompact")
	if !ok {
		t.Fatalf("expected --autocompact in claude argv: %v", argv)
	}
	if got != "200000" {
		t.Errorf("--autocompact = %q, want %q", got, "200000")
	}
}

func TestCommandAutocompactClaudeCustom(t *testing.T) {
	d := New(Config{})
	st := State{}
	fb := &board.Board{
		Version:  board.Version,
		Name:     "Test",
		Columns:  []string{"Backlog"},
		Director: &board.Director{AutocompactTokens: 150000},
	}
	argv, err := d.command(harness.Get("claude"), &st, fb, nil)
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	got, ok := flagValue(argv, "--autocompact")
	if !ok || got != "150000" {
		t.Errorf("--autocompact = (%q, %v), want (%q, true); argv=%v", got, ok, "150000", argv)
	}
}

func TestCommandAutocompactAgyOmitted(t *testing.T) {
	d := New(Config{})
	st := State{Agent: "agy"}
	fb := &board.Board{
		Version:  board.Version,
		Name:     "Test",
		Columns:  []string{"Backlog"},
		Director: &board.Director{AutocompactTokens: 150000},
	}
	argv, err := d.command(harness.Get("agy"), &st, fb, nil)
	if err != nil {
		t.Fatalf("command: %v", err)
	}
	if slices.Contains(argv, "--autocompact") {
		t.Errorf("unexpected --autocompact in agy argv: %v", argv)
	}
}
