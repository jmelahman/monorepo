package director

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

// ErrStaffNotFound is returned when a board has no staff agent by that name.
var ErrStaffNotFound = errors.New("no such staff agent")

// staffPTYID keys a staff agent's PTY in its own negative namespace, apart
// from sessions' positive ids and the director's -boardID.
func staffPTYID(boardID int64, index int) int64 {
	return -((boardID << 32) + int64(index) + 1)
}

func staffStartPrompt(name, briefFile string) string {
	return fmt.Sprintf("You are this board's %s staff agent. Read %s (if present) and wait for messages. Do not start worker sessions or submit jobs unless the user explicitly asks you to.", name, briefFile)
}

// See REGRESSIONS.md: "Staff PTYs belong to names across board edits".
type staffKey struct {
	boardID int64
	name    string
}

type staffRun struct {
	pty int64
	sb  *sandbox.Sandbox
	agy *agyStart
}

// startStaff starts every staff agent configured on the board that isn't
// already running, updating their conversation ids in st.
func (d *Director) startStaff(ctx context.Context, boardID int64, b *db.Board, root string, fb *board.Board, st *State) error {
	d.reconcileStaff(ctx, boardID, fb, st)
	if fb.Director == nil || len(fb.Director.Staff) == 0 {
		return nil
	}
	projects, dirs := d.projects(ctx, b)
	binds := append([]string{filepath.Join(root, board.Dir)}, dirs...)
	for _, staff := range fb.Director.Staff {
		key := staffKey{boardID, staff.Name}
		d.mu.Lock()
		_, running := d.staff[key]
		d.mu.Unlock()
		if running {
			continue
		}
		// Never recycle an id under an in-flight send, attach or queued notice.
		pty := staffPTYID(boardID, d.nextStaff)
		d.nextStaff++
		ss := st.Staff[staff.Name]
		h := harness.Get(staff.Harness)
		if h.ID != staff.Harness {
			return fmt.Errorf("staff %q runs on Claude Code, Antigravity or OpenCode, not %q", staff.Name, staff.Harness)
		}

		env := map[string]string{
			"KANBAN_BOARD_ID": strconv.FormatInt(boardID, 10),
			"KANBAN_API_URL":  d.cfg.APIBase,
			"KANBAN_ACTOR":    staff.Name,
		}
		if len(projects) > 0 {
			ids := make([]string, len(projects))
			for j, p := range projects {
				ids[j] = strconv.FormatInt(p.ID, 10)
			}
			env["KANBAN_PROJECT_BOARDS"] = strings.Join(ids, ",")
		}
		// The board's .board/ is writable, as it is for the director, so a
		// staff agent can use kanban files; the rest of the checkout is
		// read-only unless the board's [sandbox] config says otherwise.
		spec, err := d.cfg.Sessions.StandaloneSpec(ctx, b, root, binds, env, fmt.Sprintf("staff-%d-%s", boardID, staff.Name))
		if err != nil {
			return fmt.Errorf("start staff %q: %w", staff.Name, err)
		}
		cmd, err := d.staffCommand(h, staff, &ss, fb, root, spec.StateHome, spec.Env)
		if err != nil {
			return err
		}
		if _, set := spec.Env["CLAUDE_CODE_EXPERIMENTAL_CODE_MODE"]; !set && h.ID == "claude" {
			spec.Env["CLAUDE_CODE_EXPERIMENTAL_CODE_MODE"] = "1"
		}
		if !spec.Direct {
			if err := sandbox.Available(); err != nil {
				return fmt.Errorf("start staff %q: %w", staff.Name, err)
			}
		}
		sb := &sandbox.Sandbox{ID: fmt.Sprintf("staff-%d-%s", boardID, staff.Name), Spec: spec}
		run := staffRun{pty: pty, sb: sb}
		if h.ID == "agy" && ss.AgyConversationID == "" {
			run.agy = &agyStart{before: harness.AgyIDsFor(spec.StateHome), since: time.Now().Add(-time.Second), stateHome: spec.StateHome}
		}
		cmd, err = harness.ResolveCommand(cmd)
		if err != nil {
			return fmt.Errorf("start staff %q: %w", staff.Name, err)
		}
		sb, cmd, err = session.ConfigureAgent(sb, h.ID, cmd, root, fb.Limits())
		if err != nil {
			return fmt.Errorf("start staff %q: %w", staff.Name, err)
		}
		run.sb = sb
		if started, err := d.cfg.Sessions.StartStandalone(pty, sb, h.ID, cmd, root); err != nil {
			return fmt.Errorf("start staff %q: %w", staff.Name, err)
		} else if !started {
			return fmt.Errorf("start staff %q: PTY already in use", staff.Name)
		}
		d.mu.Lock()
		d.staff[key] = run
		d.mu.Unlock()
		if st.Staff == nil {
			st.Staff = map[string]StaffState{}
		}
		st.Staff[staff.Name] = ss
	}
	return nil
}

// With life held, retire removed or exited agents. A nil board stops all
// launches, even if the board file is missing or unreadable.
func (d *Director) reconcileStaff(ctx context.Context, boardID int64, fb *board.Board, st *State) {
	for key, run := range d.staff {
		if key.boardID != boardID || (staffIndex(fb, key.name) >= 0 && d.cfg.Sessions.AgentRunning(run.pty)) {
			continue
		}
		d.mu.Lock()
		delete(d.staff, key)
		d.mu.Unlock()
		if start := run.agy; start != nil {
			ss := st.Staff[key.name]
			if id := harness.AgyNewFor(start.stateHome, start.before, start.since); id != "" {
				ss.AgyConversationID = id
				if st.Staff == nil {
					st.Staff = map[string]StaffState{}
				}
				st.Staff[key.name] = ss
			}
		}
		d.cfg.Sessions.StopAgent(ctx, run.pty)
	}
}

func (d *Director) staffAgent(ctx context.Context, boardID int64, name string) (board.StaffAgent, staffRun, error) {
	_, _, fb, err := d.open(ctx, boardID)
	if err != nil {
		return board.StaffAgent{}, staffRun{}, err
	}
	idx := staffIndex(fb, name)
	if idx < 0 {
		return board.StaffAgent{}, staffRun{}, fmt.Errorf("%w: %q", ErrStaffNotFound, name)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return fb.Director.Staff[idx], d.staff[staffKey{boardID, name}], nil
}

// SendStaff types a message into a named staff agent's running PTY, as the
// user would at its terminal.
func (d *Director) SendStaff(ctx context.Context, boardID int64, name, text string) error {
	_, run, err := d.staffAgent(ctx, boardID, name)
	if err != nil {
		return err
	}
	if run.pty == 0 {
		return fmt.Errorf("staff agent %q isn't running", name)
	}
	if err := d.cfg.Sessions.SendAgent(run.pty, text); err != nil {
		if errors.Is(err, session.ErrAgentNotRunning) {
			return fmt.Errorf("staff agent %q isn't running", name)
		}
		return err
	}
	return nil
}

// ScreenStaff returns a named staff agent's raw terminal output and PTY size.
func (d *Director) ScreenStaff(ctx context.Context, boardID int64, name string) ([]byte, uint, uint, error) {
	_, run, err := d.staffAgent(ctx, boardID, name)
	if err != nil {
		return nil, 0, 0, err
	}
	if run.pty == 0 {
		return nil, 0, 0, session.ErrAgentNotRunning
	}
	return d.cfg.Sessions.AgentScreenSize(run.pty)
}

// LogStaff returns the last n messages of a named staff agent's conversation,
// read from its harness transcript.
func (d *Director) LogStaff(ctx context.Context, boardID int64, name string, n int) ([]harness.Turn, error) {
	staff, _, err := d.staffAgent(ctx, boardID, name)
	if err != nil {
		return nil, err
	}
	ss := d.load(boardID).Staff[name]
	state := d.sandboxStateFor(ctx, boardID, fmt.Sprintf("staff-%d-%s", boardID, name))
	var turns []harness.Turn
	switch staff.Harness {
	case "claude":
		path := harness.ClaudeTranscriptFor(state.Home, state.Env, ss.ClaudeSessionID)
		if path == "" {
			return []harness.Turn{}, nil
		}
		turns, err = harness.ClaudeTail(path, n)
	case "opencode":
		path := harness.OpencodeSessionFor(state.Home, state.Env, ss.OpencodeSessionID)
		if path == "" {
			return []harness.Turn{}, nil
		}
		turns, err = harness.OpencodeTail(path, ss.OpencodeSessionID, n)
	default:
		// Antigravity's conversations aren't a format we read; clients show
		// its terminal instead.
		return []harness.Turn{}, nil
	}
	if err != nil {
		return nil, err
	}
	// The prompts the server starts the staff agent with aren't the user's.
	return slices.DeleteFunc(turns, func(t harness.Turn) bool {
		return t.Role == "user" && isServerPrompt(t.Text)
	}), nil
}

// AttachStaff connects a WebSocket to a named staff agent's running terminal.
func (d *Director) AttachStaff(ctx context.Context, boardID int64, name string, w http.ResponseWriter, r *http.Request) error {
	_, run, err := d.staffAgent(ctx, boardID, name)
	if err != nil {
		code := http.StatusConflict
		if errors.Is(err, ErrStaffNotFound) {
			code = http.StatusNotFound
		}
		http.Error(w, err.Error(), code)
		return err
	}
	if run.pty == 0 || !d.cfg.Sessions.AgentRunning(run.pty) {
		http.Error(w, session.ErrAgentNotRunning.Error(), http.StatusConflict)
		return session.ErrAgentNotRunning
	}
	return d.cfg.Sessions.AttachStandalone(run.pty, run.sb, w, r)
}

func staffIndex(fb *board.Board, name string) int {
	if fb == nil || fb.Director == nil {
		return -1
	}
	return slices.IndexFunc(fb.Director.Staff, func(s board.StaffAgent) bool { return s.Name == name })
}

func (d *Director) staffPTY(ctx context.Context, boardID int64, name string) (int64, bool) {
	_, run, err := d.staffAgent(ctx, boardID, name)
	return run.pty, err == nil && run.pty != 0
}

// staffCommand returns a staff agent's argv, resuming its conversation when
// there is one.
func (d *Director) staffCommand(h harness.Harness, staff board.StaffAgent, ss *StaffState, fb *board.Board, root, stateHome string, stateEnv map[string]string) ([]string, error) {
	brief, err := readStaffBrief(root, staff.BriefFile)
	if err != nil {
		return nil, err
	}
	limits := fb.Limits()
	start := staffStartPrompt(staff.Name, staff.BriefFile)
	cmd := append([]string(nil), h.PTYCommand...)
	switch h.ID {
	case "agy":
		// See REGRESSIONS.md: "Antigravity's nested terminal sandbox breaks
		// inside kanban bwrap".
		cmd = append(cmd, "--dangerously-skip-permissions")
		if ss.AgyConversationID != "" {
			if path := harness.AgyConversationFor(stateHome, ss.AgyConversationID); path != "" {
				if tokens, err := harness.AgyContextTokens(path); err == nil && tokens >= limits.AutocompactTokens {
					summary := ""
					if turns, err := harness.AgyTail(path, handoverMaxTurns); err == nil {
						summary = transcriptHandover(turns)
					}
					ss.AgyConversationID = ""
					return append(cmd, "-i", freshHandoverPrompt(brief, start, "", summary)), nil
				}
				cmd = append(cmd, "--conversation", ss.AgyConversationID)
				return cmd, nil
			}
		}
		ss.AgyConversationID = ""
		return append(cmd, "-i", brief+"\n\n"+start), nil
	case "opencode":
		// See REGRESSIONS.md: "OpenCode director session tracking".
		if ss.OpencodeSessionID != "" {
			if path := harness.OpencodeSessionFor(stateHome, stateEnv, ss.OpencodeSessionID); path != "" {
				if tokens, err := harness.OpencodeContextTokens(path, ss.OpencodeSessionID); err == nil && tokens >= limits.AutocompactTokens {
					summary := ""
					if turns, err := harness.OpencodeTail(path, ss.OpencodeSessionID, handoverMaxTurns); err == nil {
						summary = transcriptHandover(turns)
					}
					ss.OpencodeSessionID = newOpencodeSessionID()
					cmd = append(cmd, "--session", ss.OpencodeSessionID)
					return append(cmd, "--prompt", freshHandoverPrompt(brief, start, "", summary)), nil
				}
				cmd = append(cmd, "--session", ss.OpencodeSessionID)
				return cmd, nil
			}
		}
		ss.OpencodeSessionID = newOpencodeSessionID()
		cmd = append(cmd, "--session", ss.OpencodeSessionID)
		return append(cmd, "--prompt", brief+"\n\n"+start), nil
	case "claude":
		if ss.ClaudeSessionID != "" && harness.ClaudeTranscriptFor(stateHome, stateEnv, ss.ClaudeSessionID) != "" {
			cmd = append(cmd, "--resume", ss.ClaudeSessionID)
		} else {
			ss.ClaudeSessionID = newUUID()
			cmd = append(cmd, start, "--session-id", ss.ClaudeSessionID)
		}
		if limits.AutocompactTokens > 0 {
			cmd = append(cmd, "--autocompact", strconv.Itoa(limits.AutocompactTokens))
		}
		// See REGRESSIONS.md: "A resumed Claude conversation keeps its first
		// system prompt".
		cmd = append(cmd, "--system-prompt-snapshot", "off", "--append-system-prompt", brief, "--allowedTools")
		cmd = append(cmd, baseTools...)
		cmd = append(cmd, limits.AllowedTools...)
		if limits.LeanContextEnabled() {
			cmd = append(cmd,
				"--strict-mcp-config",
				"--settings", leanClaudeSettings(root),
				"--tools", strings.Join(leanBuiltinTools, ","),
			)
		}
		return cmd, nil
	}
	return nil, fmt.Errorf("staff %q runs on Claude Code, Antigravity or OpenCode, not %q", staff.Name, h.ID)
}

// See REGRESSIONS.md: "Staff brief files must not follow symlinks".
func readStaffBrief(root, rel string) (string, error) {
	if _, err := board.StaffBriefPath(root, rel); err != nil {
		return "", fmt.Errorf("staff brief %q: %w", rel, err)
	}
	rootFS, err := os.OpenRoot(root)
	if err != nil {
		return "", fmt.Errorf("staff brief %q: %w", rel, err)
	}
	defer rootFS.Close()
	data, err := rootFS.ReadFile(filepath.Clean(rel))
	if err != nil {
		return "", fmt.Errorf("staff brief %q: %w", rel, err)
	}
	return strings.TrimSpace(string(data)), nil
}
