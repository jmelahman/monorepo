package api_test

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
)

func doRaw(t *testing.T, e *testEnv, method, path, contentType, origin, host string, body []byte) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if host != "" {
		req.Host = host
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestAPIRejectsCrossOriginMutation(t *testing.T) {
	e := newEnv(t)
	resp := doRaw(t, e, http.MethodPost, "/api/boards", "application/json", "http://evil.example", "", []byte(`{"name":"pwn","mount_path":"/tmp"}`))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin POST status = %d, want 403", resp.StatusCode)
	}
	_ = readBody(t, resp)

	// Same-origin is accepted.
	resp = doRaw(t, e, http.MethodPost, "/api/boards", "application/json", e.srv.URL, "", []byte(`{"name":"ok-origin","mount_path":"/tmp"}`))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("same-origin POST status = %d, want 201", resp.StatusCode)
	}
	_ = readBody(t, resp)
}

func TestAPIRequiresJSONContentType(t *testing.T) {
	e := newEnv(t)
	for _, tc := range []struct {
		name string
		ct   string
	}{
		{"text/plain", "text/plain"},
		{"missing", ""},
		{"form", "application/x-www-form-urlencoded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := doRaw(t, e, http.MethodPost, "/api/boards", tc.ct, "", "", []byte(`{"name":"pwn","mount_path":"/tmp"}`))
			if resp.StatusCode != http.StatusUnsupportedMediaType {
				t.Fatalf("status = %d, want 415", resp.StatusCode)
			}
			_ = readBody(t, resp)
		})
	}

	// Bodyless mutations stay usable without a Content-Type.
	resp := doRaw(t, e, http.MethodPost, "/api/sessions/9999/stop", "", "", "", nil)
	if resp.StatusCode == http.StatusUnsupportedMediaType {
		t.Fatalf("bodyless POST got 415")
	}
	_ = readBody(t, resp)
}

func TestAPIRejectsDisallowedHost(t *testing.T) {
	e := newEnv(t)
	// Matching Origin and Host (DNS rebinding) are rejected by the Host allowlist.
	resp := doRaw(t, e, http.MethodGet, "/api/boards", "", "", "evil.example", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("GET with evil Host status = %d, want 403", resp.StatusCode)
	}
	_ = readBody(t, resp)
	resp = doRaw(t, e, http.MethodPost, "/api/boards", "application/json", "http://evil.example", "evil.example", []byte(`{"name":"pwn","mount_path":"/tmp"}`))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("POST with spoofed Host status = %d, want 403", resp.StatusCode)
	}
	_ = readBody(t, resp)
}

func TestAPIAllowsConfiguredHost(t *testing.T) {
	t.Setenv("KANBAN_ALLOWED_HOSTS", "kanban.lan")
	e := newEnv(t)
	resp := doRaw(t, e, http.MethodGet, "/api/boards", "", "", "kanban.lan", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET with configured Host status = %d, want 200", resp.StatusCode)
	}
	_ = readBody(t, resp)
	resp = doRaw(t, e, http.MethodPost, "/api/boards", "application/json", "http://kanban.lan", "kanban.lan", []byte(`{"name":"configured-host","mount_path":"/tmp"}`))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST with configured Host/Origin status = %d, want 201", resp.StatusCode)
	}
	_ = readBody(t, resp)
}

func TestAPIRejectsOversizedBody(t *testing.T) {
	e := newEnv(t)
	body := []byte(`{"name":"` + strings.Repeat("a", 5<<20) + `","mount_path":"/tmp"}`)
	resp := doRaw(t, e, http.MethodPost, "/api/boards", "application/json", "", "", body)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized POST status = %d, want 413", resp.StatusCode)
	}
	_ = readBody(t, resp)

	// The error-report endpoint also surfaces 413 rather than swallowing it.
	resp = doRaw(t, e, http.MethodPost, "/api/errors", "application/json", "", "", body)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized /api/errors status = %d, want 413", resp.StatusCode)
	}
	_ = readBody(t, resp)
}
