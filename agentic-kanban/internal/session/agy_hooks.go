package session

import (
	"os"
	"path/filepath"
)

// agyHooks is the contents of .agents/hooks.json dropped into each worktree
// for Antigravity (agy) workers. Hooks call back into the kanban API with the
// session's activity state so the server learns immediately when an agy turn
// starts, asks a question, or finishes.
//
// Each command guards on KANBAN_API_URL and KANBAN_SESSION_ID so running agy
// outside a kanban worker session is a no-op, swallows curl failures so the
// agent never blocks on a kanban outage, and prints the JSON object agy
// expects on stdout.
//
// writeAgyHooks never overwrites an existing file, so a repo's hand-authored
// .agents/hooks.json is left untouched.
const agyHooks = `{
  "kanban-activity": {
    "PreInvocation": [
      {
        "type": "command",
        "command": "if [ -n \"$KANBAN_API_URL\" ] && [ -n \"$KANBAN_SESSION_ID\" ]; then curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d '{\"state\":\"working\"}' \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true; fi; printf '{}'"
      }
    ],
    "PreToolUse": [
      {
        "matcher": "ask_question",
        "hooks": [
          {
            "type": "command",
            "command": "if [ -n \"$KANBAN_API_URL\" ] && [ -n \"$KANBAN_SESSION_ID\" ]; then curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d '{\"state\":\"waiting\"}' \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true; fi; printf '{\"decision\":\"allow\"}'"
          }
        ]
      }
    ],
    "PostToolUse": [
      {
        "matcher": "ask_question",
        "hooks": [
          {
            "type": "command",
            "command": "if [ -n \"$KANBAN_API_URL\" ] && [ -n \"$KANBAN_SESSION_ID\" ]; then curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d '{\"state\":\"working\"}' \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true; fi; printf '{}'"
          }
        ]
      }
    ],
    "Stop": [
      {
        "type": "command",
        "command": "if [ -n \"$KANBAN_API_URL\" ] && [ -n \"$KANBAN_SESSION_ID\" ]; then curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d '{\"state\":\"finished\"}' \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true; fi; printf '{}'"
      }
    ]
  }
}
`

// writeAgyHooks writes .agents/hooks.json into the worktree when no file is
// present. Anything already there is left untouched.
func writeAgyHooks(worktreePath string) error {
	dir := filepath.Join(worktreePath, ".agents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, "hooks.json")
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	return os.WriteFile(path, []byte(agyHooks), 0o644)
}
