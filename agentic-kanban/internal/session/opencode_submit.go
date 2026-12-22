package session

import (
	"log"
	"slices"
	"strings"
	"time"
)

const (
	// opencodeSubmitWait is how long a submitted prompt may stay in OpenCode's
	// composer before its Enter is taken to have been dropped.
	opencodeSubmitWait = 2 * time.Second
	// opencodeSubmitRetries bounds the extra Enters for one prompt.
	opencodeSubmitRetries = 3
)

// confirmOpencodeSubmit presses Enter again while OpenCode still holds text in
// its composer: OpenCode 2.5.0 can drop an Enter typed just after its model
// loads. It never pastes again, and an Enter on a composer that has since
// emptied does nothing, so the prompt cannot go in twice. seen says the text
// was on screen before the first Enter. The caller holds sendMu.
func (b *sessionPTY) confirmOpencodeSubmit(text string, seen bool) error {
	for retry := 0; ; retry++ {
		var v screenView
		held := false
		for start := time.Now(); time.Since(start) < opencodeSubmitWait; {
			time.Sleep(readyPoll)
			v = b.view()
			held = opencodeComposerHolds(v.lines, text)
			if !held && seen {
				return nil
			}
			seen = seen || held
		}
		b.mu.Lock()
		typing := b.typingLen > 0
		b.mu.Unlock()
		// A key would answer a dialog, or submit what a user is typing.
		if !held || typing || dialogShown(b.harness, v.lines) {
			return nil
		}
		if retry == opencodeSubmitRetries {
			// Not an error: a caller that sent it again would paste it twice.
			log.Printf("session: opencode still holds a prompt after %d extra Enters", retry)
			return nil
		}
		log.Print("session: opencode has not taken a prompt; pressing Enter again")
		if _, err := b.currentProc().Write([]byte("\r")); err != nil {
			return err
		}
	}
}

// opencodeComposerEnd returns the index of the "╹" line that closes
// OpenCode's composer, or -1 when none shows. lines are the rendered screen,
// newest first.
func opencodeComposerEnd(lines []string) int {
	return slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "╹") })
}

// opencodeComposerHolds reports whether text sits in OpenCode's composer: the
// "┃" block that the "╹" line closes, which the transcript's blocks lack.
// OpenCode shows a long paste as a "[Pasted ~N lines]" placeholder.
func opencodeComposerHolds(lines []string, text string) bool {
	end := opencodeComposerEnd(lines)
	if end < 0 {
		return false
	}
	var block []string
	for _, l := range lines[end+1:] {
		rest, ok := strings.CutPrefix(l, "┃")
		if !ok {
			break
		}
		block = append(block, rest)
	}
	slices.Reverse(block)
	shown := strings.Join(strings.Fields(strings.Join(block, " ")), " ")
	if strings.Contains(shown, "[Pasted ~") {
		return true
	}
	first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	head := []rune(strings.Join(strings.Fields(first), " "))
	head = head[:min(len(head), 20)]
	return len(head) > 0 && strings.Contains(shown, string(head))
}
