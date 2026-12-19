package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"unigw2api/codearts/auth"
	"unigw2api/codearts/pool"
	"unigw2api/codearts/upstream"
)

// 修复 D-4：未鉴权的 /oauth/callback 不得开放重定向，也不能用已知 ticket_id 篡改 secret。
func TestOAuthCallbackRejectsNonPortalRedirect(t *testing.T) {
	h := NewHandler(Config{APIKey: "panel-key", AuthDir: t.TempDir(), Listen: ":7866"})
	// 先创建一个活跃登录会话拿 ticket_id。
	startReq := httptest.NewRequest(http.MethodPost, "/admin/api/oauth/start", bytes.NewReader([]byte("{}")))
	startReq.Header.Set("Authorization", "Bearer panel-key")
	startRec := httptest.NewRecorder()
	h.ServeHTTP(startRec, startReq)
	var start struct {
		SessionID string `json:"session_id"`
	}
	_ = json.Unmarshal(startRec.Body.Bytes(), &start)
	sess := h.oauth.get(start.SessionID)

	// 外域 redirect：拒绝，不 307。
	evil := "https://evil.example/steal?ticket_id=" + url.QueryEscape(sess.TicketID)
	req := httptest.NewRequest(http.MethodGet, "/oauth/callback?secret=attacker-secret&redirect="+url.QueryEscape(evil), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusTemporaryRedirect || rec.Header().Get("Location") != "" {
		t.Fatalf("open redirect allowed: code=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if got := h.oauth.get(start.SessionID); got.Secret == "attacker-secret" || got.TicketFallback {
		t.Fatalf("attacker secret injected: %+v", got)
	}
}

// 修复 D-5：身份不可用时 saveLoginResult 不得落盘空 uid / unknown 文件。
func TestSaveLoginResultRejectsEmptyIdentity(t *testing.T) {
	h := NewHandler(Config{APIKey: "panel-key", AuthDir: t.TempDir(), Listen: ":7866"})
	// STS 指向一个恒失败的地址：lookupIdentity 失败；refresh_token 非 JWT：identityFromRefreshToken 返回空。
	h.cfg.LoginConfig.STSHost = "http://127.0.0.1:1"
	tok := &upstream.TokenResponse{UserName: "someone", RefreshToken: "opaque-token"}
	tok.Credentials.SecurityToken = "st"
	tok.Credentials.Expiration = time.Now().Add(time.Hour).Format(time.RFC3339)
	if err := h.saveLoginResult(tok, "verifier"); err == nil {
		t.Fatal("saveLoginResult accepted empty identity")
	}
}

// 修复 D-2：ticket 回退通道必须把 DPoP 私钥一并保存，否则后续无法刷新。
func TestOAuthTicketFallbackSavesDPoPKey(t *testing.T) {
	sts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"user_id":"u-dpop","user_name":"tester","domain_id":"domain","refresh_token":"refresh-token","credentials":{"access_key_id":"ak","secret_access_key":"sk","security_token":"st","expiration":"2026-09-03T00:00:00Z"}}`)
	}))
	defer sts.Close()
	loginCfg := upstream.DefaultLoginConfig()
	loginCfg.STSHost = sts.URL
	loginCfg.SnapManager = sts.URL
	p, err := pool.New(nil, pool.Config{LoginConfig: loginCfg}, "")
	if err != nil {
		t.Fatal(err)
	}
	authDir := t.TempDir()
	h := NewHandler(Config{APIKey: "panel-key", AuthDir: authDir, Listen: ":7866", Pool: p, OAuthClient: upstream.New(5 * time.Second), LoginConfig: loginCfg})
	startReq := httptest.NewRequest(http.MethodPost, "/admin/api/oauth/start", bytes.NewReader([]byte("{}")))
	startReq.Header.Set("Authorization", "Bearer panel-key")
	startRec := httptest.NewRecorder()
	h.ServeHTTP(startRec, startReq)
	var start struct {
		SessionID string `json:"session_id"`
	}
	_ = json.Unmarshal(startRec.Body.Bytes(), &start)
	sess := h.oauth.get(start.SessionID)
	h.oauth.enableTicketFallbackByID(start.SessionID, "portal-secret")

	pollBody, _ := json.Marshal(map[string]string{"session_id": start.SessionID})
	pollReq := httptest.NewRequest(http.MethodPost, "/admin/api/oauth/poll", bytes.NewReader(pollBody))
	pollReq.Header.Set("Authorization", "Bearer panel-key")
	pollRec := httptest.NewRecorder()
	h.ServeHTTP(pollRec, pollReq)
	if !strings.Contains(pollRec.Body.String(), `"done"`) {
		t.Fatalf("ticket fallback did not finish: %s", pollRec.Body.String())
	}
	_ = sess
	auths, err := auth.LoadDir(authDir)
	if err != nil || len(auths) != 1 {
		t.Fatalf("load auths: %v len=%d", err, len(auths))
	}
	if len(auths[0].DPoPPrivateJWK()) == 0 || auths[0].DPoPPrivateJWK()["d"] == "" {
		t.Fatal("ticket fallback credential missing DPoP private key")
	}
}

// 修复 D-1：AcquireLockWaitContext 在 ctx 取消时立即返回，不再空等满 timeout。
func TestAcquireLockWaitContextCancel(t *testing.T) {
	p, err := pool.New(nil, pool.Config{MaxConcurrent: 1}, "")
	if err != nil {
		t.Fatal(err)
	}
	a := auth.New("u-lock", "user", "domain", "token", "ak", "sk", time.Now().Add(time.Hour).Format(time.RFC3339), "", "verifier")
	p.SetMaxConcurrent("u-lock", 1)
	p.SyncToDir([]*auth.Auth{a})
	if !p.AcquireLockWait("u-lock", 0) {
		t.Fatal("setup acquire failed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if p.AcquireLockWaitContext(ctx, "u-lock", 5*time.Second) {
		t.Fatal("acquired despite full slot")
	}
	if time.Since(start) > time.Second {
		t.Fatalf("ctx cancellation ignored, waited %v", time.Since(start))
	}
}

// 修复 D-3：刷新 token 时使用凭证自带的 client_id。
func TestRefreshTokenUsesAccountClientID(t *testing.T) {
	var gotClient string
	sts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		gotClient = r.Form.Get("client_id")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"refresh_token":"new-rt","credentials":{"access_key_id":"ak2","secret_access_key":"sk2","security_token":"st2","expiration":"2030-01-01T00:00:00Z"}}`)
	}))
	defer sts.Close()
	dpopPrivateJWK, err := upstream.NewDPoPPrivateJWK()
	if err != nil {
		t.Fatal(err)
	}
	loginCfg := upstream.DefaultLoginConfig()
	loginCfg.STSHost = sts.URL
	a := auth.New("u-client", "user", "domain", "token", "ak", "sk", time.Now().Add(time.Hour).Format(time.RFC3339), "refresh", "verifier", map[string]string(dpopPrivateJWK))
	a.SetClientID("custom-client-id")
	dir := t.TempDir()
	if err := auth.SaveNew(dir, a); err != nil {
		t.Fatal(err)
	}
	loaded, err := auth.LoadDir(dir)
	if err != nil || len(loaded) != 1 {
		t.Fatalf("load: %v", err)
	}
	if _, err := pool.New(loaded, pool.Config{LoginConfig: loginCfg}, ""); err != nil {
		t.Fatal(err)
	}
	p, _ := pool.New(loaded, pool.Config{LoginConfig: loginCfg}, "")
	if err := p.RefreshToken("u-client"); err != nil {
		t.Fatal(err)
	}
	if gotClient != "custom-client-id" {
		t.Fatalf("refresh used client_id=%q want custom-client-id", gotClient)
	}
}
