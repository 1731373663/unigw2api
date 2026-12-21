package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"unigw2api/codearts/auth"
)

var safeAccountID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var accountFilesMu sync.Mutex

func (h *Handler) adminImport(w http.ResponseWriter, r *http.Request) {
	var input struct {
		RawJSON string `json:"raw_json"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	if err := dec.Decode(&input); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request", "invalid credential JSON")
		return
	}
	var a auth.Auth
	if err := json.Unmarshal([]byte(input.RawJSON), &a); err != nil || !safeAccountID.MatchString(a.UserID) || strings.TrimSpace(a.Token()) == "" {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_credentials", "user_id must be a safe ID and cloud_dragon_token must be present")
		return
	}
	if _, err := time.Parse(time.RFC3339, a.Expiration); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_credentials", "expiration must be an RFC3339 timestamp")
		return
	}
	if h.cfg.AuthDir == "" {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_config", "auth_dir is required")
		return
	}
	accountFilesMu.Lock()
	defer accountFilesMu.Unlock()
	if err := auth.SaveNew(h.cfg.AuthDir, &a); err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "save_error", err.Error())
		return
	}
	h.cfg.Pool.AddAccount(&a)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "凭证已保存，账号池已同步"})
}

func (h *Handler) adminDelete(w http.ResponseWriter, r *http.Request) {
	var input struct {
		UID     string `json:"uid"`
		Confirm string `json:"confirm"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil ||
		!safeAccountID.MatchString(input.UID) || input.Confirm != input.UID {
		writeOpenAIError(w, http.StatusBadRequest, "confirm_required", "uid and matching confirm are required")
		return
	}
	accountFilesMu.Lock()
	defer accountFilesMu.Unlock()
	acct := h.cfg.Pool.Get(input.UID)
	if acct == nil {
		writeOpenAIError(w, http.StatusNotFound, "not_found", "account not found")
		return
	}
	// Only credentials inside the configured directory may be removed.
	base, err := filepath.Abs(h.cfg.AuthDir)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "delete_error", err.Error())
		return
	}
	authz := acct.AuthSnapshot()
	if authz == nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_path", fmt.Sprintf("account %s has no auth", input.UID))
		return
	}
	path, err := filepath.Abs(authz.PathSnapshot())
	if err != nil || path == "" || filepath.Dir(path) != base || !strings.HasPrefix(filepath.Base(path), "codearts-") {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_path", fmt.Sprintf("account %s has no managed credential file", input.UID))
		return
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		writeOpenAIError(w, http.StatusInternalServerError, "delete_error", err.Error())
		return
	}
	auths, err := auth.LoadDir(h.cfg.AuthDir)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "reload_error", err.Error())
		return
	}
	h.cfg.Pool.SyncToDir(auths)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "凭证已删除，账号池已同步"})
}
