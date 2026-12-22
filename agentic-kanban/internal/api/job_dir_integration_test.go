package api_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/jobs"
)

func TestSubmitJobDirValidation(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("JobDirs")
	tk := e.seedTicket(b, "Check dir")
	sess := e.seedSession(tk)

	// Workspace whose basename is "veloverse", matching friction #247.
	ws := filepath.Join(t.TempDir(), "veloverse")
	sub := filepath.Join(ws, "sub")
	file := filepath.Join(ws, "file.txt")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("not a dir\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	outsideMissing := filepath.Join(outside, "does-not-exist")
	escapeLink := filepath.Join(ws, "escape")
	if err := os.Symlink(outsideMissing, escapeLink); err != nil {
		t.Fatal(err)
	}
	escapeExistingLink := filepath.Join(ws, "escape-existing")
	if err := os.Symlink(outside, escapeExistingLink); err != nil {
		t.Fatal(err)
	}

	sess.WorktreePath = ws
	if err := e.store.UpsertSession(context.Background(), sess); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/start", sess.ID), nil), http.StatusOK)
	t.Cleanup(func() { e.post(fmt.Sprintf("/api/sessions/%d/stop", sess.ID), nil) })

	submit := func(dir string) *http.Response {
		body := map[string]any{
			"session_id": sess.ID,
			"command":    "true",
		}
		if dir != "" {
			body["dir"] = dir
		}
		return e.post("/api/jobs", body)
	}
	assertNoJobs := func(t *testing.T) {
		t.Helper()
		list := decodeJSON[[]jobs.Job](t, e.get(fmt.Sprintf("/api/jobs?board_id=%d", b.ID)))
		if len(list) != 0 {
			t.Fatalf("expected no jobs queued, got %+v", list)
		}
	}
	assertBadDir := func(t *testing.T, resp *http.Response, wantResolved, wantSubstr string) {
		t.Helper()
		defer resp.Body.Close()
		assertStatus(t, resp, http.StatusBadRequest)
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		msg := string(raw)
		for _, want := range []string{wantResolved, "--dir is relative to the workspace", ws, wantSubstr} {
			if !strings.Contains(msg, want) {
				t.Errorf("400 body = %q, want substring %q", msg, want)
			}
		}
		assertNoJobs(t)
	}

	t.Run("missing relative folder", func(t *testing.T) {
		assertBadDir(t, submit("veloverse"), filepath.Join(ws, "veloverse"), "does not exist")
	})

	t.Run("missing absolute folder inside workspace", func(t *testing.T) {
		target := filepath.Join(ws, "missing")
		assertBadDir(t, submit(target), target, "does not exist")
	})

	t.Run("file given as folder", func(t *testing.T) {
		assertBadDir(t, submit("file.txt"), file, "is not a directory")
	})

	t.Run("path under file", func(t *testing.T) {
		assertBadDir(t, submit("file.txt/sub"), filepath.Join(file, "sub"), "is not a directory")
	})

	t.Run("good relative folder", func(t *testing.T) {
		resp := submit("sub")
		assertStatus(t, resp, http.StatusCreated)
		j := decodeJSON[jobs.Job](t, resp)
		if j.Dir != sub {
			t.Fatalf("job.Dir = %q, want %q", j.Dir, sub)
		}
		t.Cleanup(func() { e.post(fmt.Sprintf("/api/jobs/%d/cancel", j.ID), nil) })
	})

	t.Run("good absolute folder", func(t *testing.T) {
		resp := submit(sub)
		assertStatus(t, resp, http.StatusCreated)
		j := decodeJSON[jobs.Job](t, resp)
		if j.Dir != sub {
			t.Fatalf("job.Dir = %q, want %q", j.Dir, sub)
		}
		t.Cleanup(func() { e.post(fmt.Sprintf("/api/jobs/%d/cancel", j.ID), nil) })
	})

	t.Run("no dir defaults to workspace", func(t *testing.T) {
		resp := submit("")
		assertStatus(t, resp, http.StatusCreated)
		j := decodeJSON[jobs.Job](t, resp)
		if j.Dir != ws {
			t.Fatalf("job.Dir = %q, want %q", j.Dir, ws)
		}
		t.Cleanup(func() { e.post(fmt.Sprintf("/api/jobs/%d/cancel", j.ID), nil) })
	})

	// POST /api/jobs has no existing outside-workspace refusal; paths outside
	// the workspace (and symlinks escaping it) keep their present 201 behavior
	// and never get the new 400 error, so it cannot be used to probe outside ws.
	t.Run("outside workspace is not probed", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			dir  string
		}{
			{"relative traversal missing", "../does-not-exist"},
			{"absolute missing", outsideMissing},
			{"absolute existing", outside},
			{"escaping symlink to missing", "escape"},
			{"escaping symlink to existing", "escape-existing"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				resp := submit(tc.dir)
				assertStatus(t, resp, http.StatusCreated)
				j := decodeJSON[jobs.Job](t, resp)
				t.Cleanup(func() { e.post(fmt.Sprintf("/api/jobs/%d/cancel", j.ID), nil) })
			})
		}
	})
}
