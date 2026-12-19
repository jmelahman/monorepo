package session

import "testing"

// TestTrackTypingResetsOnSubmitAndClear feeds trackTyping the bytes the
// clients send for typing and then submitting or clearing: VTE (native/linux)
// and ghostty-web in legacy mode send a bare CR, ESC or control byte; once a
// TUI enables the kitty keyboard protocol ghostty-web encodes them as CSI u;
// xterm's modifyOtherKeys uses CSI 27;mods;code ~. Each must leave no
// pending typing behind. See REGRESSIONS.md: "A stuck typing count holds
// director notices".
func TestTrackTypingResetsOnSubmitAndClear(t *testing.T) {
	cases := []struct {
		name  string
		input []string // one client write per element
		want  int
	}{
		{"legacy enter", []string{"h", "i", "\r"}, 0},
		{"legacy ctrl-c", []string{"hi", "\x03"}, 0},
		{"legacy ctrl-u", []string{"hi", "\x15"}, 0},
		{"lone esc", []string{"hi", "\x1b"}, 0},
		{"double esc", []string{"hi", "\x1b\x1b"}, 0},
		{"kitty enter", []string{"hi", "\x1b[13u"}, 0},
		{"kitty enter press event", []string{"hi", "\x1b[13;1:1u"}, 0},
		{"kitty enter num lock", []string{"hi", "\x1b[13;129u"}, 0},
		{"kitty esc", []string{"hi", "\x1b[27u"}, 0},
		{"kitty ctrl-c", []string{"hi", "\x1b[99;5u"}, 0},
		{"kitty ctrl-u", []string{"hi", "\x1b[117;5u"}, 0},
		{"modifyOtherKeys enter", []string{"hi", "\x1b[27;1;13~"}, 0},
		{"modifyOtherKeys ctrl-c", []string{"hi", "\x1b[27;5;99~"}, 0},
		{"bracketed paste then enter", []string{"\x1b[200~pasted\x1b[201~", "\r"}, 0},

		// Not submits or clears: the count stays.
		{"kitty shift-enter is a newline", []string{"hi", "\x1b[13;2u"}, 2},
		{"kitty plain c is typing", []string{"hi", "\x1b[99u"}, 2},
		{"arrow keys", []string{"hi", "\x1b[A", "\x1bOB"}, 2},
		{"focus events", []string{"hi", "\x1b[I", "\x1b[O"}, 2},
		{"alt-b", []string{"hi", "\x1bb"}, 2},
		{"bracketed paste counts", []string{"\x1b[200~abc\x1b[201~"}, 3},
		{"backspace", []string{"abc", "\x7f"}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := 0
			for _, w := range tc.input {
				n = trackTyping(n, []byte(w))
			}
			if n != tc.want {
				t.Fatalf("typing count = %d, want %d", n, tc.want)
			}
		})
	}
}
