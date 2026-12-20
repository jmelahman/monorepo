package friction

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
)

func TestClaude(t *testing.T) {
	const log = `{"type":"assistant","timestamp":"2026-01-01T00:00:00Z","message":{"id":"a","usage":{"input_tokens":50},"content":[{"type":"tool_use","id":"x","name":"Bash","input":{"command":"git rebase main"}}]}}
{"type":"user","timestamp":"2026-01-01T00:02:30Z","message":{"content":[{"type":"tool_result","tool_use_id":"x","is_error":true,"content":"User rejected this tool use"}]}}
{"type":"assistant","message":{"id":"a","usage":{"input_tokens":50,"output_tokens":10},"content":[{"type":"tool_use","id":"y","name":"Bash","input":{"command":"git rebase main"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"y","content":"Exit code 1\nCONFLICT (content): Merge conflict in a.go"}]}}
{"type":"system","subtype":"compact_boundary"}
{"type":"assistant","timestamp":"2026-01-01T00:03:00Z","message":{"content":[{"type":"text","text":"Done"}]}}
{"type":"user","timestamp":"2026-01-01T00:13:00Z","message":{"content":"Again"}}
{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"tool_use","id":"z","name":"Read"}]}}
`
	tr, err := ParseClaude(strings.NewReader(log), "c", false)
	if err != nil {
		t.Fatal(err)
	}
	s := Analyze(tr, Context{Wall: time.Hour, MedianWall: 20 * time.Minute, DiffLines: 3}).Signals
	if s.ToolCalls != 2 || s.FailedCalls != 2 || s.Denials.N != 1 || s.PermissionWait.Seconds != 150 || s.IdleWait.Seconds != 600 || s.Compactions.N != 1 || s.Conflicts.N != 1 || s.TokensPerDiffLine != 20 || s.WallVsMedian != 3 || s.TokenRef != "c:3" {
		t.Fatalf("%+v", s)
	}
}

func TestCodexLoopAndBurst(t *testing.T) {
	const edit = `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"FileChange","changes":{"dir/x.go":{}},"status":"completed"}}}` + "\n"
	const fail = `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","command":["sh","-lc","go test ./..."],"exit_code":1,"aggregated_output":"private text"}}}` + "\n"
	log := strings.Repeat(edit+fail, 3) + strings.Repeat(fail, 9) + `{"type":"event_msg","payload":{"type":"exec_command_end","exit_code":1}}
{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":200}}}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"ContextCompaction"}}}
{"type":"compacted"}
`
	tr, err := ParseCodex(strings.NewReader(log), "r", false)
	if err != nil {
		t.Fatal(err)
	}
	c := NoteContext(t.Context(), []board.Note{{Author: "director", Text: "Sent back to worker: changes needed"}, {Text: "Rebase conflict on main"}, {Text: "Auto-review (round 2): CHANGES NEEDED"}}, "")
	got := Analyze(tr, c)
	s := got.Signals
	if !reflect.DeepEqual(got, Analyze(tr, c)) || !got.Flagged || s.ToolCalls != 15 || s.FailedCalls != 12 || s.FailureRate != 0.8 || s.Compactions.N != 1 || s.Tokens != 200 || s.SendBacks.N != 2 || s.NoteConflicts.N != 1 || len(s.Repeats) != 1 || s.Repeats[0].Count != 12 || len(s.Bursts) != 1 || s.Bursts[0].Len != 10 || len(s.TestLoops) != 1 || s.TestLoops[0].Cycles != 3 || s.TestLoops[0].Refs[0] != "r:2" {
		t.Fatalf("%+v", got)
	}
	data, _ := json.Marshal(got)
	if strings.Contains(string(data), "private text") {
		t.Fatal("tool output leaked")
	}
}

func TestCodexLegacyApproval(t *testing.T) {
	tr, err := ParseCodex(strings.NewReader(`{"timestamp":"2026-01-01T00:00:00Z","type":"event_msg","payload":{"type":"exec_approval_request"}}
{"timestamp":"2026-01-01T00:05:01Z","type":"event_msg","payload":{"type":"exec_command_end","command":["go","test"],"duration":{"secs":1},"exit_code":0}}`), "r", false)
	s := Analyze(tr, Context{}).Signals
	if err != nil || s.PermissionWait.Seconds != 300 || s.FailedCalls != 0 || s.ToolCalls != 1 {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestOpenCode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE session_v2(id,directory,parent_id,time_created);
 INSERT INTO session_v2 VALUES('s','/work/project',NULL,0),('child','/work','s',1),('other','/work2',NULL,1);
 CREATE TABLE session_message(session_id,id,type,time_created,data);
 INSERT INTO session_message VALUES('s','u','user',10,'{}'),('s','a','assistant',1000,'{"finish":"stop","tokens":{"input":42,"output":8}}');
 CREATE TABLE session_part(session_id,message_id,ordinal,type,time_created,data);
 INSERT INTO session_part VALUES('s','a',1,'tool',100,'{"name":"bash","state":{"status":"completed","input":{"command":"go test"},"metadata":{"exit":0}}}');`)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ids, err := OpencodeSessions(t.Context(), path, "/work")
	if err != nil || len(ids) != 1 || ids[0] != "s" {
		t.Fatalf("%v %v", ids, err)
	}
	tr, err := ReadOpencode(t.Context(), path, ids)
	r := Analyze(tr, Context{})
	if err != nil || r.Score != 0 || r.ToolCalls != 1 || r.Tokens != 50 || tr.Events[1].Ref != "opencode:a:1" {
		t.Fatalf("%+v %v", tr, err)
	}
	for i := range 3 {
		_, err = db.Exec(`INSERT INTO session_part VALUES ('s','b',?,'tool',?,'{"tool":"bash","state":{"status":"error","error":"permission rejected","time":{"start":1000,"end":61000}}}')`, i, 1000+i)
		if err != nil {
			t.Fatal(err)
		}
	}
	tr, err = ReadOpencode(t.Context(), path, ids)
	s := Analyze(tr, Context{}).Signals
	if err != nil || s.PermissionWait.Seconds != 180 || len(s.Bursts) != 1 || s.FailureRefs[0] != "opencode:b:0" {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestBoundedTail(t *testing.T) {
	p := filepath.Join(t.TempDir(), "log")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Seek(MaxLogBytes+10, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = fmt.Fprintln(f, "\n"+`{"type":"system","subtype":"compact_boundary"}`); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	tr, err := ReadClaude(p)
	if err != nil || !tr.Truncated || len(tr.Events) != 1 || tr.Events[0].Ref != "log:2" {
		t.Fatalf("%+v %v", tr, err)
	}
}
