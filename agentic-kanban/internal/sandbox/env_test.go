package sandbox

import "testing"

func TestMergeEnvUnsetPrefixes(t *testing.T) {
	got := mergeEnv(
		[]string{"PATH=/bin", "KANBAN_SESSION_ID=7", "KANBAN_API_URL=http://x", "OPENCODE_CONFIG_CONTENT={}"},
		map[string]string{"KEEP": "1"},
		[]string{"EXTRA=2"},
		[]string{"OPENCODE_CONFIG_CONTENT"},
		[]string{"KANBAN_"},
	)
	want := []string{"EXTRA=2", "KEEP=1", "PATH=/bin"}
	if len(got) != len(want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("env = %v, want %v", got, want)
		}
	}
}
