package session

import "testing"

func TestOpencodeComposerHolds(t *testing.T) {
	// screen is newest first, as renderedTailLines returns it.
	composer := func(body ...string) []string {
		lines := []string{"ctrl+p commands", "╹▀▀▀▀", "┃  Build auto · Model", "┃"}
		for _, l := range body {
			lines = append(lines, "┃  "+l)
		}
		return append(lines, "┃")
	}
	cases := []struct {
		name  string
		lines []string
		text  string
		want  bool
	}{
		{"text waiting", composer("say ok"), "say ok", true},
		{"long first line", composer("please read the whole ticket and", "then start"), "please read the whole ticket and then start", true},
		{"collapsed paste", composer("[Pasted ~4 lines]"), "a\nb\nc\nd", true},
		{"emptied", composer(), "say ok", false},
		{"only in the transcript", append(composer(), "Thinking", "┃  say ok"), "say ok", false},
		{"no composer", []string{"┃  say ok"}, "say ok", false},
	}
	for _, c := range cases {
		if got := opencodeComposerHolds(c.lines, c.text); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
