package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"unigw2api/codearts/pool"
	caserver "unigw2api/codearts/server"
)

func TestCodeArtsSessionPermissionsAndAccountLifecycle(t *testing.T) {
	cfg := testConfig()
	cfg.GatewayAPIKey = "internal-key"
	cfg.CodeArtsEnabled = true
	p, _ := pool.New(nil, pool.Config{}, "")
	ca := caserver.NewHandler(caserver.Config{Pool: p, AuthDir: t.TempDir(), APIKey: cfg.GatewayAPIKey, Listen: ":7863"})
	s := NewServer(cfg, nil, http.NotFoundHandler(), "test")
	s.SetCodeArtsHandler(ca)
	h := s.Handler()
	token, ok, _ := s.sessions.Create(cfg.UI.Username, cfg.UI.Password, cfg, "test")
	if !ok {
		t.Fatal("login failed")
	}
	request := func(method, path, body, authorization string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+authorization)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := request("GET", "/api/codearts/accounts", "", cfg.GatewayAPIKey); w.Code != 401 {
		t.Fatalf("API key bypassed GUI session: %d", w.Code)
	}
	if w := request("GET", "/api/codearts/accounts", "", token); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	importBody, _ := json.Marshal(map[string]string{"raw_json": `{"user_id":"test-user","cloud_dragon_token":"test-token","expiration":"2099-01-01T00:00:00Z"}`})
	cfg.ReadOnly = true
	if w := request("POST", "/api/codearts/accounts/import", string(importBody), token); w.Code != 403 {
		t.Fatalf("read-only bypass: %d", w.Code)
	}
	cfg.ReadOnly = false
	if w := request("POST", "/api/codearts/accounts/import", string(importBody), token); w.Code != 200 || len(p.Accounts()) != 1 {
		t.Fatalf("import failed: %d %s", w.Code, w.Body.String())
	}
	if w := request("POST", "/api/codearts/accounts/delete", `{"uid":"test-user","confirm":"test-user"}`, token); w.Code != 403 {
		t.Fatalf("dangerous_ops bypass: %d", w.Code)
	}
	cfg.DangerousOps = true
	if w := request("POST", "/api/codearts/accounts/delete", `{"uid":"test-user","confirm":"wrong"}`, token); w.Code != 400 {
		t.Fatal("delete without confirmation")
	}
	if w := request("POST", "/api/codearts/accounts/delete", `{"uid":"test-user","confirm":"test-user"}`, token); w.Code != 200 || len(p.Accounts()) != 0 {
		t.Fatalf("delete failed: %d %s", w.Code, w.Body.String())
	}
	malicious, _ := json.Marshal(map[string]string{"raw_json": `{"user_id":"../../escape","cloud_dragon_token":"token","expiration":"2099-01-01T00:00:00Z"}`})
	if w := request("POST", "/api/codearts/accounts/import", string(malicious), token); w.Code != 400 {
		t.Fatal("unsafe account ID accepted")
	}
	start := request("POST", "/api/codearts/oauth/start", `{}`, token)
	if start.Code != 200 || !strings.Contains(start.Body.String(), "auth_url") {
		t.Fatalf("OAuth start: %d %s", start.Code, start.Body.String())
	}
	if w := request("POST", "/api/codearts/../../v1/chat/completions", `{}`, token); w.Code == 200 {
		t.Fatal("non-admin path accepted")
	}
	cfg.CodeArtsEnabled = false
	if w := request("GET", "/api/codearts/accounts", "", token); w.Code != 503 {
		t.Fatalf("disabled provider: %d", w.Code)
	}
}
