package api_test

import (
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/attachstore"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
)

// pngBytes is a 1x1 PNG.
var pngBytes = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0xf8, 0xcf, 0xc0, 0xf0,
	0x1f, 0x00, 0x05, 0x00, 0x01, 0xff, 0x89, 0x99, 0x3d, 0x1d, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45,
	0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
}

func writePNG(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
}

// filesBoard opens b's .board/ in the repo, making it if needed, and keeps it
// out of git so land sees a clean checkout.
func filesBoard(t *testing.T, repo, name string) *board.Store {
	t.Helper()
	exclude := filepath.Join(repo, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(exclude, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("\n.board/\n")
	_ = f.Close()
	fs, err := board.Open(repo)
	if err == nil {
		return fs
	}
	fs, err = board.Init(repo, board.Board{Name: name, Columns: []string{"Doing", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

func storeDir(e *testEnv, b *db.Board, slug string) string {
	return filepath.Join(e.cfg.DataDir, "attachments", strconv.FormatInt(b.ID, 10), slug)
}

func TestAttachCopiesStillIntoDurableStore(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)
	b := e.seedBoard("Attach")
	fs := filesBoard(t, e.repoPath, "Attach")
	tk, err := fs.Create(board.Ticket{Title: "Coast shot", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	// A still made in a session worktree, which land deletes.
	shot := filepath.Join(b.WorktreeRoot, "coast-shot", ".shots", "coast.png")
	writePNG(t, shot)

	base := fmt.Sprintf("/api/boards/%d/files/%s/", b.ID, tk.Slug)
	got := decodeJSON[map[string]any](t, e.post(base+"attach", map[string]string{
		"path": shot, "caption": "coast descent", "group": "v1", "as": "worker",
	}))
	atts, _ := got["attachments"].([]any)
	if len(atts) != 1 {
		t.Fatalf("attachments = %v, want one", got["attachments"])
	}
	att, _ := atts[0].(map[string]any)
	kept, _ := att["path"].(string)
	if !strings.HasPrefix(kept, storeDir(e, b, tk.Slug)+string(filepath.Separator)) {
		t.Fatalf("path = %q, want a copy under %s", kept, storeDir(e, b, tk.Slug))
	}
	if att["source"] != shot || att["caption"] != "coast descent" {
		t.Fatalf("attachment = %v, want source %s and the caption", att, shot)
	}

	// The worktree goes; the still stays on Progress and keeps serving.
	if err := os.RemoveAll(b.WorktreeRoot); err != nil {
		t.Fatal(err)
	}
	progress := decodeJSON[[]map[string]any](t, e.get(fmt.Sprintf("/api/boards/%d/progress", b.ID)))
	if len(progress) != 1 {
		t.Fatalf("progress = %v, want the kept still", progress)
	}
	assertStatus(t, e.get(base+"attachments/0"), http.StatusOK)

	// Attaching the same source again replaces the entry instead of adding one.
	writePNG(t, shot)
	again := decodeJSON[map[string]any](t, e.post(base+"attach", map[string]string{"path": shot, "caption": "coast descent", "group": "v1"}))
	if atts, _ := again["attachments"].([]any); len(atts) != 1 {
		t.Fatalf("attachments after re-attach = %v, want one", again["attachments"])
	}
}

func TestAttachRefusesPathsOutsideTheBoard(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)
	b := e.seedBoard("Attach Guard")
	fs := filesBoard(t, e.repoPath, "Attach Guard")
	tk, err := fs.Create(board.Ticket{Title: "Guarded", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(t.TempDir(), "private.png")
	writePNG(t, elsewhere)
	base := fmt.Sprintf("/api/boards/%d/files/%s/attach", b.ID, tk.Slug)
	assertStatus(t, e.post(base, map[string]string{"path": elsewhere}), http.StatusForbidden)
	assertStatus(t, e.post(base, map[string]string{"path": "relative.png"}), http.StatusBadRequest)
	assertStatus(t, e.post(base, map[string]string{"path": filepath.Join(e.repoPath, "nope.png")}), http.StatusBadRequest)

	// A file in the repo itself is fine; a log is recorded where it is.
	logPath := filepath.Join(e.repoPath, "build.log")
	writeFile(t, e.repoPath, "build.log", "ok\n")
	got := decodeJSON[map[string]any](t, e.post(base, map[string]string{"path": logPath, "kind": "log"}))
	atts, _ := got["attachments"].([]any)
	if first, _ := firstAttachment(atts); len(atts) != 1 || first["path"] != logPath {
		t.Fatalf("attachments = %v, want the log at its own path", got["attachments"])
	}
	if _, err := os.Stat(filepath.Join(e.cfg.DataDir, "attachments")); !os.IsNotExist(err) {
		t.Fatalf("store should hold nothing after refused and non-image attaches (err=%v)", err)
	}
}

func TestAttachContainmentAndDataDirGuard(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)
	b := e.seedBoard("Containment")
	fs := filesBoard(t, e.repoPath, "Containment")
	tk, err := fs.Create(board.Ticket{Title: "Containment shot", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	dbTk := e.seedTicket(b, "Containment shot")
	sess := e.seedSession(dbTk)

	wtDir := filepath.Join(b.WorktreeRoot, "containment-shot")
	shot := filepath.Join(wtDir, "ui.png")
	writePNG(t, shot)

	outside := filepath.Join(t.TempDir(), "outside.png")
	writePNG(t, outside)
	secret := filepath.Join(t.TempDir(), ".ssh", "id_rsa.png")
	writePNG(t, secret)
	inWorktreeSecret := filepath.Join(wtDir, ".ssh", "id_rsa.png")
	writePNG(t, inWorktreeSecret)

	// Paths under the data dir outside the attachment store and worktrees dir must be refused.
	dataDirOther := filepath.Join(e.cfg.DataDir, "scratch", fmt.Sprintf("session-%d", sess.ID), "ui.png")
	writePNG(t, dataDirOther)
	dataDirPrivate := filepath.Join(e.cfg.DataDir, "private", "shot.png")
	writePNG(t, dataDirPrivate)
	dataDirKey := filepath.Join(e.cfg.DataDir, "secrets.key")
	if err := os.WriteFile(dataDirKey, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Symlinks inside wtDir: one stays inside (allowed), others escape (refused).
	internalLink := filepath.Join(wtDir, "sub", "alias.png")
	if err := os.MkdirAll(filepath.Dir(internalLink), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "ui.png"), internalLink); err != nil {
		t.Fatal(err)
	}
	escapeLink := filepath.Join(wtDir, "escape.png")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Fatal(err)
	}
	escapeSecretLink := filepath.Join(wtDir, "leak.png")
	if err := os.Symlink(secret, escapeSecretLink); err != nil {
		t.Fatal(err)
	}
	danglingEscapeLink := filepath.Join(wtDir, "dangling.png")
	if err := os.Symlink(filepath.Join(t.TempDir(), "missing.png"), danglingEscapeLink); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(wtDir, "dirlink")
	if err := os.Symlink(filepath.Dir(outside), linkDir); err != nil {
		t.Fatal(err)
	}

	// Non-regular entries inside wtDir.
	subDir := filepath.Join(wtDir, "folder.png")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fifoPath := filepath.Join(wtDir, "pipe.png")
	if err := syscall.Mkfifo(fifoPath, 0o644); err != nil {
		t.Fatal(err)
	}

	base := fmt.Sprintf("/api/boards/%d/files/%s/attach", b.ID, tk.Slug)
	withSession := map[string]string{api.SessionIDHeader: strconv.FormatInt(sess.ID, 10)}
	attachmentsDir := filepath.Join(e.cfg.DataDir, "attachments")
	worktreesDir := e.cfg.WorktreesDir()

	// Regular file and internal symlink inside the worktree are accepted.
	resp := e.sendAs(http.MethodPost, base, map[string]string{"path": shot, "caption": "wt ui"}, withSession)
	assertStatus(t, resp, http.StatusOK)
	assertStatus(t, e.sendAs(http.MethodPost, base, map[string]string{"path": internalLink}, withSession), http.StatusOK)

	// Refused paths must return 403 and name only the remaining allowed folders, both with and without a session header.
	checkForbidden := func(t *testing.T, p string, headers map[string]string) {
		t.Helper()
		resp := e.sendAs(http.MethodPost, base, map[string]string{"path": p}, headers)
		assertStatus(t, resp, http.StatusForbidden)
		body := string(readBody(t, resp))
		_, allowedPart, hasAllowed := strings.Cut(body, "allowed folders (")
		if !hasAllowed ||
			!strings.Contains(allowedPart, e.repoPath) ||
			!strings.Contains(allowedPart, b.WorktreeRoot) ||
			!strings.Contains(allowedPart, worktreesDir) ||
			!strings.Contains(allowedPart, attachmentsDir) {
			t.Fatalf("403 body %q must name allowed folders (%s, %s, %s, %s)", body, e.repoPath, b.WorktreeRoot, worktreesDir, attachmentsDir)
		}
		if strings.Contains(allowedPart, "scratch") {
			t.Fatalf("403 allowed folders %q must not name any scratch folder", allowedPart)
		}
	}

	for name, p := range map[string]string{
		"outside":            outside,
		"secret":             secret,
		"secret_in_worktree": inWorktreeSecret,
		"escape_symlink":     escapeLink,
		"escape_secret":      escapeSecretLink,
		"dangling_escape":    danglingEscapeLink,
		"dir_symlink_escape": filepath.Join(linkDir, "outside.png"),
	} {
		t.Run("refuse_"+name, func(t *testing.T) {
			checkForbidden(t, p, withSession)
		})
	}

	// Paths under the data dir outside the attachment store and worktrees dir are refused with and without X-Kanban-Session-ID.
	for name, p := range map[string]string{
		"data_dir_scratch": dataDirOther,
		"data_dir_private": dataDirPrivate,
		"data_dir_secret":  dataDirKey,
		"data_dir_escape":  filepath.Join(attachmentsDir, "..", "private", "shot.png"),
	} {
		t.Run("refuse_"+name+"_with_session", func(t *testing.T) {
			checkForbidden(t, p, withSession)
		})
		t.Run("refuse_"+name+"_without_session", func(t *testing.T) {
			checkForbidden(t, p, nil)
		})
	}

	// Non-regular entries (directory, FIFO) inside wtDir are rejected with 400 (FIFO does not hang).
	assertStatus(t, e.sendAs(http.MethodPost, base, map[string]string{"path": subDir}, withSession), http.StatusBadRequest)
	assertStatus(t, e.sendAs(http.MethodPost, base, map[string]string{"path": fifoPath}, withSession), http.StatusBadRequest)
}

func TestAttachUploadStoresImageAndEnforcesSecurity(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)
	b := e.seedBoard("Upload")
	fs := filesBoard(t, e.repoPath, "Upload")
	tk, err := fs.Create(board.Ticket{Title: "Uploaded shot", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("/api/boards/%d/files/%s/attach", b.ID, tk.Slug)
	upload := func(name, source, contentType string, body []byte) *http.Response {
		q := url.Values{}
		q.Set("name", name)
		if source != "" {
			q.Set("source", source)
		}
		req, err := http.NewRequest(http.MethodPost, e.srv.URL+base+"/upload?"+q.Encode(), bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// Valid image upload > 1 MiB proves the upload route uses attachstore.MaxBytes, not maxJSONBodyBytes.
	largePNG := append(append([]byte(nil), pngBytes...), bytes.Repeat([]byte{0}, (1<<20)+1024)...)
	resp := upload("shot.png", "/tmp/private/shot.png", "image/png", largePNG)
	assertStatus(t, resp, http.StatusOK)
	got := decodeJSON[map[string]any](t, resp)
	atts, _ := got["attachments"].([]any)
	first, ok := firstAttachment(atts)
	kept, _ := first["path"].(string)
	if !ok || !strings.HasPrefix(kept, storeDir(e, b, tk.Slug)+string(filepath.Separator)) || first["source"] != "/tmp/private/shot.png" {
		t.Fatalf("attachment = %+v, want stored copy with source /tmp/private/shot.png", first)
	}
	stored, err := os.ReadFile(kept)
	if err != nil || !bytes.Equal(stored, largePNG) {
		t.Fatalf("stored bytes mismatch: err=%v len=%d", err, len(stored))
	}

	// CORS-simple and JSON Content-Types are rejected on the upload route.
	for _, ct := range []string{"", "text/plain", "multipart/form-data; boundary=x", "application/x-www-form-urlencoded", "application/json"} {
		assertStatus(t, upload("shot.png", "", ct, pngBytes), http.StatusUnsupportedMediaType)
	}
	// JSON attach route still rejects non-JSON Content-Type and > 1 MiB bodies.
	req, err := http.NewRequest(http.MethodPost, e.srv.URL+base, bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "image/png")
	nonJSONResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, nonJSONResp, http.StatusUnsupportedMediaType)

	// Invalid names, non-images, empty body, and > 25 MiB bodies are rejected.
	assertStatus(t, upload("../escape.png", "", "image/png", pngBytes), http.StatusBadRequest)
	assertStatus(t, upload("notes.txt", "", "application/octet-stream", []byte("hi")), http.StatusBadRequest)
	assertStatus(t, upload("empty.png", "", "image/png", nil), http.StatusBadRequest)
	assertStatus(t, upload("too-big.png", "", "image/png", make([]byte, attachstore.MaxBytes+1)), http.StatusRequestEntityTooLarge)
}

func TestDetachRemovesAttachmentAndRecordsHistory(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Detach")
	fs := filesBoard(t, e.repoPath, "Detach")
	tk, err := fs.Create(board.Ticket{Title: "Dead stills", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(t.TempDir(), "gone.png")
	kept := filepath.Join(t.TempDir(), "kept.png")
	writePNG(t, kept)
	for _, p := range []string{gone, kept} {
		if _, err := fs.Attach(tk.Slug, board.Attachment{Path: p, Caption: "shot"}, "worker"); err != nil {
			t.Fatal(err)
		}
	}
	base := fmt.Sprintf("/api/boards/%d/files/%s/detach", b.ID, tk.Slug)
	assertStatus(t, e.post(base, map[string]any{}), http.StatusBadRequest)
	assertStatus(t, e.post(base, map[string]any{"index": 2}), http.StatusBadRequest)
	assertStatus(t, e.post(fmt.Sprintf("/api/boards/%d/files/nope/detach", b.ID), map[string]any{"index": 0}), http.StatusNotFound)
	assertStatus(t, e.post(base, map[string]any{"index": 0, "as": "director"}), http.StatusOK)

	got, err := fs.Get(tk.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Path != kept {
		t.Fatalf("attachments = %+v, want only %s", got.Attachments, kept)
	}
	last := got.History[len(got.History)-1]
	if last.Kind != board.EventDetached || last.From != gone || last.Actor != "director" {
		t.Fatalf("last history event = %+v, want director detaching %s", last, gone)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("detach must leave files alone: %v", err)
	}
}

func TestDeleteAttachmentRemovesEntryAndStoredCopy(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)
	b := e.seedBoard("Delete Still")
	fs := filesBoard(t, e.repoPath, "Delete Still")
	tk, err := fs.Create(board.Ticket{Title: "Bad shots", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	shot := filepath.Join(b.WorktreeRoot, "bad-shots", "blurry.png")
	writePNG(t, shot)
	base := fmt.Sprintf("/api/boards/%d/files/%s/", b.ID, tk.Slug)
	got := decodeJSON[map[string]any](t, e.post(base+"attach", map[string]string{"path": shot, "caption": "blurry"}))
	atts, _ := got["attachments"].([]any)
	first, ok := firstAttachment(atts)
	kept, _ := first["path"].(string)
	if !ok || !strings.HasPrefix(kept, storeDir(e, b, tk.Slug)) {
		t.Fatalf("path = %q, want a store copy", kept)
	}

	assertStatus(t, e.delete(base+"attachments/x"), http.StatusBadRequest)
	assertStatus(t, e.delete(base+"attachments/-1"), http.StatusBadRequest)
	assertStatus(t, e.delete(base+"attachments/1"), http.StatusNotFound)
	assertStatus(t, e.delete(fmt.Sprintf("/api/boards/%d/files/nope/attachments/0", b.ID)), http.StatusNotFound)
	assertStatus(t, e.delete(base+"attachments/0?as=director"), http.StatusOK)

	tkt, err := fs.Get(tk.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if len(tkt.Attachments) != 0 {
		t.Fatalf("attachments = %+v, want none", tkt.Attachments)
	}
	last := tkt.History[len(tkt.History)-1]
	if last.Kind != board.EventDetached || last.From != kept || last.Actor != "director" {
		t.Fatalf("last history event = %+v, want director detaching %s", last, kept)
	}
	if _, err := os.Stat(kept); !os.IsNotExist(err) {
		t.Fatalf("stored copy should be deleted (err=%v)", err)
	}
	if _, err := os.Stat(storeDir(e, b, tk.Slug)); !os.IsNotExist(err) {
		t.Fatalf("emptied ticket store dir should be removed (err=%v)", err)
	}
	if _, err := os.Stat(shot); err != nil {
		t.Fatalf("the original source must be left alone: %v", err)
	}
	if p := decodeJSON[[]map[string]any](t, e.get(fmt.Sprintf("/api/boards/%d/progress", b.ID))); len(p) != 0 {
		t.Fatalf("progress = %v, want the deleted still gone", p)
	}
}

func TestDeleteAttachmentLeavesFilesOutsideTheBoardStore(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)
	b := e.seedBoard("Delete Guard")
	fs := filesBoard(t, e.repoPath, "Delete Guard")
	tk, err := fs.Create(board.Ticket{Title: "Guarded", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(e.cfg.DataDir, "attachments")
	repoFile := filepath.Join(e.repoPath, "keep.png")
	otherBoard := filepath.Join(store, "999", "x", "other.png")
	escape := filepath.Join(store, strconv.FormatInt(b.ID, 10), "..", "999", "x", "other.png")
	shared := filepath.Join(storeDir(e, b, tk.Slug), "abc-shared.png")
	for _, p := range []string{repoFile, otherBoard, shared} {
		writePNG(t, p)
	}
	// A symlink in the board's store dir that points out of it.
	link := filepath.Join(storeDir(e, b, tk.Slug), "link.png")
	if err := os.Symlink(repoFile, link); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Update(tk.Slug, "worker", func(tk *board.Ticket) error {
		for _, p := range []string{repoFile, otherBoard, escape, link, shared, shared} {
			tk.Attachments = append(tk.Attachments, board.Attachment{Path: p, Caption: "shot"})
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("/api/boards/%d/files/%s/attachments/0", b.ID, tk.Slug)
	// Each delete removes the first entry; only the last, unshared, copy goes.
	for range 5 {
		assertStatus(t, e.delete(base), http.StatusOK)
	}
	for _, p := range []string{repoFile, otherBoard, link, shared} {
		if _, err := os.Lstat(p); err != nil {
			t.Fatalf("%s must be left alone: %v", p, err)
		}
	}
	assertStatus(t, e.delete(base), http.StatusOK)
	if _, err := os.Stat(shared); !os.IsNotExist(err) {
		t.Fatalf("last use of the shared copy should delete it (err=%v)", err)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("the symlink's dir holds it, so it must survive: %v", err)
	}
}

func TestProgressSkipsStillsWhoseFileIsGone(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Progress Missing")
	fs := filesBoard(t, e.repoPath, "Progress Missing")
	tk, err := fs.Create(board.Ticket{Title: "Shots", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	alive := filepath.Join(dir, "alive.png")
	dead := filepath.Join(dir, "dead.png")
	writePNG(t, alive)
	for _, p := range []string{dead, alive} {
		if _, err := fs.Attach(tk.Slug, board.Attachment{Path: p, Caption: "coast", Group: filepath.Base(p)}, "worker"); err != nil {
			t.Fatal(err)
		}
	}
	got := decodeJSON[[]map[string]any](t, e.get(fmt.Sprintf("/api/boards/%d/progress", b.ID)))
	if len(got) != 1 || got[0]["group"] != "alive.png" || got[0]["index"] != float64(1) {
		t.Fatalf("progress = %v, want only alive.png at its own index 1", got)
	}
	// The ticket itself still lists both, so a detail view can say "file missing".
	ticket := decodeJSON[map[string]any](t, e.get(fmt.Sprintf("/api/boards/%d/files/%s", b.ID, tk.Slug)))
	if atts, _ := ticket["attachments"].([]any); len(atts) != 2 {
		t.Fatalf("ticket attachments = %v, want both", ticket["attachments"])
	}
	statuses, _ := ticket["attachment_status"].([]any)
	if len(statuses) != 2 {
		t.Fatalf("attachment_status = %v, want 2 entries", ticket["attachment_status"])
	}
	deadStatus, _ := statuses[0].(map[string]any)
	aliveStatus, _ := statuses[1].(map[string]any)
	if deadStatus["exists"] != false {
		t.Fatalf("dead attachment status = %v, want exists=false", deadStatus)
	}
	if aliveStatus["exists"] != true || aliveStatus["size"] != float64(len(pngBytes)) {
		t.Fatalf("alive attachment status = %v, want exists=true size=%d", aliveStatus, len(pngBytes))
	}
}

func TestAttachReceiptStatusAndSessionOwnership(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)
	b := e.seedBoard("Receipt")
	fs := filesBoard(t, e.repoPath, "Receipt")
	tk1, err := fs.Create(board.Ticket{Title: "Owner ticket", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	tk2, err := fs.Create(board.Ticket{Title: "Other ticket", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	dbTk1 := e.seedTicket(b, "Owner ticket")
	dbTk2 := e.seedTicket(b, "Other ticket")
	sess1 := e.seedSession(dbTk1)
	_ = dbTk2

	shot := filepath.Join(b.WorktreeRoot, tk1.Slug, "proof.png")
	writePNG(t, shot)
	base1 := fmt.Sprintf("/api/boards/%d/files/%s/", b.ID, tk1.Slug)
	base2 := fmt.Sprintf("/api/boards/%d/files/%s/", b.ID, tk2.Slug)

	// Path attach returns a response-only receipt with the stored size.
	pathResp := decodeJSON[map[string]any](t, e.post(base1+"attach", map[string]string{"path": shot, "caption": "proof"}))
	receipt, _ := pathResp["attached"].(map[string]any)
	if receipt["index"] != float64(0) || receipt["size"] != float64(len(pngBytes)) {
		t.Fatalf("attached receipt = %v, want index=0 size=%d", receipt, len(pngBytes))
	}
	keptPath, _ := receipt["path"].(string)
	if !strings.HasPrefix(keptPath, storeDir(e, b, tk1.Slug)+string(filepath.Separator)) {
		t.Fatalf("receipt path = %q, want copy under %s", keptPath, storeDir(e, b, tk1.Slug))
	}

	uploadAs := func(base, sid, name string, body []byte) *http.Response {
		req, err := http.NewRequest(http.MethodPost, e.srv.URL+base+"attach/upload?name="+url.QueryEscape(name)+"&as=worker", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "image/png")
		if sid != "" {
			req.Header.Set(api.SessionIDHeader, sid)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// Worker session cannot upload to another ticket.
	assertStatus(t, uploadAs(base2, strconv.FormatInt(sess1.ID, 10), "stolen.png", pngBytes), http.StatusForbidden)
	assertStatus(t, uploadAs(base1, "999999", "bogus.png", pngBytes), http.StatusForbidden)

	// Owning worker session upload succeeds and reports exact stored size.
	upBody := append(append([]byte(nil), pngBytes...), []byte("extra-bytes")...)
	upResp := uploadAs(base1, strconv.FormatInt(sess1.ID, 10), "uploaded.png", upBody)
	assertStatus(t, upResp, http.StatusOK)
	upGot := decodeJSON[map[string]any](t, upResp)
	upReceipt, _ := upGot["attached"].(map[string]any)
	if upReceipt["index"] != float64(1) || upReceipt["size"] != float64(len(upBody)) {
		t.Fatalf("upload receipt = %v, want index=1 size=%d", upReceipt, len(upBody))
	}
	upStatuses, _ := upGot["attachment_status"].([]any)
	if len(upStatuses) != 2 {
		t.Fatalf("attachment_status = %v, want 2 entries", upGot["attachment_status"])
	}
	if s1, _ := upStatuses[1].(map[string]any); s1["exists"] != true || s1["size"] != float64(len(upBody)) {
		t.Fatalf("attachment_status[1] = %v, want exists=true size=%d", s1, len(upBody))
	}

	// Response-only fields must never be persisted to .board/tickets/<slug>.json.
	rawFile, err := os.ReadFile(filepath.Join(e.repoPath, board.Dir, "tickets", tk1.Slug+".json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{`"attached"`, `"attachment_status"`} {
		if strings.Contains(string(rawFile), forbidden) {
			t.Fatalf("ticket file contains response-only key %s: %s", forbidden, rawFile)
		}
	}
}

func TestLandDoneKeepsAttachmentsFromTheWorktree(t *testing.T) {
	f := newLandFixture(t, "Keep Stills")
	commitFile(t, f.wt(), "feature.txt", "feature\n", "feat(kanban): keep stills")
	fs := filesBoard(t, f.repo(), "Keep Stills")
	tk, err := fs.Create(board.Ticket{Title: "Keep stills", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	// Attached the old way: straight at the worktree, untracked but ignored so
	// cleanup can still remove the worktree and rescue the attachment.
	exclude := filepath.Join(f.repo(), ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exclude, []byte(".shots/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	shot := filepath.Join(f.wt(), ".shots", "after.png")
	writePNG(t, shot)
	if _, err := fs.Attach(tk.Slug, board.Attachment{Path: shot, Caption: "after"}, "worker"); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.AddNote(tk.Slug, board.Note{Author: "director", Text: "this corner", On: shot}); err != nil {
		t.Fatal(err)
	}

	resp := f.postLand(t, map[string]any{"move_to_done": true}, map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusOK)
	if res := decodeJSON[client.LandResult](t, resp); res.RemovedWorktree != f.wt() {
		t.Fatalf("removed_worktree = %q, want %q (warnings=%v)", res.RemovedWorktree, f.wt(), res.Warnings)
	}

	got, err := fs.Get(tk.Slug)
	if err != nil {
		t.Fatal(err)
	}
	a := got.Attachments[0]
	if !strings.HasPrefix(a.Path, storeDir(f.e, f.board, tk.Slug)) || a.Source != shot {
		t.Fatalf("attachment = %+v, want a copy in the store with source %s", a, shot)
	}
	if b, err := os.ReadFile(a.Path); err != nil || len(b) != len(pngBytes) {
		t.Fatalf("kept copy unreadable: %v", err)
	}
	if got.Notes[0].On != a.Path {
		t.Fatalf("pinned note on %q, want it moved to %q", got.Notes[0].On, a.Path)
	}
	last := got.History[len(got.History)-1]
	if last.Kind != board.EventRepointed || last.From != shot || last.To != a.Path {
		t.Fatalf("last history event = %+v, want the repoint", last)
	}
}

func TestWorktreePruneKeepsAttachments(t *testing.T) {
	p := newPruneFixture(t, "Orphan Stills", true, true)
	fs := filesBoard(t, p.e.repoPath, "Orphan Stills")
	tk, err := fs.Create(board.Ticket{Title: "Orphan stills", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	exclude := filepath.Join(p.e.repoPath, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exclude, []byte("shot.png\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	shot := filepath.Join(p.wt, "shot.png")
	writePNG(t, shot)
	if _, err := fs.Attach(tk.Slug, board.Attachment{Path: shot, Caption: "orphan"}, "worker"); err != nil {
		t.Fatal(err)
	}
	res := p.postPrune(t, false)
	if e := findPruneEntry(res, p.wt); e == nil || !e.Removed {
		t.Fatalf("prune entries = %+v, want %s removed", res.Entries, p.wt)
	}
	got, err := fs.Get(tk.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if a := got.Attachments[0]; !strings.HasPrefix(a.Path, storeDir(p.e, p.board, tk.Slug)) {
		t.Fatalf("attachment = %+v, want it kept in the store", a)
	}
	if _, err := os.Stat(got.Attachments[0].Path); err != nil {
		t.Fatal(err)
	}
}

func TestDeletingTicketKeepsAttachmentsFromItsWorktree(t *testing.T) {
	f := newLandFixture(t, "Delete Stills")
	fs := filesBoard(t, f.repo(), "Delete Stills")
	tk, err := fs.Create(board.Ticket{Title: "Other ticket", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	shot := filepath.Join(f.wt(), "shot.png")
	writePNG(t, shot)
	if _, err := fs.Attach(tk.Slug, board.Attachment{Path: shot, Caption: "deleted"}, "worker"); err != nil {
		t.Fatal(err)
	}
	for _, req := range []struct{ method, path string }{
		{http.MethodPost, fmt.Sprintf("/api/tickets/%d/archive", f.tk.ID)},
		{http.MethodDelete, fmt.Sprintf("/api/tickets/%d", f.tk.ID)},
	} {
		resp := f.e.send(req.method, req.path, nil)
		if resp.StatusCode >= 300 {
			t.Fatalf("%s %s: %s %s", req.method, req.path, resp.Status, readBody(t, resp))
		}
	}
	if _, err := os.Stat(f.wt()); !os.IsNotExist(err) {
		t.Fatalf("worktree should be gone after delete (err=%v)", err)
	}
	got, err := fs.Get(tk.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if a := got.Attachments[0]; !strings.HasPrefix(a.Path, storeDir(f.e, f.board, tk.Slug)) || a.Source != shot {
		t.Fatalf("attachment = %+v, want it kept in the store", a)
	}
}

func firstAttachment(atts []any) (map[string]any, bool) {
	if len(atts) == 0 {
		return nil, false
	}
	m, ok := atts[0].(map[string]any)
	return m, ok
}

func TestVideoClipAttachServeRangeAndLimit(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)
	b := e.seedBoard("Clips")
	fs := filesBoard(t, e.repoPath, "Clips")
	tk, err := fs.Create(board.Ticket{Title: "Demo clip", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}

	mp4Bytes := append([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'}, bytes.Repeat([]byte("V"), 200)...)
	webmBytes := append([]byte{0x1a, 0x45, 0xdf, 0xa3}, bytes.Repeat([]byte("W"), 150)...)

	mp4Path := filepath.Join(b.WorktreeRoot, "demo-clip", "demo.mp4")
	if err := os.MkdirAll(filepath.Dir(mp4Path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mp4Path, mp4Bytes, 0o644); err != nil {
		t.Fatal(err)
	}

	base := fmt.Sprintf("/api/boards/%d/files/%s/", b.ID, tk.Slug)

	// Path attach copies mp4 into the durable store.
	resp := e.post(base+"attach", map[string]string{
		"path": mp4Path, "caption": "demo run", "group": "v1", "as": "worker",
	})
	assertStatus(t, resp, http.StatusOK)
	got := decodeJSON[map[string]any](t, resp)
	atts, _ := got["attachments"].([]any)
	first, ok := firstAttachment(atts)
	keptMP4, _ := first["path"].(string)
	if !ok || !strings.HasPrefix(keptMP4, storeDir(e, b, tk.Slug)+string(filepath.Separator)) || first["source"] != mp4Path {
		t.Fatalf("mp4 attachment = %+v, want stored copy under %s", first, storeDir(e, b, tk.Slug))
	}

	// Refused path outside allowed folders returns 403.
	outsideMP4 := filepath.Join(t.TempDir(), "outside.mp4")
	if err := os.WriteFile(outsideMP4, mp4Bytes, 0o644); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, e.post(base+"attach", map[string]string{"path": outsideMP4}), http.StatusForbidden)

	// Upload route accepts video/webm and video/mp4.
	upload := func(name, contentType string, body []byte) *http.Response {
		req, err := http.NewRequest(http.MethodPost, e.srv.URL+base+"attach/upload?name="+url.QueryEscape(name)+"&caption="+url.QueryEscape("webm clip")+"&as=worker", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", contentType)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	assertStatus(t, upload("clip.webm", "video/webm", webmBytes), http.StatusOK)
	assertStatus(t, upload("clip.mov", "video/quicktime", mp4Bytes), http.StatusUnsupportedMediaType)

	// Oversized clip returns 413 with a clear error message for both path attach and upload.
	bigMP4 := filepath.Join(b.WorktreeRoot, "demo-clip", "too-big.mp4")
	f, err := os.Create(bigMP4)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(attachstore.MaxBytes + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	bigResp := e.post(base+"attach", map[string]string{"path": bigMP4})
	assertStatus(t, bigResp, http.StatusRequestEntityTooLarge)
	if msg := string(readBody(t, bigResp)); !strings.Contains(msg, "25 MiB") {
		t.Fatalf("413 body = %q, want clear size limit message mentioning 25 MiB", msg)
	}
	bigUpResp := upload("too-big.mp4", "video/mp4", make([]byte, attachstore.MaxBytes+1))
	assertStatus(t, bigUpResp, http.StatusRequestEntityTooLarge)
	if msg := string(readBody(t, bigUpResp)); !strings.Contains(msg, "25 MiB") {
		t.Fatalf("upload 413 body = %q, want clear size limit message mentioning 25 MiB", msg)
	}

	// Progress lists both clips with media="video", content hash, and no image dimensions.
	progress := decodeJSON[[]api.ProgressStill](t, e.get(fmt.Sprintf("/api/boards/%d/progress", b.ID)))
	if len(progress) != 2 {
		t.Fatalf("progress len = %d, want 2: %+v", len(progress), progress)
	}
	for _, item := range progress {
		if item.Media != "video" || len(item.Hash) != 12 || item.Width != 0 || item.Height != 0 {
			t.Fatalf("unexpected video progress item: %+v", item)
		}
	}

	// Range request on mp4 (with ?w=320 to prove videos skip thumbnail decoding).
	req, err := http.NewRequest(http.MethodGet, e.srv.URL+base+"attachments/0?w=320&v="+progress[0].Hash, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=0-15")
	rangeResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, rangeResp, http.StatusPartialContent)
	if ct := rangeResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "video/mp4") {
		t.Errorf("mp4 Content-Type = %q, want video/mp4", ct)
	}
	if ar := rangeResp.Header.Get("Accept-Ranges"); ar != "bytes" {
		t.Errorf("Accept-Ranges = %q, want bytes", ar)
	}
	wantCR := fmt.Sprintf("bytes 0-15/%d", len(mp4Bytes))
	if cr := rangeResp.Header.Get("Content-Range"); cr != wantCR {
		t.Errorf("Content-Range = %q, want %q", cr, wantCR)
	}
	if cc := rangeResp.Header.Get("Cache-Control"); cc != "private, max-age=31536000, immutable" {
		t.Errorf("Cache-Control = %q, want immutable", cc)
	}
	gotSlice := readBody(t, rangeResp)
	if !bytes.Equal(gotSlice, mp4Bytes[:16]) {
		t.Errorf("range body = %x, want %x", gotSlice, mp4Bytes[:16])
	}

	// WebM full serve sets video/webm.
	webmResp := e.get(base + "attachments/1?w=320")
	assertStatus(t, webmResp, http.StatusOK)
	if ct := webmResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "video/webm") {
		t.Errorf("webm Content-Type = %q, want video/webm", ct)
	}
	if got := readBody(t, webmResp); !bytes.Equal(got, webmBytes) {
		t.Errorf("webm body mismatch")
	}

	// Out-of-range request returns 416.
	oobReq, err := http.NewRequest(http.MethodGet, e.srv.URL+base+"attachments/0", nil)
	if err != nil {
		t.Fatal(err)
	}
	oobReq.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", len(mp4Bytes)+10, len(mp4Bytes)+20))
	oobResp, err := http.DefaultClient.Do(oobReq)
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, oobResp, http.StatusRequestedRangeNotSatisfiable)
	_ = oobResp.Body.Close()

	// No thumbnail files were created for the video clips.
	if entries, err := os.ReadDir(filepath.Join(e.cfg.DataDir, "thumbs")); err == nil && len(entries) != 0 {
		t.Fatalf("thumbs dir should be empty after serving videos, got %v", entries)
	}
}
