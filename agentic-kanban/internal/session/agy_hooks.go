package session

import (
	"errors"
	"io/fs"
	"slices"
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
// writeAgyHooks never overwrites a file it didn't write, so a repo's
// hand-authored .agents/hooks.json is left untouched. It does replace any
// previous kanban-generated file in legacyAgyHooks.
//
// When changing this template, add the previous text to legacyAgyHooks so
// worktree cleanup still matches hook files written by older kanban versions
// (enforced by TestAgyHooksTemplateHashes).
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
        "command": "if [ -n \"$KANBAN_API_URL\" ] && [ -n \"$KANBAN_SESSION_ID\" ]; then u=\"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity?state=finished${KANBAN_PTY_ID:+&pty_id=$KANBAN_PTY_ID}\"; code=$(curl -sS -m 2 -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' --data-binary @- \"$u\" 2>/dev/null) || code=000; case \"$code\" in 400|413) curl -fsS -m 2 -X POST \"$u\" >/dev/null 2>&1 || true;; esac; fi; printf '{}'"
      }
    ]
  }
}
`

// legacyAgyHooks holds the templates written by earlier versions of kanban
// (before pty_id tagging and before forwarding Stop hook stdin JSON).
var legacyAgyHooks = []string{
	legacyAgyHooksV1,
	legacyAgyHooksV2,
}

const legacyAgyHooksV2 = `{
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

const legacyAgyHooksV1 = `{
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

var agyHooksSpec = worktreeHookSpec{
	dirName:        ".agents",
	fileName:       "hooks.json",
	content:        agyHooks,
	legacyContents: legacyAgyHooks,
}

// writeAgyHooks writes .agents/hooks.json into the worktree when no file is
// present, or when the file is byte-for-byte one an older kanban generated.
// Anything else is left untouched.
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
	existing, err := hf.read()
	if err == nil && !slices.Contains(agyHooksSpec.legacyContents, string(existing)) {
		return nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return hf.write([]byte(agyHooksSpec.content))
}
