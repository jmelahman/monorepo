package harness

import "testing"

func TestModelFamily(t *testing.T) {
	tests := []struct {
		harness string
		model   string
		want    string
	}{
		{"opencode", "", "deepseek"},
		{"opencode", "opencode-go/deepseek-v4.1-flash", "deepseek"},
		{"opencode", "opencode-go/gpt-6-luna#xhigh", "openai"},
		{"opencode", "opencode-go/glm-5.3#high", "glm"},
		{"opencode", "opencode-go/qwen3-coder", "qwen"},
		{"opencode", "opencode-go/kimi-k2", "moonshot"},
		{"opencode", "opencode-go/minimax-m2", "minimax"},
		{"opencode", "openrouter/anthropic/claude-sonnet-4", "anthropic"},
		{"opencode", "openrouter/google/gemini-2.5-pro", "google"},
		{"opencode", "opencode/big-pickle", ""},
		{"opencode", "opencode-go/mystery-model", ""},
		{"claude", "", "anthropic"},
		{"claude", "sonnet", "anthropic"},
		{"claude", "opus", "anthropic"},
		{"claude", "claude-3-7-sonnet", "anthropic"},
		{"agy", "", "google"},
		{"agy", "gemini-2.5-pro", "google"},
		{"agy", "claude-sonnet-4-5", "anthropic"},
		{"codex", "", "openai"},
		{"codex", "o3-mini", "openai"},
		{"codex", "gpt-5-codex", "openai"},
		{"unknown", "", ""},
		{"opencode", "openai/custom-model", "openai"},
		{"opencode", "anthropic/custom-model", "anthropic"},
		{"opencode", "mistral/devstral-small", "mistral"},
		{"opencode", "xai/grok-4", "xai"},
		{"opencode", "meta/llama-4", "meta"},
	}
	for _, tc := range tests {
		if got := ModelFamily(tc.harness, tc.model); got != tc.want {
			t.Errorf("ModelFamily(%q, %q) = %q, want %q", tc.harness, tc.model, got, tc.want)
		}
	}
}

func TestSameModel(t *testing.T) {
	if !SameModel("opencode-go/gpt-6-luna#xhigh", "opencode-go/gpt-6-luna#medium") {
		t.Fatal("variants of same model should match")
	}
	if !SameModel(" OpenCode-Go/DeepSeek-V4.1-Flash ", "opencode-go/deepseek-v4.1-flash") {
		t.Fatal("case/whitespace should be ignored")
	}
	if SameModel("opencode-go/deepseek-v4.1-flash", "opencode-go/gpt-6-luna#xhigh") {
		t.Fatal("different models should not match")
	}
	if SameModel("", "") {
		t.Fatal("empty models should not match")
	}
}
