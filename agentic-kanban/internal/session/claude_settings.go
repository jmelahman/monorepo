package session

import (
	"errors"
	"io/fs"
	"slices"
)

// claudeSettings is the contents of .claude/settings.local.json dropped into
// each worktree. Hooks call back into the kanban API with the session's
// activity state so the ticket badge, activity feed, and director notices
// reflect what claude is doing, and to record the Claude Code session UUID so
// it can be `--resume`d after a container/Kanban restart.
//
// The hook commands rely on KANBAN_SESSION_ID and KANBAN_API_URL being
// injected into the session container's environment by the session manager.
// Failures are swallowed so the agent never blocks on a kanban outage. The
// SessionStart hook parses session_id from its stdin JSON via sed (no jq
// dependency assumed) — Claude Code passes the canonical UUID first in the
// payload object.
//
// PostToolUse reports "working" again once a tool has run. Without it a
// session that stopped for a permission prompt stays "awaiting_perm" for the
// rest of the turn after the user approves, and a second prompt in the same
// turn is indistinguishable from the first.
//
// PreToolUse reports a question as it is asked: the Notification hook comes
// seconds later, too late to tell when the worker's turn stopped.
//
// writeClaudeSettings never overwrites a file it didn't write, so a
// hand-authored settings.local.json is left alone and opts out of these
// hooks. It does replace any previous kanban-generated file in
// legacyClaudeSettings.
const claudeSettings = `{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "sid=$(sed -n 's/.*\"session_id\"[[:space:]]*:[[:space:]]*\"\\([^\"]*\\)\".*/\\1/p'); [ -n \"$sid\" ] && curl -fsS -m 2 -X PATCH -H 'Content-Type: application/json' -d \"{\\\"claude_session_id\\\":\\\"$sid\\\"}\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/claude-session\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "UserPromptSubmit": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "d=\"{\\\"state\\\":\\\"working\\\"${KANBAN_PTY_ID:+,\\\"pty_id\\\":\\\"$KANBAN_PTY_ID\\\"}}\"; curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d \"$d\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "u=\"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity?state=finished${KANBAN_PTY_ID:+&pty_id=$KANBAN_PTY_ID}\"; code=$(curl -sS -m 2 -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' --data-binary @- \"$u\" 2>/dev/null) || code=000; case \"$code\" in 400|413) curl -fsS -m 2 -X POST \"$u\" >/dev/null 2>&1 || true;; esac"
          }
        ]
      }
    ],
    "PreToolUse": [
      {
        "matcher": "AskUserQuestion|ExitPlanMode",
        "hooks": [
          {
            "type": "command",
            "command": "d=\"{\\\"state\\\":\\\"waiting\\\",\\\"question\\\":true${KANBAN_PTY_ID:+,\\\"pty_id\\\":\\\"$KANBAN_PTY_ID\\\"}}\"; curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d \"$d\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "PostToolUse": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "d=\"{\\\"state\\\":\\\"working\\\"${KANBAN_PTY_ID:+,\\\"pty_id\\\":\\\"$KANBAN_PTY_ID\\\"}}\"; curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d \"$d\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "Notification": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "d=\"{\\\"state\\\":\\\"waiting\\\"${KANBAN_PTY_ID:+,\\\"pty_id\\\":\\\"$KANBAN_PTY_ID\\\"}}\"; curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d \"$d\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ]
  }
}
`

// legacyClaudeSettings holds the templates written by earlier versions of
// kanban (before PreToolUse, before PostToolUse, before POST /api/sessions/{id}/activity,
// before pty_id tagging, and before forwarding Stop hook stdin JSON).
var legacyClaudeSettings = []string{
	legacyClaudeSettingsV1,
	legacyClaudeSettingsV2,
	legacyClaudeSettingsV3,
	legacyClaudeSettingsV4,
	legacyClaudeSettingsV5,
}

const legacyClaudeSettingsV5 = `{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "sid=$(sed -n 's/.*\"session_id\"[[:space:]]*:[[:space:]]*\"\\([^\"]*\\)\".*/\\1/p'); [ -n \"$sid\" ] && curl -fsS -m 2 -X PATCH -H 'Content-Type: application/json' -d \"{\\\"claude_session_id\\\":\\\"$sid\\\"}\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/claude-session\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "UserPromptSubmit": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "d=\"{\\\"state\\\":\\\"working\\\"${KANBAN_PTY_ID:+,\\\"pty_id\\\":\\\"$KANBAN_PTY_ID\\\"}}\"; curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d \"$d\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "d=\"{\\\"state\\\":\\\"finished\\\"${KANBAN_PTY_ID:+,\\\"pty_id\\\":\\\"$KANBAN_PTY_ID\\\"}}\"; curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d \"$d\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "PreToolUse": [
      {
        "matcher": "AskUserQuestion|ExitPlanMode",
        "hooks": [
          {
            "type": "command",
            "command": "d=\"{\\\"state\\\":\\\"waiting\\\",\\\"question\\\":true${KANBAN_PTY_ID:+,\\\"pty_id\\\":\\\"$KANBAN_PTY_ID\\\"}}\"; curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d \"$d\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "PostToolUse": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "d=\"{\\\"state\\\":\\\"working\\\"${KANBAN_PTY_ID:+,\\\"pty_id\\\":\\\"$KANBAN_PTY_ID\\\"}}\"; curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d \"$d\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "Notification": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "d=\"{\\\"state\\\":\\\"waiting\\\"${KANBAN_PTY_ID:+,\\\"pty_id\\\":\\\"$KANBAN_PTY_ID\\\"}}\"; curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d \"$d\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ]
  }
}
`

const legacyClaudeSettingsV4 = `{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "sid=$(sed -n 's/.*\"session_id\"[[:space:]]*:[[:space:]]*\"\\([^\"]*\\)\".*/\\1/p'); [ -n \"$sid\" ] && curl -fsS -m 2 -X PATCH -H 'Content-Type: application/json' -d \"{\\\"claude_session_id\\\":\\\"$sid\\\"}\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/claude-session\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "UserPromptSubmit": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "d=\"{\\\"state\\\":\\\"working\\\"${KANBAN_PTY_ID:+,\\\"pty_id\\\":\\\"$KANBAN_PTY_ID\\\"}}\"; curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d \"$d\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "u=\"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity?state=finished${KANBAN_PTY_ID:+&pty_id=$KANBAN_PTY_ID}\"; code=$(curl -sS -m 2 -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' --data-binary @- \"$u\" 2>/dev/null) || code=000; case \"$code\" in 400|413) curl -fsS -m 2 -X POST \"$u\" >/dev/null 2>&1 || true;; esac"
          }
        ]
      }
    ],
    "PostToolUse": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "d=\"{\\\"state\\\":\\\"working\\\"${KANBAN_PTY_ID:+,\\\"pty_id\\\":\\\"$KANBAN_PTY_ID\\\"}}\"; curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d \"$d\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "Notification": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "d=\"{\\\"state\\\":\\\"waiting\\\"${KANBAN_PTY_ID:+,\\\"pty_id\\\":\\\"$KANBAN_PTY_ID\\\"}}\"; curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d \"$d\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ]
  }
}
`

const legacyClaudeSettingsV3 = `{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "sid=$(sed -n 's/.*\"session_id\"[[:space:]]*:[[:space:]]*\"\\([^\"]*\\)\".*/\\1/p'); [ -n \"$sid\" ] && curl -fsS -m 2 -X PATCH -H 'Content-Type: application/json' -d \"{\\\"claude_session_id\\\":\\\"$sid\\\"}\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/claude-session\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "UserPromptSubmit": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d '{\"state\":\"working\"}' \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d '{\"state\":\"finished\"}' \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "PostToolUse": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d '{\"state\":\"working\"}' \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "Notification": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "curl -fsS -m 2 -X POST -H 'Content-Type: application/json' -d '{\"state\":\"waiting\"}' \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/activity\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ]
  }
}
`

const legacyClaudeSettingsV1 = legacyClaudeSettingsHead + legacyClaudeSettingsTail
const legacyClaudeSettingsV2 = legacyClaudeSettingsHead + legacyClaudeSettingsPostToolUse + legacyClaudeSettingsTail

const legacyClaudeSettingsHead = `{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "sid=$(sed -n 's/.*\"session_id\"[[:space:]]*:[[:space:]]*\"\\([^\"]*\\)\".*/\\1/p'); [ -n \"$sid\" ] && curl -fsS -m 2 -X PATCH -H 'Content-Type: application/json' -d \"{\\\"claude_session_id\\\":\\\"$sid\\\"}\" \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/claude-session\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "UserPromptSubmit": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "curl -fsS -m 2 -X PATCH -H 'Content-Type: application/json' -d '{\"status\":\"working\"}' \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/status\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "curl -fsS -m 2 -X PATCH -H 'Content-Type: application/json' -d '{\"status\":\"idle\"}' \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/status\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
`

const legacyClaudeSettingsPostToolUse = `    "PostToolUse": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "curl -fsS -m 2 -X PATCH -H 'Content-Type: application/json' -d '{\"status\":\"working\"}' \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/status\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ],
`

const legacyClaudeSettingsTail = `    "Notification": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "curl -fsS -m 2 -X PATCH -H 'Content-Type: application/json' -d '{\"status\":\"awaiting_perm\"}' \"$KANBAN_API_URL/api/sessions/$KANBAN_SESSION_ID/status\" >/dev/null 2>&1 || true"
          }
        ]
      }
    ]
  }
}
`

var claudeSettingsSpec = worktreeHookSpec{
	dirName:        ".claude",
	fileName:       "settings.local.json",
	content:        claudeSettings,
	legacyContents: legacyClaudeSettings,
}

// writeClaudeSettings writes .claude/settings.local.json into the worktree
// when no file is present, or when the file is byte-for-byte one an older
// kanban generated. Anything else is left untouched, so hand-authored
// settings keep their file (and opt out of the features the hooks enable,
// e.g. automatic resume).
func writeClaudeSettings(worktreePath string, projectDir ...string) error {
	rel := ""
	if len(projectDir) > 0 {
		rel = projectDir[0]
	}
	hf, err := prepareHookFile(worktreePath, rel, claudeSettingsSpec.dirName, claudeSettingsSpec.fileName)
	if err != nil {
		return err
	}
	defer hf.Close()
	existing, err := hf.read()
	if err == nil && !slices.Contains(claudeSettingsSpec.legacyContents, string(existing)) {
		return nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return hf.write([]byte(claudeSettingsSpec.content))
}
