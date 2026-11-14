package server

import "strings"

// isGPTModelName reports whether a model is GPT-family.
func isGPTModelName(name string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(name)), "gpt-")
}

// resolveModel parses the optional realm prefix.
// GPT-family models default to global; codearts: preserves its namespace.
func resolveModel(model string) (realm, bare string) {
	idx := strings.IndexByte(model, ':')
	if idx < 0 {
		if isGPTModelName(model) {
			return "global", model
		}
		return "cn", model
	}
	prefix := model[:idx]
	if prefix != "cn" && prefix != "global" && prefix != "codearts" {
		return "cn", model
	}
	bare = model[idx+1:]
	if prefix != "codearts" && isGPTModelName(bare) {
		return "global", bare
	}
	return prefix, bare
}

func ResolveModel(model string) (realm, bare string) {
	return resolveModel(model)
}
