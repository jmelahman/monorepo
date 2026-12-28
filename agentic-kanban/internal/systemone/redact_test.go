package systemone

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/testenv"
)

func TestRedactState(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"plain text unchanged", "panic: nil pointer at handler.go:42", "panic: nil pointer at handler.go:42"},
		{"bearer token", "Authorization: Bearer abc.def-123_XYZ", "Authorization: Bearer [REDACTED]"},
		{"lowercase bearer", "bearer s3cr3tValue", "Bearer [REDACTED]"},
		{"api key assignment", "GET /hook?api_key=abc123&x=1", "GET /hook?api_key=[REDACTED]&x=1"},
		{"quoted secret", `config: {"token": "abc def"}`, `config: {"token": [REDACTED]}`},
		{"password colon", "password: hunter2", "password: [REDACTED]"},
		{"access key", "access_key=AKIA1234", "access_key=[REDACTED]"},
		{"labeled prefix token", "key sk-abcdef1234567890 leaked", "key [REDACTED] leaked"},
		{"github token", "ghp_abcdefgh12345678", "[REDACTED]"},
		{"multiple secrets", "Bearer one api_key=two token=three", "Bearer [REDACTED] api_key=[REDACTED] token=[REDACTED]"},
		{"ordinary word token untouched", "token limit exceeded", "token limit exceeded"},
		{"database password env", "DATABASE_PASSWORD=hunter2", "DATABASE_PASSWORD=[REDACTED]"},
		{"my secret env quoted", `MY_SECRET="s3cr3t value"`, "MY_SECRET=[REDACTED]"},
		{"kanban clef token env", "KANBAN_CLEF_TOKEN=cf_token_123", "KANBAN_CLEF_TOKEN=[REDACTED]"},
		{"escaped quote in value", `password="abc\"def\"ghi" user=bob`, "password=[REDACTED] user=bob"},
		{"escaped quote single quoted", `token='a\'b c'`, "token=[REDACTED]"},
		{"basic auth", "Authorization: Basic dXNlcjpzZWNyZXQ=", "Authorization: Basic [REDACTED]"},
		{"github fine-grained pat", "clone github" + "_pat_11ABCDEFGH12345678", "clone [REDACTED]"},
		{"slack token", "hook " + "xoxb" + "-1234567890-abcdef", "hook [REDACTED]"},
		{"google api key", "AIza" + "SyD-1234567890abcdefGHIJKL", "[REDACTED]"},
		{"bare jwt", "eyJ" + "hbGciOiJIUzI1NiJ9." + "eyJzdWIiOiIxMjM0NTYifQ." + "SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c", "[REDACTED]"},
		{"url userinfo", "https://alice:s3cr3t@example.com/repo.git", "https://alice:[REDACTED]@example.com/repo.git"},
		{"pem private key", "before\n" + "-----BEGIN " + "OPENSSH PRIVATE KEY-----\nabcdef123456\n-----END " + "OPENSSH PRIVATE KEY-----\nafter", "before\n[REDACTED]\nafter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := RedactState(tc.in); got != tc.want {
				t.Errorf("RedactState(%q) = %q; want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestPrepareStateRedactsAndBounds(t *testing.T) {
	raw := "Authorization: Bearer supersecret999\n" + strings.Repeat("a", MaxStateBytes+500) + "\ntoken=tailsecret"
	got := PrepareState(raw)
	if len(got) > MaxStateBytes {
		t.Fatalf("len(PrepareState) = %d; cap is %d", len(got), MaxStateBytes)
	}
	if strings.Contains(got, "supersecret999") || strings.Contains(got, "tailsecret") {
		t.Fatalf("PrepareState leaked secret: %q", got[:min(len(got), 120)])
	}
	if !strings.Contains(got, "Bearer [REDACTED]") || !strings.HasSuffix(got, "[truncated]") {
		t.Fatalf("PrepareState missing redaction or truncation marker")
	}
}

func TestAskSendsRedactedState(t *testing.T) {
	var got struct {
		State string `json:"state"`
	}
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"model":"kev-latest","answers":{"q":{"type":"noul","noul":0.1}}}`))
	}))
	defer srv.Close()

	client := newKev(srv.URL, &http.Client{Timeout: time.Second})
	state := "request failed: Authorization: Bearer abc.def api_key=sk-live-1234567890"
	if _, err := client.Ask(context.Background(), state, []Question{{ID: "q", Type: KindNoul, Instructions: "?"}}); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"abc.def", "sk-live-1234567890"} {
		if strings.Contains(got.State, secret) {
			t.Errorf("sent state leaked %q: %q", secret, got.State)
		}
	}
	if !strings.Contains(got.State, "[REDACTED]") {
		t.Errorf("sent state missing redaction marker: %q", got.State)
	}
}
