package api_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
)

// TestAPIVersion_HeaderOnEveryResponse checks that a client can read the
// server's API version off any response, an error included.
func TestAPIVersion_HeaderOnEveryResponse(t *testing.T) {
	e := newEnv(t)
	want := strconv.Itoa(api.APIVersion)
	for _, path := range []string{"/api/health", "/api/boards", "/api/tickets/999999", "/"} {
		resp := e.get(path)
		resp.Body.Close()
		if got := resp.Header.Get(api.APIVersionHeader); got != want {
			t.Errorf("GET %s (HTTP %d): %s = %q, want %q", path, resp.StatusCode, api.APIVersionHeader, got, want)
		}
	}
}

// TestAPIVersion_InVersionEndpoints checks the version is in the JSON of both
// version endpoints, alongside the build metadata.
func TestAPIVersion_InVersionEndpoints(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/api/version", "/api/server/version"} {
		resp := e.get(path)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: HTTP %d", path, resp.StatusCode)
		}
		var body map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("GET %s: decode: %v", path, err)
		}
		resp.Body.Close()
		if got, ok := body["api_version"].(float64); !ok || int(got) != api.APIVersion {
			t.Errorf("GET %s: api_version = %v, want %d", path, body["api_version"], api.APIVersion)
		}
		if _, ok := body["version"]; !ok {
			t.Errorf("GET %s: version missing from %v", path, body)
		}
	}
}

// TestAPIVersion_ClientsMatch fails when api.APIVersion is bumped without the
// constants the web and native clients were built for.
func TestAPIVersion_ClientsMatch(t *testing.T) {
	root := filepath.Join("..", "..")
	cases := []struct {
		file string
		re   *regexp.Regexp
	}{
		{"web/src/api/apiVersion.ts", regexp.MustCompile(`export const WEB_API_VERSION = (\d+);`)},
		{"native/linux/src/api/version.rs", regexp.MustCompile(`pub const API_VERSION: u32 = (\d+);`)},
	}
	for _, c := range cases {
		src, err := os.ReadFile(filepath.Join(root, c.file))
		if err != nil {
			t.Fatalf("read %s: %v", c.file, err)
		}
		m := c.re.FindSubmatch(src)
		if m == nil {
			t.Fatalf("%s: no match for %s", c.file, c.re)
		}
		if got, _ := strconv.Atoi(string(m[1])); got != api.APIVersion {
			t.Errorf("%s says API version %d, server says %d: bump it with api.APIVersion", c.file, got, api.APIVersion)
		}
	}
}
