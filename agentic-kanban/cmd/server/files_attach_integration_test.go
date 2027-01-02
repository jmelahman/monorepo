package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/attachstore"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/testenv"
)

// TestFilesCLIAttachKeepsACopyAndDetachRecordsIt attaches a still from a
// throwaway directory with no server: the board points at a copy in the data
// dir's attachment store (the server knows no such board), which outlives the original. Detach then drops one
// entry and leaves the history saying so.
func TestFilesCLIAttachKeepsACopyAndDetachRecordsIt(t *testing.T) {
	data := t.TempDir()
	for k, v := range map[string]string{
		"KANBAN_DATA_DIR": data, "KANBAN_URL": "", "KANBAN_API_URL": kanbantest.New(t).Server.URL,
		"KANBAN_BOARD_ID": "", "KANBAN_SESSION_ID": "", "KANBAN_PROJECT_BOARDS": "", "KANBAN_ACTOR": "",
	} {
		t.Setenv(k, v)
	}
	root := t.TempDir()
	mustFiles(t, root, "init", "--name", "Stills", "--lanes", "Life")
	mustFiles(t, root, "new", "Coast", "--lane", "Life")

	shots := t.TempDir()
	shot := filepath.Join(shots, "coast.png")
	if err := os.WriteFile(shot, []byte("\x89PNG\r\n\x1a\nnot really"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustFiles(t, root, "attach", "coast", shot, "--caption", "coast")
	if err := os.RemoveAll(shots); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(root, "run.log")
	if err := os.WriteFile(logPath, []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustFiles(t, root, "attach", "coast", logPath, "--kind", "log")

	var got ticketJSON
	if err := json.Unmarshal([]byte(mustFiles(t, root, "show", "coast", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Attachments) != 2 {
		t.Fatalf("attachments = %+v, want two", got.Attachments)
	}
	still := got.Attachments[0]
	if !strings.HasPrefix(still.Path, filepath.Join(data, "attachments")+string(filepath.Separator)) || still.Source != shot {
		t.Fatalf("still = %+v, want a copy under %s/attachments with source %s", still, data, shot)
	}
	if _, err := os.Stat(still.Path); err != nil {
		t.Fatalf("kept copy: %v", err)
	}
	if got.Attachments[1].Path != logPath {
		t.Fatalf("log = %+v, want it left at %s", got.Attachments[1], logPath)
	}

	if _, err := runFiles(t, root, "detach", "coast", "2"); err == nil {
		t.Fatal("detach of an index past the end should fail")
	}
	if _, err := runFiles(t, root, "detach", "coast", "x"); err == nil {
		t.Fatal("detach of a non-number should fail")
	}
	mustFiles(t, root, "detach", "coast", "0")
	if err := json.Unmarshal([]byte(mustFiles(t, root, "show", "coast", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Path != logPath {
		t.Fatalf("attachments after detach = %+v, want only the log", got.Attachments)
	}
	last := got.History[len(got.History)-1]
	if last.Kind != "detached" || last.From != still.Path || last.Actor != "tester" {
		t.Fatalf("last history = %+v, want tester detaching %s", last, still.Path)
	}
}

func TestFilesCLIAttachUploadsWorkerScratchImage(t *testing.T) {
	env := kanbantest.New(t)
	ctx := context.Background()
	b := &db.Board{Name: "Scratch CLI", Slug: "scratch-cli", RepoPath: env.RepoPath, BaseBranch: "main", WorktreeRoot: t.TempDir()}
	if err := env.Store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	fs, err := board.Init(env.RepoPath, board.Board{Name: "Scratch CLI", Columns: []string{"Doing", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := fs.Create(board.Ticket{Title: "UI shot", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	cols, err := env.Store.ListColumns(ctx, b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("list columns: %v (len=%d)", err, len(cols))
	}
	dbTk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: tk.Title, Slug: tk.Slug}
	if err := env.Store.CreateTicket(ctx, dbTk); err != nil {
		t.Fatal(err)
	}
	otherTk, err := fs.Create(board.Ticket{Title: "Other ticket", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	dbOtherTk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: otherTk.Title, Slug: otherTk.Slug}
	if err := env.Store.CreateTicket(ctx, dbOtherTk); err != nil {
		t.Fatal(err)
	}
	sess1 := &db.Session{TicketID: dbTk.ID, WorktreePath: t.TempDir(), BranchName: "kanban/scratch-cli/ui-shot", Status: db.SessionStatusWorking}
	if err := env.Store.UpsertSession(ctx, sess1); err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	for k, v := range map[string]string{
		"HOME": home, "KANBAN_DATA_DIR": env.Dir,
		"KANBAN_URL": "", "KANBAN_API_URL": env.Server.URL,
		"KANBAN_BOARD_ID":   strconv.FormatInt(b.ID, 10),
		"KANBAN_SESSION_ID": strconv.FormatInt(sess1.ID, 10),
		"KANBAN_ACTOR":      "worker",
	} {
		t.Setenv(k, v)
	}

	png := []byte("\x89PNG\r\n\x1a\nworker-shot")
	// 1. Worker temp dir (/tmp via t.TempDir()) is uploaded and survives deletion.
	tmpShots := t.TempDir()
	tmpShot := filepath.Join(tmpShots, "ui.png")
	if err := os.WriteFile(tmpShot, png, 0o644); err != nil {
		t.Fatal(err)
	}
	// Run from a directory without .board/ and without --root, matching a worker session.
	cwd := t.TempDir()
	t.Chdir(cwd)
	runNoRoot := func(args ...string) (string, error) {
		cmd := filesCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}
	mustNoRoot := func(args ...string) string {
		t.Helper()
		out, err := runNoRoot(args...)
		if err != nil {
			t.Fatalf("files %v: %v\n%s", args, err, out)
		}
		return out
	}
	mustNoRoot("attach", tk.Slug, tmpShot, "--caption", "from tmp")
	if err := os.RemoveAll(tmpShots); err != nil {
		t.Fatal(err)
	}

	// 2. Antigravity scratch folder (~/.gemini/antigravity-cli/brain/<id>/scratch/) is uploaded.
	agyShot := filepath.Join(home, ".gemini", "antigravity-cli", "brain", "conv-1", "scratch", "agy.png")
	if err := os.MkdirAll(filepath.Dir(agyShot), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agyShot, png, 0o644); err != nil {
		t.Fatal(err)
	}
	mustNoRoot("attach", tk.Slug, agyShot, "--caption", "from agy scratch")

	// 2b. Ticket's own shared cache scratch folder (~/.cache/opencycle/scratch/<slug>/) is uploaded.
	ticketScratchShot := filepath.Join(home, ".cache", "opencycle", "scratch", tk.Slug, "still.png")
	if err := os.MkdirAll(filepath.Dir(ticketScratchShot), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ticketScratchShot, png, 0o644); err != nil {
		t.Fatal(err)
	}
	slugOut := mustNoRoot("attach", tk.Slug, ticketScratchShot, "--caption", "from ticket scratch")
	wantSizeText := "(" + strconv.Itoa(len(png)) + " bytes)"
	if !strings.Contains(slugOut, wantSizeText) {
		t.Fatalf("attach output %q missing receipt size %s", slugOut, wantSizeText)
	}

	// 2b2. Ticket's own numeric shared cache scratch folder (~/.cache/opencycle/scratch/<ticket-id>/) is uploaded.
	numericID := strconv.FormatInt(dbTk.ID, 10)
	otherNumericID := strconv.FormatInt(dbOtherTk.ID, 10)
	numericScratchShot := filepath.Join(home, ".cache", "opencycle", "scratch", numericID, "numeric.png")
	if err := os.MkdirAll(filepath.Dir(numericScratchShot), 0o755); err != nil {
		t.Fatal(err)
	}
	numericPNG := append(append([]byte(nil), png...), []byte("-num")...)
	if err := os.WriteFile(numericScratchShot, numericPNG, 0o644); err != nil {
		t.Fatal(err)
	}
	numOut := mustNoRoot("attach", tk.Slug, numericScratchShot, "--caption", "from numeric scratch", "--json")
	var numResp ticketJSON
	if err := json.Unmarshal([]byte(numOut), &numResp); err != nil {
		t.Fatalf("unmarshal numeric attach json: %v\n%s", err, numOut)
	}
	if numResp.Attached == nil || numResp.Attached.Size != int64(len(numericPNG)) {
		t.Fatalf("numeric attach receipt = %+v, want size %d", numResp.Attached, len(numericPNG))
	}

	var got ticketJSON
	if err := json.Unmarshal([]byte(mustNoRoot("show", tk.Slug, "--json")), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Attachments) != 4 {
		t.Fatalf("attachments = %+v, want 4", got.Attachments)
	}
	storePrefix := filepath.Join(env.Dir, "attachments", strconv.FormatInt(b.ID, 10), tk.Slug) + string(filepath.Separator)
	for i, wantSrc := range []string{tmpShot, agyShot, ticketScratchShot, numericScratchShot} {
		att := got.Attachments[i]
		if !strings.HasPrefix(att.Path, storePrefix) || att.Source != wantSrc {
			t.Fatalf("attachment[%d] = %+v, want stored copy under %s with source %s", i, att, storePrefix, wantSrc)
		}
		if _, err := os.Stat(att.Path); err != nil {
			t.Fatalf("stored copy %s missing: %v", att.Path, err)
		}
	}

	// 2c. Refused: another ticket's shared scratch folder (slug and numeric), with message naming both allowed folders.
	otherTicketShot := filepath.Join(home, ".cache", "opencycle", "scratch", otherTk.Slug, "still.png")
	if err := os.MkdirAll(filepath.Dir(otherTicketShot), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherTicketShot, png, 0o644); err != nil {
		t.Fatal(err)
	}
	otherNumericShot := filepath.Join(home, ".cache", "opencycle", "scratch", otherNumericID, "other.png")
	if err := os.MkdirAll(filepath.Dir(otherNumericShot), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherNumericShot, png, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{otherTicketShot, otherNumericShot} {
		if _, err := runNoRoot("attach", tk.Slug, p); err == nil {
			t.Fatalf("another ticket's scratch file %s should be refused", p)
		} else if msg := err.Error(); !strings.Contains(msg, "~/.cache/<project>/scratch/"+tk.Slug+"/") ||
			!strings.Contains(msg, "~/.cache/<project>/scratch/"+numericID+"/") ||
			!strings.Contains(msg, "/tmp") {
			t.Fatalf("refusal error for %s = %q, want both ticket folders and /tmp listed", p, msg)
		}
	}

	// 2c2. Refused: worker cannot spoof KANBAN_TICKET_ID to attach another ticket's numeric folder.
	t.Setenv("KANBAN_TICKET_ID", otherNumericID)
	if _, err := runNoRoot("attach", tk.Slug, otherNumericShot); err == nil {
		t.Fatal("spoofed KANBAN_TICKET_ID must not allow attaching another ticket's scratch folder")
	}
	t.Setenv("KANBAN_TICKET_ID", "")

	// 2c3. Refused: worker cannot attach another ticket's numeric scratch file onto that other ticket's slug.
	if _, err := runNoRoot("attach", otherTk.Slug, otherNumericShot); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("attaching to another ticket's slug should return 403, got: %v", err)
	}

	// 2c4. Refused: leading-zero numeric folder does not match.
	leadingZeroShot := filepath.Join(home, ".cache", "opencycle", "scratch", "0"+numericID, "lead.png")
	if err := os.MkdirAll(filepath.Dir(leadingZeroShot), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(leadingZeroShot, png, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runNoRoot("attach", tk.Slug, leadingZeroShot); err == nil {
		t.Fatal("leading-zero numeric scratch folder should be refused")
	}

	// 2d. Refused: symlinks inside slug or numeric scratch folders escaping to another ticket's folder or outside.
	scratchEscapeLink := filepath.Join(home, ".cache", "opencycle", "scratch", tk.Slug, "escape.png")
	if err := os.Symlink(otherTicketShot, scratchEscapeLink); err != nil {
		t.Fatal(err)
	}
	numEscapeLink := filepath.Join(home, ".cache", "opencycle", "scratch", numericID, "escape.png")
	if err := os.Symlink(otherNumericShot, numEscapeLink); err != nil {
		t.Fatal(err)
	}
	numDirEscape := filepath.Join(home, ".cache", "opencycle", "scratch", numericID, "sublink")
	if err := os.Symlink(filepath.Dir(otherNumericShot), numDirEscape); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{scratchEscapeLink, numEscapeLink, filepath.Join(numDirEscape, "other.png")} {
		if _, err := runNoRoot("attach", tk.Slug, p); err == nil {
			t.Fatalf("escaping symlink %s should be refused", p)
		}
	}

	// 3. Refused: symlink in /tmp escaping to a non-scratch outside dir.
	nonScratch := filepath.Join(home, "Documents")
	if err := os.MkdirAll(nonScratch, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(nonScratch, "private.png")
	if err := os.WriteFile(outside, png, 0o644); err != nil {
		t.Fatal(err)
	}
	escapeLink := filepath.Join(t.TempDir(), "escape.png")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Fatal(err)
	}
	if _, err := runNoRoot("attach", tk.Slug, escapeLink); err == nil {
		t.Fatal("symlink escaping to non-scratch dir should be refused")
	}

	// 4. Refused: secret location (direct and via symlink).
	secret := filepath.Join(home, ".ssh", "id_rsa.png")
	if err := os.MkdirAll(filepath.Dir(secret), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, png, 0o644); err != nil {
		t.Fatal(err)
	}
	secretLink := filepath.Join(t.TempDir(), "leak.png")
	if err := os.Symlink(secret, secretLink); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{secret, secretLink} {
		if _, err := runNoRoot("attach", tk.Slug, p); err == nil {
			t.Fatalf("secret path %s should be refused", p)
		}
	}

	// 5. Refused: file inside the kanban data dir (even if env.Dir is under /tmp).
	dataDirOther := filepath.Join(env.Dir, "private")
	otherShot := filepath.Join(dataDirOther, "other.png")
	if err := os.MkdirAll(dataDirOther, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherShot, png, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runNoRoot("attach", tk.Slug, otherShot); err == nil {
		t.Fatal("file inside kanban data dir should be refused")
	}
}

func TestFilesCLIAttachUploadsWorkerScratchVideo(t *testing.T) {
	env := kanbantest.New(t)
	ctx := context.Background()
	b := &db.Board{Name: "Video CLI", Slug: "video-cli", RepoPath: env.RepoPath, BaseBranch: "main", WorktreeRoot: t.TempDir()}
	if err := env.Store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	fs, err := board.Init(env.RepoPath, board.Board{Name: "Video CLI", Columns: []string{"Doing", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := fs.Create(board.Ticket{Title: "Demo clip", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	cols, err := env.Store.ListColumns(ctx, b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("list columns: %v (len=%d)", err, len(cols))
	}
	dbTk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: tk.Title, Slug: tk.Slug}
	if err := env.Store.CreateTicket(ctx, dbTk); err != nil {
		t.Fatal(err)
	}
	sess := &db.Session{TicketID: dbTk.ID, WorktreePath: t.TempDir(), BranchName: "kanban/video-cli/demo-clip", Status: db.SessionStatusWorking}
	if err := env.Store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	for k, v := range map[string]string{
		"HOME": home, "KANBAN_DATA_DIR": env.Dir,
		"KANBAN_URL": "", "KANBAN_API_URL": env.Server.URL,
		"KANBAN_BOARD_ID":   strconv.FormatInt(b.ID, 10),
		"KANBAN_SESSION_ID": strconv.FormatInt(sess.ID, 10),
		"KANBAN_ACTOR":      "worker",
	} {
		t.Setenv(k, v)
	}
	t.Chdir(t.TempDir())

	runNoRoot := func(args ...string) (string, error) {
		cmd := filesCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}

	mp4 := []byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom-clip")
	webm := []byte("\x1a\x45\xdf\xa3webm-clip")

	scratchDir := filepath.Join(home, ".cache", "agentic-kanban", "scratch", tk.Slug)
	if err := os.MkdirAll(scratchDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mp4Path := filepath.Join(scratchDir, "demo.mp4")
	webmPath := filepath.Join(scratchDir, "demo.webm")
	if err := os.WriteFile(mp4Path, mp4, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(webmPath, webm, 0o644); err != nil {
		t.Fatal(err)
	}

	if out, err := runNoRoot("attach", tk.Slug, mp4Path, "--caption", "demo mp4"); err != nil {
		t.Fatalf("attach scratch mp4 failed: %v\n%s", err, out)
	} else if want := "(" + strconv.Itoa(len(mp4)) + " bytes)"; !strings.Contains(out, want) {
		t.Fatalf("attach mp4 output %q missing receipt size %s", out, want)
	}
	if out, err := runNoRoot("attach", tk.Slug, webmPath, "--caption", "demo webm"); err != nil {
		t.Fatalf("attach scratch webm failed: %v\n%s", err, out)
	}
	numScratchDir := filepath.Join(home, ".cache", "agentic-kanban", "scratch", strconv.FormatInt(dbTk.ID, 10))
	if err := os.MkdirAll(numScratchDir, 0o755); err != nil {
		t.Fatal(err)
	}
	numMP4Path := filepath.Join(numScratchDir, "num-demo.mp4")
	if err := os.WriteFile(numMP4Path, mp4, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := runNoRoot("attach", tk.Slug, numMP4Path, "--caption", "numeric mp4"); err != nil {
		t.Fatalf("attach numeric scratch mp4 failed: %v\n%s", err, out)
	} else if want := "(" + strconv.Itoa(len(mp4)) + " bytes)"; !strings.Contains(out, want) {
		t.Fatalf("attach numeric mp4 output %q missing receipt size %s", out, want)
	}

	showOut, err := runNoRoot("show", tk.Slug, "--json")
	if err != nil {
		t.Fatalf("show failed: %v\n%s", err, showOut)
	}
	var got ticketJSON
	if err := json.Unmarshal([]byte(showOut), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Attachments) != 3 {
		t.Fatalf("attachments = %+v, want 3", got.Attachments)
	}
	storePrefix := filepath.Join(env.Dir, "attachments", strconv.FormatInt(b.ID, 10), tk.Slug) + string(filepath.Separator)
	for i, wantSrc := range []string{mp4Path, webmPath, numMP4Path} {
		att := got.Attachments[i]
		if !strings.HasPrefix(att.Path, storePrefix) || att.Source != wantSrc {
			t.Fatalf("attachment[%d] = %+v, want copy under %s with source %s", i, att, storePrefix, wantSrc)
		}
	}

	// Refused: another ticket's shared scratch folder.
	otherMP4 := filepath.Join(home, ".cache", "agentic-kanban", "scratch", "other-ticket", "demo.mp4")
	if err := os.MkdirAll(filepath.Dir(otherMP4), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherMP4, mp4, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runNoRoot("attach", tk.Slug, otherMP4); err == nil {
		t.Fatal("another ticket's scratch mp4 should be refused")
	}

	// Refused: oversized clip in scratch reports a clear size limit error.
	bigMP4 := filepath.Join(scratchDir, "huge.mp4")
	f, err := os.Create(bigMP4)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(attachstore.MaxBytes + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := runNoRoot("attach", tk.Slug, bigMP4); err == nil || !strings.Contains(err.Error(), "25 MiB") {
		t.Fatalf("oversized scratch mp4 err = %v, want clear error mentioning 25 MiB", err)
	}
}

func TestFilesShowChecksServerAttachmentStatusInSandbox(t *testing.T) {
	hiddenPath := "/nonexistent-in-sandbox/kanban/attachments/1/demo/shot.png"
	missingPath := "/nonexistent-in-sandbox/kanban/attachments/1/demo/gone.png"

	var reply map[string]any
	var localRoot string
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/boards" {
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 1, "repo_path": localRoot}})
			return
		}
		_ = json.NewEncoder(w).Encode(reply)
	}))

	runShow := func(root string, args ...string) string {
		t.Helper()
		cmd := filesCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		if root != "" {
			args = append([]string{"--root", root}, args...)
		}
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("files %v: %v\n%s", args, err, out.String())
		}
		return out.String()
	}

	t.Setenv("KANBAN_URL", "")
	t.Setenv("KANBAN_API_URL", srv.URL)
	t.Setenv("KANBAN_BOARD_ID", "1")
	t.Setenv("KANBAN_SESSION_ID", "42")
	t.Chdir(t.TempDir())

	// 1. Server confirms hidden file exists (size 1234) and second file is missing.
	reply = map[string]any{
		"slug": "demo", "column": "Doing", "title": "Demo",
		"attachments": []map[string]any{
			{"path": hiddenPath, "caption": "proof"},
			{"path": missingPath, "caption": "deleted"},
		},
		"attachment_status": []map[string]any{
			{"exists": true, "size": 1234},
			{"exists": false},
		},
	}
	out := runShow("", "show", "demo")
	if !strings.Contains(out, "attached 0: "+hiddenPath+" proof (1234 bytes)") {
		t.Fatalf("show output = %q, want hidden file shown with server size", out)
	}
	if !strings.Contains(out, "attached 1: "+missingPath+" deleted [file missing]") {
		t.Fatalf("show output = %q, want missing file marked [file missing]", out)
	}

	// 2. Older server without attachment_status inside a sandbox must not say [file missing].
	reply = map[string]any{
		"slug": "demo", "column": "Doing", "title": "Demo",
		"attachments": []map[string]any{
			{"path": hiddenPath, "caption": "proof"},
		},
	}
	out = runShow("", "show", "demo")
	if strings.Contains(out, "[file missing]") || !strings.Contains(out, "[not visible from sandbox]") {
		t.Fatalf("sandbox show output without server status = %q, want [not visible from sandbox]", out)
	}

	// 3. Outside a sandbox without server status, [file missing] is still shown.
	t.Setenv("KANBAN_SESSION_ID", "")
	out = runShow("", "show", "demo")
	if !strings.Contains(out, "[file missing]") {
		t.Fatalf("non-sandbox show output without server status = %q, want [file missing]", out)
	}

	// 4. Local .board/ inside a sandbox queries the server for attachments not visible locally.
	localRoot = t.TempDir()
	fs, err := board.Init(localRoot, board.Board{Name: "Local", Columns: []string{"Doing"}})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := fs.Create(board.Ticket{Title: "Demo", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Attach(tk.Slug, board.Attachment{Path: hiddenPath, Caption: "proof"}, "worker"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KANBAN_SESSION_ID", "42")
	reply = map[string]any{
		"slug": tk.Slug, "column": "Doing", "title": "Demo",
		"attachments": []map[string]any{
			{"path": hiddenPath, "caption": "proof"},
		},
		"attachment_status": []map[string]any{
			{"exists": true, "size": 55},
		},
	}
	out = runShow(localRoot, "show", tk.Slug)
	if !strings.Contains(out, "(55 bytes)") || strings.Contains(out, "[file missing]") {
		t.Fatalf("local-board sandbox show output = %q, want server size (55 bytes)", out)
	}

	// 5. Local .board/ inside a sandbox with older server (no attachment_status) says [not visible from sandbox].
	reply = map[string]any{
		"slug": tk.Slug, "column": "Doing", "title": "Demo",
		"attachments": []map[string]any{
			{"path": hiddenPath, "caption": "proof"},
		},
	}
	out = runShow(localRoot, "show", tk.Slug)
	if strings.Contains(out, "[file missing]") || !strings.Contains(out, "[not visible from sandbox]") {
		t.Fatalf("local-board sandbox show output without server status = %q, want [not visible from sandbox]", out)
	}
}
