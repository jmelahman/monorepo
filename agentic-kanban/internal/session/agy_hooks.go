package session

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
        "command": "if [ -n \"$KANBAN_API_URL\" ] && [ -n \"$KANBAN_SESSION_ID\" ]; then d=\"{\\\"state\\\":\\\"working\\\"${KANBAN_PTY_ID:+,\\\"pty_id\\\":\\\"$KANBAN_PTY_ID\\\"}}\"; curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d \"$d\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true; fi; printf '{}'"
      }
    ],
    "PreToolUse": [
      {
        "matcher": "ask_question",
        "hooks": [
          {
            "type": "command",
            "command": "if [ -n \"$KANBAN_API_URL\" ] && [ -n \"$KANBAN_SESSION_ID\" ]; then d=\"{\\\"state\\\":\\\"waiting\\\"${KANBAN_PTY_ID:+,\\\"pty_id\\\":\\\"$KANBAN_PTY_ID\\\"}}\"; curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d \"$d\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true; fi; printf '{\"decision\":\"allow\"}'"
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
            "command": "if [ -n \"$KANBAN_API_URL\" ] && [ -n \"$KANBAN_SESSION_ID\" ]; then d=\"{\\\"state\\\":\\\"working\\\"${KANBAN_PTY_ID:+,\\\"pty_id\\\":\\\"$KANBAN_PTY_ID\\\"}}\"; curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d \"$d\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true; fi; printf '{}'"
          }
        ]
      }
    ],
    "Stop": [
      {
        "type": "command",
        "command": "if [ -n \"$KANBAN_API_URL\" ] && [ -n \"$KANBAN_SESSION_ID\" ]; then d=\"{\\\"state\\\":\\\"finished\\\"${KANBAN_PTY_ID:+,\\\"pty_id\\\":\\\"$KANBAN_PTY_ID\\\"}}\"; curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d \"$d\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true; fi; printf '{}'"
      }
    ]
  }
}
`

var agyHooksSpec = worktreeHookSpec{
	dirName:  ".agents",
	fileName: "hooks.json",
	content:  agyHooks,
}

// writeAgyHooks writes .agents/hooks.json into the worktree when no file is
// present. Anything already there is left untouched.
func writeAgyHooks(worktreePath string, projectDir ...string) error {
	rel := ""
	if len(projectDir) > 0 {
		rel = projectDir[0]
	}
	hf, err := prepareHookFile(worktreePath, rel, agyHooksSpec.dirName, agyHooksSpec.fileName)
	if err != nil {
		return err
	}
	defer hf.Close()
	if hf.exists {
		return nil
	}
	return hf.write([]byte(agyHooksSpec.content))
}
