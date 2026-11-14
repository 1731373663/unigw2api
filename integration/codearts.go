// Package integration contains the in-process adapters between the original
// WorkBuddy gateway and the original CodeArts gateway.
package integration

import (
	"context"
	"net/http"
	"strings"

	codeartserver "unigw2api/codearts/server"
)

// CodeArtsAdapter exposes the original CodeArts handler without duplicating its
// account pool, availability probe, retry policy, or SSE parser.
type CodeArtsAdapter struct {
	Handler *codeartserver.Handler
}

// NewCodeArtsAdapter wraps an already constructed CodeArts handler.
func NewCodeArtsAdapter(h *codeartserver.Handler) *CodeArtsAdapter {
	return &CodeArtsAdapter{Handler: h}
}

// ModelEntries returns namespaced model entries. It first loads the original
// CodeArts model list so the caller sees the exact upstream IDs and metadata.
func (a *CodeArtsAdapter) ModelEntries(ctx context.Context) []map[string]any {
	if a == nil || a.Handler == nil {
		return nil
	}
	entries := a.Handler.ModelEntries(ctx)
	out := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		id, _ := entry["id"].(string)
		if strings.TrimSpace(id) == "" {
			continue
		}
		entry["id"] = "codearts:" + id
		entry["provider"] = "codearts"
		out = append(out, entry)
	}
	return out
}

// Chat removes the public namespace and delegates to the original handler.
func (a *CodeArtsAdapter) Chat(w http.ResponseWriter, r *http.Request, body []byte, publicModel, bareModel string, stream bool) {
	if a == nil || a.Handler == nil {
		http.Error(w, "CodeArts provider is not configured", http.StatusServiceUnavailable)
		return
	}
	a.Handler.ServeChat(w, r, body, publicModel, bareModel, stream)
}
