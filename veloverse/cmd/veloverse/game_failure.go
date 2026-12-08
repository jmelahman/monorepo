package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// gameLogPath is where a packaged build writes its log, inside its version folder.
func gameLogPath(verDir string) string {
	return filepath.Join(verDir, "Veloverse", "Saved", "Logs", "Veloverse.log")
}

var logPrefix = regexp.MustCompile(`^\[[^\]]*\]\[[^\]]*\]`)

// gameLog is what a run's log says about why it stopped.
type gameLog struct {
	dialog       string   // the text of the last message box Unreal tried to show
	dialogHidden bool     // a message box failed to open, so the player never saw it
	errors       []string // the last few error lines
}

func readGameLog(logFile string) gameLog {
	var g gameLog
	f, err := os.Open(logFile)
	if err != nil {
		return g
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(logPrefix.ReplaceAllString(sc.Text(), ""))
		if _, text, ok := strings.Cut(line, "Message dialog closed, result: "); ok {
			if _, text, ok := strings.Cut(text, ", text: "); ok {
				g.dialog = clip(text, 600)
			}
		} else if strings.Contains(line, "Failed to create dialog") {
			// A build against the binary engine has no dialog resources (8 Dec).
			g.dialogHidden = true
		} else if strings.Contains(line, "Error:") || strings.Contains(line, "Fatal error") {
			g.errors = append(g.errors, clip(line, 300))
			if len(g.errors) > 3 {
				g.errors = g.errors[1:]
			}
		}
	}
	return g
}

// gameFailureMessage says why a run that started at started stopped, from the game's log, for
// a launcher with no console to print to. It returns "" for a normal exit. The exit code alone
// can't tell: Unreal exits 0 when it finds no usable GPU.
func gameFailureMessage(verDir string, code int, started time.Time) string {
	logFile := gameLogPath(verDir)
	var g gameLog
	if st, err := os.Stat(logFile); err == nil && !st.ModTime().Before(started.Add(-2*time.Second)) {
		g = readGameLog(logFile) // this run's log, not one left by an earlier run
	}
	var msg string
	switch {
	case code != 0:
		msg = fmt.Sprintf("Veloverse closed unexpectedly (exit code %d).", code)
		if g.dialog != "" {
			msg += "\n\n" + g.dialog
		} else if len(g.errors) > 0 {
			msg += "\n\n" + strings.Join(g.errors, "\n")
		}
	case g.dialogHidden && g.dialog != "":
		msg = "Veloverse stopped:\n\n" + g.dialog
	default:
		return ""
	}
	return msg + "\n\nLog: " + logFile
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
