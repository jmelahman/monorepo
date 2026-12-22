package session_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

// droppingTUI stands in for OpenCode dropping the first Enter after a paste:
// the text stays in its composer until a second one. It writes both lines it
// read to $1, then empties the composer. Anything typed after that goes to
// $1.extra.
const droppingTUI = `
stty -echo
printf '┃\r\n╹▀▀▀▀\r\nctrl+p commands\r\n'
IFS= read -r first
printf '\033[2J\033[H┃\r\n┃  work the ticket\r\n┃\r\n╹▀▀▀▀\r\nctrl+p commands'
IFS= read -r second
printf '%s|%s' "$first" "$second" > "$1.tmp" && mv "$1.tmp" "$1"
printf '\033[2J\033[H┃\r\n┃\r\n╹▀▀▀▀\r\nctrl+p commands'
IFS= read -r third && : > "$1.extra"
`

// connectingTUI stands in for OpenCode answering the first Enter with its
// connect dialog, drawn over the composer. Esc closes it and the next Enter is
// taken. It writes to $1 as droppingTUI does.
const connectingTUI = `
stty -echo
printf '┃\r\n╹▀▀▀▀\r\nctrl+p commands\r\n'
IFS= read -r first
printf '\033[2J\033[H  Connect an integration   esc\r\n┃  work     Google\r\n┃\r\n╹▀▀▀▀'
IFS= read -r -n1 -d '' key
[ "$key" = $'\033' ] || exit 1
printf '\033[2J\033[H┃\r\n┃  work the ticket\r\n┃\r\n╹▀▀▀▀\r\nctrl+p commands'
IFS= read -r second
printf '%s|%s' "$first" "$second" > "$1.tmp" && mv "$1.tmp" "$1"
printf '\033[2J\033[H┃\r\n┃\r\n╹▀▀▀▀\r\nctrl+p commands'
IFS= read -r third && : > "$1.extra"
`

// A prompt OpenCode did not take, whether it dropped the Enter or asked to
// connect a provider, is submitted by another Enter alone, never by pasting it
// again.
func TestSendAgentResendsEnterOpencodeDropped(t *testing.T) {
	for name, tui := range map[string]string{"dropped": droppingTUI, "connect dialog": connectingTUI} {
		t.Run(name, func(t *testing.T) { testSendAgentResendsEnter(t, tui) })
	}
}

func testSendAgentResendsEnter(t *testing.T, tui string) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	m := session.NewManager(store, hooks.NewRunner(store))
	m.SetDirect(true)

	const id = -4243
	out := filepath.Join(dir, "received")
	sb := &sandbox.Sandbox{ID: "submit-test", Spec: sandbox.Spec{Dir: dir, Direct: true}}
	started, err := m.StartStandalone(id, sb, "opencode", []string{"bash", "-c", tui, "tui", out}, dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v; want started", started, err)
	}
	t.Cleanup(func() { m.StopAgent(t.Context(), id) })

	if err := m.SendAgent(id, "work the ticket"); err != nil {
		t.Fatalf("SendAgent: %v", err)
	}
	// The stand-in writes the file before it empties its composer, which is
	// what SendAgent returns on.
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	first, second, _ := strings.Cut(string(got), "|")
	if !strings.Contains(first, "work the ticket") || second != "" {
		t.Fatalf("agent read %q then %q; want the message then a bare Enter", first, second)
	}
	if _, err := os.Stat(out + ".extra"); err == nil {
		t.Fatal("a key was sent after the composer emptied")
	}
}
