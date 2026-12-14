package api

import "testing"

func TestPlainText(t *testing.T) {
	raw := "\x1b[2J\x1b[H\x1b[1;32m> \x1b[0mhello   \r\n\x1b[?25l\n\n\n\nworld\x07"
	if got, want := plainText([]byte(raw)), "> hello\n\nworld"; got != want {
		t.Fatalf("plainText = %q, want %q", got, want)
	}
}
