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

func TestAttachAllowsCallingSessionScratchFolder(t *testing.T) {
	redirectUserConfig(t)
	e := newEnv(t)
	b := e.seedBoard("Scratch")
	fs := filesBoard(t, e.repoPath, "Scratch")
	tk, err := fs.Create(board.Ticket{Title: "Scratch shot", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	dbTk := e.seedTicket(b, "Scratch shot")
	sess1 := e.seedSession(dbTk)
	dbTk2 := e.seedTicket(b, "Other shot")
	sess2 := e.seedSession(dbTk2)

	otherBoard := e.seedBoard("Other Board")
	otherBoardTk := e.seedTicket(otherBoard, "Elsewhere")
	otherBoardSess := e.seedSession(otherBoardTk)

	scratch1 := attachstore.SessionScratchDir(e.cfg.DataDir, sess1.ID)
	scratch2 := attachstore.SessionScratchDir(e.cfg.DataDir, sess2.ID)
	otherBoardScratch := attachstore.SessionScratchDir(e.cfg.DataDir, otherBoardSess.ID)
	shot := filepath.Join(scratch1, "ui.png")
	writePNG(t, shot)
	otherShot := filepath.Join(scratch2, "other.png")
	writePNG(t, otherShot)
	otherBoardShot := filepath.Join(otherBoardScratch, "wrong-board.png")
	writePNG(t, otherBoardShot)

	outside := filepath.Join(t.TempDir(), "outside.png")
	writePNG(t, outside)
	secret := filepath.Join(t.TempDir(), ".ssh", "id_rsa.png")
	writePNG(t, secret)
	inScratchSecret := filepath.Join(scratch1, ".ssh", "id_rsa.png")
	writePNG(t, inScratchSecret)

	// Symlinks inside scratch1: one stays inside (allowed), three escape (refused).
	internalLink := filepath.Join(scratch1, "sub", "alias.png")
	if err := os.MkdirAll(filepath.Dir(internalLink), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "ui.png"), internalLink); err != nil {
		t.Fatal(err)
	}
	escapeLink := filepath.Join(scratch1, "escape.png")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Fatal(err)
	}
	escapeSecretLink := filepath.Join(scratch1, "leak.png")
	if err := os.Symlink(secret, escapeSecretLink); err != nil {
		t.Fatal(err)
	}
	escapeOtherSessionLink := filepath.Join(scratch1, "peer.png")
	if err := os.Symlink(otherShot, escapeOtherSessionLink); err != nil {
		t.Fatal(err)
	}
	danglingEscapeLink := filepath.Join(scratch1, "dangling.png")
	if err := os.Symlink(filepath.Join(t.TempDir(), "missing.png"), danglingEscapeLink); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(scratch1, "dirlink")
	if err := os.Symlink(filepath.Dir(outside), linkDir); err != nil {
		t.Fatal(err)
	}

	// Non-regular entries inside scratch1.
	subDir := filepath.Join(scratch1, "folder.png")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fifoPath := filepath.Join(scratch1, "pipe.png")
	if err := syscall.Mkfifo(fifoPath, 0o644); err != nil {
		t.Fatal(err)
	}

	base := fmt.Sprintf("/api/boards/%d/files/%s/attach", b.ID, tk.Slug)
	h1 := map[string]string{api.SessionIDHeader: strconv.FormatInt(sess1.ID, 10)}

	// Regular file in the calling session's own scratch folder is accepted and copied.
	resp := e.sendAs(http.MethodPost, base, map[string]string{"path": shot, "caption": "scratch ui"}, h1)
	assertStatus(t, resp, http.StatusOK)
	got := decodeJSON[map[string]any](t, resp)
	atts, _ := got["attachments"].([]any)
	first, ok := firstAttachment(atts)
	kept, _ := first["path"].(string)
	if !ok || !strings.HasPrefix(kept, storeDir(e, b, tk.Slug)+string(filepath.Separator)) || first["source"] != shot {
		t.Fatalf("attachment = %+v, want stored copy from %s", first, shot)
	}

	// Internal symlink that stays inside scratch1 is accepted.
	assertStatus(t, e.sendAs(http.MethodPost, base, map[string]string{"path": internalLink}, h1), http.StatusOK)

	// Refused paths must return 403 and name the allowed folders (including scratch1, not scratch2).
	traversal := filepath.Join(scratch1, "..", "session-"+strconv.FormatInt(sess2.ID, 10), "other.png")
	for name, p := range map[string]string{
		"outside":            outside,
		"secret":             secret,
		"secret_in_scratch":  inScratchSecret,
		"other_session":      otherShot,
		"traversal_to_other": traversal,
		"escape_symlink":     escapeLink,
		"escape_secret":      escapeSecretLink,
		"escape_other":       escapeOtherSessionLink,
		"dangling_escape":    danglingEscapeLink,
		"dir_symlink_escape": filepath.Join(linkDir, "outside.png"),
	} {
		t.Run("refuse_"+name, func(t *testing.T) {
			resp := e.sendAs(http.MethodPost, base, map[string]string{"path": p}, h1)
			assertStatus(t, resp, http.StatusForbidden)
			body := string(readBody(t, resp))
			_, allowedPart, hasAllowed := strings.Cut(body, "allowed folders (")
			if !hasAllowed || !strings.Contains(allowedPart, e.repoPath) || !strings.Contains(allowedPart, scratch1) {
				t.Fatalf("403 body %q must name allowed folders %q and %q", body, e.repoPath, scratch1)
			}
			if strings.Contains(allowedPart, scratch2) {
				t.Fatalf("403 allowed folders %q must not name other session scratch %q", allowedPart, scratch2)
			}
		})
	}

	// A session from another board cannot use its scratch folder on this board.
	hOtherBoard := map[string]string{api.SessionIDHeader: strconv.FormatInt(otherBoardSess.ID, 10)}
	assertStatus(t, e.sendAs(http.MethodPost, base, map[string]string{"path": otherBoardShot}, hOtherBoard), http.StatusForbidden)

	// Missing or invalid session header must not grant access to scratch1.
	assertStatus(t, e.post(base, map[string]string{"path": shot}), http.StatusForbidden)
	assertStatus(t, e.sendAs(http.MethodPost, base, map[string]string{"path": shot}, map[string]string{api.SessionIDHeader: "not-a-number"}), http.StatusForbidden)

	// Non-regular entries (directory, FIFO) inside scratch1 are rejected with 400 (FIFO does not hang).
	assertStatus(t, e.sendAs(http.MethodPost, base, map[string]string{"path": subDir}, h1), http.StatusBadRequest)
	assertStatus(t, e.sendAs(http.MethodPost, base, map[string]string{"path": fifoPath}, h1), http.StatusBadRequest)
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
