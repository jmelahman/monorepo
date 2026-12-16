package session

import "testing"

func TestScreenText(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"? for shortcuts", "?forshortcuts"},
		{"\x1b[2m?\x1b[1Cfor\x1b[1Cshortcuts\x1b[0m", "?forshortcuts"},
		{"\x1b]0;agy title\x07ready", "ready"},
		{"\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\", "link"},
		{"\x1b(Bok\r\n", "ok"},
		{"tail\x1b", "tail"},
		{"\x1b[38;2;1;2;3mé", "é"},
	} {
		if got := string(screenText([]byte(tc.in))); got != tc.want {
			t.Errorf("screenText(%q) = %q; want %q", tc.in, got, tc.want)
		}
	}
}
