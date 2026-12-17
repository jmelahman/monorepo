package api_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
)

func TestFileRoutesRejectInvalidSlugs(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("File Slugs")
	fs, err := board.Init(e.repoPath, board.Board{Name: "File Slugs", Columns: []string{"Doing"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Create(board.Ticket{Title: "Safe ticket", Column: "Doing"}, "director"); err != nil {
		t.Fatal(err)
	}
	// A valid ticket JSON outside .board/tickets that the encoded traversal
	// "../../secret" would reach if slugs were not validated.
	secretPath := filepath.Join(e.repoPath, "secret.json")
	secret := []byte(`{"title":"secret","column":"Doing"}`)
	if err := os.WriteFile(secretPath, secret, 0o644); err != nil {
		t.Fatal(err)
	}

	bad := []string{
		"..%2F..%2Fsecret",
		"..%2Fx",
		"%2Fetc%2Fpasswd",
		"%2E%2E%2Fx",
		"Bad_Slug",
	}
	for _, raw := range bad {
		t.Run(raw, func(t *testing.T) {
			// Read routes: ticket and attachment.
			for _, path := range []string{
				fmt.Sprintf("/api/boards/%d/files/%s", b.ID, raw),
				fmt.Sprintf("/api/boards/%d/files/%s/attachments/0", b.ID, raw),
			} {
				resp := e.get(path)
				status := resp.StatusCode
				body := readBody(t, resp)
				if status != http.StatusBadRequest {
					t.Errorf("GET %s status = %d; want 400 (body %s)", path, status, body)
				}
			}
			// Write routes: note, answer, ask, move.
			for _, tc := range []struct {
				suffix string
				body   any
			}{
				{"note", map[string]string{"text": "x"}},
				{"answer", map[string]string{"text": "x"}},
				{"ask", map[string]string{"text": "x"}},
				{"move", map[string]string{"column": "Doing"}},
			} {
				path := fmt.Sprintf("/api/boards/%d/files/%s/%s", b.ID, raw, tc.suffix)
				resp := e.post(path, tc.body)
				status := resp.StatusCode
				body := readBody(t, resp)
				if status != http.StatusBadRequest {
					t.Errorf("POST %s status = %d; want 400 (body %s)", path, status, body)
				}
			}
		})
	}
	got, err := os.ReadFile(secretPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(secret) {
		t.Fatalf("outside secret.json changed: got %q, want %q", got, secret)
	}
}
