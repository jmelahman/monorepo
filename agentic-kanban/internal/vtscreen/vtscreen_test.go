package vtscreen

import (
	"os"
	"strings"
	"testing"
)

func TestRenderBasicCursorMoves(t *testing.T) {
	raw := "\x1b[2J\x1b[H\x1b[1;32m> \x1b[0mhello\x1b[1Cthere\x1b[C!   \r\n\x1b[?25l\n\n\n\nworld\x07"
	if got, want := Render([]byte(raw), 80, 24), "> hello there !\n\nworld"; got != want {
		t.Fatalf("Render = %q, want %q", got, want)
	}
}

func TestRenderAlternateScreenRestore(t *testing.T) {
	raw := "main\r\n" +
		"\x1b[?1049h\x1b[2J\x1b[1;1Halt screen" +
		"\x1b[?1049l"
	if got, want := Render([]byte(raw), 80, 24), "main"; got != want {
		t.Fatalf("after leaving alt screen = %q, want %q", got, want)
	}
}

func TestRenderAbsoluteCursorPositioning(t *testing.T) {
	// A TUI that draws one piece at a time using CUP, as OpenCode's opentui
	// does, must assemble the pieces onto one line, not one per line.
	raw := "\x1b[1;1H\x1b[38;2;255;255;255mhello\x1b[0m" +
		"\x1b[1;7H\x1b[38;2;255;255;255mworld\x1b[0m" +
		"\x1b[2;3Hsecond line"
	want := "hello world\n  second line"
	if got := Render([]byte(raw), 40, 10); got != want {
		t.Fatalf("Render = %q, want %q", got, want)
	}
}

func TestRenderWideCharacters(t *testing.T) {
	raw := "\x1b[1;1H中文 ok\r\n\x1b[2;1H\x1b[Kdone"
	want := "中文 ok\ndone"
	if got := Render([]byte(raw), 20, 5); got != want {
		t.Fatalf("Render = %q, want %q", got, want)
	}
}

func TestRenderCapturedOpenCodeScreen(t *testing.T) {
	raw, err := os.ReadFile("testdata/opencode-home.raw")
	if err != nil {
		t.Fatal(err)
	}
	got := Render(raw, 120, 40)
	lines := strings.Split(got, "\n")
	if len(lines) > 40 {
		t.Fatalf("rendered %d lines for a 40-row screen", len(lines))
	}
	for _, want := range []string{
		"Ask anything",
		"shift+tab",
		"commands",
		"2.5.0",
		"/workspace",
		"Big Pickle",
		"OpenCode",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("captured OpenCode screen missing %q:\n%s", want, got)
		}
	}
	// The old strip-to-lines output split every cursor-positioned run, leaving
	// a screen-height of fragments; the real footer line must stay intact.
	for _, line := range lines {
		if strings.Contains(line, "Ask anything") && !strings.Contains(line, "\"What is the tech stack") {
			t.Errorf("input placeholder was split across lines: %q", line)
		}
	}
}

func TestRenderStyles(t *testing.T) {
	raw := []byte("a \x1b[7mb\x1b[27m\x1b[2mc 世\x1b[22md \x1b[38;2;2;7;2me\x1b[38;5;2mf\x1b[2mg\x1b[0mh")
	if got, want := RenderStyles(raw, 40, 5), "x if ffx xxfx"; got != want {
		t.Fatalf("RenderStyles = %q, want %q (screen %q)", got, want, Render(raw, 40, 5))
	}
}
