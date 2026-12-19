package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"unigw2api/gui/authstore"
	"unigw2api/gui/config"
	"unigw2api/gui/gateway"
	"unigw2api/gui/ops"
	upstream "unigw2api/gui/workbuddy"
)

// TestNormalizeProvidersMissingAPIKeyIsEmpty 缺 api_key 时不能再产出字符串 "<nil>"。
func TestNormalizeProvidersMissingAPIKeyIsEmpty(t *testing.T) {
	out := normalizeProviders([]any{map[string]any{"name": "x", "base_url": "https://e.com/v1"}})
	if len(out) != 1 {
		t.Fatalf("len=%d", len(out))
	}
	if out[0].APIKey != "" {
		t.Fatalf("api_key=%q want empty", out[0].APIKey)
	}
	if out[0].Name != "x" || out[0].BaseURL != "https://e.com/v1" {
		t.Fatalf("unexpected: %+v", out[0])
	}
}

func TestValidateProviderBaseURL(t *testing.T) {
	for _, bad := range []string{"ftp://e.com/v1", "file:///etc/passwd", "http://user:pw@e.com", "e.com/v1", "://"} {
		if err := validateProviderBaseURL(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
	for _, good := range []string{"https://api.example.com/v1", "http://127.0.0.1:8080/v1"} {
		if err := validateProviderBaseURL(good); err != nil {
			t.Errorf("%q should be accepted: %v", good, err)
		}
	}
}

func TestProviderTestAndModelsRespectReadOnly(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.UI.Username = "admin"
	cfg.UI.Password = "pw"
	cfg.UI.TTL = 0
	cfg.ReadOnly = true
	store, err := authstore.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := ops.New(cfg, store, gateway.New("http://127.0.0.1:1", func() string { return "" }, 0), upstream.New(0))
	s := NewServer(cfg, svc, http.NotFoundHandler(), "test")
	token, ok, _ := s.sessions.Create("admin", "pw", cfg, "1.1.1.1")
	if !ok {
		t.Fatal("login failed")
	}
	for _, tc := range []struct{ path, body string }{
		{"/api/providers/test", `{"name":"p","base_url":"http://127.0.0.1:1/v1"}`},
		{"/api/providers/models", `{"name":"p","base_url":"http://127.0.0.1:1/v1"}`},
		{"/api/accounts/u1/models", `{"enabled_models":["m"]}`},
	} {
		method := http.MethodPost
		if strings.HasSuffix(tc.path, "/models") && strings.HasPrefix(tc.path, "/api/accounts") {
			method = http.MethodPut
		}
		req := httptest.NewRequest(method, tc.path, strings.NewReader(tc.body))
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: code=%d body=%s want 403 read_only", tc.path, w.Code, w.Body.String())
		}
	}
}

func TestGeminiExchangeRejectsReservedProviderName(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.UI.Username = "admin"
	cfg.UI.Password = "pw"
	cfg.UI.TTL = 0
	store, err := authstore.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := ops.New(cfg, store, gateway.New("http://127.0.0.1:1", func() string { return "" }, 0), upstream.New(0))
	s := NewServer(cfg, svc, http.NotFoundHandler(), "test")
	token, ok, _ := s.sessions.Create("admin", "pw", cfg, "1.1.1.1")
	if !ok {
		t.Fatal("login failed")
	}
	req := httptest.NewRequest(http.MethodPost, "/api/gemini/exchange", strings.NewReader(`{"code":"abc","name":"global"}`))
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	// 保留名校验发生在调用 Google 之前，因此无需网络即可返回 400。
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "保留路由") {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	_ = context.Background()
}
