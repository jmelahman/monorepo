package hooks

import (
	"strings"
	"testing"
)

func TestHookEnvUsesAllowlist(t *testing.T) {
	t.Setenv("PATH", "/test/bin")
	t.Setenv("SECRET_SHOULD_NOT_LEAK", "sentinel")
	t.Setenv("GH_TOKEN", "ghp_secret")

	got := make(map[string]string)
	for _, kv := range hookEnv("ticket.created", map[string]string{"ticket_id": "9"}) {
		if k, v, ok := strings.Cut(kv, "="); ok {
			got[k] = v
		}
	}
	for _, secret := range []string{"SECRET_SHOULD_NOT_LEAK", "GH_TOKEN"} {
		if _, ok := got[secret]; ok {
			t.Errorf("hook env inherited %s", secret)
		}
	}
	if got["PATH"] != "/test/bin" {
		t.Errorf("hook env PATH = %q, want allowlisted server PATH", got["PATH"])
	}
	if got["KANBAN_EVENT"] != "ticket.created" {
		t.Errorf("hook env KANBAN_EVENT = %q", got["KANBAN_EVENT"])
	}
	if got["KANBAN_TICKET_ID"] != "9" {
		t.Errorf("hook env KANBAN_TICKET_ID = %q", got["KANBAN_TICKET_ID"])
	}
}
