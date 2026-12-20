package session

import (
	"strings"
	"unicode/utf8"

	"github.com/jmelahman/kanban/internal/vtscreen"
)

// PermissionPromptText extracts a recognized command dialog rather than
// forwarding the worker's transcript. Unknown or oversized dialogs are not
// scored. See REGRESSIONS.md: "Session screen text comes from terminal state, not escape stripping".
func PermissionPromptText(raw []byte, cols, rows int) string {
	if !permissionPromptShown(raw) {
		return ""
	}
	lines := strings.Split(strings.TrimRight(vtscreen.Render(raw, cols, rows), " \t\r\n"), "\n")
	for i := len(lines) - 1; i >= max(0, len(lines)-promptTailLines); i-- {
		line := strings.ToLower(strings.TrimSpace(lines[i]))
		var footer string
		switch {
		case strings.Contains(line, "requesting permission for:"):
			footer = "run this command?"
		case strings.Contains(line, "would you like to run the following command?"):
			footer = "press enter to confirm or esc to cancel"
		case strings.Contains(line, "permission required"):
			footer = "allow once"
		case strings.Contains(line, "bash command"):
			footer = "do you want to proceed"
		default:
			continue
		}
		prompt := strings.Join(lines[i:], "\n")
		if strings.Contains(strings.ToLower(prompt), footer) && utf8.RuneCountInString(prompt) <= 1000 {
			return prompt
		}
		return ""
	}
	return ""
}
