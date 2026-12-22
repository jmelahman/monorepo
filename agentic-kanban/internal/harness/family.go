package harness

import "strings"

// NormalizeModelID returns a lowercased model identifier with surrounding
// whitespace and any #variant suffix removed.
func NormalizeModelID(model string) string {
	model = strings.ToLower(strings.TrimSpace(model))
	if base, _, ok := strings.Cut(model, "#"); ok {
		model = base
	}
	return strings.TrimSpace(model)
}

// SameModel reports whether two model identifiers refer to the same base model
// (ignoring whitespace, case, and #variant suffix).
func SameModel(a, b string) bool {
	na, nb := NormalizeModelID(a), NormalizeModelID(b)
	return na != "" && na == nb
}

// ModelFamily returns the normalized model family for a harness and model
// (such as "openai", "deepseek", "anthropic", or "google"), or "" when the
// family cannot be determined. An explicit model takes precedence over the
// harness default; harness defaults apply only when model is empty.
func ModelFamily(harnessID, model string) string {
	base := NormalizeModelID(model)
	if base != "" {
		return modelFamilyFromID(base)
	}
	switch strings.ToLower(strings.TrimSpace(harnessID)) {
	case "claude":
		return "anthropic"
	case "codex":
		return "openai"
	case "agy":
		return "google"
	case "opencode":
		return modelFamilyFromID(NormalizeModelID(OpencodeDefaultModel))
	default:
		return ""
	}
}

func modelFamilyFromID(base string) string {
	provider := ""
	name := base
	if _, after, ok := strings.CutLast(base, "/"); ok {
		name = after
		if before, _, ok := strings.Cut(base, "/"); ok {
			provider = before
		}
	}
	if fam := familyFromName(name); fam != "" {
		return fam
	}
	// Only trust first-party provider names; never treat aggregators like
	// opencode, opencode-go, openrouter, or local as a model family.
	switch provider {
	case "openai", "anthropic", "google", "deepseek", "mistral", "xai", "meta", "qwen", "moonshot", "minimax":
		return provider
	default:
		return ""
	}
}

func familyFromName(name string) string {
	switch {
	case strings.Contains(name, "deepseek"):
		return "deepseek"
	case strings.Contains(name, "claude"),
		hasFamilyToken(name, "sonnet"),
		hasFamilyToken(name, "opus"),
		hasFamilyToken(name, "haiku"):
		return "anthropic"
	case strings.Contains(name, "gemini"):
		return "google"
	case strings.HasPrefix(name, "gpt"),
		strings.Contains(name, "chatgpt"),
		strings.Contains(name, "codex"),
		hasReasoningPrefix(name, "o1"),
		hasReasoningPrefix(name, "o3"),
		hasReasoningPrefix(name, "o4"):
		return "openai"
	case strings.HasPrefix(name, "glm"), strings.Contains(name, "chatglm"), strings.Contains(name, "zhipu"):
		return "glm"
	case strings.Contains(name, "qwen"):
		return "qwen"
	case strings.Contains(name, "kimi"), strings.Contains(name, "moonshot"):
		return "moonshot"
	case strings.Contains(name, "minimax"):
		return "minimax"
	case strings.Contains(name, "llama"):
		return "meta"
	case strings.Contains(name, "mistral"), strings.Contains(name, "devstral"), strings.Contains(name, "codestral"):
		return "mistral"
	case strings.Contains(name, "grok"):
		return "xai"
	default:
		return ""
	}
}

func hasFamilyToken(name, token string) bool {
	if name == token {
		return true
	}
	if strings.HasPrefix(name, token) {
		next := name[len(token)]
		return next == '-' || next == '.' || next == '_'
	}
	return false
}

func hasReasoningPrefix(name, prefix string) bool {
	return hasFamilyToken(name, prefix)
}
