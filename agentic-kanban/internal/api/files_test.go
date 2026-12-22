package api_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

func TestInboxAnswerAndNote(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Files")
	fs, err := board.Init(e.repoPath, board.Board{Name: "Files", Columns: []string{"Doing"}})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := fs.Create(board.Ticket{Title: "Pick a greeting", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Ask(tk.Slug, "What should it print?", []string{"Hello, world!", "Hi"}, "director"); err != nil {
		t.Fatal(err)
	}

	inbox := decodeJSON[[]map[string]any](t, e.get(fmt.Sprintf("/api/boards/%d/inbox", b.ID)))
	if opts, _ := inbox[0]["options"].([]any); len(inbox) != 1 || inbox[0]["slug"] != tk.Slug || len(opts) != 2 {
		t.Fatalf("inbox = %v, want the one question with its two options", inbox)
	}

	path := fmt.Sprintf("/api/boards/%d/files/%s/", b.ID, tk.Slug)
	assertStatus(t, e.post(path+"answer", map[string]string{"text": " "}), http.StatusBadRequest)
	assertStatus(t, e.post(fmt.Sprintf("/api/boards/%d/files/nope/answer", b.ID), map[string]string{"text": "x"}), http.StatusNotFound)
	assertStatus(t, e.post(path+"answer", map[string]string{"text": "Hello, world!"}), http.StatusOK)
	assertStatus(t, e.post(path+"note", map[string]string{"text": "scaffolded", "as": "worker"}), http.StatusOK)

	if inbox := decodeJSON[[]map[string]any](t, e.get(fmt.Sprintf("/api/boards/%d/inbox", b.ID))); len(inbox) != 0 {
		t.Fatalf("inbox after answering = %v, want empty", inbox)
	}
	got, err := fs.Get(tk.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if got.NeedsUser.Answer != "Hello, world!" {
		t.Errorf("answer = %q", got.NeedsUser.Answer)
	}
	if len(got.Notes) != 1 || got.Notes[0].Author != "worker" || got.Notes[0].Text != "scaffolded" {
		t.Errorf("notes = %+v, want one from worker", got.Notes)
	}
}

func TestFileTicketResponseIDIsNotPersisted(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("File IDs")
	fs, err := board.Init(e.repoPath, board.Board{Name: "File IDs", Columns: []string{"Doing"}})
	if err != nil {
		t.Fatal(err)
	}
	ft, err := fs.Create(board.Ticket{Title: "Match me", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	cols, err := e.store.ListColumns(t.Context(), b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("columns = %+v, %v", cols, err)
	}
	dt := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: ft.Title, Slug: ft.Slug}
	if err := e.store.CreateTicket(t.Context(), dt); err != nil {
		t.Fatal(err)
	}

	base := fmt.Sprintf("/api/boards/%d/files/%s", b.ID, ft.Slug)
	got := decodeJSON[map[string]any](t, e.get(base))
	if got["id"] != float64(dt.ID) {
		t.Fatalf("GET file ticket id = %v, want %d", got["id"], dt.ID)
	}
	noted := decodeJSON[map[string]any](t, e.post(base+"/note", map[string]string{"text": "read me", "as": "worker"}))
	if noted["id"] != float64(dt.ID) {
		t.Fatalf("POST note id = %v, want %d", noted["id"], dt.ID)
	}

	data, err := os.ReadFile(filepath.Join(e.repoPath, board.Dir, "tickets", ft.Slug+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var onDisk map[string]any
	if err := json.Unmarshal(data, &onDisk); err != nil {
		t.Fatal(err)
	}
	if id, ok := onDisk["id"]; ok {
		t.Fatalf("ticket file persisted id %v; id must be response-only", id)
	}
}

func TestInboxBoardWithoutFiles(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("NoFiles")
	// A repo board whose .board/ is missing gets its mirror restored from the
	// database, so it has an empty inbox rather than a 404.
	resp := e.get(fmt.Sprintf("/api/boards/%d/inbox", b.ID))
	assertStatus(t, resp, http.StatusOK)
	if got := decodeJSON[[]map[string]any](t, resp); len(got) != 0 {
		t.Fatalf("inbox = %v, want []", got)
	}
}

// A board whose repo/project directory is not on this machine still answers
// file routes with 404; restoring a missing mirror must not create the tree.
func TestFileRoutesDoNotCreateMissingRoot(t *testing.T) {
	e := newEnv(t)
	root := filepath.Join(t.TempDir(), "absent", "project")
	b := &db.Board{Name: "Absent", Slug: "absent", RepoPath: root, BaseBranch: "main"}
	if err := e.store.CreateBoard(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, e.get(fmt.Sprintf("/api/boards/%d/files", b.ID)), http.StatusNotFound)
	assertStatus(t, e.get(fmt.Sprintf("/api/boards/%d/research", b.ID)), http.StatusNotFound)
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file route created missing root %s: %v", root, err)
	}
}

func TestGetFileTicketAttachmentsAndPinnedNotes(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Stills")
	fs, err := board.Init(e.repoPath, board.Board{Name: "Stills", Columns: []string{"Doing"}})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := fs.Create(board.Ticket{Title: "Coast sunset", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	// Minimal 1x1 PNG header bytes (enough for ServeContent).
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	imgPath := filepath.Join(dir, "coast.png")
	if err := os.WriteFile(imgPath, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	txtPath := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(txtPath, []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirAsPng := filepath.Join(dir, "fake.png")
	if err := os.Mkdir(dirAsPng, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := fs.Attach(tk.Slug, board.Attachment{Path: imgPath, Kind: "still", Caption: "coast", Group: "v1"}, "worker"); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Attach(tk.Slug, board.Attachment{Path: txtPath, Kind: "log"}, "worker"); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Attach(tk.Slug, board.Attachment{Path: dirAsPng, Kind: "still"}, "worker"); err != nil {
		t.Fatal(err)
	}

	// GET file ticket.
	base := fmt.Sprintf("/api/boards/%d/files/%s", b.ID, tk.Slug)
	assertStatus(t, e.get(fmt.Sprintf("/api/boards/%d/files/missing", b.ID)), http.StatusNotFound)
	ft := decodeJSON[map[string]any](t, e.get(base))
	if ft["slug"] != tk.Slug {
		t.Fatalf("slug = %v, want %q", ft["slug"], tk.Slug)
	}
	if atts, _ := ft["attachments"].([]any); len(atts) != 3 {
		t.Fatalf("attachments = %v, want 3", ft["attachments"])
	}
	if hist, _ := ft["history"].([]any); len(hist) == 0 {
		t.Fatalf("history = %v, want non-empty", ft["history"])
	}

	// GET attachment 0 (PNG) succeeds with Cache-Control and exact bytes.
	resp := e.get(base + "/attachments/0")
	assertStatus(t, resp, http.StatusOK)
	if cc := resp.Header.Get("Cache-Control"); cc == "" {
		t.Errorf("Cache-Control header missing")
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body, pngBytes) {
		t.Errorf("attachment body = %x, want %x", body, pngBytes)
	}

	// Non-image extension -> 403.
	assertStatus(t, e.get(base+"/attachments/1"), http.StatusForbidden)
	// Directory named .png -> 403.
	assertStatus(t, e.get(base+"/attachments/2"), http.StatusForbidden)
	// Out of range / invalid index -> 404.
	assertStatus(t, e.get(base+"/attachments/3"), http.StatusNotFound)
	assertStatus(t, e.get(base+"/attachments/-1"), http.StatusNotFound)
	assertStatus(t, e.get(base+"/attachments/abc"), http.StatusNotFound)

	// Pinned notes validation.
	assertStatus(t, e.post(base+"/note", map[string]any{
		"text": "bad path", "on": "/not/attached.png", "x": 0.5, "y": 0.5,
	}), http.StatusBadRequest)
	assertStatus(t, e.post(base+"/note", map[string]any{
		"text": "out of range", "on": imgPath, "x": 1.2, "y": 0.5,
	}), http.StatusBadRequest)
	assertStatus(t, e.post(base+"/note", map[string]any{
		"text": "only x", "on": imgPath, "x": 0.5,
	}), http.StatusBadRequest)
	assertStatus(t, e.post(base+"/note", map[string]any{
		"text": "missing on", "x": 0.5, "y": 0.5,
	}), http.StatusBadRequest)

	// Valid pinned note succeeds.
	assertStatus(t, e.post(base+"/note", map[string]any{
		"text": "too bright here", "on": imgPath, "x": 0.25, "y": 0.75,
	}), http.StatusOK)

	got, err := fs.Get(tk.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Notes) != 1 || got.Notes[0].On != imgPath || got.Notes[0].X == nil || *got.Notes[0].X != 0.25 || *got.Notes[0].Y != 0.75 {
		t.Fatalf("pinned note = %+v", got.Notes)
	}
}

func TestBoardProgress(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Progress")
	fs, err := board.Init(e.repoPath, board.Board{Name: "Progress", Columns: []string{"Doing"}})
	if err != nil {
		t.Fatal(err)
	}
	t1, err := fs.Create(board.Ticket{Title: "Early pass", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	t2, err := fs.Create(board.Ticket{Title: "Later pass", Column: "Doing"}, "director")
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	p1 := filepath.Join(dir, "a.png")
	p2 := filepath.Join(dir, "b.png")
	p3 := filepath.Join(dir, "c.png")
	pTxt := filepath.Join(dir, "d.txt")
	for _, p := range []string{p1, p2, p3, pTxt} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fs.Attach(t1.Slug, board.Attachment{Path: p1, Kind: "still", Caption: "coast descent", Group: "v1"}, "worker"); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Attach(t1.Slug, board.Attachment{Path: pTxt, Kind: "log", Caption: "coast descent", Group: "v1"}, "worker"); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Update(t1.Slug, "director", func(t *board.Ticket) error {
		t.Archived = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Attach(t2.Slug, board.Attachment{Path: p2, Kind: "still", Caption: "other shot", Group: "v2"}, "worker"); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Attach(t2.Slug, board.Attachment{Path: p3, Kind: "still", Caption: "Coast Descent", Group: "v2"}, "worker"); err != nil {
		t.Fatal(err)
	}

	all := decodeJSON[[]map[string]any](t, e.get(fmt.Sprintf("/api/boards/%d/progress", b.ID)))
	if len(all) != 3 {
		t.Fatalf("all progress = %v, want 3 image stills (ignoring txt, including archived)", all)
	}

	filtered := decodeJSON[[]map[string]any](t, e.get(fmt.Sprintf("/api/boards/%d/progress?caption=coast+descent", b.ID)))
	if len(filtered) != 2 {
		t.Fatalf("filtered progress = %v, want 2", filtered)
	}
	if filtered[0]["group"] != "v1" || filtered[1]["group"] != "v2" {
		t.Errorf("order = [%v, %v], want [v1, v2]", filtered[0]["group"], filtered[1]["group"])
	}
}

func TestCreateMoveAndAskFileTickets(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Files")
	fs, err := board.Init(e.repoPath, board.Board{Name: "Files", Columns: []string{"Backlog", "Doing"}})
	if err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("/api/boards/%d/files", b.ID)
	assertStatus(t, e.post(base, map[string]string{"title": " "}), http.StatusBadRequest)
	assertStatus(t, e.post(base, map[string]string{"title": "x", "column": "Nowhere"}), http.StatusBadRequest)
	created := decodeJSON[map[string]any](t, e.post(base, map[string]any{"title": "Coast road", "lane": "", "as": "director"}))
	if created["slug"] != "coast-road" || created["column"] != "Backlog" {
		t.Fatalf("created = %v, want coast-road in Backlog", created)
	}

	assertStatus(t, e.post(base+"/coast-road/move", map[string]string{}), http.StatusBadRequest)
	assertStatus(t, e.post(base+"/nope/move", map[string]string{"column": "Doing"}), http.StatusNotFound)
	assertStatus(t, e.post(base+"/coast-road/move", map[string]string{"column": "Doing", "as": "director"}), http.StatusOK)
	assertStatus(t, e.post(base+"/coast-road/ask", map[string]any{"text": ""}), http.StatusBadRequest)
	assertStatus(t, e.post(base+"/coast-road/ask", map[string]any{"text": "Cliff or beach?", "options": []string{"cliff", "beach"}, "as": "director"}), http.StatusOK)

	got, err := fs.Get("coast-road")
	if err != nil {
		t.Fatal(err)
	}
	if got.Column != "Doing" || got.NeedsUser == nil || len(got.NeedsUser.Options) != 2 {
		t.Fatalf("ticket = %+v, want in Doing with a two-option question", got)
	}
	if len(got.History) == 0 || got.History[0].Actor != "director" {
		t.Fatalf("history = %+v, want the director's edits", got.History)
	}
}

func TestEditFileTicket(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Files")
	fs, err := board.Init(e.repoPath, board.Board{Name: "Files", Columns: []string{"Backlog"}, Lanes: []string{"Core", "UI"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Create(board.Ticket{Title: "Coast road", Body: "old body", Lane: "Core"}, "director"); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/boards/%d/files/coast-road/edit", b.ID)
	missing := fmt.Sprintf("/api/boards/%d/files/missing/edit", b.ID)

	// Worker session header, worker actor header, and worker body actor are all refused.
	assertStatus(t, e.sendAs(http.MethodPost, path, map[string]string{"title": "Spoof", "as": "director"}, map[string]string{api.SessionIDHeader: "42"}), http.StatusForbidden)
	assertStatus(t, e.sendAs(http.MethodPost, path, map[string]string{"title": "Spoof", "as": "director"}, map[string]string{api.ActorHeader: "worker"}), http.StatusForbidden)
	assertStatus(t, e.post(path, map[string]string{"title": "Spoof", "as": "worker"}), http.StatusForbidden)

	// Validation and not found.
	assertStatus(t, e.post(path, map[string]string{"as": "director"}), http.StatusBadRequest)
	assertStatus(t, e.post(path, map[string]string{"title": " ", "as": "director"}), http.StatusBadRequest)
	assertStatus(t, e.post(missing, map[string]string{"title": "Nope", "as": "director"}), http.StatusNotFound)

	// Valid partial update keeps untouched fields and records history.
	body := ""
	assertStatus(t, e.post(path, map[string]any{"title": "Cliff road", "body": body, "lane": "UI", "difficulty": "M", "as": "director"}), http.StatusOK)
	got, err := fs.Get("coast-road")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Cliff road" || got.Body != "" || got.Lane != "UI" || got.Difficulty != "M" {
		t.Fatalf("edited ticket = %+v", got)
	}
}
