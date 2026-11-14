package api

import (
	"net/http"

	"unigw2api/gui/ops"
)

func (s *Server) handleCodeArtsAction(w http.ResponseWriter, r *http.Request) {
	if s.cfg.ReadOnly {
		writeError(w, ops.ErrReadOnly)
		return
	}
	action := r.PathValue("action")
	switch action {
	case "credits", "checkin", "keepalive", "reload",
		"accounts/enable", "accounts/disable", "accounts/clear-cooldown",
		"accounts/import", "accounts/delete", "oauth/start", "oauth/poll", "oauth/import-callback":
	default:
		http.NotFound(w, r)
		return
	}
	if (action == "accounts/delete" || action == "accounts/enable" || action == "accounts/clear-cooldown") && !s.cfg.DangerousOps {
		writeError(w, ops.ErrDangerousDisabled)
		return
	}
	s.serveCodeArts(w, r, "/admin/api/"+action)
}

func (s *Server) serveCodeArts(w http.ResponseWriter, r *http.Request, path string) {
	if !s.cfg.CodeArtsEnabled || s.codeArts == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"enabled": false, "accounts": []any{}, "error": "CodeArts 已禁用", "code": "provider_disabled",
		})
		return
	}
	clone := r.Clone(r.Context())
	clone.URL.Path = path
	clone.URL.RawPath = ""
	clone.Header = r.Header.Clone()
	clone.Header.Set("Authorization", "Bearer "+s.cfg.GatewayAPIKey)
	clone.Header.Del("Cookie")
	clone.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	s.codeArts.ServeHTTP(w, clone)
}
