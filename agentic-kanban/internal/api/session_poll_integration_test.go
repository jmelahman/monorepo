package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmelahman/kanban/internal/perffixture"
	"github.com/jmelahman/kanban/internal/perftest"
)

func TestSessionPollResolvesConfigOncePerBoard(t *testing.T) {
	f := perffixture.New(t, perffixture.S)
	project := filepath.Join(f.Boards[0].RepoPath, ".kanban.toml")
	user := filepath.Join(f.Dir, "home", "config.toml")
	t.Setenv("KANBAN_CONFIG", user)
	write := func(path, config string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Two distinct files prevent inotify from coalescing repeated opens of
	// just one file (which would hide an accidental per-session config load).
	write(project, "[harness]\nid = 'codex'\ncodex_worker_model = 'first-codex'\nagy_worker_model = 'first-agy'\n")
	write(user, "# user config\n")
	rows, err := f.Store.ListSessionsByBoard(t.Context(), f.Boards[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	// Leave some rows on the configured harness and pin the others to agy.
	for _, row := range rows[:len(rows)/2] {
		if err := f.Store.UpdateSessionHarness(t.Context(), row.ID, "agy"); err != nil {
			t.Fatal(err)
		}
	}

	sessions := fmt.Sprintf("/api/boards/%d/sessions", f.Boards[0].ID)
	for _, ep := range []struct {
		path string
		max  float64
	}{
		{sessions, 4},     // user + project for harness and model defaults
		{"/api/usage", 3}, // board settings plus user + project harness defaults
	} {
		counts, err := perftest.Measure(f.Files, 2, func() { f.Get(t, ep.path) })
		if err != nil {
			t.Fatal(err)
		}
		if perftest.FilesSupported && counts.Opens > ep.max {
			t.Errorf("%s: %.0f opens per poll, want no more than %.0f", ep.path, counts.Opens, ep.max)
		}
	}

	checkModels := func(codex, agy string) {
		t.Helper()
		resp := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, sessions, nil)
		req.Host = "localhost"
		f.Handler.ServeHTTP(resp, req)
		var rows []struct {
			Harness string `json:"agent_harness"`
			Model   string `json:"agent_model"`
		}
		if err := json.Unmarshal(resp.Body.Bytes(), &rows); resp.Code != http.StatusOK || err != nil {
			t.Fatalf("sessions: status %d, decode error %v: %s", resp.Code, err, resp.Body)
		}
		if len(rows) != f.Size.Sessions {
			t.Fatalf("got %d sessions, want %d", len(rows), f.Size.Sessions)
		}
		want := map[string]string{"codex": codex, "agy": agy}
		counts := map[string]int{}
		for _, row := range rows {
			if model, ok := want[row.Harness]; !ok || row.Model != model {
				t.Errorf("got harness %q and model %q, want one of %v", row.Harness, row.Model, want)
			}
			counts[row.Harness]++
		}
		if counts["agy"] != len(rows)/2 || counts["codex"] != len(rows)-len(rows)/2 {
			t.Errorf("unexpected harness counts: %v", counts)
		}
	}
	checkModels("first-codex", "first-agy")
	write(user, "[harness]\ncodex_worker_model = 'new-codex'\nagy_worker_model = ''\n")
	checkModels("new-codex", "")
}
